package sutra

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

// A completion can take longer than the workflow-task lease (the server uploads
// inline payloads over the inline limit before it commits). The worker must keep
// renewing the lease until the server answers; otherwise the lease lapses, another
// worker claims the task and sends its own completion, and so on (L18, 5,000
// activities on the e2e stack with a 5s lease never committed).
func TestLeaseRenewedWhileCompleting(t *testing.T) {
	const lease = 150 * time.Millisecond
	var mu sync.Mutex
	expires := time.Now().Add(lease)
	lapsed := false
	heartbeatsDuringComplete := 0
	completing := false
	check := func(now time.Time) {
		if now.After(expires) {
			lapsed = true
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/heartbeat"):
			mu.Lock()
			now := time.Now()
			check(now)
			expires = now.Add(lease)
			if completing {
				heartbeatsDuringComplete++
			}
			mu.Unlock()
			w.Write([]byte(`{}`)) //nolint:errcheck
		case strings.HasSuffix(r.URL.Path, "/complete"):
			mu.Lock()
			completing = true
			mu.Unlock()
			time.Sleep(4 * lease) // slow server-side uploads
			mu.Lock()
			completing = false
			check(time.Now())
			bad := lapsed
			mu.Unlock()
			if bad {
				w.WriteHeader(http.StatusConflict)
				w.Write([]byte(`{"code":"LEASE_LOST","message":"lease expired"}`)) //nolint:errcheck
				return
			}
			w.Write([]byte(`{}`)) //nolint:errcheck
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c, err := NewClient(ClientOptions{URL: srv.URL, RetryFor: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	w := NewWorker(c, "queue", WorkerOptions{WorkflowTaskHeartbeat: lease / 5})
	RegisterWorkflow(w, "workflow", completedReplayWorkflow)
	w.runWorkflowTask(&api.WorkflowTask{TaskID: 1, TaskNumber: 1, LeaseToken: "lease", Run: api.Run{WorkflowType: "workflow"}})
	mu.Lock()
	defer mu.Unlock()
	if lapsed {
		t.Fatalf("the lease lapsed while the server was completing the task (%d heartbeats during the completion)", heartbeatsDuringComplete)
	}
	if heartbeatsDuringComplete == 0 {
		t.Fatal("no heartbeat was sent while the completion ran")
	}
}

func TestLeaseAcrossStagingAndCompletion(t *testing.T) {
	const lease = 160 * time.Millisecond
	var mu sync.Mutex
	expires := time.Now().Add(lease)
	lapsed := false
	saved := false
	responses := map[string]time.Duration{
		"/payloads":        2 * lease,
		"/complete-staged": 3 * lease,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/'):]
		if path == "/heartbeat" {
			mu.Lock()
			now := time.Now()
			lapsed = lapsed || now.After(expires)
			expires = now.Add(lease)
			mu.Unlock()
			w.Write([]byte("{}")) //nolint:errcheck
			return
		}
		if delay, ok := responses[path]; ok {
			time.Sleep(delay)
		}
		mu.Lock()
		lapsed = lapsed || time.Now().After(expires)
		bad := lapsed
		saved = path == "/complete-staged" && !bad
		mu.Unlock()
		switch {
		case bad:
			http.Error(w, `{"code":"LEASE_LOST"}`, http.StatusConflict)
		case path == "/payloads":
			w.Write([]byte(`{"payloads":[{"ref":"staged","size":256}]}`)) //nolint:errcheck
		case path == "/complete-staged":
			w.Write([]byte("{}")) //nolint:errcheck
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c, err := NewClient(ClientOptions{URL: srv.URL, RetryFor: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	w := NewWorker(c, "queue", WorkerOptions{
		WorkflowTaskHeartbeat: lease / 5, MaxWorkflowTaskTime: lease,
		StagePayloadsOver: 1, StageMinPayload: 1, StageTimeout: time.Second,
		WorkflowTaskCompletionTimeout: time.Second,
	})
	RegisterWorkflow(w, "workflow", func(Context, struct{}) (string, error) {
		return strings.Repeat("x", 254), nil
	})
	w.runWorkflowTask(&api.WorkflowTask{TaskID: 1, TaskNumber: 1, LeaseToken: "lease", Run: api.Run{WorkflowType: "workflow"}})
	mu.Lock()
	defer mu.Unlock()
	if !saved || lapsed {
		t.Fatalf("slow staging and completion should save with a live lease: saved=%t lapsed=%t", saved, lapsed)
	}
}

func TestWorkflowResultIOStops(t *testing.T) {
	for _, tc := range []struct {
		name, blockPath     string
		loseLease, shutdown bool
	}{
		{name: "stage timeout", blockPath: "/payloads"},
		{name: "lease lost while staging", blockPath: "/payloads", loseLease: true},
		{name: "completion timeout", blockPath: "/complete-staged"},
		{name: "shutdown while saving", blockPath: "/complete-staged", shutdown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{})
			canceled := make(chan struct{})
			var heartbeats atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/'):]
				switch path {
				case "/heartbeat":
					heartbeats.Add(1)
					if tc.loseLease {
						select {
						case <-started:
							http.Error(w, `{"code":"LEASE_LOST"}`, http.StatusConflict)
							return
						default:
						}
					}
					w.Write([]byte("{}")) //nolint:errcheck
				case tc.blockPath:
					if _, err := io.Copy(io.Discard, r.Body); err != nil {
						t.Errorf("read %s: %v", path, err)
					}
					close(started)
					<-r.Context().Done()
					close(canceled)
				case "/payloads":
					w.Write([]byte(`{"payloads":[{"ref":"staged","size":256}]}`)) //nolint:errcheck
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			c, err := NewClient(ClientOptions{URL: srv.URL, RetryFor: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			opts := WorkerOptions{
				WorkflowTaskHeartbeat: 20 * time.Millisecond,
				StagePayloadsOver:     1, StageMinPayload: 1,
				StageTimeout: 250 * time.Millisecond, WorkflowTaskCompletionTimeout: 250 * time.Millisecond,
			}
			if tc.loseLease {
				opts.StageTimeout = 5 * time.Second
			}
			if tc.shutdown {
				opts.WorkflowTaskCompletionTimeout = 5 * time.Second
			}
			observing, releaseObserver := make(chan struct{}), make(chan struct{})
			stopObserver := sync.OnceFunc(func() { close(releaseObserver) })
			defer stopObserver()
			if tc.name == "stage timeout" {
				opts.ObserveWorkflowReplay = func(WorkflowReplayObservation) {
					close(observing)
					<-releaseObserver
				}
			}
			w := NewWorker(c, "queue", opts)
			RegisterWorkflow(w, "workflow", func(Context, struct{}) (string, error) {
				return strings.Repeat("x", 254), nil
			})
			done := make(chan struct{})
			go func() {
				defer close(done)
				w.runWorkflowTask(&api.WorkflowTask{TaskID: 1, TaskNumber: 1, LeaseToken: "lease", Run: api.Run{WorkflowType: "workflow"}})
			}()
			if opts.ObserveWorkflowReplay != nil {
				select {
				case <-observing:
				case <-time.After(time.Second):
					t.Fatal("replay observer did not start after the staging timeout")
				}
				time.Sleep(2 * opts.WorkflowTaskHeartbeat) // allow an in-flight heartbeat to return
				before := heartbeats.Load()
				time.Sleep(3 * opts.WorkflowTaskHeartbeat)
				if heartbeats.Load() != before {
					t.Fatal("lease renewal continued after staging timed out while the replay observer was blocked")
				}
				stopObserver()
			}
			if tc.shutdown {
				select {
				case <-started:
					w.stopActs()
				case <-time.After(time.Second):
					w.stopActs()
					t.Fatal("completion did not start")
				}
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				w.stopActs()
				t.Fatal("worker did not stop its request")
			}
			select {
			case <-canceled:
			case <-time.After(time.Second):
				t.Fatal("server did not see the request canceled")
			}
		})
	}
}
