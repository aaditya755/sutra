//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debrajrout/sutra/internal/store"
	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

func leasedActivity(t *testing.T, q string) api.ActivityTask {
	t.Helper()
	id := uniq(t)
	start(t, q, id, "ThreeStep", map[string]int{"sleep_ms": 0})
	t.Cleanup(func() { _ = client.TerminateWorkflow(bg, id, "test cleanup") })
	task := pollTask(t, q, "")
	code, body := raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/complete", task.TaskID),
		api.CompleteWorkflowTaskRequest{LeaseToken: task.LeaseToken, TaskNumber: task.TaskNumber, Commands: []api.Command{
			{Kind: api.CmdScheduleActivity, Seq: 1, Name: "Step",
				Activity: &api.ActivityOptions{Queue: q, StartToClose: api.Duration(15 * time.Second)}},
		}}, nil)
	if code != http.StatusOK {
		t.Fatalf("schedule activity: %d %s", code, body)
	}
	var activity api.ActivityTask
	code, body = raw(t, "POST", "/queues/"+q+"/activity-tasks/poll", api.PollRequest{WorkerID: "raw"}, &activity)
	if code != http.StatusOK || activity.TaskID == 0 {
		t.Fatalf("activity poll: %d %s", code, body)
	}

	return activity
}

func TestLeaseRequiresMatchingTaskKind(t *testing.T) {
	q := uniq(t)
	activity := leasedActivity(t, q)
	id := uniq(t)
	start(t, q, id, "ThreeStep", map[string]int{"sleep_ms": 0})
	t.Cleanup(func() { _ = client.TerminateWorkflow(bg, id, "test cleanup") })
	task := pollTask(t, q, "")
	for _, check := range []struct {
		path string
		body any
	}{
		{fmt.Sprintf("/activity-tasks/%d/complete", task.TaskID), api.CompleteActivityRequest{LeaseToken: task.LeaseToken}},
		{fmt.Sprintf("/activity-tasks/%d/fail", task.TaskID), api.FailActivityRequest{LeaseToken: task.LeaseToken}},
		{fmt.Sprintf("/workflow-tasks/%d/complete", activity.TaskID), api.CompleteWorkflowTaskRequest{LeaseToken: activity.LeaseToken, TaskNumber: 2}},
		{fmt.Sprintf("/workflow-tasks/%d/fail", activity.TaskID), api.FailWorkflowTaskRequest{LeaseToken: activity.LeaseToken}},
	} {
		if code, body := raw(t, "POST", check.path, check.body, nil); code != http.StatusConflict || !strings.Contains(string(body), "LEASE_LOST") {
			t.Errorf("%s: expected LEASE_LOST, got %d %s", check.path, code, body)
		}
	}
	path := fmt.Sprintf("/activity-tasks/%d/complete", activity.TaskID)
	req := api.CompleteActivityRequest{LeaseToken: activity.LeaseToken, Output: json.RawMessage(`"ok"`)}
	for _, want := range []int{http.StatusOK, http.StatusConflict} {
		if code, body := raw(t, "POST", path, req, nil); code != want {
			t.Fatalf("activity completion: got %d %s, want %d", code, body, want)
		}
	}
	if code, body := raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/complete", task.TaskID), api.CompleteWorkflowTaskRequest{LeaseToken: task.LeaseToken, TaskNumber: task.TaskNumber}, nil); code != http.StatusOK {
		t.Fatalf("workflow completion: %d %s", code, body)
	}
}

func TestTaskUpdatesWhileNamespaceLockIsBusy(t *testing.T) {
	q := uniq(t)
	activity := leasedActivity(t, q)
	heartbeatID := uniq(t)
	start(t, q, heartbeatID, "ThreeStep", map[string]int{"sleep_ms": 0})
	t.Cleanup(func() { _ = client.TerminateWorkflow(bg, heartbeatID, "test cleanup") })
	task := pollTask(t, q, "")
	lockDB, err := store.Open(bg, dbURL, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer lockDB.Close()
	ctx, cancel := context.WithTimeout(bg, 3*time.Second)
	defer cancel()
	release, err := lockDB.LockNamespace(ctx, "default", true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	request := func(path string, data any) (int, error) {
		t.Helper()
		body, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		rctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(rctx, "POST", sutraURL+"/api/v1/namespaces/default"+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+adminKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		_, err = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, err
	}
	activityPath := fmt.Sprintf("/activity-tasks/%d", activity.TaskID)
	for _, check := range []struct {
		path string
		body any
	}{
		{fmt.Sprintf("/workflow-tasks/%d/heartbeat", task.TaskID), api.WorkflowTaskHeartbeatRequest{LeaseToken: task.LeaseToken}},
		{activityPath + "/heartbeat", api.HeartbeatRequest{LeaseToken: activity.LeaseToken, Details: json.RawMessage(`"checkpoint"`)}},
	} {
		if code, err := request(check.path, check.body); err != nil || code != http.StatusOK {
			t.Fatalf("task renewal must not wait for the namespace lock: %s code=%d err=%v", check.path, code, err)
		}
	}
	big := json.RawMessage(`"` + strings.Repeat("x", 5000) + `"`)
	if code, err := request(activityPath+"/heartbeat", api.HeartbeatRequest{LeaseToken: activity.LeaseToken, Details: big}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("heartbeat writing to GCS must wait for the namespace lock: code=%d err=%v", code, err)
	}
	if code, err := request(activityPath+"/complete", api.CompleteActivityRequest{LeaseToken: activity.LeaseToken, Output: json.RawMessage(`"done"`)}); err != nil || code != http.StatusOK {
		t.Fatalf("inline activity completion must not wait for the namespace lock: code=%d err=%v", code, err)
	}
}

func TestExpiredWorkflowCompletionSkipsPayloadUpload(t *testing.T) {
	q := uniq(t)
	id := uniq(t)
	run := start(t, q, id, "ThreeStep", map[string]int{"sleep_ms": 0})
	t.Cleanup(func() { _ = client.TerminateWorkflow(bg, id, "test cleanup") })
	task := pollTask(t, q, "")
	if _, err := db.Exec(bg, "UPDATE tasks SET lease_expires_at = clock_timestamp() - interval '1 second' WHERE id = $1", task.TaskID); err != nil {
		t.Fatal(err)
	}
	big := json.RawMessage(`"` + strings.Repeat("x", 5000) + `"`)
	uploads := serverMetric(t, "sutra_payload_uploads_total", `result="ok"`)
	code, body := raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/complete", task.TaskID), api.CompleteWorkflowTaskRequest{
		LeaseToken: task.LeaseToken, TaskNumber: task.TaskNumber,
		Commands: []api.Command{{Kind: api.CmdCompleteWorkflow, Output: big}},
	}, nil)
	if code != http.StatusConflict || !strings.Contains(body, "LEASE_LOST") {
		t.Fatalf("expired completion: %d %s", code, body)
	}
	if after := serverMetric(t, "sutra_payload_uploads_total", `result="ok"`); after != uploads {
		t.Fatalf("expired completion uploaded %.0f objects", after-uploads)
	}

	startWorker(t, q, "retry-expired-workflow")
	var out []string
	if err := result(t, run, &out, 30*time.Second); err != nil || len(out) != 3 {
		t.Fatalf("a fresh worker should complete all 3 steps: result=%v err=%v", out, err)
	}
}

func TestSlowStagingAndCompletionKeepOneWorkflowLease(t *testing.T) {
	// Use real Sutra, Postgres, and fake GCS. Delay the worker's two HTTP
	// requests so staging outlasts replay and the save outlasts the 5s lease.
	target, err := url.Parse(sutraURL)
	if err != nil {
		t.Fatal(err)
	}
	backend := httputil.NewSingleHostReverseProxy(target)
	var staged, completed atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var delay time.Duration
		switch {
		case strings.HasSuffix(r.URL.Path, "/payloads"):
			staged.Add(1)
			delay = 2 * time.Second
		case strings.HasSuffix(r.URL.Path, "/complete-staged"):
			completed.Add(1)
			delay = 7 * time.Second
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-r.Context().Done():
				return
			case <-timer.C:
			}
		}
		backend.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	workerClient, err := sutra.NewClient(sutra.ClientOptions{URL: proxy.URL, APIKey: adminKey})
	if err != nil {
		t.Fatal(err)
	}
	q := uniq(t)
	worker := sutra.NewWorker(workerClient, q, sutra.WorkerOptions{
		MaxWorkflowTaskTime: time.Second, WorkflowTaskHeartbeat: 400 * time.Millisecond,
		StagePayloadsOver: 1, StageTimeout: 15 * time.Second, WorkflowTaskCompletionTimeout: 15 * time.Second,
	})
	want := strings.Repeat("x", 20_000)
	sutra.RegisterWorkflow(worker, "SlowStagedSave", func(sutra.Context, struct{}) (string, error) {
		return want, nil
	})
	worker.Start()
	defer worker.Stop()

	id := uniq(t)
	run := start(t, q, id, "SlowStagedSave", nil)
	t.Cleanup(func() { _ = client.TerminateWorkflow(bg, id, "test cleanup") })
	var got string
	if err := result(t, run, &got, 25*time.Second); err != nil || got != want {
		t.Fatalf("expected the saved payload: size=%d, error=%v", len(got), err)
	}
	if staged.Load() != 1 || completed.Load() != 1 {
		t.Fatalf("expected one upload and one save: staged=%d completed=%d", staged.Load(), completed.Load())
	}
}
