package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

// Scale + observability scenarios (docs/testing/results/2026-12-10-scale-observability.md).

// L19: big fan-out with big inputs. 2,000 activities with 70 KB inputs (about 140 MB
// in one workflow task, 14x the old completion limit). "before" = staging off
// (STAGE_OVER=-1, the old SDK behaviour): the completion is refused as too large and
// the run cannot make progress. "after" = staging with 1 and 4 parallel uploads.
func l19(ctx context.Context) bool {
	const count, pad = 2000, 70_000
	ok := true
	fmt.Fprintf(&report, "### L19 fan-out of %d activities with %d KB inputs in one workflow task\n\n", count, pad/1000)
	for _, c := range []struct {
		name string
		env  []string
		want bool
	}{
		{"before: staging off (old SDK)", []string{"STAGE_OVER=-1"}, false},
		{"staging, 1 upload at a time", []string{"STAGE_CONCURRENCY=1"}, true},
		{"staging, 4 uploads at a time (default)", nil, true},
	} {
		q := fmt.Sprintf("load-l19-%d", time.Now().UnixNano())
		ws := []*proc{startWorker(q, "w0", c.env...)}
		wid := q + "-wf"
		t0 := time.Now()
		_, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: wid, Queue: q}, "FanOutWF", map[string]int{"count": count, "pad": pad})
		if err != nil {
			fmt.Println("L19 start:", err)
		}
		limit := 10 * time.Minute
		if !c.want {
			limit = 40 * time.Second
		}
		pass := waitDone(ctx, wid, 1, limit)
		took := time.Since(t0)
		stopAll(ws)
		var status string
		var commitS float64
		var steps int
		db.QueryRow(ctx, `SELECT status FROM runs WHERE workflow_id = $1`, wid).Scan(&status) //nolint:errcheck
		db.QueryRow(ctx, `SELECT coalesce(max(extract(epoch FROM e.at - (e.details->>'started_at')::timestamptz)), 0)
			FROM run_events e JOIN runs r USING (run_id) WHERE r.workflow_id = $1 AND e.type = 'WorkflowTaskCompleted'
			AND (e.details->>'commands')::int >= $2`, wid, count).Scan(&commitS) //nolint:errcheck
		db.QueryRow(ctx, `SELECT count(*) FROM steps s JOIN runs r USING (run_id) WHERE r.workflow_id = $1`, wid).Scan(&steps) //nolint:errcheck
		good := pass == c.want && (status == "COMPLETED") == c.want
		if !c.want {
			// The old path: no step is ever written; the run waits (terminate it).
			good = steps == 0
			client.TerminateWorkflow(ctx, wid, "L19 before case") //nolint:errcheck
		}
		ok = ok && good
		fmt.Fprintf(&report, "- %s — %s: run %s, steps %d, wall %.1fs, fan-out task start → commit (incl. staging) %.2fs\n",
			c.name, map[bool]string{true: "PASS", false: "FAIL"}[good], status, steps, took.Seconds(), commitS)
	}
	fmt.Fprintln(&report)
	return ok
}

// L20: replay cost on long histories, sticky workers off vs on. 20 chains of 300
// sequential activities each (301 workflow tasks per run; task k replays k steps
// without a cache). The worker reports its replay time per task.
func l20(ctx context.Context) bool {
	const runs, steps = 20, 300
	ok := true
	fmt.Fprintf(&report, "### L20 replay cost: %d runs x %d sequential steps\n\n", runs, steps)
	for i, c := range []struct {
		name string
		env  []string
	}{
		{"sticky off (StickyCacheSize 0)", []string{"STICKY_CACHE=0"}},
		{"sticky on (StickyCacheSize 1000)", []string{"STICKY_CACHE=1000"}},
	} {
		q := fmt.Sprintf("load-l20-%d", time.Now().UnixNano())
		addr := fmt.Sprintf("127.0.0.1:%d", 7390+i)
		ws := []*proc{startWorker(q, "w0", append(c.env, "HEALTH_ADDR="+addr)...)}
		prefix := q + "-"
		t0 := time.Now()
		startAll(ctx, q, prefix, runs, "ChainWF", map[string]any{"n": steps})
		pass := waitDone(ctx, prefix, runs, 15*time.Minute)
		took := time.Since(t0)
		stats := replayStats(addr)
		stopAll(ws)
		var tasks int64
		var nanos int64
		for _, s := range stats {
			tasks += s[0]
			nanos += s[1]
		}
		var p50, p99 float64
		db.QueryRow(ctx, `SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY d), percentile_cont(0.99) WITHIN GROUP (ORDER BY d)
			FROM (SELECT extract(epoch FROM e.at - (e.details->>'started_at')::timestamptz) * 1000 AS d
			FROM run_events e JOIN runs r USING (run_id) WHERE r.workflow_id LIKE $1 AND e.type = 'WorkflowTaskCompleted') x`, prefix+"%").Scan(&p50, &p99) //nolint:errcheck
		ok = ok && pass
		avg := 0.0
		if tasks > 0 {
			avg = float64(nanos) / float64(tasks) / 1e6
		}
		fmt.Fprintf(&report, "- %s — %s: wall %.1fs; %d workflow tasks; worker replay time total %.2fs, avg %.3f ms/task; task start → commit p50 %.1f ms, p99 %.1f ms; modes %v\n",
			c.name, map[bool]string{true: "PASS", false: "FAIL"}[pass], took.Seconds(), tasks, float64(nanos)/1e9, avg, p50, p99, stats)
	}
	fmt.Fprintln(&report)
	return ok
}

func replayStats(addr string) map[string][2]int64 {
	out := map[string][2]int64{}
	resp, err := http.Get("http://" + addr + "/replay-stats")
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	var raw map[string]map[string]int64
	json.NewDecoder(resp.Body).Decode(&raw) //nolint:errcheck
	for k, v := range raw {
		out[k] = [2]int64{v["tasks"], v["nanos"]}
	}
	return out
}

// L21: autovacuum under churn. The same churn (L1-style short workflows) runs with the
// Postgres default settings on the hot tables and then with migration 0019's settings.
// Reported per phase: dead rows at the end, peak dead rows, autovacuum runs and the
// tasks table size.
func l21(ctx context.Context) bool {
	hot := []string{"tasks", "runs", "steps", "run_events", "signals", "namespace_open_runs", "usage_daily"}
	type snap struct {
		dead, live, autovac map[string]int64
		tasksBytes          int64
	}
	take := func() snap {
		s := snap{dead: map[string]int64{}, live: map[string]int64{}, autovac: map[string]int64{}}
		rows, err := db.Query(ctx, `SELECT relname, n_dead_tup, n_live_tup, autovacuum_count FROM pg_stat_user_tables WHERE relname = ANY($1)`, hot)
		if err == nil {
			for rows.Next() {
				var name string
				var d, l, a int64
				rows.Scan(&name, &d, &l, &a) //nolint:errcheck
				s.dead[name], s.live[name], s.autovac[name] = d, l, a
			}
			rows.Close()
		}
		db.QueryRow(ctx, `SELECT pg_total_relation_size('tasks')`).Scan(&s.tasksBytes) //nolint:errcheck
		return s
	}
	body, err := os.ReadFile(repoRoot + "/migrations/0019_autovacuum.sql")
	must(err)
	ok := true
	fmt.Fprintf(&report, "### L21 autovacuum under churn (%d short workflows per phase)\n\n", *n)
	for _, phase := range []string{"defaults", "0019 settings"} {
		for _, t := range hot {
			_, err := db.Exec(ctx, `ALTER TABLE `+t+` RESET (autovacuum_vacuum_scale_factor, autovacuum_vacuum_threshold,
				autovacuum_vacuum_insert_scale_factor, autovacuum_vacuum_insert_threshold, autovacuum_analyze_scale_factor,
				autovacuum_analyze_threshold, autovacuum_vacuum_cost_delay)`)
			must(err)
		}
		if phase != "defaults" {
			_, err := db.Exec(ctx, string(body))
			must(err)
		}
		db.Exec(ctx, `VACUUM tasks, runs, steps, run_events, signals, namespace_open_runs, usage_daily`) //nolint:errcheck
		before := take()
		peak := map[string]int64{}
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-stop:
					return
				case <-time.After(time.Second):
				}
				s := take()
				for k, v := range s.dead {
					peak[k] = max(peak[k], v)
				}
			}
		}()
		q := fmt.Sprintf("load-l21-%d", time.Now().UnixNano())
		ws := startWorkers(q, *workers)
		prefix := q + "-"
		t0 := time.Now()
		startAll(ctx, q, prefix, *n, "ThreeStep", map[string]any{"no_ledger": true})
		pass := waitDone(ctx, prefix, *n, 10*time.Minute)
		took := time.Since(t0)
		stopAll(ws)
		time.Sleep(70 * time.Second) // autovacuum wakes every autovacuum_naptime (60s): give it one full round
		close(stop)
		<-done
		after := take()
		ok = ok && pass
		fmt.Fprintf(&report, "- %s — %s: churn %.1fs (%.0f wf/s); tasks table %d KB → %d KB\n", phase,
			map[bool]string{true: "PASS", false: "FAIL"}[pass], took.Seconds(), float64(*n)/took.Seconds(), before.tasksBytes/1024, after.tasksBytes/1024)
		for _, t := range hot {
			fmt.Fprintf(&report, "  - %-20s dead peak %7d, dead 70s after %7d (live %7d), autovacuum runs %d\n", t, peak[t], after.dead[t], after.live[t], after.autovac[t]-before.autovac[t])
		}
	}
	fmt.Fprintln(&report)
	return ok
}

// L22: tracing overhead. L1 with the servers' SUTRA_TRACING off, then on (spans to
// jaeger, every request sampled: the worst case). Restarts the two servers.
func l22(ctx context.Context) bool {
	ok := true
	fmt.Fprintf(&report, "### L22 tracing overhead (L1 with SUTRA_TRACING off, then on, sampling everything)\n\n")
	compose("--profile", "tracing", "up", "-d", "jaeger")
	for _, mode := range []string{"off", "on"} {
		os.Setenv("E2E_TRACING", mode) //nolint:errcheck
		compose("up", "-d", "--wait", "sutra-1", "sutra-2", "lb")
		time.Sleep(3 * time.Second)
		fmt.Fprintf(&report, "#### tracing %s\n\n", mode)
		ok = l1(ctx) && ok
	}
	os.Unsetenv("E2E_TRACING") //nolint:errcheck
	compose("up", "-d", "--wait", "sutra-1", "sutra-2", "lb")
	return ok
}
