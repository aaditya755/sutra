package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debrajrout/sutra/internal/supervisor"
)

func get(t *testing.T, h http.Handler, path string) (int, healthBody) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var b healthBody
	_ = json.Unmarshal(rec.Body.Bytes(), &b)
	return rec.Code, b
}

func TestFrontHandlerStartingReadyStuck(t *testing.T) {
	var mu sync.Mutex
	now := time.Now()
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	sup := supervisor.New(supervisor.Options{Now: clock})
	draining := make(chan struct{})
	f := newFrontHandler(sup, draining)

	// Starting: alive, not ready, the API is not served yet.
	if code, b := get(t, f, "/healthz"); code != 200 || b.Status != "starting" {
		t.Fatalf("starting /healthz: %d %+v", code, b)
	}
	if code, _ := get(t, f, "/readyz"); code != 503 {
		t.Fatalf("starting /readyz: %d", code)
	}
	if code, _ := get(t, f, "/api/v1/whoami"); code != 503 {
		t.Fatalf("starting API: %d", code)
	}

	// Ready with a loop that beats once and then hangs.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	sup.Go(ctx, &wg, supervisor.Spec{Name: "timers", StallAfter: time.Minute, Run: func(c context.Context) {
		supervisor.Beat(c)
		<-c.Done()
	}})
	for deadline := time.Now().Add(2 * time.Second); sup.Status()[0].State != "running"; {
		if time.Now().After(deadline) {
			t.Fatal("loop did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(299) })
	f.api.Store(func() *http.Handler { var h http.Handler = api; return &h }())
	if code, b := get(t, f, "/healthz"); code != 200 || b.Status != "ok" || len(b.Loops) != 1 || !b.Loops[0].Healthy {
		t.Fatalf("ready /healthz: %d %+v", code, b)
	}
	if code, _ := get(t, f, "/api/v1/whoami"); code != 299 {
		t.Fatalf("ready API not served: %d", code)
	}

	// Two minutes without a beat: liveness fails and names the loop.
	mu.Lock()
	now = now.Add(2 * time.Minute)
	mu.Unlock()
	code, b := get(t, f, "/healthz")
	if code != 503 || b.Status != "unhealthy" || b.Loops[0].Healthy || b.Loops[0].Reason == "" {
		t.Fatalf("stuck /healthz: %d %+v", code, b)
	}

	// Draining: not ready (no DB needed to decide that).
	close(draining)
	if code, _ := get(t, f, "/readyz"); code != 503 {
		t.Fatalf("draining /readyz: %d", code)
	}
	cancel()
	wg.Wait()
}

// Shutdown waits for the loops, but not forever: a hung loop is named and left behind.
func TestWaitLoopsGivesUpOnAHungLoop(t *testing.T) {
	sup := supervisor.New(supervisor.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	sup.Go(ctx, &wg, supervisor.Spec{Name: "polite", Run: func(c context.Context) { <-c.Done() }})
	block := make(chan struct{})
	defer close(block)
	sup.Go(ctx, &wg, supervisor.Spec{Name: "hung", Run: func(context.Context) { <-block }})
	time.Sleep(20 * time.Millisecond)
	cancel()
	var buf bytes.Buffer
	t0 := time.Now()
	waitLoops(&wg, sup, 200*time.Millisecond, slog.New(slog.NewTextHandler(&buf, nil)))
	if d := time.Since(t0); d > time.Second {
		t.Fatalf("waited %v", d)
	}
	if out := buf.String(); !strings.Contains(out, "hung") || strings.Contains(out, "polite") {
		t.Fatalf("log should name only the hung loop: %s", out)
	}
}

// While the database does not answer, a loop waiting on it is not reported stuck and
// /healthz says why; once the database answers again, a loop that still does not
// move is reported after its normal stall limit.
func TestWatchLoopsExcusesStallsWhileDatabaseDown(t *testing.T) {
	sup := supervisor.New(supervisor.Options{FatalAfter: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	sup.Go(ctx, &wg, supervisor.Spec{Name: "waits-on-db", StallAfter: 300 * time.Millisecond, Run: func(c context.Context) { <-c.Done() }})
	f := newFrontHandler(sup, make(chan struct{}))
	f.ready(http.NotFoundHandler(), nil)
	var down atomic.Bool
	down.Store(true)
	ping := func(context.Context) error {
		if down.Load() {
			return errors.New("database frozen")
		}
		return nil
	}
	go watchLoops(ctx, sup, f, ping, 20*time.Millisecond)
	deadline := time.Now().Add(time.Second) // more than 3x the stall limit
	for time.Now().Before(deadline) {
		code, b := get(t, f, "/healthz")
		if code != 200 {
			t.Fatalf("liveness failed while only the database is down: %d %+v", code, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, b := get(t, f, "/healthz"); b.Database != "unreachable" {
		t.Fatalf("/healthz should say the database is unreachable: %+v", b)
	}
	down.Store(false)
	time.Sleep(100 * time.Millisecond)
	if code, _ := get(t, f, "/healthz"); code != 200 {
		t.Fatal("reported stuck before the stall limit passed since the database came back")
	}
	waitUntil := time.Now().Add(2 * time.Second)
	for {
		if code, b := get(t, f, "/healthz"); code == 503 && b.Database == "" {
			return
		}
		if time.Now().After(waitUntil) {
			t.Fatal("a loop still stuck after the database is back must be reported")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
