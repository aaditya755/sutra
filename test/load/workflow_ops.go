package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// L11: Signal-With-Start storm. Many callers hit the same workflow IDs at once
// (like webhooks for one customer arriving together). Each ID must get exactly one
// run, and every signal must arrive exactly once.
func l11(ctx context.Context) bool {
	q := fmt.Sprintf("load-l11-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	const ids, perID = 500, 20
	prefix := q + "-"
	var calls, errs, started atomic.Int64
	t0 := time.Now()
	parallel(128, ids*perID, func(k int) {
		id, v := k%ids, k/ids
		r, err := client.SignalWithStart(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, id), Queue: q},
			"SignalWF", map[string]int{"count": perID}, "item", v)
		calls.Add(1)
		if err != nil {
			errs.Add(1)
			fmt.Println("sws:", err)
		} else if r.Started {
			started.Add(1)
		}
	})
	callDur := time.Since(t0)
	pass := waitDone(ctx, prefix, ids, 5*time.Minute)
	// Every run received 0..perID-1 exactly once.
	rows, err := db.Query(ctx, `SELECT workflow_id, result FROM runs WHERE workflow_id LIKE $1`, prefix+"%")
	must(err)
	runsPerID := map[string]int{}
	bad := 0
	for rows.Next() {
		var wid string
		var res []byte
		must(rows.Scan(&wid, &res))
		runsPerID[wid]++
		var got []int
		_ = json.Unmarshal(res, &got)
		sort.Ints(got)
		if len(got) != perID {
			bad++
			continue
		}
		for i, v := range got {
			if v != i {
				bad++
				break
			}
		}
	}
	rows.Close()
	dupRuns := 0
	for _, n := range runsPerID {
		if n != 1 {
			dupRuns++
		}
	}
	ok := pass && errs.Load() == 0 && started.Load() == ids && len(runsPerID) == ids && dupRuns == 0 && bad == 0
	ok = summarize("L11 signal-with-start storm (500 IDs x 20 concurrent callers)", prefix, ids, t0, 0, pass, 0) && ok
	fmt.Fprintf(&report, "- %d calls in %.1fs (%.0f calls/s), errors %d; runs started %d (want %d); IDs with more than one run **%d**; runs with lost/repeated signals **%d**\n\n",
		calls.Load(), callDur.Seconds(), float64(calls.Load())/callDur.Seconds(), errs.Load(), started.Load(), ids, dupRuns, bad)
	return ok
}

// L12: many runs pass their run timeout at the same moment (no worker runs them).
// All must close as TIMED_OUT, promptly, with one close event each.
func l12(ctx context.Context) bool {
	q := fmt.Sprintf("load-l12-%d", time.Now().Unix())
	const runs = 5000
	prefix := q + "-"
	t0 := time.Now()
	parallel(64, runs, func(k int) {
		if _, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, k), Queue: q, RunTimeout: 8 * time.Second},
			"SleepWF", map[string]int{"sleep_ms": 3600000}); err != nil {
			fmt.Println("start:", err)
		}
	})
	startDur := time.Since(t0)
	pass := waitDone(ctx, prefix, runs, 3*time.Minute)
	var timedOut int
	var p50, p99, maxLate float64
	must(db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status = 'TIMED_OUT'),
			coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM closed_at - deadline)), 0),
			coalesce(percentile_cont(0.99) WITHIN GROUP (ORDER BY extract(epoch FROM closed_at - deadline)), 0),
			coalesce(max(extract(epoch FROM closed_at - deadline)), 0)
		FROM runs WHERE workflow_id LIKE $1`, prefix+"%").Scan(&timedOut, &p50, &p99, &maxLate))
	hok := historyConsistent(ctx, prefix)
	ok := pass && timedOut == runs && hok && p99 < 10
	fmt.Fprintf(&report, "### L12 %d runs timing out together (run timeout 8s) — %s\n\n", runs, map[bool]string{true: "PASS", false: "FAIL"}[ok])
	fmt.Fprintf(&report, "- started in %.1fs; TIMED_OUT %d of %d\n- closed after deadline: p50 %.2fs, p99 %.2fs, max %.2fs\n\n", startDur.Seconds(), timedOut, runs, p50, p99, maxLate)
	return ok
}

// L13: a 1000-fire backfill (one per minute over ~16.7 hours) with 50 at a time.
// Every fire time must run exactly once, never more than 50 open at once.
func l13(ctx context.Context) bool {
	q := fmt.Sprintf("load-l13-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	sched := q
	in, _ := json.Marshal(map[string]int{"sleep_ms": 200})
	_, err := client.CreateSchedule(ctx, api.Schedule{ID: sched, Paused: true, Spec: api.ScheduleSpec{Cron: "* * * * *"},
		Action: api.ScheduleAction{WorkflowType: "ReportWF", Queue: q, Input: in}})
	must(err)
	defer client.DeleteSchedule(ctx, sched) //nolint:errcheck
	end := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
	from := end.Add(-999 * time.Minute)
	p, err := client.PreviewBackfill(ctx, sched, api.BackfillRequest{StartAt: from, EndAt: end})
	must(err)
	want := p.WillStart
	t0 := time.Now()
	b, err := client.Backfill(ctx, sched, api.BackfillRequest{StartAt: from, EndAt: end, MaxConcurrent: 50, ExpectedCount: &want})
	must(err)
	peak := 0
	var last *api.Backfill
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		last, err = client.GetBackfill(ctx, sched, b.ID)
		if err == nil {
			peak = max(peak, last.Open)
			if last.Status == api.BackfillCompleted {
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	took := time.Since(t0)
	var runs, wids, completed, wrong int
	must(db.QueryRow(ctx, `SELECT count(*), count(DISTINCT workflow_id), count(*) FILTER (WHERE status = 'COMPLETED'),
			count(*) FILTER (WHERE convert_from(result, 'UTF8') <> '"' || to_char(scheduled_for AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') || '"')
		FROM runs WHERE backfill_id = $1`, b.ID).Scan(&runs, &wids, &completed, &wrong))
	ok := p.Total == 1000 && last != nil && last.Status == api.BackfillCompleted && runs == 1000 && wids == 1000 && completed == 1000 && wrong == 0 && peak <= 50
	fmt.Fprintf(&report, "### L13 backfill of 1000 fire times, 50 at a time — %s\n\n", map[bool]string{true: "PASS", false: "FAIL"}[ok])
	fmt.Fprintf(&report, "- finished in %.1fs (%.0f runs/s); runs %d, distinct workflow IDs %d, completed %d; runs that processed the wrong time **%d**; most open at once %d (limit 50)\n\n",
		took.Seconds(), float64(runs)/took.Seconds(), runs, wids, completed, wrong, peak)
	return ok
}

var _ = sync.Mutex{}
