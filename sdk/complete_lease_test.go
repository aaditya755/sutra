package sutra

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
