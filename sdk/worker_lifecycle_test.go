//go:build soak

package sutra

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"
)

// TestWorkerLifecycleSoak exercises actual long polls and checks that Stop
// cancels both polls before the next worker starts. Run separately so unrelated
// tests don't affect the process-wide memory and goroutine measurements.
func TestWorkerLifecycleSoak(t *testing.T) {
	if testing.Short() {
		t.Skip("worker lifecycle soak")
	}
	const cycles = 5000
	started := make(chan struct{}, 2)
	done := make(chan struct{})
	exited := make(chan struct{}, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case started <- struct{}{}:
		case <-done:
			return
		}
		select {
		case <-r.Context().Done():
		case <-done:
			return
		}
		select {
		case exited <- struct{}{}:
		case <-done:
		}
	}))
	defer srv.Close()
	defer close(done)
	client, err := NewClient(ClientOptions{URL: srv.URL, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	wait := func(ch <-chan struct{}, cycle int, stage string) {
		t.Helper()
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for range 2 {
			select {
			case <-ch:
			case <-deadline.C:
				t.Fatalf("worker %d timed out waiting for polls to %s", cycle, stage)
			}
		}
	}
	for i := 1; i <= cycles; i++ {
		w := NewWorker(client, "lifecycle", WorkerOptions{})
		RegisterActivity(w, "noop", func(_ context.Context, input string) (string, error) { return input, nil })
		w.Start()
		wait(started, i, "start")
		stopped := make(chan struct{})
		go func() {
			w.Stop()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			t.Fatalf("worker %d did not stop", i)
		}
		wait(exited, i, "exit")
		if w.Health().Running {
			t.Fatalf("worker %d still running", i)
		}
		if i%500 == 0 {
			runtime.GC()
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			t.Logf("cycles=%d goroutines=%d heap_bytes=%d", i, runtime.NumGoroutine(), m.HeapAlloc)
		}
	}
}
