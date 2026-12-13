package sutra

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestObserveWorkflowReplay(t *testing.T) {
	for _, tc := range []struct {
		name          string
		workflow      func(Context, struct{}) (string, error)
		steps         []api.Step
		wantRoute     string
		wantFailed    bool
		observerPanic bool
	}{
		{name: "completed", workflow: completedReplayWorkflow, wantRoute: "/complete"},
		{name: "workflow returned error", workflow: func(Context, struct{}) (string, error) {
			return "", errors.New("workflow failed")
		}, wantRoute: "/complete"},
		{name: "nondeterminism", workflow: func(ctx Context, _ struct{}) (string, error) {
			return "", Sleep(ctx, 1)
		}, steps: []api.Step{{Seq: 1, Kind: api.KindActivity, Name: "old", Status: api.StepScheduled}}, wantRoute: "/fail", wantFailed: true},
		{name: "workflow panic", workflow: func(Context, struct{}) (string, error) { panic("workflow panic") }, wantRoute: "/fail", wantFailed: true},
		{name: "unknown workflow", wantRoute: "/fail"},
		{name: "observer panic", workflow: completedReplayWorkflow, wantRoute: "/complete", observerPanic: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reports atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, tc.wantRoute) {
					t.Errorf("worker reported to %s, expected suffix %s", r.URL.Path, tc.wantRoute)
				}
				reports.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()
			c, err := NewClient(ClientOptions{URL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			var samples []WorkflowReplayObservation
			w := NewWorker(c, "queue", WorkerOptions{ObserveWorkflowReplay: func(sample WorkflowReplayObservation) {
				if reports.Load() != 1 {
					t.Error("callback ran before the worker attempted to report its task result")
				}
				samples = append(samples, sample)
				if tc.observerPanic {
					panic("observer panic")
				}
			}})
			if tc.workflow != nil {
				RegisterWorkflow(w, "workflow", tc.workflow)
			}
			// Only the mismatch case replays an earlier task.
			n := 1
			if len(tc.steps) > 0 {
				n = 2
			}
			w.runWorkflowTask(&api.WorkflowTask{TaskID: 1, TaskNumber: n, Run: api.Run{WorkflowType: "workflow"}, Steps: tc.steps})
			if reports.Load() != 1 {
				t.Fatalf("reported %d times, want 1", reports.Load())
			}
			if tc.workflow == nil {
				if len(samples) != 0 {
					t.Fatalf("replay did not run, got samples %+v", samples)
				}
				return
			}
			// A replay can finish within one clock tick on Windows.
			if len(samples) != 1 || samples[0].Duration < 0 || samples[0].Failed != tc.wantFailed {
				t.Fatalf("unexpected replay observation: %+v", samples)
			}
		})
	}
}

func completedReplayWorkflow(Context, struct{}) (string, error) { return "ok", nil }
