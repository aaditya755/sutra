package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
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
