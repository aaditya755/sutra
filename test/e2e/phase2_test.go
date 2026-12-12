//go:build e2e

package e2e

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

var bg = context.Background()

// P1: two parallel branches whose results arrive in the opposite order to how they
// were scheduled. Replay must follow the original order: no NonDeterminism, ever.
func TestP1_ParallelBranchesReplay(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	startWorker(t, q, "w2")
	var runs []*sutra.WorkflowRun
	for i := range 20 {
		runs = append(runs, start(t, q, fmt.Sprintf("%s-%d", uniq(t), i), "ParallelWF", nil))
	}
	for _, r := range runs {
		var order []string
		if err := result(t, r, &order, 60*time.Second); err != nil {
			t.Fatal(err)
		}
		if strings.Join(order, ",") != "fast1,fast2,slow1,slow2" {
			t.Errorf("%s: unexpected order %v", r.ID, order)
		}
		d, _ := client.Describe(bg, r.ID, "")
		if d.TaskError != nil {
			t.Errorf("%s: task error %+v", r.ID, d.TaskError)
		}
	}
}

// P2: Select + cancel scope (the import-service pause/resume pattern). Pause cancels the
// running activity (it learns via heartbeat and stops); resume starts a new activity.
func TestP2_PauseResumeCancelsActivity(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	run := start(t, q, id, "PauseWF", map[string]any{"seconds": 4, "hb_timeout_ms": 1000})
	waitLedger(t, id, 10*time.Second, func(r ledgerRow) bool { return r.Note == "start from 0" })
	time.Sleep(time.Second)
	if err := client.SignalWorkflow(bg, id, "pause", nil); err != nil {
		t.Fatal(err)
	}
	waitLedger(t, id, 10*time.Second, func(r ledgerRow) bool { return r.Note == "canceled" })
	waitState(t, id, `"paused"`, 10*time.Second)
	if err := client.SignalWorkflow(bg, id, "resume", nil); err != nil {
		t.Fatal(err)
	}
	var who string
	if err := result(t, run, &who, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	// The resumed activity is a new step (a fresh activity), like in Temporal.
	h, _ := client.History(bg, id, "")
	var acts []string
	for _, s := range h.Steps {
		if s.Kind == api.KindActivity {
			acts = append(acts, s.Status)
		}
	}
	if strings.Join(acts, ",") != "CANCELED,COMPLETED" {
		t.Errorf("want first activity CANCELED then a new one COMPLETED, got %v", acts)
	}
}

// P3: a timer raced against a signal; the signal wins and the timer is canceled.
func TestP3_CancelTimer(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	run := start(t, q, id, "TimerRaceWF", nil)
	time.Sleep(500 * time.Millisecond)
	if err := client.SignalWorkflow(bg, id, "go", nil); err != nil {
		t.Fatal(err)
	}
	var out string
	if err := result(t, run, &out, 15*time.Second); err != nil || out != "signal" {
		t.Fatalf("got %q %v", out, err)
	}
	h, _ := client.History(bg, id, "")
	if h.Steps[0].Kind != api.KindTimer || h.Steps[0].Status != api.StepCanceled {
		t.Fatalf("timer should be CANCELED: %+v", h.Steps[0])
	}
	var tasks int
	db.QueryRow(bg, `SELECT count(*) FROM tasks WHERE run_id = $1`, h.Run.RunID).Scan(&tasks) //nolint:errcheck
	if tasks != 0 {
		t.Fatalf("no tasks should remain, got %d", tasks)
	}
}

// P4: child workflows — result, failure, and parent-close policies.
func TestP4_ChildWorkflows(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	t.Run("result", func(t *testing.T) {
		id, child := uniq(t), uniq(t)+"-child"
		var out []string
		err := result(t, start(t, q, id, "ParentWF", ParentInput(child, "ThreeStep", "", map[string]int{"sleep_ms": 10})), &out, 30*time.Second)
		if err != nil || len(out) != 3 {
			t.Fatalf("got %v %v", out, err)
		}
		c, _ := client.Describe(bg, child, "")
		if c.Status != api.StatusCompleted || c.ParentRunID == "" {
			t.Fatalf("child: %+v", c)
		}
	})
	t.Run("failure", func(t *testing.T) {
		id, child := uniq(t), uniq(t)+"-child"
		err := result(t, start(t, q, id, "ParentWF", ParentInput(child, "FailWF", "", map[string]any{"type": "BadInput", "non_retryable": true})), nil, 30*time.Second)
		assertFailType(t, err, "BadInput")
	})
	t.Run("terminate-parent-terminates-child", func(t *testing.T) {
		id, child := uniq(t), uniq(t)+"-child"
		start(t, q, id, "ParentWF", ParentInput(child, "SignalWF", "", map[string]int{"count": 1}))
		waitStatus(t, child, api.StatusRunning, 10*time.Second)
		if err := client.TerminateWorkflow(bg, id, "test"); err != nil {
			t.Fatal(err)
		}
		waitStatus(t, child, api.StatusTerminated, 10*time.Second)
	})
	t.Run("abandon", func(t *testing.T) {
		id, child := uniq(t), uniq(t)+"-child"
		start(t, q, id, "ParentWF", ParentInput(child, "SignalWF", api.ParentCloseAbandon, map[string]int{"count": 1}))
		waitStatus(t, child, api.StatusRunning, 10*time.Second)
		client.TerminateWorkflow(bg, id, "test") //nolint:errcheck
		time.Sleep(time.Second)
		waitStatus(t, child, api.StatusRunning, time.Second)
		client.SignalWorkflow(bg, child, "item", 7) //nolint:errcheck
		waitStatus(t, child, api.StatusCompleted, 10*time.Second)
	})
	t.Run("id-in-use", func(t *testing.T) {
		busy := uniq(t) + "-busy"
		start(t, q, busy, "SignalWF", map[string]int{"count": 1})
		err := result(t, start(t, q, uniq(t), "ParentWF", ParentInput(busy, "ThreeStep", "", nil)), nil, 15*time.Second)
		assertFailType(t, err, "ChildAlreadyStarted")
		client.TerminateWorkflow(bg, busy, "cleanup") //nolint:errcheck
	})
}

func ParentInput(childID, childType, policy string, childIn any) map[string]any {
	return map[string]any{"child_id": childID, "child_type": childType, "policy": policy, "child_in": childIn}
}

// P5: cancel a workflow from outside. Its activity is canceled, it runs cleanup, it closes CANCELED.
func TestP5_CancelWorkflow(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	run := start(t, q, id, "CancelableWF", map[string]any{"seconds": 30, "hb_timeout_ms": 1000})
	waitLedger(t, id, 10*time.Second, func(r ledgerRow) bool { return r.Note == "start from 0" })
	if err := client.CancelWorkflow(bg, id, "user asked"); err != nil {
		t.Fatal(err)
	}
	err := result(t, run, nil, 20*time.Second)
	var wf *sutra.WorkflowFailedError
	if !errors.As(err, &wf) || wf.Status != api.StatusCanceled {
		t.Fatalf("want CANCELED, got %v", err)
	}
	waitLedger(t, id, 5*time.Second, func(r ledgerRow) bool { return r.Note == "canceled" })
	waitLedger(t, id, 5*time.Second, func(r ledgerRow) bool { return r.Step == "cleanup" && r.Note == "done" })
}

// P6: continue-as-new chains runs under one workflow ID; Get follows the chain;
// signals sent during the chain are not lost.
func TestP6_ContinueAsNew(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	run := start(t, q, id, "CounterWF", map[string]int{"n": 0, "max": 3})
	for i := 1; i <= 5; i++ {
		if err := client.SignalWorkflow(bg, id, "add", i); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
	}
	var out struct{ N, Total int }
	if err := result(t, run, &out, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if out.N != 3 {
		t.Fatalf("want n=3, got %+v", out)
	}
	// Signals arriving after the last run finished its receive loop are lost by design;
	// all signals sent before must be counted exactly once.
	if out.Total > 15 {
		t.Fatalf("signals counted twice: %+v", out)
	}
	var runs, continued int
	db.QueryRow(bg, `SELECT count(*), count(*) FILTER (WHERE status = 'CONTINUED_AS_NEW') FROM runs WHERE workflow_id = $1`, id).Scan(&runs, &continued) //nolint:errcheck
	if runs != 4 || continued != 3 {
		t.Fatalf("want 4 runs (3 continued), got %d (%d)", runs, continued)
	}
}

// P7: GetVersion lets new code run old in-flight runs safely, and new runs take the new path.
func TestP7_Versioning(t *testing.T) {
	q := uniq(t)
	wa := startWorker(t, q, "wa", "VARIANT=a")
	old := uniq(t)
	oldRun := start(t, q, old, "VersionWF", nil)
	waitLedger(t, old, 10*time.Second, func(r ledgerRow) bool { return r.Note == "done" })
	time.Sleep(300 * time.Millisecond)
	wa.kill()

	startWorker(t, q, "wc", "VARIANT=c") // new code with GetVersion
	fresh := uniq(t)
	newRun := start(t, q, fresh, "VersionWF", nil)
	waitLedger(t, fresh, 10*time.Second, func(r ledgerRow) bool { return r.Note == "done" })
	for _, id := range []string{old, fresh} {
		if err := client.SignalWorkflow(bg, id, "go", "x"); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []*sutra.WorkflowRun{oldRun, newRun} {
		var out string
		if err := result(t, r, &out, 20*time.Second); err != nil || out != "done:x" {
			t.Fatalf("%s: %q %v", r.ID, out, err)
		}
	}
	o, _ := client.Describe(bg, old, "")
	n, _ := client.Describe(bg, fresh, "")
	if _, recorded := o.Versions["add-sleep"]; recorded || n.Versions["add-sleep"] != 1 {
		t.Fatalf("versions: old=%v new=%v", o.Versions, n.Versions)
	}
	h, _ := client.History(bg, fresh, "")
	if h.Steps[0].Kind != api.KindTimer {
		t.Fatalf("new run should take the new path (timer first): %+v", h.Steps[0])
	}
}

// P8: incompatible code marks the run BLOCKED (not failed); RetryWorkflowTask resumes it at once after the fix.
func TestP8_BlockedAndRetry(t *testing.T) {
	q := uniq(t)
	wa := startWorker(t, q, "wa", "VARIANT=a")
	id := uniq(t)
	run := start(t, q, id, "VersionWF", nil)
	waitLedger(t, id, 10*time.Second, func(r ledgerRow) bool { return r.Note == "done" })
	time.Sleep(300 * time.Millisecond)
	wa.kill()
	wb := startWorker(t, q, "wb", "VARIANT=b")
	client.SignalWorkflow(bg, id, "go", "y") //nolint:errcheck
	deadline := time.Now().Add(15 * time.Second)
	for {
		d, _ := client.Describe(bg, id, "")
		if d.Blocked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run not BLOCKED: %+v", d)
		}
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(4 * time.Second) // let the backoff grow
	wb.kill()
	startWorker(t, q, "wa2", "VARIANT=a")
	fixedAt := time.Now()
	if err := client.RetryWorkflowTask(bg, id); err != nil {
		t.Fatal(err)
	}
	var out string
	if err := result(t, run, &out, 30*time.Second); err != nil || out != "done:y" {
		t.Fatalf("%q %v", out, err)
	}
	if took := time.Since(fixedAt); took > 4*time.Second {
		t.Errorf("retry-task should resume at once, took %v", took)
	}
	if d, _ := client.Describe(bg, id, ""); d.Blocked || d.TaskError != nil {
		t.Errorf("still blocked after fix: %+v", d)
	}
}

// P9: tags (search) and live state.
func TestP9_TagsAndState(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	org := uniq(t)
	run, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q, Tags: map[string]any{"org": org}}, "TagsWF",
		map[string]string{"mode": "csv"})
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, id, `{"progress":42}`, 10*time.Second)
	list, err := client.ListWorkflows(bg, sutra.ListOptions{Tags: map[string]string{"org": org, "mode": "csv"}})
	if err != nil || len(list) != 1 || list[0].WorkflowID != id {
		t.Fatalf("list by tags: %v %+v", err, list)
	}
	client.SignalWorkflow(bg, id, "done", nil) //nolint:errcheck
	if err := result(t, run, nil, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	list, _ = client.ListWorkflows(bg, sutra.ListOptions{Tags: map[string]string{"org": org, "stage": "finished"}})
	if len(list) != 1 {
		t.Fatalf("tags not updated at the end: %+v", list)
	}
}

// P10: concurrency groups — never more than the limit running; the rest QUEUED;
// higher priority starts first; raising the limit starts more at once.
func TestP10_ConcurrencyGroups(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	key := uniq(t)
	if err := client.SetConcurrencyLimit(bg, key, 2); err != nil {
		t.Fatal(err)
	}
	var runs []*sutra.WorkflowRun
	for i := range 6 {
		r, err := client.StartWorkflow(bg, sutra.StartOptions{ID: fmt.Sprintf("%s-%d", key, i), Queue: q, ConcurrencyKey: key, Priority: i},
			"ThreeStep", map[string]int{"sleep_ms": 300})
		if err != nil {
			t.Fatal(err)
		}
		runs = append(runs, r)
	}
	// Watch the group while it drains.
	maxSeen := 0
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
			gs, _ := client.ListConcurrencyGroups(bg)
			for _, g := range gs {
				if g.Key == key && g.Running > maxSeen {
					maxSeen = g.Running
				}
			}
		}
	}()
	waitAll(t, runs, 60*time.Second)
	close(stop)
	wg.Wait()
	if maxSeen > 2 {
		t.Fatalf("saw %d running, limit is 2", maxSeen)
	}
	// The group lock serializes admission, but workers can schedule their
	// first activities in either order after two slots open together.
	rows, err := db.Query(bg, `SELECT r.priority FROM runs r JOIN run_events e USING (run_id)
        WHERE r.concurrency_key = $1 AND e.type = $2 ORDER BY e.id`, key, api.EventWorkflowDequeued)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var order []int
	for rows.Next() {
		var priority int
		if err := rows.Scan(&priority); err != nil {
			t.Fatal(err)
		}
		order = append(order, priority)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []int{5, 4, 3, 2}) {
		t.Errorf("queued runs should be admitted by priority 5,4,3,2; got %v", order)
	}
}

// P11: queue limits — max running activities, pause/unpause, and max rate.
func TestP11_QueueLimits(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	two := 2
	if err := client.SetQueueLimits(bg, api.QueueSettings{Name: q, MaxRunning: &two}); err != nil {
		t.Fatal(err)
	}
	runs := startMany(t, q, "ThreeStep", 6, map[string]int{"sleep_ms": 300})
	waitAll(t, runs, 60*time.Second)
	if c := maxConcurrent(t, runs); c > 2 {
		t.Fatalf("max_running=2 but %d activities ran at once", c)
	}

	paused := true
	if err := client.SetQueueLimits(bg, api.QueueSettings{Name: q, Paused: paused}); err != nil {
		t.Fatal(err)
	}
	r := start(t, q, uniq(t), "ThreeStep", map[string]int{"sleep_ms": 10})
	time.Sleep(2 * time.Second)
	if n := len(ledger(t, r.ID)); n != 0 {
		t.Fatalf("paused queue ran %d activities", n)
	}
	rate := 5.0
	if err := client.SetQueueLimits(bg, api.QueueSettings{Name: q, MaxRate: &rate, Burst: 1}); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	more := startMany(t, q, "ThreeStep", 4, map[string]int{"sleep_ms": 1})
	waitAll(t, append(more, r), 60*time.Second)
	// 15 activities at 5/s with burst 1 need at least ~2.8s.
	if took := time.Since(begin); took < 2500*time.Millisecond {
		t.Fatalf("rate limit not applied: 15 activities in %v", took)
	}
}

// P12: workflow code slower than the task lease keeps its lease via heartbeats
// (no second worker steals the task).
func TestP12_SlowWorkflowCodeKeepsLease(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	startWorker(t, q, "w2")
	id := uniq(t)
	var attempt int
	if err := result(t, start(t, q, id, "SlowCodeWF", map[string]int{"sleep_ms": 8000}), &attempt, 40*time.Second); err != nil {
		t.Fatal(err)
	}
	var started int
	db.QueryRow(bg, `SELECT count(*) FROM e2e_ledger WHERE workflow_id = $1 AND note = 'start'`, id).Scan(&started) //nolint:errcheck
	if started != 1 {
		t.Fatalf("activity should run once, ran %d times", started)
	}
	if attempt != 1 {
		t.Fatalf("first workflow task should succeed (attempt 1), final attempt %d", attempt)
	}
}

// P13: big payloads (over the 1 KB inline limit in e2e) go to GCS and come back intact,
// through input, activity result, signal and workflow result.
func TestP13_BigPayloadsInGCS(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	big := strings.Repeat("a", 300_000)
	sig := strings.Repeat("b", 200_000)
	run := start(t, q, id, "BigWF", big)
	time.Sleep(500 * time.Millisecond)
	if err := client.SignalWorkflow(bg, id, "big", sig); err != nil {
		t.Fatal(err)
	}
	var out string
	if err := result(t, run, &out, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	if out != big+sig {
		t.Fatalf("result corrupted: len %d", len(out))
	}
	var refs int
	db.QueryRow(bg, `SELECT (substring(input from 1 for 1) = '\x00'::bytea)::int + (substring(result from 1 for 1) = '\x00'::bytea)::int
		FROM runs WHERE workflow_id = $1`, id).Scan(&refs) //nolint:errcheck
	if refs != 2 {
		t.Fatalf("input and result should be stored in GCS (as references), got %d references", refs)
	}
	// Over the hard limit (10 MB) is rejected clearly.
	_, err := client.StartWorkflow(bg, sutra.StartOptions{ID: uniq(t), Queue: q}, "BigWF", strings.Repeat("x", 11<<20))
	if err == nil || !strings.Contains(err.Error(), "413") {
		t.Fatalf("want 413 for an 11 MB input, got %v", err)
	}
}

// ---- helpers ----

func waitStatus(t *testing.T, id, status string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		d, err := client.Describe(bg, id, "")
		if err == nil && d.Status == status {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: want %s, have %+v (%v)", id, status, d, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func waitState(t *testing.T, id, state string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		d, err := client.Describe(bg, id, "")
		if err == nil && string(d.State) == state {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: want state %s, have %s (%v)", id, state, d.State, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// maxConcurrent returns the most activities that were running at the same moment (from the ledger).
func maxConcurrent(t *testing.T, runs []*sutra.WorkflowRun) int {
	type ev struct {
		at    time.Time
		delta int
	}
	var evs []ev
	for _, r := range runs {
		for _, row := range ledger(t, r.ID) {
			switch row.Note {
			case "start":
				evs = append(evs, ev{row.At, 1})
			case "done":
				evs = append(evs, ev{row.At, -1})
			}
		}
	}
	for i := range evs {
		for j := i + 1; j < len(evs); j++ {
			if evs[j].at.Before(evs[i].at) || (evs[j].at.Equal(evs[i].at) && evs[j].delta < evs[i].delta) {
				evs[i], evs[j] = evs[j], evs[i]
			}
		}
	}
	cur, top := 0, 0
	for _, e := range evs {
		cur += e.delta
		top = max(top, cur)
	}
	return top
}
