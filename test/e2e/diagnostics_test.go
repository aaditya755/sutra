//go:build e2e

// Event history, pending activities, run summary and namespace usage.
// The e2e stack sets SUTRA_HISTORY_MAX_ATTEMPT_EVENTS=5, SUTRA_USAGE_FLUSH_INTERVAL=1s
// and SUTRA_STORAGE_INTERVAL=3s (deploy/compose/docker-compose.e2e.yml).
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

const attemptEventCap = 5 // matches the e2e compose file

func events(t *testing.T, wid, runID string) []api.Event {
	t.Helper()
	evs, err := client.AllEvents(bg, wid, runID)
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

func eventTypes(evs []api.Event) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		out[i] = e.Type
	}
	return out
}

func countType(evs []api.Event, typ string) int {
	n := 0
	for _, e := range evs {
		if e.Type == typ {
			n++
		}
	}
	return n
}

func firstOf(t *testing.T, evs []api.Event, typ string) api.Event {
	t.Helper()
	for _, e := range evs {
		if e.Type == typ {
			return e
		}
	}
	t.Fatalf("no %s event in %v", typ, eventTypes(evs))
	return api.Event{}
}

// waitPending polls the run's pending activities until fn accepts one.
func waitPending(t *testing.T, wid string, timeout time.Duration, fn func(api.PendingActivity) bool) api.PendingActivity {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last []api.PendingActivity
	for time.Now().Before(deadline) {
		list, err := client.PendingActivities(bg, wid, "")
		if err != nil {
			t.Fatal(err)
		}
		last = list
		for _, p := range list {
			if fn(p) {
				return p
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no matching pending activity within %v; last %+v", timeout, last)
	return api.PendingActivity{}
}

// assertConsistent checks history against state: exactly one start event, a close
// event only for closed runs, one terminal event per closed activity step, and
// event numbers 1..N with increasing ids.
func assertConsistent(t *testing.T, wid, runID string) []api.Event {
	t.Helper()
	evs := events(t, wid, runID)
	if len(evs) == 0 || evs[0].Type != api.EventWorkflowStarted || countType(evs, api.EventWorkflowStarted) != 1 {
		t.Fatalf("history must start with exactly one WorkflowStarted: %v", eventTypes(evs))
	}
	for i, e := range evs {
		if e.Number != i+1 || (i > 0 && e.ID <= evs[i-1].ID) {
			t.Fatalf("event %d has number %d id %d (prev id %d)", i, e.Number, e.ID, evs[max(i-1, 0)].ID)
		}
	}
	h, err := client.History(bg, wid, runID)
	if err != nil {
		t.Fatal(err)
	}
	closes := 0
	for _, typ := range []string{api.EventWorkflowCompleted, api.EventWorkflowFailed, api.EventWorkflowCanceled, api.EventWorkflowTerminated, api.EventWorkflowContinuedAsNew, api.EventWorkflowTimedOut} {
		closes += countType(evs, typ)
	}
	open := h.Run.Status == api.StatusRunning || h.Run.Status == api.StatusQueued
	if (open && closes != 0) || (!open && closes != 1) || (!open && evs[len(evs)-1].Type == api.EventWorkflowStarted) {
		t.Fatalf("status %s but %d close events: %v", h.Run.Status, closes, eventTypes(evs))
	}
	for _, s := range h.Steps {
		if s.Kind != api.KindActivity {
			continue
		}
		terminal := 0
		scheduled := 0
		for _, e := range evs {
			if e.Seq == nil || *e.Seq != s.Seq {
				continue
			}
			switch e.Type {
			case api.EventActivityCompleted, api.EventActivityFailed, api.EventActivityTimedOut, api.EventActivityCanceled:
				terminal++
			case api.EventActivityScheduled:
				scheduled++
			}
		}
		want := 0
		if api.StepClosed(s.Status) {
			want = 1
		}
		if scheduled != 1 || terminal != want {
			t.Fatalf("step %d (%s): %d scheduled and %d terminal events, want 1 and %d", s.Seq, s.Status, scheduled, terminal, want)
		}
	}
	return evs
}

// ---- event history ----

func TestH1_HistoryHappyPathAndPaging(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "h1-worker")
	id := uniq(t)
	run := start(t, q, id, "ThreeStep", map[string]any{"sleep_ms": 10})
	if err := result(t, run, nil, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	evs := assertConsistent(t, id, run.RunID)
	want := []string{api.EventWorkflowStarted, api.EventWorkflowTaskCompleted}
	for range 3 {
		want = append(want, api.EventActivityScheduled, api.EventActivityCompleted, api.EventWorkflowTaskCompleted)
	}
	// The last workflow task also closes the run in the same transaction.
	want[len(want)-1] = api.EventWorkflowTaskCompleted
	want = append(want, api.EventWorkflowCompleted)
	got := eventTypes(evs)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("event order\n got %v\nwant %v", got, want)
	}
	done := firstOf(t, evs, api.EventActivityCompleted)
	if done.Worker != "h1-worker" || done.Attempt == nil || *done.Attempt != 1 || done.Details["started_at"] == nil {
		t.Fatalf("ActivityCompleted lacks worker/attempt/start: %+v", done)
	}
	wtc := firstOf(t, evs, api.EventWorkflowTaskCompleted)
	if wtc.Worker != "h1-worker" || wtc.Details["task"] != float64(1) || wtc.Details["scheduled_at"] == nil {
		t.Fatalf("WorkflowTaskCompleted details: %+v", wtc)
	}

	// Paging: 3 at a time ascending, then descending, then a type filter.
	var paged []api.Event
	o := sutra.EventsOptions{RunID: run.RunID, Limit: 3}
	for {
		page, err := client.Events(bg, id, o)
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != len(evs) {
			t.Fatalf("total %d, want %d", page.Total, len(evs))
		}
		paged = append(paged, page.Events...)
		if page.Next == "" {
			break
		}
		o.Cursor = page.Next
	}
	if len(paged) != len(evs) {
		t.Fatalf("paged %d events, want %d", len(paged), len(evs))
	}
	desc, err := client.Events(bg, id, sutra.EventsOptions{RunID: run.RunID, Desc: true, Limit: 2})
	if err != nil || len(desc.Events) != 2 || desc.Events[0].Type != api.EventWorkflowCompleted || desc.Events[0].Number != len(evs) {
		t.Fatalf("desc page wrong: %+v %v", desc, err)
	}
	only, err := client.Events(bg, id, sutra.EventsOptions{RunID: run.RunID, Types: []string{api.EventActivityCompleted}})
	if err != nil || len(only.Events) != 3 || only.Events[0].Number != done.Number {
		t.Fatalf("type filter wrong: %+v %v", only, err)
	}
	// One step's events only (seq filter), and the attempt-event cap is reported.
	code, body := call(t, "GET", "/api/v1/namespaces/default/workflows/"+id+"/events?run_id="+run.RunID+"&seq=1", adminKey, nil)
	var step1 api.EventsResponse
	if code != 200 || json.Unmarshal(body, &step1) != nil || len(step1.Events) != 2 || step1.AttemptEventCap != attemptEventCap {
		t.Fatalf("seq filter: %d %s", code, body)
	}
	for _, e := range step1.Events {
		if e.Seq == nil || *e.Seq != 1 {
			t.Fatalf("seq filter returned %+v", e)
		}
	}
	// Bad parameters are rejected.
	for _, qs := range []string{"limit=0", "limit=5000", "cursor=-1", "cursor=x", "seq=0", "seq=x"} {
		if code, _ := call(t, "GET", "/api/v1/namespaces/default/workflows/"+id+"/events?"+qs, adminKey, nil); code != 400 {
			t.Fatalf("%s returned %d", qs, code)
		}
	}
	// Summary of a closed run: no blockers, actions = 1 start + 3 attempts.
	sum, err := client.RunSummary(bg, id, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Blockers) != 0 || sum.Actions.Total != 4 || sum.Actions.ActivityAttempts != 3 || sum.EventCount != len(evs) || sum.HistoryBytes <= 0 {
		t.Fatalf("closed summary wrong: %+v", sum)
	}
}

// The webhook case from the Temporal screenshot: unlimited retries, and the run page
// must say which activity is stuck, its attempt, the next retry and the last error.
func TestH2_RetryForeverPendingActivity(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "webhook-worker")
	id := uniq(t)
	run := start(t, q, id, "WebhookWF", map[string]any{"initial_ms": 300, "max_ms": 1500})

	p := waitPending(t, id, 20*time.Second, func(p api.PendingActivity) bool {
		return p.State == api.PendingRetryWait && p.Attempt >= 4
	})
	if p.Name != "PostWebhookData" || p.MaxAttempts != 0 || p.LastWorker != "webhook-worker" || p.Worker != nil {
		t.Fatalf("pending identity wrong: %+v", p)
	}
	if p.LastFailure == nil || p.LastFailure.Type != "WebhookDown" {
		t.Fatalf("last failure: %+v", p.LastFailure)
	}
	if p.NextAttemptAt == nil || p.LastAttemptFailedAt == nil || !p.NextAttemptAt.After(*p.LastAttemptFailedAt) || p.LastStartedAt == nil {
		t.Fatalf("retry timing missing: %+v", p)
	}
	// Backoff 300ms * 2^(n-2) capped at 1500ms; attempt n waits the interval after attempt n-1 failed.
	wantMS := min(300*(1<<(p.Attempt-2)), 1500)
	if p.CurrentRetryIntervalMS == nil || abs(*p.CurrentRetryIntervalMS-int64(wantMS)) > 50 {
		t.Fatalf("retry interval %v, want ~%dms (attempt %d)", p.CurrentRetryIntervalMS, wantMS, p.Attempt)
	}

	sum, err := client.RunSummary(bg, id, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	var blocker *api.Blocker
	for i := range sum.Blockers {
		if sum.Blockers[i].Kind == "activity" {
			blocker = &sum.Blockers[i]
		}
	}
	if blocker == nil || !strings.Contains(blocker.Detail, "/ ∞") || !strings.Contains(blocker.Detail, "PostWebhookData") {
		t.Fatalf("summary does not explain the stuck activity: %+v", sum.Blockers)
	}
	if sum.Actions.ActivityAttempts < p.Attempt { // InitWebhook (1) + attempts already started
		t.Fatalf("actions %+v for attempt %d", sum.Actions, p.Attempt)
	}

	// Namespace-wide view finds it too, filtered by state and attempt.
	code, body := call(t, "GET", "/api/v1/namespaces/default/pending-activities?state=RETRY_WAIT&min_attempt=2&queue="+q, adminKey, nil)
	var list api.PendingActivitiesResponse
	if code != 200 || json.Unmarshal(body, &list) != nil || len(list.PendingActivities) != 1 || list.PendingActivities[0].WorkflowID != id {
		t.Fatalf("namespace pending list: %d %s", code, body)
	}
	if code, _ := call(t, "GET", "/api/v1/namespaces/default/pending-activities?state=BOGUS", adminKey, nil); code != 400 {
		t.Fatalf("bad state returned %d", code)
	}

	// Attempt events are written in the same transaction as the retry, so while the
	// activity waits to retry, failed-attempt events == attempt-1 (until the cap).
	for {
		p = waitPending(t, id, 20*time.Second, func(p api.PendingActivity) bool { return p.State == api.PendingRetryWait })
		evs := events(t, id, run.RunID)
		cur, err := client.PendingActivities(bg, id, run.RunID)
		if err != nil || len(cur) != 1 || cur[0].Attempt != p.Attempt || cur[0].State != api.PendingRetryWait {
			continue // a new attempt started between the two reads; try again
		}
		failed := countType(evs, api.EventActivityAttemptFailed)
		want := min(p.Attempt-1, attemptEventCap)
		if failed != want {
			t.Fatalf("attempt %d waiting: %d ActivityAttemptFailed events, want %d", p.Attempt, failed, want)
		}
		if p.Attempt > attemptEventCap+1 {
			break // the cap is now in effect and verified
		}
		time.Sleep(500 * time.Millisecond)
	}
	evs := assertConsistent(t, id, run.RunID)
	// Retries start on time: attempt n+1 starts close to the next_attempt_at recorded
	// when attempt n failed (delayed tasks wake a poller at their ready time).
	var fails []api.Event
	for _, e := range evs {
		if e.Type == api.EventActivityAttemptFailed {
			fails = append(fails, e)
		}
	}
	for i := 0; i+1 < len(fails); i++ {
		due, err1 := time.Parse(time.RFC3339Nano, fmt.Sprint(fails[i].Details["next_attempt_at"]))
		started, err2 := time.Parse(time.RFC3339Nano, fmt.Sprint(fails[i+1].Details["started_at"]))
		if err1 != nil || err2 != nil {
			t.Fatalf("bad times in %+v / %+v", fails[i].Details, fails[i+1].Details)
		}
		if late := started.Sub(due); late < -20*time.Millisecond || late > 250*time.Millisecond {
			t.Fatalf("attempt %d started %v after its retry time", *fails[i+1].Attempt, late)
		}
	}
	af := firstOf(t, evs, api.EventActivityAttemptFailed)
	if af.Worker != "webhook-worker" || af.Details["error"] == nil || af.Details["next_attempt_at"] == nil || af.Details["retry_in_ms"] == nil {
		t.Fatalf("attempt event details: %+v", af)
	}
	if err := client.TerminateWorkflow(bg, id, "test done"); err != nil {
		t.Fatal(err)
	}
	evs = assertConsistent(t, id, run.RunID)
	term := evs[len(evs)-1]
	if term.Type != api.EventWorkflowTerminated || !strings.Contains(fmt.Sprint(term.Details["error"]), "test done") || term.Details["abandoned_activities"] != float64(1) {
		t.Fatalf("terminate event: %+v", term)
	}
	if left, _ := client.PendingActivities(bg, id, run.RunID); len(left) != 0 {
		t.Fatalf("closed run still lists pending activities: %+v", left)
	}
}

// No worker polls the activity queue: SCHEDULED, attempt 1, no worker; a paused queue is reported.
func TestH3_PendingWithoutWorkerAndPausedQueue(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "h3-worker")
	aq := uniq(t) // nobody polls this queue
	id := uniq(t)
	run := start(t, q, id, "LongWF", map[string]any{"seconds": 1, "activity_queue": aq})
	p := waitPending(t, id, 10*time.Second, func(p api.PendingActivity) bool { return true })
	if p.State != api.PendingScheduled || p.Attempt != 1 || p.Worker != nil || p.LastWorker != "" || p.LastStartedAt != nil || p.Queue != aq || p.QueuePaused {
		t.Fatalf("unclaimed activity: %+v", p)
	}
	if err := client.PauseQueue(bg, aq, true); err != nil {
		t.Fatal(err)
	}
	p = waitPending(t, id, 5*time.Second, func(p api.PendingActivity) bool { return p.QueuePaused })
	sum, err := client.RunSummary(bg, id, run.RunID)
	if err != nil || len(sum.Blockers) != 1 || !strings.Contains(sum.Blockers[0].Detail, "waiting for a worker") || !strings.Contains(sum.Blockers[0].Detail, "paused") {
		t.Fatalf("blockers: %+v %v", sum, err)
	}
	if err := client.PauseQueue(bg, aq, false); err != nil {
		t.Fatal(err)
	}
	startWorker(t, aq, "late-worker")
	if err := result(t, run, nil, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	evs := assertConsistent(t, id, run.RunID)
	if w := firstOf(t, evs, api.EventActivityCompleted).Worker; w != "late-worker" {
		t.Fatalf("completed by %q", w)
	}
}

// A running heartbeating activity shows its worker and heartbeat; when that worker
// is killed, the heartbeat timeout is recorded against it, and the retry on a new
// worker completes. Exactly one ActivityCompleted.
func TestH4_HeartbeatWorkerCrash(t *testing.T) {
	q := uniq(t)
	w := startWorker(t, q, "doomed")
	id := uniq(t)
	run := start(t, q, id, "LongWF", map[string]any{"seconds": 4, "hb_timeout_ms": 1500, "max_tries": 5})
	p := waitPending(t, id, 10*time.Second, func(p api.PendingActivity) bool {
		return p.State == api.PendingStarted && p.LastHeartbeatAt != nil && len(p.HeartbeatDetails) > 0
	})
	if p.Worker == nil || *p.Worker != "doomed" || p.HeartbeatTimeoutMS == nil || *p.HeartbeatTimeoutMS != 1500 || p.LeaseExpiresAt == nil {
		t.Fatalf("running activity: %+v", p)
	}
	w.kill()
	p = waitPending(t, id, 10*time.Second, func(p api.PendingActivity) bool { return p.Attempt == 2 })
	if p.LastWorker != "doomed" || p.LastFailure == nil || p.LastFailure.Type != "HeartbeatTimeout" {
		t.Fatalf("after crash: %+v", p)
	}
	startWorker(t, q, "rescuer")
	if err := result(t, run, nil, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	evs := assertConsistent(t, id, run.RunID)
	af := firstOf(t, evs, api.EventActivityAttemptFailed)
	if af.Worker != "doomed" || !strings.Contains(fmt.Sprint(af.Details["error"]), "HeartbeatTimeout") {
		t.Fatalf("timeout event: %+v", af)
	}
	done := firstOf(t, evs, api.EventActivityCompleted)
	if done.Worker != "rescuer" || *done.Attempt != 2 || countType(evs, api.EventActivityCompleted) != 1 {
		t.Fatalf("completion: %+v", done)
	}
}

// Workflow code that panics: each failed workflow task is an event with the error,
// and the summary explains the retry while it waits.
func TestH5_WorkflowTaskFailures(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "h5-worker")
	id := uniq(t)
	run := start(t, q, id, "PanicTwiceWF", nil)
	if err := result(t, run, nil, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	evs := assertConsistent(t, id, run.RunID)
	if n := countType(evs, api.EventWorkflowTaskFailed); n != 2 {
		t.Fatalf("%d WorkflowTaskFailed, want 2: %v", n, eventTypes(evs))
	}
	f := firstOf(t, evs, api.EventWorkflowTaskFailed)
	if f.Worker != "h5-worker" || *f.Attempt != 1 || !strings.Contains(fmt.Sprint(f.Details["error"]), "boom on task attempt 1") {
		t.Fatalf("failure event: %+v", f)
	}
	if c := firstOf(t, evs, api.EventWorkflowTaskCompleted); *c.Attempt != 3 {
		t.Fatalf("completed on attempt %d", *c.Attempt)
	}
}

// Cancel with cleanup, timers, signals with duplicate request IDs, and duplicate starts.
func TestH6_CancelTimersSignalsDuplicates(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "h6-worker")

	t.Run("cancel", func(t *testing.T) {
		id := uniq(t)
		run := start(t, q, id, "CancelableWF", map[string]any{"seconds": 30, "hb_timeout_ms": 1000})
		waitPending(t, id, 10*time.Second, func(p api.PendingActivity) bool { return p.State == api.PendingStarted })
		if err := client.CancelWorkflow(bg, id, "user asked"); err != nil {
			t.Fatal(err)
		}
		_ = result(t, run, nil, 20*time.Second)
		evs := assertConsistent(t, id, run.RunID)
		// The workflow closes as soon as its code returns; like Temporal, it does not
		// wait for the running activity to acknowledge the cancel.
		for _, typ := range []string{api.EventWorkflowCancelRequested, api.EventActivityCancelRequested, api.EventActivityCompleted, api.EventWorkflowCanceled} {
			firstOf(t, evs, typ)
		}
		if req := firstOf(t, evs, api.EventActivityCancelRequested); req.Worker != "h6-worker" {
			t.Fatalf("cancel requested event: %+v", req)
		}
		if r := firstOf(t, evs, api.EventWorkflowCancelRequested); r.Details["reason"] != "user asked" {
			t.Fatalf("cancel reason: %+v", r)
		}
	})

	t.Run("timer", func(t *testing.T) {
		id := uniq(t)
		run := start(t, q, id, "SleepWF", map[string]any{"sleep_ms": 300})
		if err := result(t, run, nil, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		evs := assertConsistent(t, id, run.RunID)
		st, fired := firstOf(t, evs, api.EventTimerStarted), firstOf(t, evs, api.EventTimerFired)
		if *st.Seq != *fired.Seq || fired.Number <= st.Number || fired.At.Sub(st.At) < 250*time.Millisecond {
			t.Fatalf("timer events: %+v / %+v", st, fired)
		}
	})

	t.Run("signals-and-duplicates", func(t *testing.T) {
		id := uniq(t)
		reqID := "req-" + id
		run1, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q, RequestID: reqID}, "SignalWF", map[string]int{"count": 2})
		if err != nil {
			t.Fatal(err)
		}
		run2, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q, RequestID: reqID}, "SignalWF", map[string]int{"count": 2})
		if err != nil || run2.RunID != run1.RunID {
			t.Fatalf("retried start: %v %v", run2, err)
		}
		for i, rid := range []string{"s1", "s1", "s2"} { // s1 is sent twice (a retried call)
			code, body := call(t, "POST", "/api/v1/namespaces/default/workflows/"+id+"/signals", adminKey,
				api.SignalRequest{Name: "item", Payload: json.RawMessage(fmt.Sprint(i)), RequestID: rid})
			if code != 200 {
				t.Fatalf("signal: %d %s", code, body)
			}
		}
		if err := result(t, run1, nil, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		evs := assertConsistent(t, id, run1.RunID)
		if countType(evs, api.EventSignalReceived) != 2 || countType(evs, api.EventSignalConsumed) != 2 {
			t.Fatalf("signals: %v", eventTypes(evs))
		}
	})
}

// Children and continue-as-new: events on both sides of each link.
func TestH7_ChildrenAndContinueAsNew(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "h7-worker")

	t.Run("child-completes", func(t *testing.T) {
		id, child := uniq(t), uniq(t)+"-child"
		run := start(t, q, id, "ParentWF", map[string]any{"child_id": child, "child_type": "SleepWF", "child_in": map[string]int{"sleep_ms": 100}})
		if err := result(t, run, nil, 20*time.Second); err != nil {
			t.Fatal(err)
		}
		evs := assertConsistent(t, id, run.RunID)
		st := firstOf(t, evs, api.EventChildWorkflowStarted)
		done := firstOf(t, evs, api.EventChildWorkflowCompleted)
		if st.Details["child_workflow_id"] != child || done.Details["child_run_id"] != st.Details["child_run_id"] {
			t.Fatalf("child events: %+v %+v", st, done)
		}
		cevs := assertConsistent(t, child, fmt.Sprint(st.Details["child_run_id"]))
		if cevs[0].Details["parent_run_id"] != run.RunID {
			t.Fatalf("child start event: %+v", cevs[0])
		}
		sum, err := client.RunSummary(bg, child, "")
		if err != nil || sum.ParentWorkflowID != id {
			t.Fatalf("child summary parent: %+v %v", sum, err)
		}
	})

	t.Run("parent-terminated", func(t *testing.T) {
		id, child := uniq(t), uniq(t)+"-child"
		start(t, q, id, "ParentWF", map[string]any{"child_id": child, "child_type": "SleepWF", "child_in": map[string]int{"sleep_ms": 60000}})
		var childRun string
		for end := time.Now().Add(10 * time.Second); childRun == "" && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if r, err := client.Describe(bg, child, ""); err == nil {
				childRun = r.RunID
			}
		}
		sum, err := client.RunSummary(bg, id, "")
		if err != nil || sum.OpenChildren != 1 || len(sum.Blockers) == 0 || sum.Blockers[0].Kind != "child" {
			t.Fatalf("parent summary while child runs: %+v %v", sum, err)
		}
		if err := client.TerminateWorkflow(bg, id, "stop all"); err != nil {
			t.Fatal(err)
		}
		cevs := assertConsistent(t, child, childRun)
		if last := cevs[len(cevs)-1]; last.Type != api.EventWorkflowTerminated || !strings.Contains(fmt.Sprint(last.Details["error"]), "parent workflow closed") {
			t.Fatalf("child close event: %+v", last)
		}
	})

	t.Run("continue-as-new", func(t *testing.T) {
		id := uniq(t)
		run := start(t, q, id, "CounterWF", map[string]any{"n": 0, "max": 2})
		cur := run.RunID // Get follows the chain and moves run.RunID to the last run
		if err := result(t, run, nil, 30*time.Second); err != nil {
			t.Fatal(err)
		}
		for hops := 0; hops < 2; hops++ {
			evs := assertConsistent(t, id, cur)
			last := evs[len(evs)-1]
			if last.Type != api.EventWorkflowContinuedAsNew {
				t.Fatalf("run %s ended with %s", cur, last.Type)
			}
			next := fmt.Sprint(last.Details["next_run_id"])
			nevs := assertConsistent(t, id, next)
			if nevs[0].Details["continued_from"] != cur {
				t.Fatalf("next run start event: %+v", nevs[0])
			}
			cur = next
		}
	})
}

// A run in a full concurrency group says so.
func TestH8_QueuedRunBlocker(t *testing.T) {
	q := uniq(t)
	key := uniq(t)
	if err := client.SetConcurrencyLimit(bg, key, 0); err != nil {
		t.Fatal(err)
	}
	id := uniq(t)
	if _, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q, ConcurrencyKey: key}, "SleepWF", map[string]int{"sleep_ms": 1}); err != nil {
		t.Fatal(err)
	}
	sum, err := client.RunSummary(bg, id, "")
	if err != nil || len(sum.Blockers) != 1 || sum.Blockers[0].Kind != "concurrency" || !strings.Contains(sum.Blockers[0].Detail, key) {
		t.Fatalf("queued summary: %+v %v", sum, err)
	}
	startWorker(t, q, "h8-worker")
	if err := client.SetConcurrencyLimit(bg, key, 1); err != nil {
		t.Fatal(err)
	}
	r, _ := client.GetWorkflow(bg, id)
	if err := result(t, r, nil, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	evs := assertConsistent(t, id, r.RunID)
	if evs[0].Details["status"] != api.StatusQueued || evs[1].Type != api.EventWorkflowDequeued {
		t.Fatalf("queued run events: %v %+v", eventTypes(evs), evs[0])
	}
}

// ---- usage ----

func usageFor(t *testing.T, key string) *api.UsageResponse {
	t.Helper()
	c, err := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: key, Namespace: usageNS})
	if err != nil {
		t.Fatal(err)
	}
	u, err := c.Usage(bg, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

var usageNS = fmt.Sprintf("usage-e2e-%d", time.Now().UnixNano())

// Usage counts are exact for committed work, survive a graceful replica restart,
// ignore retried (duplicate) calls, and count every activity attempt.
func TestU1_UsageCountsExact(t *testing.T) {
	c, err := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey, Namespace: usageNS})
	if err != nil {
		t.Fatal(err)
	}
	q := uniq(t)
	startWorker(t, q, "u1-worker", "SUTRA_NAMESPACE="+usageNS)
	const runs = 20
	var all []*sutra.WorkflowRun
	for i := range runs {
		r, err := c.StartWorkflow(bg, sutra.StartOptions{ID: fmt.Sprintf("%s-%d", q, i), Queue: q, RequestID: "r"}, "SleepWF", map[string]int{"sleep_ms": 50})
		if err != nil {
			t.Fatal(err)
		}
		// A retried start (same request ID) must not count again.
		if _, err := c.StartWorkflow(bg, sutra.StartOptions{ID: fmt.Sprintf("%s-%d", q, i), Queue: q, RequestID: "r"}, "SleepWF", map[string]int{"sleep_ms": 50}); err != nil {
			t.Fatal(err)
		}
		all = append(all, r)
		if i == runs/2 {
			// Graceful restart of one replica mid-run: its pending counts are flushed on shutdown.
			out, err := exec.Command("docker", "compose", "-f", repoRoot+"/deploy/compose/docker-compose.yml", "-f", repoRoot+"/deploy/compose/docker-compose.e2e.yml", "restart", "sutra-1").CombinedOutput()
			if err != nil {
				t.Fatalf("restart: %v %s", err, out)
			}
			waitReady(t, 60*time.Second)
		}
	}
	for _, r := range all {
		if err := result(t, r, nil, 60*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]int64{api.UsageWorkflowsStarted: runs, api.UsageTimers: runs, api.UsageActivityAttempts: runs,
		api.UsageWorkflowTasks: runs * 3}
	deadline := time.Now().Add(15 * time.Second)
	for {
		u := usageFor(t, adminKey)
		ok := true
		for k, v := range want {
			if u.Totals[k] != v {
				ok = false
			}
		}
		// Events counted == events stored. Timer-fired events are counted by whichever
		// replica fired the timer, so wait for every replica's flush, not just the others.
		var stored int64
		if err := db.QueryRow(bg, `SELECT count(*) FROM run_events e JOIN runs r USING (run_id) WHERE r.ns = $1`, usageNS).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if ok && stored == u.Totals[api.UsageEvents] {
			if u.Actions != runs*3 {
				t.Fatalf("actions %d (want %d)", u.Actions, runs*3)
			}
			t.Logf("usage totals after a graceful restart: %v (events stored %d)", u.Totals, stored)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("usage totals %v, want %v; events stored %d", u.Totals, want, stored)
		}
		time.Sleep(500 * time.Millisecond)
	}
	// Storage is measured in the background (every 3s in e2e).
	deadline = time.Now().Add(20 * time.Second)
	for {
		u := usageFor(t, adminKey)
		if u.Storage != nil && u.Storage.ClosedRuns == runs && u.Storage.OpenRuns == 0 && u.Storage.RetainedBytes > 0 && u.Storage.Events > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("storage not measured: %+v", u.Storage)
		}
		time.Sleep(time.Second)
	}
	// Bad ranges are rejected.
	for _, qs := range []string{"from=2026-13-01", "from=2026-11-10&to=2026-11-01", "from=2024-01-01&to=2026-01-01"} {
		if code, _ := call(t, "GET", "/api/v1/namespaces/"+usageNS+"/usage?"+qs, adminKey, nil); code != 400 {
			t.Fatalf("%s returned %d", qs, code)
		}
	}
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

var _ = context.Background
