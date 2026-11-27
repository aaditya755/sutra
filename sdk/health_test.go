package sutra

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testWorker(t *testing.T, handler http.HandlerFunc, opts WorkerOptions) *Worker {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := NewClient(ClientOptions{URL: srv.URL, RetryFor: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil)) // the panics below are expected
	}
	w := NewWorker(c, "q", opts)
	RegisterActivity(w, "noop", func(ctx context.Context, in string) (string, error) { return in, nil })
	return w
}

func waitFor(t *testing.T, what string, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !fn() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWorkerHealthNormalAndHandler(t *testing.T) {
	w := testWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		rw.WriteHeader(http.StatusNoContent) // empty queue
	}, WorkerOptions{})
	if h := w.Health(); h.Running || len(h.Pollers) != 0 {
		t.Fatalf("before Start: %+v", h)
	}
	w.Start()
	defer w.Stop()
	waitFor(t, "a successful poll", 2*time.Second, func() bool {
		h := w.Health()
		return len(h.Pollers) == 2 && !h.Pollers[0].LastSuccessAt.IsZero()
	})
	h := w.Health()
	if !h.Healthy || h.Degraded || !h.Running {
		t.Fatalf("normal: %+v", h)
	}
	rec := httptest.NewRecorder()
	w.HealthHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health/sutra", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"healthy":true`) {
		t.Fatalf("handler: %d %s", rec.Code, rec.Body)
	}
	w.Stop()
	if h := w.Health(); h.Running || h.Pollers[0].State != "stopped" {
		t.Fatalf("after Stop: %+v", h)
	}
}

// The server keeps failing: the worker is degraded but still healthy, because
// restarting the service would not bring the server back.
func TestWorkerHealthServerDown(t *testing.T) {
	w := testWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		rw.WriteHeader(http.StatusServiceUnavailable)
	}, WorkerOptions{})
	w.Start()
	defer w.Stop()
	waitFor(t, "degraded", 5*time.Second, func() bool { return w.Health().Degraded })
	h := w.Health()
	worst := 0
	for _, p := range h.Pollers {
		worst = max(worst, p.ConsecutiveErrors)
	}
	if !h.Healthy || !strings.Contains(h.Reason, "cannot reach the Sutra server") || worst < 3 {
		t.Fatalf("server down: %+v", h)
	}
}

// A poll that panics every time: the loop and the process keep running; after a few
// panics in a row the worker reports unhealthy (a restart might help).
func TestWorkerHealthPollPanics(t *testing.T) {
	w := testWorker(t, func(rw http.ResponseWriter, r *http.Request) { rw.WriteHeader(http.StatusNoContent) }, WorkerOptions{})
	w.started = true
	p := &pollerState{kind: "activity-1", startedAt: time.Now()}
	w.pollStates = append(w.pollStates, p)
	var calls atomic.Int32
	w.pollers.Add(1)
	go w.pollLoop(p, w.actSlots, func() bool { calls.Add(1); panic("bug in poll") })
	waitFor(t, "three panics", 10*time.Second, func() bool { return calls.Load() >= 3 })
	waitFor(t, "unhealthy", 2*time.Second, func() bool { return !w.Health().Healthy })
	if h := w.Health(); !strings.Contains(h.Reason, "keeps crashing") || h.Pollers[0].Panics < 3 {
		t.Fatalf("panicking poll: %+v", h)
	}
	if len(w.actSlots) != 0 {
		t.Fatalf("a panicking poll leaked %d slots", len(w.actSlots))
	}
	w.stopPoll()
	w.pollers.Wait()
}

// A poll that hangs (no attempt finishes while a slot is free) is "stuck"; a loop
// waiting because every slot is busy is not.
func TestWorkerHealthStuckVersusBusy(t *testing.T) {
	w := testWorker(t, func(rw http.ResponseWriter, r *http.Request) {}, WorkerOptions{HealthStallAfter: 150 * time.Millisecond, MaxConcurrentActivities: 1})
	w.started = true
	stuck := &pollerState{kind: "activity-1", startedAt: time.Now()}
	w.pollStates = []*pollerState{stuck}
	release := make(chan struct{})
	w.pollers.Add(1)
	go w.pollLoop(stuck, w.actSlots, func() bool { <-release; return true })
	waitFor(t, "stuck", 2*time.Second, func() bool { return !w.Health().Healthy })
	if h := w.Health(); !strings.Contains(h.Reason, "stuck") {
		t.Fatalf("hung poll: %+v", h)
	}
	close(release)
	w.stopPoll()
	w.pollers.Wait()

	// Busy: the only slot is taken by a running task, so the loop waits for it.
	w2 := testWorker(t, func(rw http.ResponseWriter, r *http.Request) {}, WorkerOptions{HealthStallAfter: 100 * time.Millisecond, MaxConcurrentActivities: 1})
	w2.started = true
	busy := &pollerState{kind: "activity-1", startedAt: time.Now()}
	w2.pollStates = []*pollerState{busy}
	w2.actSlots <- struct{}{} // a long activity holds the slot
	w2.pollers.Add(1)
	go w2.pollLoop(busy, w2.actSlots, func() bool { return true })
	time.Sleep(300 * time.Millisecond)
	if h := w2.Health(); !h.Healthy || h.Pollers[0].State != "busy" {
		t.Fatalf("busy loop: %+v", h)
	}
	w2.stopPoll()
	w2.pollers.Wait()
}

func TestRecoverTaskReportsPanic(t *testing.T) {
	w := testWorker(t, func(rw http.ResponseWriter, r *http.Request) {}, WorkerOptions{})
	var got string
	func() {
		defer w.recoverTask("running an activity", func(msg string) { got = msg })
		panic("nil map")
	}()
	if !strings.Contains(got, "panic in the Sutra SDK while running an activity: nil map") {
		t.Fatalf("got %q", got)
	}
	// A panic inside onPanic is swallowed too.
	func() {
		defer w.recoverTask("x", func(string) { panic("again") })
		panic("first")
	}()
}
