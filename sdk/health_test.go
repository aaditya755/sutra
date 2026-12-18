package sutra

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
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
	if opts.HealthStallAfter > 0 {
		w.opts.HealthStallAfter = opts.HealthStallAfter // below the 2m floor, so tests stay fast
	}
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

// After a long task frees the only slot, the loop starts a new (long) poll. That poll
// has only just begun, so the worker must not look stuck because the previous poll
// finished long ago.
func TestWorkerHealthAfterLongTaskIsNotStuck(t *testing.T) {
	w := testWorker(t, func(rw http.ResponseWriter, r *http.Request) {}, WorkerOptions{HealthStallAfter: 200 * time.Millisecond, MaxConcurrentActivities: 1})
	w.started = true
	p := &pollerState{kind: "activity-1", startedAt: time.Now()}
	w.pollStates = []*pollerState{p}
	pollHolds := make(chan struct{})
	defer close(pollHolds)
	var n atomic.Int32
	w.pollers.Add(1)
	go w.pollLoop(p, w.actSlots, func() bool {
		if n.Add(1) == 1 {
			return true // got a task: it keeps the slot (released below, after a long run)
		}
		<-pollHolds // a long poll on an empty queue
		return true
	})
	waitFor(t, "first poll got a task", time.Second, func() bool { return n.Load() == 1 })
	time.Sleep(400 * time.Millisecond) // the task runs longer than HealthStallAfter
	if h := w.Health(); !h.Healthy || h.Pollers[0].State != "busy" {
		t.Fatalf("while the task runs: %+v", h)
	}
	<-w.actSlots // the task finishes; the loop starts a new long poll
	waitFor(t, "second poll started", time.Second, func() bool { return n.Load() == 2 })
	if h := w.Health(); !h.Healthy {
		t.Fatalf("a poll that just started must not look stuck: %+v", h)
	}
	w.stopPoll()
}

// A HealthStallAfter shorter than a server long poll (60s by default) would report an
// idle worker as stuck; the SDK keeps the limit above the longest poll.
func TestWorkerHealthStallFloor(t *testing.T) {
	c, _ := NewClient(ClientOptions{URL: "http://127.0.0.1:1"})
	w := NewWorker(c, "q", WorkerOptions{HealthStallAfter: 10 * time.Second})
	if w.opts.HealthStallAfter < 2*time.Minute {
		t.Fatalf("HealthStallAfter %v is shorter than a long poll can last", w.opts.HealthStallAfter)
	}
}

// Activity code that ignores its deadline keeps its slot after the attempt is over.
// When every slot is held like that the worker can do no work at all: unhealthy, since
// a restart is the only thing that frees them. Some (not all) held: degraded.
func TestWorkerHealthSlotsHeldPastDeadline(t *testing.T) {
	old := overdueGrace
	overdueGrace = 100 * time.Millisecond
	defer func() { overdueGrace = old }()
	var handed atomic.Int32
	release := make(chan struct{})
	w := testWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/activity-tasks/poll") && handed.Add(1) <= 2:
			deadline := time.Now().Add(50 * time.Millisecond)
			_ = json.NewEncoder(rw).Encode(api.ActivityTask{TaskID: int64(handed.Load()), LeaseToken: "x", Name: "stubborn",
				Input: json.RawMessage(`"x"`), Deadline: &deadline})
		case strings.HasSuffix(r.URL.Path, "/poll"):
			time.Sleep(20 * time.Millisecond)
			rw.WriteHeader(http.StatusNoContent)
		default:
			_, _ = rw.Write([]byte("{}"))
		}
	}, WorkerOptions{MaxConcurrentActivities: 2})
	RegisterActivity(w, "stubborn", func(ctx context.Context, in string) (string, error) {
		<-release // ignores ctx: a call with no timeout
		return in, nil
	})
	w.Start()
	defer w.Stop()
	waitFor(t, "both slots held past the deadline", 3*time.Second, func() bool { return !w.Health().Healthy })
	h := w.Health()
	if h.OverdueActivities != 2 || !strings.Contains(h.Reason, "past their deadline") {
		t.Fatalf("all slots held: %+v", h)
	}
	close(release)
	waitFor(t, "healthy again", 3*time.Second, func() bool { h := w.Health(); return h.Healthy && h.OverdueActivities == 0 })
}

func TestWorkerLifecycleHealth(t *testing.T) {
	worker := func() *Worker {
		return testWorker(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }, WorkerOptions{})
	}
	w := worker()
	w.Stop()
	w.Start()
	if h := w.Health(); h.Running || len(h.Pollers) != 0 {
		t.Errorf("start after shutdown created pollers: %+v", h)
	}

	for i := range 20 {
		w := worker()
		started := make(chan struct{})
		go func() { w.Start(); close(started) }()
		h := w.Health()
		if h.Running && len(h.Pollers) != 2 {
			t.Errorf("partially started worker: %+v", h)
		}
		if i%2 == 0 {
			<-started
		}
		w.Stop()
		<-started
		for _, p := range w.Health().Pollers {
			if p.State != "stopped" {
				t.Fatalf("poller after shutdown: %+v", p)
			}
		}
	}
}
