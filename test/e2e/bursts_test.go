//go:build e2e

// Bursts handled in batches: fan-out (many activities from one workflow task), many
// leases of one run expiring together, and a concurrency limit releasing many runs.
package e2e

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// A fan-out of 300 activities over two queues plus a timer, all from one workflow task:
// every activity runs once on the right queue and returns its own result.
func TestBU1_FanOutTwoQueuesAndTimer(t *testing.T) {
	q, q2 := uniq(t), uniq(t)+"-b"
	startWorker(t, q, "bu1-a")
	startWorker(t, q2, "bu1-b")
	id := uniq(t)
	r := start(t, q, id, "FanOutWF", map[string]any{"count": 300, "queue2": q2, "every": 3, "timer": true})
	var n int
	if err := result(t, r, &n, 60*time.Second); err != nil || n != 300 {
		t.Fatalf("fan-out result %d %v", n, err)
	}
	evs := assertConsistent(t, id, r.RunID)
	if c := countType(evs, api.EventActivityScheduled); c != 300 {
		t.Fatalf("%d ActivityScheduled, want 300", c)
	}
	// The first workflow task scheduled all 300 activities and the timer.
	first := firstOf(t, evs, api.EventWorkflowTaskCompleted)
	if first.Details["commands"] != float64(301) {
		t.Fatalf("first task had %v commands, want 301", first.Details["commands"])
	}
	byWorker := map[string]int{}
	for _, e := range evs {
		if e.Type == api.EventActivityCompleted {
			byWorker[e.Worker]++
		}
	}
	if byWorker["bu1-b"] != 100 || byWorker["bu1-a"] != 200 {
		t.Fatalf("activities per worker: %v (want bu1-a 200 on %s, bu1-b 100 on %s)", byWorker, q, q2)
	}
	var queued int
	if err := db.QueryRow(bg, `SELECT count(*) FROM steps WHERE run_id = $1 AND kind = 'activity' AND options->>'queue' = $2`, r.RunID, q2).Scan(&queued); err != nil || queued != 100 {
		t.Fatalf("steps on %s: %d %v", q2, queued, err)
	}
}

// A workflow task whose batch of activities repeats a step number is rejected as a
// whole: nothing from it is written, and a correct completion afterwards works.
func TestBU2_FanOutDuplicateSeqRejected(t *testing.T) {
	q := uniq(t)
	id := uniq(t)
	r := start(t, q, id, "Raw", nil) // no worker: this test acts as the worker
	poll := func() api.WorkflowTask {
		t.Helper()
		code, body := call(t, "POST", "/api/v1/namespaces/default/queues/"+q+"/workflow-tasks/poll", adminKey, api.PollRequest{WorkerID: "raw"})
		var task api.WorkflowTask
		if code != 200 || json.Unmarshal(body, &task) != nil || task.TaskID == 0 {
			t.Fatalf("poll: %d %s", code, body)
		}
		return task
	}
	act := func(seq int) api.Command {
		return api.Command{Kind: api.CmdScheduleActivity, Seq: seq, Name: "Echo", Input: json.RawMessage(`"x"`),
			Activity: &api.ActivityOptions{Queue: q}}
	}
	task := poll()
	complete := func(cmds ...api.Command) (int, []byte) {
		return call(t, "POST", fmt.Sprintf("/api/v1/namespaces/default/workflow-tasks/%d/complete", task.TaskID), adminKey,
			api.CompleteWorkflowTaskRequest{LeaseToken: task.LeaseToken, TaskNumber: task.TaskNumber, Commands: cmds})
	}
	if code, body := complete(act(1), act(2), act(2)); code != 409 {
		t.Fatalf("duplicate seq in a batch: %d %s", code, body)
	}
	var steps, tasks int
	if err := db.QueryRow(bg, `SELECT (SELECT count(*) FROM steps WHERE run_id = $1), (SELECT count(*) FROM tasks WHERE run_id = $1 AND kind = 'activity')`,
		r.RunID).Scan(&steps, &tasks); err != nil || steps != 0 || tasks != 0 {
		t.Fatalf("a rejected batch left %d steps and %d tasks", steps, tasks)
	}
	if code, body := complete(act(1), act(2), act(3)); code != 200 {
		t.Fatalf("good batch: %d %s", code, body)
	}
	if err := db.QueryRow(bg, `SELECT (SELECT count(*) FROM steps WHERE run_id = $1), (SELECT count(*) FROM tasks WHERE run_id = $1 AND kind = 'activity')`,
		r.RunID).Scan(&steps, &tasks); err != nil || steps != 3 || tasks != 3 {
		t.Fatalf("good batch wrote %d steps and %d tasks", steps, tasks)
	}
	_ = client.TerminateWorkflow(bg, id, "done")
}

// Three activities of one run lose their worker together: each is retried exactly
// once (the reaper handles one run's tasks one after another).
func TestBU3_SameRunLeasesExpireTogether(t *testing.T) {
	q := uniq(t)
	w := startWorker(t, q, "bu3-doomed")
	id := uniq(t)
	r := start(t, q, id, "ParallelLongWF", map[string]int{"count": 3, "seconds": 4, "hb_timeout_ms": 1000})
	deadline := time.Now().Add(15 * time.Second)
	for {
		var n int
		_ = db.QueryRow(bg, `SELECT count(*) FROM steps WHERE run_id = $1 AND status = 'STARTED' AND last_heartbeat_at IS NOT NULL`, r.RunID).Scan(&n)
		if n == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("activities did not all start")
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.kill()
	startWorker(t, q, "bu3-rescuer")
	var n int
	if err := result(t, r, &n, 30*time.Second); err != nil || n != 3 {
		t.Fatalf("result %d %v", n, err)
	}
	var steps, retriedOnce int
	if err := db.QueryRow(bg, `SELECT count(*), count(*) FILTER (WHERE attempt = 2) FROM steps WHERE run_id = $1 AND kind = 'activity'`,
		r.RunID).Scan(&steps, &retriedOnce); err != nil || steps != 3 || retriedOnce != 3 {
		t.Fatalf("steps %d, retried exactly once %d", steps, retriedOnce)
	}
	evs := assertConsistent(t, id, r.RunID)
	if c := countType(evs, api.EventActivityAttemptFailed); c != 3 {
		t.Fatalf("%d ActivityAttemptFailed, want 3", c)
	}
}

// Raising a concurrency limit starts exactly as many QUEUED runs as now fit, highest
// priority first, each with one WorkflowDequeued event.
func TestBU4_ConcurrencyReleaseLimitAndPriority(t *testing.T) {
	q, key := uniq(t), uniq(t)
	if err := client.SetConcurrencyLimit(bg, key, 0); err != nil {
		t.Fatal(err)
	}
	startWorker(t, q, "bu4-worker")
	var low, high []string
	for i := range 10 {
		for _, p := range []int{0, 5} {
			id := fmt.Sprintf("%s-p%d-%d", key, p, i)
			if _, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q, ConcurrencyKey: key, Priority: p}, "SleepWF",
				map[string]int{"sleep_ms": 60000}); err != nil {
				t.Fatal(err)
			}
			if p == 0 {
				low = append(low, id)
			} else {
				high = append(high, id)
			}
		}
	}
	statusOf := func(ids []string) map[string]int {
		out := map[string]int{}
		for _, id := range ids {
			d, err := client.Describe(bg, id, "")
			if err != nil {
				t.Fatal(err)
			}
			out[d.Status]++
		}
		return out
	}
	if err := client.SetConcurrencyLimit(bg, key, 5); err != nil {
		t.Fatal(err)
	}
	if h, l := statusOf(high), statusOf(low); h[api.StatusRunning] != 5 || l[api.StatusRunning] != 0 {
		t.Fatalf("limit 5: high %v low %v (want 5 high-priority runs started)", h, l)
	}
	if err := client.SetConcurrencyLimit(bg, key, 20); err != nil {
		t.Fatal(err)
	}
	if h, l := statusOf(high), statusOf(low); h[api.StatusRunning] != 10 || l[api.StatusRunning] != 10 {
		t.Fatalf("limit 20: high %v low %v", h, l)
	}
	for _, id := range append(high, low...) {
		r, _ := client.Describe(bg, id, "")
		if evs := events(t, id, r.RunID); countType(evs, api.EventWorkflowDequeued) != 1 {
			t.Fatalf("%s: %v", id, eventTypes(evs))
		}
		_ = client.TerminateWorkflow(bg, id, "done")
	}
}
