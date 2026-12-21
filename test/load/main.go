// Command load runs load scenarios against the local Docker stack and checks
// that nothing is lost, stuck or wrongly repeated. See docs/testing/README.md.
//
//	make e2e-up                         # stack with e2e settings
//	go run ./test/load -scenario L1     # or L2, L4, L5, all
//
// Workers are separate processes (the e2e test worker), so L4 can kill them.
// Results are read straight from Sutra's tables (runs, steps) after each scenario.
package main

import (
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	sutra "github.com/debrajrout/sutra/sdk"
)

var (
	scenario = flag.String("scenario", "all", "comma list of L1..L22, B1..B4, C, or all (every L except L9)")
	n        = flag.Int("n", 5000, "workflows for L1/L4")
	l1Rate   = flag.Int("l1-rate", 0, "target L1 starts per second across all clients (0 = burst)")
	timers   = flag.Int("timers", 20000, "sleeping workflows for L2")
	workers  = flag.Int("workers", 4, "worker processes")
	url      = flag.String("url", "http://localhost:7233", "sutra URL")
	dbURL    = flag.String("db", "host=localhost port=5433 user=sutra password=sutra dbname=sutra sslmode=disable", "sutra database (read-only checks)")
	out      = flag.String("out", "", "append a markdown report to this file")
	apiKey   = flag.String("key", "sutra_local_dev_admin_key", "API key")
	// Running against a shared cluster (e.g. dev GKE):
	nsFlag    = flag.String("ns", "", "run every scenario in this namespace (default: the key's namespace / per-scenario namespaces)")
	chaosMode = flag.String("chaos", "compose", "compose = kill/restart the local Docker stack; external = an operator injects failures (kubectl, Cloud SQL)")
	useLedger = flag.Bool("ledger", true, "workers write the e2e_ledger table (needs write access to -db)")
	workerArg = flag.String("worker-bin", "", "prebuilt test worker binary (default: go build ./test/e2e/worker)")
	stackName = flag.String("stack", "2 server replicas + nginx + Postgres 17 (Docker on a laptop)", "described in the report")
)

// scenarioNS is the namespace for a scenario that would otherwise make its own.
func scenarioNS(def string) string {
	if *nsFlag != "" {
		return *nsFlag
	}
	return def
}

var (
	client    *sutra.Client
	db        *pgxpool.Pool
	workerBin string
	repoRoot  string
	report    strings.Builder
)

func main() {
	flag.Parse()
	if *l1Rate < 0 || *l1Rate > int(time.Second) {
		fmt.Fprintln(os.Stderr, "-l1-rate must be between 0 and 1000000000")
		os.Exit(2)
	}
	ctx := context.Background()
	var err error
	repoRoot, _ = os.Getwd()
	client, err = sutra.NewClient(sutra.ClientOptions{URL: *url, APIKey: *apiKey, Namespace: scenarioNS("default")})
	must(err)
	db, err = pgxpool.New(ctx, *dbURL)
	must(err)
	if *useLedger {
		must2(db.Exec(ctx, `CREATE TABLE IF NOT EXISTS e2e_ledger (id bigserial primary key, workflow_id text, step text,
			attempt int, worker text, note text, at timestamptz default clock_timestamp())`))
	}
	if *workerArg != "" {
		workerBin = *workerArg
	} else {
		dir, _ := os.MkdirTemp("", "sutra-load")
		workerBin = filepath.Join(dir, "worker")
		b := exec.Command("go", "build", "-o", workerBin, "./test/e2e/worker")
		b.Stdout, b.Stderr = os.Stdout, os.Stderr
		must(b.Run())
	}

	fmt.Fprintf(&report, "\n## Load run %s\n\nworkers=%d processes, stack: %s\n\n",
		time.Now().Format("2006-01-02 15:04"), *workers, *stackName)
	ok := true
	want := map[string]bool{}
	for _, name := range strings.Split(*scenario, ",") {
		want[strings.TrimSpace(name)] = true
	}
	run := func(name string, fn func(context.Context) bool) {
		// "all" is L1–L8. The long capacity scenarios (C, L9) run only when named.
		if (want["all"] && strings.HasPrefix(name, "L") && name != "L9" && name != "L22") || want[name] {
			fmt.Printf("\n=== %s ===\n", name)
			if !fn(ctx) {
				ok = false
			}
		}
	}
	run("L1", l1)
	run("L2", l2)
	run("L3", l3)
	run("L4", l4)
	run("L5", l5)
	run("L6", l6)
	run("L7", l7)
	run("L8", l8)
	run("L10", l10)
	run("L11", l11)
	run("L12", l12)
	run("L13", l13)
	run("L14", l14)
	run("L15", l15) // namespace limits (limits.go)
	run("L16", l16)
	run("L17", l17)
	run("L18", l18) // payload reference fan-out (payload_fanout.go)
	run("L19", l19) // big fan-out with staged payloads (scale.go)
	run("L20", l20) // sticky workers: replay cost (scale.go)
	run("L21", l21) // autovacuum under churn (scale.go)
	run("L22", l22) // tracing overhead (scale.go)
	run("B1", b1)
	run("B2", b2)
	run("B3", b3)
	run("B4", b4) // search + bulk operations (search_bulk.go)
	run("C", capacity)
	run("L9", openRunsScenario)

	fmt.Print(report.String())
	if *out != "" {
		f, err := os.OpenFile(*out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		must(err)
		f.WriteString(report.String()) //nolint:errcheck
		f.Close()
	}
	if !ok {
		fmt.Println("LOAD TEST FAILED")
		os.Exit(1)
	}
	fmt.Println("LOAD TEST PASSED")
}

// L1: many short workflows (3 activities each).
func l1(ctx context.Context) bool {
	q := fmt.Sprintf("load-l1-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	prefix := q + "-"
	var ticks <-chan time.Time
	if *l1Rate > 0 {
		// One clock for the whole producer pool. If all clients are busy,
		// the ticker drops ticks instead of building a catch-up burst.
		clock := time.NewTicker(time.Second / time.Duration(*l1Rate))
		defer clock.Stop()
		ticks = clock.C
	}
	t0 := time.Now()
	startOnTick(ctx, q, prefix, *n, "ThreeStep", map[string]any{"no_ledger": true}, ticks)
	startDur := time.Since(t0)
	pass := waitDone(ctx, prefix, *n, 10*time.Minute)
	return summarize("L1 many short workflows", prefix, *n, t0, startDur, pass, 7)
}

// L2: many sleeping workflows that all wake at the same moment.
func l2(ctx context.Context) bool {
	q := fmt.Sprintf("load-l2-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	prefix := q + "-"
	wakeAt := time.Now().Add(time.Duration(*timers/400+20) * time.Second) // time to start them all first
	t0 := time.Now()
	var i atomic.Int64
	parallel(64, *timers, func(k int) {
		ms := int(time.Until(wakeAt).Milliseconds())
		_, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, k), Queue: q}, "SleepWF",
			map[string]any{"sleep_ms": ms, "no_ledger": true})
		if err != nil {
			fmt.Println("start:", err)
		}
		if c := i.Add(1); c%5000 == 0 {
			fmt.Printf("  started %d\n", c)
		}
	})
	fmt.Printf("  all %d started in %v; waking at %s\n", *timers, time.Since(t0).Round(time.Second), wakeAt.Format("15:04:05"))
	pass := waitDone(ctx, prefix, *timers, 10*time.Minute)
	var p50, p99, maxLag float64
	must(db.QueryRow(ctx, `SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY lag), percentile_cont(0.99) WITHIN GROUP (ORDER BY lag), max(lag)
		FROM (SELECT extract(epoch FROM s.closed_at - s.fire_at) AS lag FROM steps s JOIN runs r USING (run_id)
		WHERE r.workflow_id LIKE $1 AND s.kind = 'timer') x`, prefix+"%").Scan(&p50, &p99, &maxLag))
	fmt.Fprintf(&report, "### L2 %d timers waking together\n\n- timer lag (fired after due): p50 %.2fs, p99 %.2fs, max %.2fs\n", *timers, p50, p99, maxLag)
	ok := summarize("L2 (then one activity each)", prefix, *timers, t0, 0, pass, 0) && p99 < 30
	if p99 >= 30 {
		fmt.Fprintf(&report, "- FAIL: p99 timer lag over 30s\n")
	}
	return ok
}

// L3: many long activities heartbeating at the same time. No lease may expire by mistake.
func l3(ctx context.Context) bool {
	const count = 600
	q := fmt.Sprintf("load-l3-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	prefix := q + "-"
	t0 := time.Now()
	startAll(ctx, q, prefix, count, "LongWF", map[string]any{"seconds": 20, "hb_timeout_ms": 3000})
	pass := waitDone(ctx, prefix, count, 5*time.Minute)
	var expired int
	must(db.QueryRow(ctx, `SELECT count(*) FROM steps s JOIN runs r USING (run_id) WHERE r.workflow_id LIKE $1 AND s.attempt > 1`, prefix+"%").Scan(&expired))
	fmt.Fprintf(&report, "### L3 %d long activities (20s each, heartbeat timeout 3s, all at once)\n\n- false lease expiries (attempt > 1): **%d**\n", count, expired)
	ok := summarize("L3 result", prefix, count, t0, 0, pass, 0) && expired == 0
	return ok
}

// L6: a concurrency group under load: 1,500 runs, limit 40. RUNNING must never exceed 40.
func l6(ctx context.Context) bool {
	const count, limit = 1500, 40
	q := fmt.Sprintf("load-l6-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	prefix := q + "-"
	must(client.SetConcurrencyLimit(ctx, q, limit))
	t0 := time.Now()
	var maxRunning atomic.Int64
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
			var n int64
			if db.QueryRow(ctx, `SELECT count(*) FROM runs WHERE concurrency_key = $1 AND status = 'RUNNING'`, q).Scan(&n) == nil && n > maxRunning.Load() {
				maxRunning.Store(n)
			}
		}
	}()
	parallel(64, count, func(k int) {
		_, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, k), Queue: q, ConcurrencyKey: q},
			"ThreeStep", map[string]any{"no_ledger": true, "sleep_ms": 50})
		if err != nil {
			fmt.Println("start:", err)
		}
	})
	pass := waitDone(ctx, prefix, count, 10*time.Minute)
	close(stop)
	fmt.Fprintf(&report, "### L6 concurrency group (%d runs, limit %d)\n\n- most RUNNING at once (sampled every 100ms): **%d**\n", count, limit, maxRunning.Load())
	return summarize("L6 result", prefix, count, t0, 0, pass, 7) && maxRunning.Load() <= limit
}

// L4: L1 while killing workers and server replicas.
func l4(ctx context.Context) bool {
	q := fmt.Sprintf("load-l4-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	prefix := q + "-"
	t0 := time.Now()
	stopChaos := make(chan struct{})
	var chaosLog []string
	var chaosWG sync.WaitGroup
	chaosWG.Add(1)
	go func() { // chaos monkey
		defer chaosWG.Done()
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		for i := 0; ; i++ {
			select {
			case <-stopChaos:
				return
			case <-tick.C:
			}
			if i%2 == 0 {
				k := rand.IntN(len(ws))
				ws[k].cmd.Process.Signal(syscall.SIGKILL) //nolint:errcheck
				<-ws[k].done
				ws[k] = startWorker(q, fmt.Sprintf("w%d-r%d", k, i))
				chaosLog = append(chaosLog, fmt.Sprintf("%.0fs kill -9 worker %d", time.Since(t0).Seconds(), k))
			} else {
				svc := []string{"sutra-1", "sutra-2"}[(i/2)%2]
				compose("kill", svc)
				time.Sleep(3 * time.Second)
				compose("start", svc)
				chaosLog = append(chaosLog, fmt.Sprintf("%.0fs kill server %s (3s down)", time.Since(t0).Seconds(), svc))
			}
		}
	}()
	startAll(ctx, q, prefix, *n, "ThreeStep", map[string]any{"no_ledger": true, "sleep_ms": 200})
	startDur := time.Since(t0)
	pass := waitDone(ctx, prefix, *n, 15*time.Minute)
	close(stopChaos)
	chaosWG.Wait()
	stopAll(ws)
	ok := summarize("L4 short workflows under chaos", prefix, *n, t0, startDur, pass, 7)
	fmt.Fprintf(&report, "- chaos: %s\n", strings.Join(chaosLog, "; "))
	return ok
}

// L5: signal storm — 200 workflows x 25 signals each, sent concurrently across workflows.
func l5(ctx context.Context) bool {
	const wfs, per = 200, 25
	q := fmt.Sprintf("load-l5-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	prefix := q + "-"
	t0 := time.Now()
	runs := make([]*sutra.WorkflowRun, wfs)
	parallel(32, wfs, func(k int) {
		r, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, k), Queue: q}, "SignalWF", map[string]int{"count": per})
		must(err)
		runs[k] = r
	})
	parallel(64, wfs, func(k int) {
		for i := 1; i <= per; i++ {
			if err := client.SignalWorkflow(ctx, runs[k].ID, "item", i); err != nil {
				fmt.Println("signal:", err)
			}
		}
	})
	bad := atomic.Int64{}
	parallel(64, wfs, func(k int) {
		c, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		var got []int
		if err := runs[k].Get(c, &got); err != nil || len(got) != per {
			bad.Add(1)
			return
		}
		for i, v := range got {
			if v != i+1 {
				bad.Add(1)
				return
			}
		}
	})
	took := time.Since(t0)
	fmt.Fprintf(&report, "### L5 signal storm (%d workflows x %d signals = %d)\n\n- took %v, %.0f signals/s end to end\n- workflows with lost, repeated or out-of-order signals: **%d**\n\n",
		wfs, per, wfs*per, took.Round(time.Millisecond), float64(wfs*per)/took.Seconds(), bad.Load())
	return bad.Load() == 0
}

// L7: rolling deploy under load, the way Kubernetes replaces pods: each server replica
// gets SIGTERM (graceful drain), stays down, comes back, then the next one. Two rounds.
// Runs keep being started the whole time. Nothing may be lost, stuck or duplicated,
// and a graceful stop should cause (almost) no activity re-runs.
func l7(ctx context.Context) bool {
	q := fmt.Sprintf("load-l7-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	prefix := q + "-"
	t0 := time.Now()
	var startWG sync.WaitGroup
	startWG.Add(1)
	go func() { // start slowly so starts overlap every restart
		defer startWG.Done()
		var k atomic.Int64
		parallel(8, *n, func(int) {
			i := k.Add(1) - 1
			if _, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, i), Queue: q}, "ThreeStep",
				map[string]any{"no_ledger": true, "sleep_ms": 300}); err != nil && !sutra.IsAlreadyStarted(err) {
				fmt.Println("start:", err)
			}
			time.Sleep(4 * time.Millisecond)
		})
	}()
	var log []string
	for round := 1; round <= 2; round++ {
		for _, svc := range []string{"sutra-1", "sutra-2"} {
			time.Sleep(4 * time.Second)
			compose("stop", "-t", "10", svc) // SIGTERM, then up to 10s to drain
			log = append(log, fmt.Sprintf("%.0fs graceful stop %s", time.Since(t0).Seconds(), svc))
			time.Sleep(2 * time.Second)
			compose("up", "-d", "--wait", svc)
			log = append(log, fmt.Sprintf("%.0fs %s ready", time.Since(t0).Seconds(), svc))
		}
	}
	startWG.Wait()
	startDur := time.Since(t0)
	pass := waitDone(ctx, prefix, *n, 15*time.Minute)
	ok := summarize("L7 rolling deploy under load (2 rounds, graceful SIGTERM)", prefix, *n, t0, startDur, pass, 7)
	ok = noDoubleCompletes(ctx, prefix) && ok
	fmt.Fprintf(&report, "- restarts: %s\n\n", strings.Join(log, "; "))
	return ok
}

// L8: Postgres restarts under load (like a Cloud SQL failover: the database is gone
// for a few seconds, every connection drops). Starts continue through it.
func l8(ctx context.Context) bool {
	q := fmt.Sprintf("load-l8-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	prefix := q + "-"
	count := *n / 2
	t0 := time.Now()
	var startWG sync.WaitGroup
	startWG.Add(1)
	go func() {
		defer startWG.Done()
		var k atomic.Int64
		parallel(8, count, func(int) {
			i := k.Add(1) - 1
			if _, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, i), Queue: q}, "ThreeStep",
				map[string]any{"no_ledger": true, "sleep_ms": 200}); err != nil && !sutra.IsAlreadyStarted(err) {
				fmt.Println("start:", err)
			}
			time.Sleep(5 * time.Millisecond)
		})
	}()
	var log []string
	for i := 0; i < 2; i++ {
		time.Sleep(6 * time.Second)
		db.Reset() // our own check connections would break too
		compose("restart", "-t", "0", "postgres")
		log = append(log, fmt.Sprintf("%.0fs postgres restarted", time.Since(t0).Seconds()))
	}
	startWG.Wait()
	startDur := time.Since(t0)
	pass := waitDone(ctx, prefix, count, 15*time.Minute)
	ok := summarize("L8 Postgres restarts under load (2 restarts)", prefix, count, t0, startDur, pass, 7)
	ok = noDoubleCompletes(ctx, prefix) && ok
	fmt.Fprintf(&report, "- restarts: %s\n\n", strings.Join(log, "; "))
	return ok
}

// noDoubleCompletes checks that no workflow ID ended up with two runs (a start that was
// retried after a dropped connection must not create a second run).
func noDoubleCompletes(ctx context.Context, prefix string) bool {
	var dupRuns int
	must(db.QueryRow(ctx, `SELECT count(*) FROM (SELECT workflow_id FROM runs WHERE workflow_id LIKE $1
		GROUP BY workflow_id HAVING count(*) > 1) x`, prefix+"%").Scan(&dupRuns))
	fmt.Fprintf(&report, "- duplicate runs per workflow ID: **%d**\n", dupRuns)
	return dupRuns == 0
}

// ---- helpers ----

func startAll(ctx context.Context, q, prefix string, count int, wfType string, input any) {
	startOnTick(ctx, q, prefix, count, wfType, input, nil)
}

func startOnTick(ctx context.Context, q, prefix string, count int, wfType string, input any, ticks <-chan time.Time) {
	var started atomic.Int64
	parallel(64, count, func(k int) {
		if ticks != nil {
			select {
			case <-ctx.Done():
				return
			case <-ticks:
			}
		}
		if _, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, k), Queue: q}, wfType, input); err != nil {
			fmt.Println("start:", err)
		}
		if c := started.Add(1); c%1000 == 0 {
			fmt.Printf("  started %d\n", c)
		}
	})
}

// waitDone waits until all runs with the prefix are closed or timeout.
func waitDone(ctx context.Context, prefix string, want int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		var closed int
		// Errors are expected while L8 restarts Postgres: just try again.
		if err := db.QueryRow(ctx, `SELECT count(*) FROM runs WHERE workflow_id LIKE $1 AND status <> 'RUNNING'`, prefix+"%").Scan(&closed); err != nil {
			fmt.Println("  (db not reachable, retrying):", err)
			time.Sleep(2 * time.Second)
			continue
		}
		fmt.Printf("  closed %d/%d\n", closed, want)
		if closed >= want {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(2 * time.Second)
	}
}

// summarize checks the runs and writes the report section. tasksPerRun is used to estimate task throughput.
func summarize(title, prefix string, want int, t0 time.Time, startDur time.Duration, finished bool, tasksPerRun int) bool {
	ctx := context.Background()
	var total, completed, other, stuck int
	var p50, p95, p99, span float64
	must(db.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status = 'COMPLETED'),
			count(*) FILTER (WHERE status NOT IN ('COMPLETED','RUNNING')), count(*) FILTER (WHERE status = 'RUNNING'),
			coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM closed_at - created_at)), 0),
			coalesce(percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM closed_at - created_at)), 0),
			coalesce(percentile_cont(0.99) WITHIN GROUP (ORDER BY extract(epoch FROM closed_at - created_at)), 0),
			coalesce(extract(epoch FROM max(closed_at) - min(created_at)), 0)
		FROM runs WHERE workflow_id LIKE $1`, prefix+"%").Scan(&total, &completed, &other, &stuck, &p50, &p95, &p99, &span))
	var retried, attempts int
	must(db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE s.attempt > 1), coalesce(sum(s.attempt), 0) FROM steps s JOIN runs r USING (run_id)
		WHERE r.workflow_id LIKE $1 AND s.kind = 'activity'`, prefix+"%").Scan(&retried, &attempts))
	lost := want - total
	ok := finished && lost == 0 && stuck == 0 && other == 0 && completed == want
	status := "PASS"
	if !ok {
		status = "FAIL"
	}
	fmt.Fprintf(&report, "### %s — %s\n\n", title, status)
	fmt.Fprintf(&report, "- runs: %d started, %d completed, %d failed, **%d stuck**, **%d lost**\n", total, completed, other, stuck, lost)
	if startDur > 0 {
		fmt.Fprintf(&report, "- start rate: %.0f/s\n", float64(want)/startDur.Seconds())
	}
	if span > 0 {
		fmt.Fprintf(&report, "- throughput: %.0f workflows/s", float64(completed)/span)
		if tasksPerRun > 0 {
			fmt.Fprintf(&report, " (~%.0f tasks/s)", float64(completed*tasksPerRun)/span)
		}
		fmt.Fprintf(&report, " over %.0fs\n", span)
	}
	fmt.Fprintf(&report, "- latency start→done: p50 %.2fs, p95 %.2fs, p99 %.2fs\n", p50, p95, p99)
	fmt.Fprintf(&report, "- activity steps re-run (attempt > 1): %d of %d attempts\n", retried, attempts)
	hok := historyConsistent(ctx, prefix)
	fmt.Fprintln(&report)
	_ = t0
	return ok && hok
}

// historyConsistent checks the event history against the state tables for every run
// with the prefix: one WorkflowStarted per run, one close event per closed run (none
// for open runs), and per activity step one ActivityScheduled and exactly one terminal
// event if (and only if) the step is closed. Events are written in the same
// transaction as the state, so any mismatch is a bug, even after chaos.
func historyConsistent(ctx context.Context, prefix string) bool {
	var runs, badStart, badClose, badSteps, events int
	err := db.QueryRow(ctx, `WITH r AS (SELECT run_id, status FROM runs WHERE workflow_id LIKE $1),
		ev AS (SELECT r.run_id, r.status,
				count(e.id) FILTER (WHERE e.type = 'WorkflowStarted') AS starts,
				count(e.id) FILTER (WHERE e.type IN ('WorkflowCompleted','WorkflowFailed','WorkflowCanceled','WorkflowTerminated','WorkflowContinuedAsNew','WorkflowTimedOut')) AS closes,
				count(e.id) AS n
			FROM r LEFT JOIN run_events e USING (run_id) GROUP BY r.run_id, r.status)
		SELECT count(*), count(*) FILTER (WHERE starts <> 1),
			count(*) FILTER (WHERE (status IN ('RUNNING','QUEUED') AND closes <> 0) OR (status NOT IN ('RUNNING','QUEUED') AND closes <> 1)),
			coalesce(sum(n), 0)
		FROM ev`, prefix+"%").Scan(&runs, &badStart, &badClose, &events)
	if err != nil {
		fmt.Fprintf(&report, "- history check failed to run: %v\n", err)
		return false
	}
	err = db.QueryRow(ctx, `WITH s AS (SELECT s.run_id, s.seq, s.status FROM steps s JOIN runs r USING (run_id)
			WHERE r.workflow_id LIKE $1 AND s.kind = 'activity'),
		c AS (SELECT s.run_id, s.seq, s.status,
				count(e.id) FILTER (WHERE e.type = 'ActivityScheduled') AS sched,
				count(e.id) FILTER (WHERE e.type IN ('ActivityCompleted','ActivityFailed','ActivityTimedOut','ActivityCanceled')) AS term
			FROM s LEFT JOIN run_events e ON e.run_id = s.run_id AND e.seq = s.seq GROUP BY s.run_id, s.seq, s.status)
		SELECT count(*) FILTER (WHERE sched <> 1 OR term <> CASE WHEN status IN ('COMPLETED','FAILED','CANCELED') THEN 1 ELSE 0 END) FROM c`,
		prefix+"%").Scan(&badSteps)
	if err != nil {
		fmt.Fprintf(&report, "- history check failed to run: %v\n", err)
		return false
	}
	ok := badStart == 0 && badClose == 0 && badSteps == 0
	per := 0.0
	if runs > 0 {
		per = float64(events) / float64(runs)
	}
	fmt.Fprintf(&report, "- event history: %d events (%.1f per run); runs with wrong start events **%d**, wrong close events **%d**; activity steps with wrong events **%d**\n",
		events, per, badStart, badClose, badSteps)
	return ok
}

type proc struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func startWorkers(q string, count int) []*proc {
	ws := make([]*proc, count)
	for i := range ws {
		ws[i] = startWorker(q, fmt.Sprintf("w%d", i))
	}
	return ws
}

func startWorker(q, name string, extraEnv ...string) *proc {
	cmd := exec.Command(workerBin)
	ledgerDB := *dbURL
	if !*useLedger {
		ledgerDB = "off"
	}
	cmd.Env = append(os.Environ(), "SUTRA_URL="+*url, "LEDGER_DB="+ledgerDB, "QUEUE="+q, "WORKER_NAME="+name,
		"SUTRA_API_KEY="+*apiKey, "SUTRA_NAMESPACE="+scenarioNS("default"))
	cmd.Env = append(cmd.Env, extraEnv...)
	cmd.Stderr = os.Stderr
	must(cmd.Start())
	p := &proc{cmd: cmd, done: make(chan struct{})}
	go func() { cmd.Wait(); close(p.done) }() //nolint:errcheck
	time.Sleep(300 * time.Millisecond)
	return p
}

func stopAll(ws []*proc) {
	for _, w := range ws {
		w.cmd.Process.Signal(syscall.SIGTERM) //nolint:errcheck
	}
	for _, w := range ws {
		<-w.done
	}
}

func compose(args ...string) {
	if *chaosMode != "compose" {
		// The operator injects failures on this stack; mark the moment in the log.
		fmt.Printf("CHAOS-POINT %s %v (external: not run by the load tool)\n", time.Now().UTC().Format(time.RFC3339), args)
		return
	}
	base := []string{"compose", "-f", "deploy/compose/docker-compose.yml", "-f", "deploy/compose/docker-compose.e2e.yml"}
	if os.Getenv("COMPOSE_FILE") != "" { // capacity runs add pod-size limits (test/capacity/run.sh)
		base = []string{"compose"}
	}
	cmd := exec.Command("docker", append(base, args...)...)
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Printf("docker %v: %v %s\n", args, err, out)
	}
}

func parallel(workers, count int, fn func(int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				k := int(next.Add(1)) - 1
				if k >= count {
					return
				}
				fn(k)
			}
		}()
	}
	wg.Wait()
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func must2[T any](_ T, err error) { must(err) }
