package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// Per-namespace limits under load (docs/concepts/namespace-limits.md):
//   L15 a 10x start flood in one namespace, with and without a limit, measured from a
//       second, normal namespace (p50/p99 start and end-to-end latency).
//   L16 what the limit check costs on the start path (latency, throughput, hot-row updates).
//   L17 no open-run counter drift after a long mixed run with servers killed mid-way.

func nsClient(ns string, retryFor time.Duration) *sutra.Client {
	c, err := sutra.NewClient(sutra.ClientOptions{URL: *url, APIKey: *apiKey, Namespace: ns, RetryFor: retryFor})
	must(err)
	return c
}

func pct(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[min(len(s)-1, int(float64(len(s))*p))]
}

// paced calls fn about rate times per second for dur, from up to conc goroutines.
func paced(rate float64, dur time.Duration, conc int, fn func(i int)) {
	jobs := make(chan int, conc*4)
	var wg sync.WaitGroup
	for range conc {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				fn(i)
			}
		}()
	}
	t0 := time.Now()
	for i := 0; ; i++ {
		at := t0.Add(time.Duration(float64(i) / rate * float64(time.Second)))
		if at.Sub(t0) >= dur {
			break
		}
		time.Sleep(time.Until(at))
		jobs <- i
	}
	close(jobs)
	wg.Wait()
}

// openRuns reads the trigger-kept open-run count of ns.
func nsOpenRuns(ctx context.Context, ns string) int64 {
	var n int64
	must(db.QueryRow(ctx, `SELECT coalesce(sum(n), 0)::bigint FROM namespace_open_runs WHERE ns = $1`, ns).Scan(&n))
	return n
}

func drain(ctx context.Context, timeout time.Duration, nss ...string) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		left := int64(0)
		for _, ns := range nss {
			left += nsOpenRuns(ctx, ns)
		}
		if left == 0 {
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}

type latencies struct {
	mu         sync.Mutex
	start, e2e []time.Duration
	errs       int
}

func (l *latencies) add(start, e2e time.Duration, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err != nil {
		l.errs++
		return
	}
	l.start = append(l.start, start)
	l.e2e = append(l.e2e, e2e)
}

func (l *latencies) String() string {
	return fmt.Sprintf("start p50 %s p99 %s; end-to-end p50 %s p99 %s; runs %d, errors %d",
		pct(l.start, .5).Round(100*time.Microsecond), pct(l.start, .99).Round(100*time.Microsecond),
		pct(l.e2e, .5).Round(time.Millisecond), pct(l.e2e, .99).Round(time.Millisecond), len(l.e2e), l.errs)
}

// L15: noisy neighbour. Namespace B starts 30 short workflows per second the whole
// time. Namespace A floods at 10x that (300/s) — first with no limit, then limited to
// 30/s. B's latency must stay close to its quiet baseline when A is limited.
func l15(ctx context.Context) bool {
	stamp := time.Now().Unix()
	nsA, nsB := fmt.Sprintf("load-l15-a-%d", stamp), fmt.Sprintf("load-l15-b-%d", stamp)
	q := fmt.Sprintf("load-l15-%d", stamp)
	cA, cB := nsClient(nsA, time.Millisecond), nsClient(nsB, time.Minute)
	var ws []*proc
	for i := 0; i < 2; i++ {
		ws = append(ws, startWorker(q, fmt.Sprintf("a%d", i), "SUTRA_NAMESPACE="+nsA))
		ws = append(ws, startWorker(q, fmt.Sprintf("b%d", i), "SUTRA_NAMESPACE="+nsB))
	}
	defer stopAll(ws)
	const bRate, aRate, phase = 30.0, 300.0, 20 * time.Second
	in := map[string]any{"no_ledger": true}

	runPhase := func(name string, flood bool) (*latencies, int64, int64) {
		lat := &latencies{}
		var accepted, refused atomic.Int64
		var wg sync.WaitGroup
		if flood {
			wg.Add(1)
			go func() {
				defer wg.Done()
				paced(aRate, phase, 64, func(i int) {
					_, err := cA.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s-%d", name, i), Queue: q}, "ThreeStep", in)
					if err == nil {
						accepted.Add(1)
					} else if sutra.IsNamespaceLimited(err) {
						refused.Add(1)
					} else {
						fmt.Println("flood start:", err)
					}
				})
			}()
		}
		paced(bRate, phase, 64, func(i int) {
			t0 := time.Now()
			r, err := cB.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s-%d", name, i), Queue: q}, "ThreeStep", in)
			startDur := time.Since(t0)
			if err == nil {
				c, cancel := context.WithTimeout(ctx, 2*time.Minute)
				var out []string
				err = r.Get(c, &out)
				cancel()
			}
			lat.add(startDur, time.Since(t0), err)
		})
		wg.Wait()
		return lat, accepted.Load(), refused.Load()
	}

	base, _, _ := runPhase("quiet", false)
	fmt.Println("L15 quiet:", base)
	free, freeAcc, _ := runPhase("flood-free", true)
	fmt.Println("L15 unlimited flood:", free, "A accepted", freeAcc)
	drained1 := drain(ctx, 5*time.Minute, nsA, nsB)
	rate, burst := 30.0, 30
	_, err := cA.SetNamespaceLimits(ctx, api.NamespaceLimits{MaxStartRate: &rate, StartBurst: &burst})
	must(err)
	time.Sleep(3 * time.Second) // both replicas see the limit (cache TTL)
	lim, limAcc, limRef := runPhase("flood-limited", true)
	fmt.Println("L15 limited flood:", lim, "A accepted", limAcc, "refused", limRef)
	drained2 := drain(ctx, 5*time.Minute, nsA, nsB)

	maxA := int64(float64(burst) + rate*phase.Seconds() + 4)
	p99ok := pct(lim.e2e, .99) <= max(2*pct(base.e2e, .99), pct(base.e2e, .99)+250*time.Millisecond)
	ok := base.errs == 0 && free.errs == 0 && lim.errs == 0 && limAcc <= maxA && limRef > 0 && p99ok && drained1 && drained2
	fmt.Fprintf(&report, "### L15 noisy neighbour: B at %.0f starts/s, A floods at %.0f/s (10x) — %s\n\n", bRate, aRate, map[bool]string{true: "PASS", false: "FAIL"}[ok])
	fmt.Fprintf(&report, "| phase (%s each) | B (normal namespace) | A accepted | A refused (429) |\n|---|---|---|---|\n", phase)
	fmt.Fprintf(&report, "| quiet (B only) | %s | - | - |\n", base)
	fmt.Fprintf(&report, "| A floods, no limit | %s | %d | 0 |\n", free, freeAcc)
	fmt.Fprintf(&report, "| A floods, limited to %.0f/s | %s | %d (max %d) | %d |\n\n", rate, lim, limAcc, maxA, limRef)
	fmt.Fprintf(&report, "- pass rule: B has no errors, A accepted at most burst + rate x time, B's end-to-end p99 with A limited at most max(2x quiet p99, quiet p99 + 250ms): %v\n\n", p99ok)
	return ok
}

// tableUpdates returns the update count of a table (pg_stat_user_tables).
func tableUpdates(ctx context.Context, table string) int64 {
	var n int64
	db.QueryRow(ctx, `SELECT n_tup_upd + n_tup_ins FROM pg_stat_user_tables WHERE relname = $1`, table).Scan(&n) //nolint:errcheck
	return n
}

// L16: the cost of the limit check on the start path. The same starts in a namespace
// with no limits and in one with every limit set (high enough that nothing is refused).
func l16(ctx context.Context) bool {
	stamp := time.Now().Unix()
	nsFree, nsLim := fmt.Sprintf("load-l16-free-%d", stamp), fmt.Sprintf("load-l16-lim-%d", stamp)
	cFree, cLim := nsClient(nsFree, time.Minute), nsClient(nsLim, time.Minute)
	rate, burst, open, bytes := 1e6, 1_000_000, int64(1e9), int64(1<<60)
	_, err := cLim.SetNamespaceLimits(ctx, api.NamespaceLimits{MaxStartRate: &rate, StartBurst: &burst, MaxOpenRuns: &open, MaxStorageBytes: &bytes})
	must(err)
	time.Sleep(3 * time.Second)
	in := map[string]int{"sleep_ms": 3600000}
	type result struct {
		seq             []time.Duration
		conc            []time.Duration
		perSec          float64
		errs            int64
		bucketUpd       int64
		counterUpd      int64
		lockWaitSamples int64
	}
	measure := func(c *sutra.Client, tag string) result {
		var r result
		for i := 0; i < 500; i++ { // sequential: pure latency
			t0 := time.Now()
			if _, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s-s%d", tag, i), Queue: "nobody"}, "SleepWF", in); err != nil {
				r.errs++
			}
			r.seq = append(r.seq, time.Since(t0))
		}
		b0, c0 := tableUpdates(ctx, "namespace_start_buckets"), tableUpdates(ctx, "namespace_open_runs")
		stop := make(chan struct{})
		var waits atomic.Int64
		go func() { // sample lock waits on the limit tables while the burst runs
			for {
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
				var n int64
				db.QueryRow(ctx, `SELECT count(*) FROM pg_locks l JOIN pg_class c ON c.oid = l.relation
					WHERE NOT l.granted AND c.relname IN ('namespace_start_buckets', 'namespace_open_runs')`).Scan(&n) //nolint:errcheck
				var tx int64
				db.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND wait_event = 'transactionid'`).Scan(&tx) //nolint:errcheck
				waits.Add(n + tx)
			}
		}()
		var mu sync.Mutex
		const total = 5000
		t0 := time.Now()
		parallel(64, total, func(i int) {
			s := time.Now()
			_, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s-c%d", tag, i), Queue: "nobody"}, "SleepWF", in)
			d := time.Since(s)
			mu.Lock()
			if err != nil {
				r.errs++
			}
			r.conc = append(r.conc, d)
			mu.Unlock()
		})
		r.perSec = total / time.Since(t0).Seconds()
		close(stop)
		r.bucketUpd = tableUpdates(ctx, "namespace_start_buckets") - b0
		r.counterUpd = tableUpdates(ctx, "namespace_open_runs") - c0
		r.lockWaitSamples = waits.Load()
		return r
	}
	free := measure(cFree, nsFree)
	lim := measure(cLim, nsLim)
	free2 := measure(cFree, nsFree+"-2") // a second no-limit round shows the run-to-run noise
	// Clean up: these runs never finish on their own.
	for _, c := range []*sutra.Client{cFree, cLim} {
		res, err := c.StartBulkOperation(ctx, api.CreateBulkOperationRequest{Action: "terminate",
			Filter: &api.RunFilter{Statuses: []string{api.StatusRunning}}, Reason: "load cleanup", RequestID: "l16-cleanup", MaxRuns: 100000,
			ExpectedCount: func() *int { n := int(nsOpenRuns(ctx, c.Namespace())); return &n }()})
		if err != nil {
			fmt.Println("cleanup:", err)
			continue
		}
		_ = res
	}
	drained := drain(ctx, 5*time.Minute, nsFree, nsLim)
	row := func(name string, r result) string {
		return fmt.Sprintf("| %s | %s / %s | %s / %s | %.0f | %d | %d | %d | %d |", name,
			pct(r.seq, .5).Round(10*time.Microsecond), pct(r.seq, .99).Round(10*time.Microsecond),
			pct(r.conc, .5).Round(10*time.Microsecond), pct(r.conc, .99).Round(10*time.Microsecond),
			r.perSec, r.bucketUpd, r.counterUpd, r.lockWaitSamples, r.errs)
	}
	ok := free.errs == 0 && lim.errs == 0 && free2.errs == 0 && drained
	fmt.Fprintf(&report, "### L16 cost of the limit check on the start path — %s\n\n", map[bool]string{true: "PASS", false: "FAIL"}[ok])
	fmt.Fprintf(&report, "500 sequential starts, then 5000 starts from 64 callers, per namespace. \"limited\" has every limit set (rate 1M/s, open runs 1e9, storage 2^60) so nothing is refused but every check runs.\n\n")
	fmt.Fprintf(&report, "| namespace | sequential p50 / p99 | 64 callers p50 / p99 | starts/s | bucket row writes | counter row writes | lock-wait samples | errors |\n|---|---|---|---|---|---|---|---|\n")
	fmt.Fprintln(&report, row("no limits", free))
	fmt.Fprintln(&report, row("all limits", lim))
	fmt.Fprintln(&report, row("no limits (again)", free2))
	fmt.Fprintf(&report, "\n- bucket row writes = inserts + updates of namespace_start_buckets during the 5000-start burst (one per batch of tokens per replica, not one per start)\n")
	fmt.Fprintf(&report, "- counter row writes = inserts + updates of namespace_open_runs (one per start, spread over 16 shard rows; the no-limit namespace pays it too: the counter is always kept)\n\n")
	return ok
}

// L17: no drift. Three namespaces (rate-limited, open-run capped, unlimited) get a mixed
// load for 60s — starts (some refused), completions, continue-as-new, children,
// signal-with-start, terminate, a bulk terminate — while sutra-1 and then sutra-2 are
// killed. Afterwards the open-run counter must equal the runs table everywhere.
func l17(ctx context.Context) bool {
	stamp := time.Now().Unix()
	q := fmt.Sprintf("load-l17-%d", stamp)
	nss := []string{fmt.Sprintf("load-l17-rate-%d", stamp), fmt.Sprintf("load-l17-cap-%d", stamp), fmt.Sprintf("load-l17-free-%d", stamp)}
	clients := make([]*sutra.Client, len(nss))
	var ws []*proc
	for i, ns := range nss {
		clients[i] = nsClient(ns, 2*time.Minute)
		ws = append(ws, startWorker(q, fmt.Sprintf("w%d", i), "SUTRA_NAMESPACE="+ns))
	}
	defer func() { stopAll(ws) }()
	rate, capN := 40.0, int64(300)
	_, err := clients[0].SetNamespaceLimits(ctx, api.NamespaceLimits{MaxStartRate: &rate})
	must(err)
	_, err = clients[1].SetNamespaceLimits(ctx, api.NamespaceLimits{MaxOpenRuns: &capN})
	must(err)
	time.Sleep(3 * time.Second)
	var ops [7]atomic.Int64
	var limited, errs atomic.Int64
	note := func(op int, err error) {
		switch {
		case err == nil:
			ops[op].Add(1)
		case sutra.IsNamespaceLimited(err):
			limited.Add(1)
		case sutra.IsAlreadyStarted(err), sutra.IsNotFound(err):
		default:
			errs.Add(1)
			if errs.Load() < 20 {
				fmt.Println("L17 op", op, err)
			}
		}
	}
	// Refused starts give up fast (they are expected); everything else retries through kills.
	noWait := make([]*sutra.Client, len(nss))
	for i, ns := range nss {
		noWait[i] = nsClient(ns, 500*time.Millisecond)
	}
	const dur = 60 * time.Second
	t0 := time.Now()
	stopChaos := make(chan struct{})
	var chaosLog []string
	var chaosWG sync.WaitGroup
	chaosWG.Add(1)
	go func() {
		defer chaosWG.Done()
		for i, svc := range []string{"sutra-1", "sutra-2"} {
			select {
			case <-stopChaos:
				return
			case <-time.After(time.Until(t0.Add(time.Duration(i+1) * 20 * time.Second))):
			}
			compose("kill", svc)
			time.Sleep(3 * time.Second)
			compose("start", svc)
			chaosLog = append(chaosLog, fmt.Sprintf("%.0fs kill -9 %s (3s down)", time.Since(t0).Seconds(), svc))
		}
	}()
	var bulkOnce sync.Once
	var seq atomic.Int64
	var loadWG sync.WaitGroup
	for range 48 {
		loadWG.Add(1)
		go func() {
			defer loadWG.Done()
			for time.Since(t0) < dur {
				l17op(ctx, int(seq.Add(1)), q, nss, clients, noWait, note, t0, dur, &bulkOnce)
			}
		}()
	}
	loadWG.Wait()
	close(stopChaos)
	chaosWG.Wait()
	loadDur := time.Since(t0)
	// Close what is left (long runs, signal-with-start runs waiting for more signals).
	for i, c := range clients {
		for _, typ := range []string{"SleepWF", "SignalWF"} {
			// Parents still running may start a child between preview and start, and the
			// server then refuses the stale count (409): preview again and retry.
			f := &api.RunFilter{Statuses: []string{api.StatusRunning, api.StatusQueued}, Types: []string{typ}}
			for attempt := 0; attempt < 10; attempt++ {
				p, err := c.PreviewBulkOperation(ctx, api.BulkPreviewRequest{Action: "terminate", Filter: f})
				if err != nil || p.Count == 0 {
					break
				}
				n := p.Count
				_, err = c.StartBulkOperation(ctx, api.CreateBulkOperationRequest{Action: "terminate", Filter: f, ExpectedCount: &n,
					Reason: "l17 cleanup", RequestID: fmt.Sprintf("%s-cleanup-%d-%s-%d", q, i, typ, attempt), MaxRuns: 100000})
				if err == nil {
					break
				}
				fmt.Println("cleanup (retrying):", err)
				time.Sleep(500 * time.Millisecond)
			}
		}
	}
	drained := drain(ctx, 5*time.Minute, nss...)
	// The check: counter vs runs table for every namespace, in one snapshot.
	rows, err := db.Query(ctx, `SELECT coalesce(c.ns, r.ns), coalesce(c.n, 0), coalesce(r.n, 0)
		FROM (SELECT ns, sum(n)::bigint AS n FROM namespace_open_runs GROUP BY ns) c
		FULL JOIN (SELECT ns, count(*) AS n FROM runs WHERE status IN ('RUNNING', 'QUEUED') GROUP BY ns) r ON r.ns = c.ns
		WHERE coalesce(c.n, 0) <> coalesce(r.n, 0)`)
	must(err)
	var drift []string
	for rows.Next() {
		var ns string
		var counted, real int64
		must(rows.Scan(&ns, &counted, &real))
		drift = append(drift, fmt.Sprintf("%s counter %d table %d", ns, counted, real))
	}
	rows.Close()
	recountSame := true
	for _, c := range clients {
		rc, err := c.RecountOpenRuns(ctx)
		if err != nil || rc.Before != rc.After {
			recountSame = false
			fmt.Println("recount:", rc, err)
		}
	}
	var peakCap int64
	must(db.QueryRow(ctx, `SELECT count(*) FROM runs WHERE ns = $1`, nss[1]).Scan(&peakCap))
	ok := len(drift) == 0 && recountSame && drained && errs.Load() == 0
	fmt.Fprintf(&report, "### L17 no counter drift after %s of mixed load with servers killed — %s\n\n", loadDur.Round(time.Second), map[bool]string{true: "PASS", false: "FAIL"}[ok])
	fmt.Fprintf(&report, "- ok ops: short %d, continue-as-new chains %d, parent+child %d, signal-with-start %d, long %d, terminate %d, bulk terminate %d; refused by a limit %d; other errors **%d**\n",
		ops[0].Load(), ops[1].Load(), ops[2].Load(), ops[3].Load(), ops[4].Load(), ops[5].Load(), ops[6].Load(), limited.Load(), errs.Load())
	fmt.Fprintf(&report, "- chaos: %s\n", strings.Join(chaosLog, "; "))
	fmt.Fprintf(&report, "- all runs closed: %v; namespaces where counter != runs table (whole database): **%d** %v; recount changed nothing: %v\n\n", drained, len(drift), drift, recountSame)
	return ok
}

// l17op does one random operation of the L17 mix.
func l17op(ctx context.Context, i int, q string, nss []string, clients, noWait []*sutra.Client, note func(int, error), t0 time.Time, dur time.Duration, bulkOnce *sync.Once) {
	k := rand.IntN(len(nss))
	c, nw := clients[k], noWait[k]
	// Starts try the fast client first (a refusal by a limit should come back at once);
	// any other error (a server killed mid-request) is retried with the client that
	// retries through kills. Same request ID, so the retry is safe.
	start := func(o sutra.StartOptions, typ string, in any) error {
		_, err := nw.StartWorkflow(ctx, o, typ, in)
		if err != nil && !sutra.IsNamespaceLimited(err) && !sutra.IsAlreadyStarted(err) {
			_, err = c.StartWorkflow(ctx, o, typ, in)
		}
		return err
	}
	id := fmt.Sprintf("%s-%d", q, i)
	switch op := rand.IntN(10); {
	case op < 3: // short workflow, finishes on its own
		err := start(sutra.StartOptions{ID: id, Queue: q, RequestID: id}, "ThreeStep", map[string]any{"no_ledger": true})
		note(0, err)
	case op < 4: // continue-as-new chain
		err := start(sutra.StartOptions{ID: id, Queue: q, RequestID: id}, "CounterWF", map[string]int{"max": 3})
		note(1, err)
	case op < 5: // parent with a child
		err := start(sutra.StartOptions{ID: id, Queue: q, RequestID: id}, "ParentWF",
			map[string]any{"child_id": id + "-child", "child_type": "SleepWF", "child_in": map[string]any{"sleep_ms": 300, "no_ledger": true}})
		note(2, err)
	case op < 7: // signal-with-start into a small set of IDs: starts some, signals others
		o := sutra.StartOptions{ID: fmt.Sprintf("%s-sws-%d", q, rand.IntN(50)), Queue: q, RequestID: id}
		_, err := nw.SignalWithStart(ctx, o, "SignalWF", map[string]int{"count": 3}, "item", i)
		if err != nil && !sutra.IsNamespaceLimited(err) {
			_, err = c.SignalWithStart(ctx, o, "SignalWF", map[string]int{"count": 3}, "item", i)
		}
		note(3, err)
	case op < 9: // a long run, later terminated
		err := start(sutra.StartOptions{ID: id, Queue: q, RequestID: id}, "SleepWF", map[string]any{"sleep_ms": 3600000, "no_ledger": true})
		note(4, err)
	default: // terminate a random long run
		var wid string
		if db.QueryRow(ctx, `SELECT workflow_id FROM runs WHERE ns = $1 AND workflow_type = 'SleepWF' AND status = 'RUNNING' AND parent_run_id IS NULL LIMIT 1`, nss[k]).Scan(&wid) == nil {
			note(5, c.TerminateWorkflow(ctx, wid, "l17"))
		}
	}
	if time.Since(t0) > dur/2 {
		bulkOnce.Do(func() {
			f := &api.RunFilter{Statuses: []string{api.StatusRunning}, Types: []string{"SleepWF"}}
			p, err := clients[2].PreviewBulkOperation(ctx, api.BulkPreviewRequest{Action: "terminate", Filter: f})
			if err == nil {
				n := p.Count
				_, err = clients[2].StartBulkOperation(ctx, api.CreateBulkOperationRequest{Action: "terminate", Filter: f, ExpectedCount: &n, Reason: "l17", RequestID: q, MaxRuns: 100000})
			}
			note(6, err)
		})
	}
}
