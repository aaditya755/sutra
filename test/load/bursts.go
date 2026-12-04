package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// Burst scenarios: many items of one kind becoming due at the same moment.
// They measure how fast Sutra works through the burst and check that nothing is
// lost, repeated or left behind. Run with -scenario B1,B2,B3,B4.

// B1: a worker crash with many leases. 600 heartbeating activities run on 4 workers;
// every worker is killed at once; new workers start. All 600 leases expire together
// and must each be retried exactly once.
func b1(ctx context.Context) bool {
	q := fmt.Sprintf("burst-b1-%d", time.Now().Unix())
	prefix := q + "-"
	const wfs, per, hbMS = 20, 30, 3000 // 600 leases: below the 4 x 200 activities the test workers run at most
	ws := startWorkers(q, *workers)
	parallel(20, wfs, func(k int) {
		if _, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, k), Queue: q}, "ParallelLongWF",
			map[string]int{"count": per, "seconds": 20, "hb_timeout_ms": hbMS}); err != nil {
			fmt.Println("start:", err)
		}
	})
	total := wfs * per
	if !waitSteps(ctx, prefix, total, "s.status = 'STARTED' AND s.last_heartbeat_at IS NOT NULL", 2*time.Minute) {
		fmt.Fprintf(&report, "### B1 worker crash with %d leases — FAIL\n\n- activities never all started\n\n", total)
		stopAll(ws)
		return false
	}
	killAt := time.Now()
	for _, w := range ws {
		w.cmd.Process.Kill() //nolint:errcheck // a crash: no lease release
	}
	for _, w := range ws {
		<-w.done
	}
	ws = startWorkers(q, *workers)
	defer stopAll(ws)
	// Recovered = every activity is on attempt 2 (running again or done).
	recovered := waitSteps(ctx, prefix, total, "s.attempt >= 2", 3*time.Minute)
	recoverIn := time.Since(killAt)
	pass := waitDone(ctx, prefix, wfs, 5*time.Minute)
	// When each expired lease was handled (its ActivityAttemptFailed event), counted from the
	// crash. The heartbeat timeout (3s) is the floor; everything above it is reaper delay.
	var p50, p99, maxLag float64
	var overRetried int
	must(db.QueryRow(ctx, `SELECT coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY d), 0),
			coalesce(percentile_cont(0.99) WITHIN GROUP (ORDER BY d), 0), coalesce(max(d), 0)
		FROM (SELECT extract(epoch FROM e.at - $2::timestamptz) AS d FROM run_events e JOIN runs r USING (run_id)
			WHERE r.workflow_id LIKE $1 AND e.type = 'ActivityAttemptFailed') x`, prefix+"%", killAt).Scan(&p50, &p99, &maxLag))
	must(db.QueryRow(ctx, `SELECT count(*) FROM steps s JOIN runs r USING (run_id)
		WHERE r.workflow_id LIKE $1 AND s.kind = 'activity' AND s.attempt > 2`, prefix+"%").Scan(&overRetried))
	ok := summarize(fmt.Sprintf("B1 worker crash with %d leases (all workers killed at once)", total), prefix, wfs, killAt, 0, pass, 0)
	fmt.Fprintf(&report, "- all %d activities back on a worker %.1fs after the crash (heartbeat timeout %.0fs); recovered=%v\n",
		total, recoverIn.Seconds(), float64(hbMS)/1000, recovered)
	fmt.Fprintf(&report, "- expired lease handled after the crash: p50 %.2fs, p99 %.2fs, max %.2fs (floor = %.0fs heartbeat timeout); activities retried more than once **%d**\n\n",
		p50, p99, maxLag, float64(hbMS)/1000, overRetried)
	return ok && recovered && overRetried == 0
}

// B2: fan-out. 20 workflows each start 1,000 activities in one workflow task.
func b2(ctx context.Context) bool {
	q := fmt.Sprintf("burst-b2-%d", time.Now().Unix())
	prefix := q + "-"
	const wfs, per = 20, 1000
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	t0 := time.Now()
	parallel(20, wfs, func(k int) {
		if _, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, k), Queue: q}, "FanOutWF",
			map[string]int{"count": per}); err != nil {
			fmt.Println("start:", err)
		}
	})
	pass := waitDone(ctx, prefix, wfs, 10*time.Minute)
	// The fan-out workflow task: from its start to its commit (the WorkflowTaskCompleted event).
	var p50, maxT float64
	must(db.QueryRow(ctx, `SELECT coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY d), 0), coalesce(max(d), 0) FROM (
			SELECT extract(epoch FROM e.at - (e.details->>'started_at')::timestamptz) AS d
			FROM run_events e JOIN runs r USING (run_id)
			WHERE r.workflow_id LIKE $1 AND e.type = 'WorkflowTaskCompleted' AND (e.details->>'commands')::int >= $2) x`,
		prefix+"%", per).Scan(&p50, &maxT))
	var wrong int
	must(db.QueryRow(ctx, `SELECT count(*) FROM runs WHERE workflow_id LIKE $1 AND (status <> 'COMPLETED' OR convert_from(result, 'UTF8') <> $2)`,
		prefix+"%", fmt.Sprint(per)).Scan(&wrong))
	ok := summarize(fmt.Sprintf("B2 fan-out: %d workflows x %d activities scheduled in one workflow task", wfs, per), prefix, wfs, t0, 0, pass, per+2)
	fmt.Fprintf(&report, "- fan-out workflow task (start → commit of %d commands): p50 %.2fs, max %.2fs; runs with a wrong result **%d**\n\n", per, p50, maxT, wrong)
	return ok && wrong == 0
}

// B3: schedule storm. 300 schedules all fire at the same minute.
func b3(ctx context.Context) bool {
	q := fmt.Sprintf("burst-b3-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	const n = 300
	in, _ := json.Marshal(map[string]int{"sleep_ms": 1})
	ids := make([]string, n)
	parallel(20, n, func(k int) {
		ids[k] = fmt.Sprintf("%s-%03d", q, k)
		if _, err := client.CreateSchedule(ctx, api.Schedule{ID: ids[k], Spec: api.ScheduleSpec{Cron: "* * * * *"},
			Action: api.ScheduleAction{WorkflowType: "SleepWF", Queue: q, Input: in}}); err != nil {
			fmt.Println("schedule:", err)
		}
	})
	defer parallel(20, n, func(k int) { _ = client.DeleteSchedule(context.Background(), ids[k]) })
	// The next whole minute after every schedule exists is the storm.
	storm := time.Now().Truncate(time.Minute).Add(time.Minute)
	if time.Until(storm) < 5*time.Second {
		storm = storm.Add(time.Minute)
	}
	fmt.Printf("  storm at %s\n", storm.Format(time.TimeOnly))
	time.Sleep(time.Until(storm) + 20*time.Second)
	parallel(20, n, func(k int) { _ = client.PauseSchedule(ctx, ids[k], true, "B3 done") })
	var runs, distinct int
	var p50, p99, maxLag float64
	must(db.QueryRow(ctx, `SELECT count(*), count(DISTINCT schedule_id),
			coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM created_at - scheduled_for)), 0),
			coalesce(percentile_cont(0.99) WITHIN GROUP (ORDER BY extract(epoch FROM created_at - scheduled_for)), 0),
			coalesce(max(extract(epoch FROM created_at - scheduled_for)), 0)
		FROM runs WHERE schedule_id LIKE $1 AND scheduled_for = $2`, q+"-%", storm.UTC()).Scan(&runs, &distinct, &p50, &p99, &maxLag))
	ok := runs == n && distinct == n
	fmt.Fprintf(&report, "### B3 schedule storm: %d schedules firing in the same minute — %s\n\n", n, passFail(ok))
	fmt.Fprintf(&report, "- runs for that minute %d (want %d, one per schedule: %d distinct)\n- run started after its fire time: p50 %.2fs, p99 %.2fs, max %.2fs\n\n",
		runs, n, distinct, p50, p99, maxLag)
	return ok
}

// B4: concurrency release. 3,000 runs wait as QUEUED (limit 0); the limit is raised
// to 3,000 at once and every run must start.
func b4(ctx context.Context) bool {
	q := fmt.Sprintf("burst-b4-%d", time.Now().Unix())
	prefix := q + "-"
	const n = 3000
	must(client.SetConcurrencyLimit(ctx, q, 0))
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	parallel(64, n, func(k int) {
		if _, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, k), Queue: q, ConcurrencyKey: q},
			"SleepWF", map[string]any{"sleep_ms": 1, "no_ledger": true}); err != nil {
			fmt.Println("start:", err)
		}
	})
	t0 := time.Now()
	must(client.SetConcurrencyLimit(ctx, q, n))
	releaseCall := time.Since(t0)
	var queued int
	for time.Since(t0) < 2*time.Minute {
		must(db.QueryRow(ctx, `SELECT count(*) FROM runs WHERE workflow_id LIKE $1 AND status = 'QUEUED'`, prefix+"%").Scan(&queued))
		if queued == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	allStarted := time.Since(t0)
	pass := waitDone(ctx, prefix, n, 5*time.Minute)
	ok := summarize(fmt.Sprintf("B4 concurrency release: %d QUEUED runs, limit 0 → %d", n, n), prefix, n, t0, 0, pass, 4)
	fmt.Fprintf(&report, "- the limit change call took %v; all runs left QUEUED within %v (still queued: %d)\n\n",
		releaseCall.Round(time.Millisecond), allStarted.Round(time.Millisecond), queued)
	return ok && queued == 0
}

// waitSteps waits until `want` activity steps of runs with the prefix match cond.
func waitSteps(ctx context.Context, prefix string, want int, cond string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var n int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM steps s JOIN runs r USING (run_id)
			WHERE r.workflow_id LIKE $1 AND s.kind = 'activity' AND `+cond, prefix+"%").Scan(&n); err == nil && n >= want {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}
