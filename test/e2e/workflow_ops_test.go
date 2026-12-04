//go:build e2e

// Signal-With-Start, workflow deadlines (execution / run timeout) and schedule backfill.
package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

func runsOf(t *testing.T, wid string) []string {
	t.Helper()
	rows, err := db.Query(bg, `SELECT run_id::text FROM runs WHERE ns = 'default' AND workflow_id = $1 ORDER BY created_at`, wid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

func compose2(t *testing.T, args ...string) { compose(t, args...) }

// ---- signal-with-start ----

func TestW1_SignalWithStart(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1-worker")
	sws := func(id string, v int, reqID string, opts ...func(*sutra.StartOptions)) (*sutra.WorkflowRun, error) {
		o := sutra.StartOptions{ID: id, Queue: q, RequestID: reqID}
		for _, f := range opts {
			f(&o)
		}
		return client.SignalWithStart(bg, o, "SignalWF", map[string]int{"count": 2}, "item", v)
	}

	t.Run("start-then-signal-existing", func(t *testing.T) {
		id := uniq(t)
		r1, err := sws(id, 1, "")
		if err != nil || !r1.Started {
			t.Fatalf("first call: %+v %v", r1, err)
		}
		r2, err := sws(id, 2, "")
		if err != nil || r2.Started || r2.RunID != r1.RunID {
			t.Fatalf("second call must signal the same run: %+v %v", r2, err)
		}
		var got []int
		if err := result(t, r1, &got, 15*time.Second); err != nil || fmt.Sprint(got) != "[1 2]" {
			t.Fatalf("got %v %v", got, err)
		}
		evs := assertConsistent(t, id, r1.RunID)
		if evs[0].Type != api.EventWorkflowStarted || evs[1].Type != api.EventSignalReceived {
			t.Fatalf("start and first signal must be one step: %v", eventTypes(evs))
		}
	})

	t.Run("race-50-callers", func(t *testing.T) {
		id := uniq(t)
		const n = 50
		var wg sync.WaitGroup
		var mu sync.Mutex
		started := 0
		var errs []error
		for i := 1; i <= n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, err := client.SignalWithStart(bg, sutra.StartOptions{ID: id, Queue: q}, "SignalWF", map[string]int{"count": n}, "item", i)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					errs = append(errs, err)
				} else if r.Started {
					started++
				}
			}()
		}
		wg.Wait()
		if len(errs) > 0 || started != 1 {
			t.Fatalf("started=%d errors=%v", started, errs)
		}
		if runs := runsOf(t, id); len(runs) != 1 {
			t.Fatalf("%d runs for one workflow ID", len(runs))
		}
		r, _ := client.GetWorkflow(bg, id)
		var got []int
		if err := result(t, r, &got, 20*time.Second); err != nil {
			t.Fatal(err)
		}
		sort.Ints(got)
		for i, v := range got {
			if v != i+1 {
				t.Fatalf("signals lost or repeated: %v", got)
			}
		}
	})

	t.Run("retry-same-request-id", func(t *testing.T) {
		id := uniq(t)
		r1, err := sws(id, 7, "req-"+id)
		if err != nil {
			t.Fatal(err)
		}
		r2, err := sws(id, 7, "req-"+id)
		if err != nil || r2.RunID != r1.RunID || !r2.Started {
			t.Fatalf("retry: %+v %v", r2, err)
		}
		if evs := events(t, id, r1.RunID); countType(evs, api.EventSignalReceived) != 1 || countType(evs, api.EventWorkflowStarted) != 1 {
			t.Fatalf("retry repeated work: %v", eventTypes(evs))
		}
		// The run finishes; a late retry still returns that run and starts nothing new.
		if _, err := sws(id, 8, ""); err != nil {
			t.Fatal(err)
		}
		if err := result(t, r1, nil, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		r3, err := sws(id, 7, "req-"+id)
		if err != nil || r3.RunID != r1.RunID || len(runsOf(t, id)) != 1 {
			t.Fatalf("late retry: %+v %v runs=%d", r3, err, len(runsOf(t, id)))
		}
	})

	t.Run("reuse-policy", func(t *testing.T) {
		id := uniq(t)
		r, _ := sws(id, 1, "")
		_, _ = sws(id, 2, "")
		if err := result(t, r, nil, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		_, err := sws(id, 3, "", func(o *sutra.StartOptions) { o.ReusePolicy = api.ReuseRejectDuplicate })
		if err == nil || !strings.Contains(err.Error(), "ALREADY_STARTED") {
			t.Fatalf("reject duplicate: %v", err)
		}
		r4, err := sws(id, 4, "") // default policy allows a new run
		if err != nil || !r4.Started || r4.RunID == r.RunID {
			t.Fatalf("new run after close: %+v %v", r4, err)
		}
		_ = client.TerminateWorkflow(bg, id, "done")
	})

	t.Run("queued-run-keeps-signal", func(t *testing.T) {
		key := uniq(t)
		if err := client.SetConcurrencyLimit(bg, key, 0); err != nil {
			t.Fatal(err)
		}
		id := uniq(t)
		r, err := sws(id, 1, "", func(o *sutra.StartOptions) { o.ConcurrencyKey = key })
		if err != nil || !r.Started {
			t.Fatal(err)
		}
		if _, err := sws(id, 2, "", func(o *sutra.StartOptions) { o.ConcurrencyKey = key }); err != nil {
			t.Fatal(err)
		}
		if d, _ := client.Describe(bg, id, ""); d.Status != api.StatusQueued {
			t.Fatalf("status %s", d.Status)
		}
		if err := client.SetConcurrencyLimit(bg, key, 5); err != nil {
			t.Fatal(err)
		}
		var got []int
		if err := result(t, r, &got, 15*time.Second); err != nil || fmt.Sprint(got) != "[1 2]" {
			t.Fatalf("got %v %v", got, err)
		}
	})

	t.Run("validation", func(t *testing.T) {
		for _, body := range []map[string]any{
			{"workflow_type": "SignalWF", "queue": q},
			{"workflow_type": "SignalWF", "queue": q, "signal_name": api.CancelSignal},
			{"queue": q, "signal_name": "item"},
			{"workflow_type": "SignalWF", "queue": q, "signal_name": "item", "run_timeout": "-1s"},
		} {
			if code, b := call(t, "POST", "/api/v1/namespaces/default/workflows/"+uniq(t)+"/signal-with-start", adminKey, body); code != 400 {
				t.Fatalf("%v → %d %s", body, code, b)
			}
		}
		_, workerKey := newKey(t, "default", api.RoleWorker)
		if code, _ := call(t, "POST", "/api/v1/namespaces/default/workflows/x/signal-with-start", workerKey,
			map[string]any{"workflow_type": "SignalWF", "queue": q, "signal_name": "item"}); code != 403 {
			t.Fatalf("worker key: %d", code)
		}
	})
}

// ---- deadlines ----

func assertTimedOut(t *testing.T, err error, typ string) {
	t.Helper()
	var wf *sutra.WorkflowFailedError
	if !errors.As(err, &wf) || wf.Status != api.StatusTimedOut || wf.Err == nil || wf.Err.Type != typ {
		t.Fatalf("want TIMED_OUT %s, got %v", typ, err)
	}
}

func TestW2_WorkflowDeadlines(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w2-worker")

	t.Run("run-timeout", func(t *testing.T) {
		id := uniq(t)
		t0 := time.Now()
		r, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q, RunTimeout: time.Second}, "SleepWF", map[string]int{"sleep_ms": 60000})
		if err != nil {
			t.Fatal(err)
		}
		d, _ := client.Describe(bg, id, "")
		if d.Deadline == nil || d.RunTimeout.D() != time.Second {
			t.Fatalf("deadline not shown: %+v", d)
		}
		assertTimedOut(t, result(t, r, nil, 10*time.Second), "WorkflowRunTimeout")
		if took := time.Since(t0); took > 3*time.Second {
			t.Fatalf("timed out after %v", took)
		}
		evs := assertConsistent(t, id, r.RunID)
		last := evs[len(evs)-1]
		if last.Type != api.EventWorkflowTimedOut || last.Details["abandoned_timers"] != float64(1) || last.Details["late_ms"].(float64) > 1500 {
			t.Fatalf("timeout event: %+v", last)
		}
	})

	t.Run("finishes-before-deadline", func(t *testing.T) {
		r := start(t, q, uniq(t), "SleepWF", map[string]int{"sleep_ms": 100})
		_ = r
		r2, err := client.StartWorkflow(bg, sutra.StartOptions{ID: uniq(t), Queue: q, RunTimeout: 10 * time.Second, ExecutionTimeout: 20 * time.Second},
			"SleepWF", map[string]int{"sleep_ms": 100})
		if err != nil {
			t.Fatal(err)
		}
		if err := result(t, r2, nil, 10*time.Second); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("execution-timeout-spans-continue-as-new", func(t *testing.T) {
		id := uniq(t)
		r, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q, ExecutionTimeout: 2 * time.Second}, "LoopWF", map[string]int{"sleep_ms": 300})
		if err != nil {
			t.Fatal(err)
		}
		first, _ := client.Describe(bg, id, "")
		assertTimedOut(t, result(t, r, nil, 10*time.Second), "WorkflowExecutionTimeout")
		var runs, can int
		var deadlines int
		if err := db.QueryRow(bg, `SELECT count(*), count(*) FILTER (WHERE status = 'CONTINUED_AS_NEW'), count(DISTINCT execution_deadline)
			FROM runs WHERE ns = 'default' AND workflow_id = $1`, id).Scan(&runs, &can, &deadlines); err != nil {
			t.Fatal(err)
		}
		if can < 3 || runs != can+1 || deadlines != 1 || first.ExecutionDeadline == nil {
			t.Fatalf("runs=%d continued=%d distinct execution deadlines=%d", runs, can, deadlines)
		}
	})

	t.Run("run-timeout-is-per-run", func(t *testing.T) {
		id := uniq(t)
		if _, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q, RunTimeout: time.Second}, "LoopWF", map[string]int{"sleep_ms": 300}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		var timedOut, runs int
		if err := db.QueryRow(bg, `SELECT count(*) FILTER (WHERE status = 'TIMED_OUT'), count(*) FROM runs WHERE ns = 'default' AND workflow_id = $1`, id).
			Scan(&timedOut, &runs); err != nil {
			t.Fatal(err)
		}
		if timedOut != 0 || runs < 4 {
			t.Fatalf("each run gets a fresh run timeout: timed out %d of %d runs", timedOut, runs)
		}
		_ = client.TerminateWorkflow(bg, id, "done")
	})

	t.Run("child-run-timeout", func(t *testing.T) {
		id, child := uniq(t), uniq(t)+"-child"
		r := start(t, q, id, "TimeoutParentWF", map[string]any{"child_id": child, "child_sleep_ms": 60000, "child_run_timeout_ms": 1000})
		var out string
		if err := result(t, r, &out, 15*time.Second); err != nil || !strings.Contains(out, "WorkflowRunTimeout") {
			t.Fatalf("parent saw %q %v", out, err)
		}
		if d, _ := client.Describe(bg, child, ""); d.Status != api.StatusTimedOut {
			t.Fatalf("child status %s", d.Status)
		}
	})

	t.Run("queued-run-times-out", func(t *testing.T) {
		key := uniq(t)
		if err := client.SetConcurrencyLimit(bg, key, 0); err != nil {
			t.Fatal(err)
		}
		id := uniq(t)
		r, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q, ConcurrencyKey: key, RunTimeout: time.Second}, "SleepWF", map[string]int{"sleep_ms": 1})
		if err != nil {
			t.Fatal(err)
		}
		assertTimedOut(t, result(t, r, nil, 10*time.Second), "WorkflowRunTimeout")
		evs := events(t, id, r.RunID)
		if last := evs[len(evs)-1]; last.Details["was_queued"] != true {
			t.Fatalf("queued timeout event: %+v", last)
		}
	})

	t.Run("survives-server-restart", func(t *testing.T) {
		var ids []string
		for range 20 {
			id := uniq(t)
			if _, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q, RunTimeout: 3 * time.Second}, "SleepWF", map[string]int{"sleep_ms": 60000}); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		compose2(t, "stop", "sutra-1", "sutra-2")
		time.Sleep(4 * time.Second) // deadlines pass while no server runs
		compose2(t, "start", "sutra-1", "sutra-2")
		waitReady(t, 60*time.Second)
		for _, id := range ids {
			r, _ := client.GetWorkflow(bg, id)
			assertTimedOut(t, result(t, r, nil, 15*time.Second), "WorkflowRunTimeout")
			if evs := events(t, id, r.RunID); countType(evs, api.EventWorkflowTimedOut) != 1 {
				t.Fatalf("%s: %v", id, eventTypes(evs))
			}
		}
	})
}

// ---- backfill ----

func newSchedule(t *testing.T, q string, sleepMS int) string {
	t.Helper()
	id := uniq(t)
	in, _ := json.Marshal(map[string]int{"sleep_ms": sleepMS})
	if _, err := client.CreateSchedule(bg, api.Schedule{ID: id, Paused: true, Spec: api.ScheduleSpec{Cron: "* * * * *"},
		Action: api.ScheduleAction{WorkflowType: "ReportWF", Queue: q, Input: in}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.DeleteSchedule(bg, id) })
	return id
}

func waitBackfill(t *testing.T, sched, id string, timeout time.Duration, fn func(*api.Backfill) bool) *api.Backfill {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		b, err := client.GetBackfill(bg, sched, id)
		if err != nil {
			t.Fatal(err)
		}
		if fn(b) {
			return b
		}
		if time.Now().After(deadline) {
			t.Fatalf("backfill %s: %+v", id, b)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func TestW3_ScheduleBackfill(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w3-worker")
	end := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
	from := end.Add(-9 * time.Minute) // 10 fire times, one per minute

	t.Run("preview-run-skip-rerun", func(t *testing.T) {
		sched := newSchedule(t, q, 300)
		req := api.BackfillRequest{StartAt: from, EndAt: end, MaxConcurrent: 2}
		p, err := client.PreviewBackfill(bg, sched, req)
		if err != nil || p.Total != 10 || p.WillStart != 10 || p.Fires[0].ScheduledFor != from {
			t.Fatalf("preview: %+v %v", p, err)
		}
		want := 10
		req.ExpectedCount = &want
		req.RequestID = "bf-" + sched
		b, err := client.Backfill(bg, sched, req)
		if err != nil {
			t.Fatal(err)
		}
		again, err := client.Backfill(bg, sched, req) // retried call
		if err != nil || again.ID != b.ID {
			t.Fatalf("idempotent create: %+v %v", again, err)
		}
		// A second backfill over the same range is refused while the first runs.
		if p2, _ := client.PreviewBackfill(bg, sched, api.BackfillRequest{StartAt: from, EndAt: end}); p2.OverlappingBackfill != b.ID {
			t.Fatalf("preview must name the running backfill: %+v", p2.OverlappingBackfill)
		}
		if _, err := client.Backfill(bg, sched, api.BackfillRequest{StartAt: end, EndAt: end}); err == nil || !strings.Contains(err.Error(), "still running") {
			t.Fatalf("overlapping backfill: %v", err)
		}
		// Never more than max_concurrent backfill runs open at once.
		peak := 0
		done := waitBackfill(t, sched, b.ID, 40*time.Second, func(b *api.Backfill) bool {
			peak = max(peak, b.Open)
			return b.Status == api.BackfillCompleted
		})
		if done.Started != 10 || done.Skipped != 0 || peak > 2 || peak < 1 {
			t.Fatalf("done: %+v peak open %d", done, peak)
		}
		// Each run processed its own fire time, in order of fire time.
		rows, err := db.Query(bg, `SELECT workflow_id, scheduled_for, convert_from(result, 'UTF8') FROM runs
			WHERE backfill_id = $1 ORDER BY created_at, scheduled_for`, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		prev := time.Time{}
		for rows.Next() {
			var wid, res string
			var sf time.Time
			if err := rows.Scan(&wid, &sf, &res); err != nil {
				t.Fatal(err)
			}
			if wid != sched+"-"+sf.UTC().Format("2006-01-02T15:04:05Z") || res != fmt.Sprintf("%q", sf.UTC().Format(time.RFC3339)) || sf.Before(prev) {
				t.Fatalf("run %s: scheduled_for %v result %s", wid, sf, res)
			}
			prev = sf
			n++
		}
		rows.Close()
		if n != 10 {
			t.Fatalf("%d runs", n)
		}
		// The same range again skips every fire time (default skip_existing).
		p, _ = client.PreviewBackfill(bg, sched, api.BackfillRequest{StartAt: from, EndAt: end})
		if p.WillStart != 0 || p.WillSkip != 10 || p.Fires[0].ExistingStatus != api.StatusCompleted {
			t.Fatalf("second preview: %+v", p)
		}
		b2, _ := client.Backfill(bg, sched, api.BackfillRequest{StartAt: from, EndAt: end})
		waitBackfill(t, sched, b2.ID, 10*time.Second, func(b *api.Backfill) bool {
			return b.Status == api.BackfillCompleted && b.Skipped == 10 && b.Started == 0
		})
		// skip_existing=false re-runs them (a second run per workflow ID).
		no := false
		b3, _ := client.Backfill(bg, sched, api.BackfillRequest{StartAt: from, EndAt: from.Add(2 * time.Minute), SkipExisting: &no, MaxConcurrent: 3})
		waitBackfill(t, sched, b3.ID, 20*time.Second, func(b *api.Backfill) bool { return b.Status == api.BackfillCompleted && b.Started == 3 })
		if runs := runsOf(t, sched+"-"+from.Format("2006-01-02T15:04:05Z")); len(runs) != 2 {
			t.Fatalf("re-run: %d runs", len(runs))
		}
		// Search can find a backfill's runs by tag.
		list, err := client.ListWorkflows(bg, sutra.ListOptions{Tags: map[string]string{"sutra.backfill": b.ID}, Limit: 100})
		if err != nil || len(list) != 10 {
			t.Fatalf("tag search: %d %v", len(list), err)
		}
	})

	t.Run("validation-and-conflicts", func(t *testing.T) {
		sched := newSchedule(t, q, 1)
		base := "/api/v1/namespaces/default/schedules/" + sched
		for _, body := range []map[string]any{
			{"start_at": from, "end_at": time.Now().Add(time.Hour)},      // future
			{"start_at": end, "end_at": from},                            // reversed
			{"start_at": time.Now().Add(-48 * time.Hour), "end_at": end}, // > 1000 fires
			{"start_at": from, "end_at": end, "max_concurrent": 101},     // too many at once
		} {
			if code, b := call(t, "POST", base+"/backfill-preview", adminKey, body); code != 400 {
				t.Fatalf("%v → %d %s", body, code, b)
			}
		}
		if code, _ := call(t, "POST", base+"/backfills", adminKey, map[string]any{"start_at": from, "end_at": end, "expected_count": 3}); code != 409 {
			t.Fatalf("expected_count mismatch → %d", code)
		}
		if code, _ := call(t, "POST", "/api/v1/namespaces/default/schedules/nope/backfill-preview", adminKey, map[string]any{"start_at": from, "end_at": end}); code != 404 {
			t.Fatalf("missing schedule → %d", code)
		}
		if code, _ := call(t, "GET", base+"/backfills/not-a-uuid", adminKey, nil); code != 400 {
			t.Fatalf("bad id → %d", code)
		}
	})

	t.Run("cancel-midway", func(t *testing.T) {
		sched := newSchedule(t, q, 1500)
		b, err := client.Backfill(bg, sched, api.BackfillRequest{StartAt: from, EndAt: end, MaxConcurrent: 1})
		if err != nil {
			t.Fatal(err)
		}
		waitBackfill(t, sched, b.ID, 10*time.Second, func(b *api.Backfill) bool { return b.Started >= 1 })
		c, err := client.CancelBackfill(bg, sched, b.ID)
		if err != nil || c.Status != api.BackfillCanceled {
			t.Fatalf("cancel: %+v %v", c, err)
		}
		time.Sleep(4 * time.Second)
		after, _ := client.GetBackfill(bg, sched, b.ID)
		if after.Started != c.Started || after.Status != api.BackfillCanceled {
			t.Fatalf("kept starting after cancel: %+v vs %+v", after, c)
		}
	})

	t.Run("server-restart-midway", func(t *testing.T) {
		sched := newSchedule(t, q, 700)
		b, err := client.Backfill(bg, sched, api.BackfillRequest{StartAt: from, EndAt: from.Add(5 * time.Minute), MaxConcurrent: 1})
		if err != nil {
			t.Fatal(err)
		}
		waitBackfill(t, sched, b.ID, 10*time.Second, func(b *api.Backfill) bool { return b.Started >= 2 })
		compose2(t, "restart", "sutra-1", "sutra-2")
		waitReady(t, 60*time.Second)
		done := waitBackfill(t, sched, b.ID, 40*time.Second, func(b *api.Backfill) bool { return b.Status == api.BackfillCompleted })
		var runs, wids int
		if err := db.QueryRow(bg, `SELECT count(*), count(DISTINCT workflow_id) FROM runs WHERE backfill_id = $1`, b.ID).Scan(&runs, &wids); err != nil {
			t.Fatal(err)
		}
		if done.Started != 6 || runs != 6 || wids != 6 {
			t.Fatalf("after restart: %+v runs=%d distinct=%d", done, runs, wids)
		}
	})

	t.Run("normal-fires-know-their-time", func(t *testing.T) {
		sched := newSchedule(t, q, 1)
		wid, err := client.TriggerSchedule(bg, sched)
		if err != nil {
			t.Fatal(err)
		}
		r, _ := client.GetWorkflow(bg, wid)
		var out string
		if err := result(t, r, &out, 15*time.Second); err != nil || out == "" {
			t.Fatalf("manual fire: %q %v", out, err)
		}
	})
}
