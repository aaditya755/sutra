package main

import (
	"context"
	"fmt"
	"sort"
	"sync/atomic"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

var (
	bulkRuns   = 20_000  // L14: open runs bulk-terminated
	searchRows = 200_000 // L14: runs seeded for search latency
)

// L14: bulk-terminate many open runs while a server replica restarts, then measure
// search latency on a namespace with ~200k runs.
func l14(ctx context.Context) bool {
	ok := l14Bulk(ctx)
	return l14Search(ctx) && ok
}

func l14Bulk(ctx context.Context) bool {
	ns := scenarioNS(fmt.Sprintf("load-l14-%d", time.Now().Unix()))
	c, err := sutra.NewClient(sutra.ClientOptions{URL: *url, APIKey: *apiKey, Namespace: ns})
	must(err)
	q := "no-worker"                                     // runs stay RUNNING: nothing polls this queue
	prefix := fmt.Sprintf("bulk-%d-", time.Now().Unix()) // own runs only, even in a shared namespace
	t0 := time.Now()
	var failed atomic.Int64
	parallel(64, bulkRuns, func(k int) {
		if _, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%06d", prefix, k), Queue: q}, "SignalWF",
			map[string]int{"count": 1}); err != nil {
			failed.Add(1)
		}
	})
	fmt.Printf("  started %d runs in %v (%d errors)\n", bulkRuns, time.Since(t0).Round(time.Millisecond), failed.Load())

	f := &api.RunFilter{IDPrefix: prefix}
	pv, err := c.PreviewBulkOperation(ctx, api.BulkPreviewRequest{Action: api.BulkActionTerminate, Filter: f})
	must(err)
	res, err := c.StartBulkOperation(ctx, api.CreateBulkOperationRequest{Action: api.BulkActionTerminate, Filter: f,
		ExpectedCount: &pv.Count, MaxRuns: api.BulkHardMaxRuns, Rate: api.BulkMaxRate, Reason: "load L14"})
	must(err)
	created := time.Since(t0)
	t1 := time.Now()
	restarted := false
	var op *api.BulkOperation
	for {
		op, err = c.GetBulkOperation(ctx, res.Operation.ID)
		if err != nil {
			fmt.Println("  get op:", err)
		} else if op.Status != api.BulkPending && op.Status != api.BulkRunning {
			break
		}
		if !restarted && op != nil && op.Succeeded > pv.Count/3 {
			fmt.Printf("  %d/%d done: killing sutra-1\n", op.Succeeded, pv.Count)
			compose("kill", "sutra-1")
			time.Sleep(3 * time.Second)
			compose("start", "sutra-1")
			restarted = true
		}
		if time.Since(t1) > 10*time.Minute {
			fmt.Println("  bulk operation did not finish in 10m")
			return false
		}
		time.Sleep(500 * time.Millisecond)
	}
	took := time.Since(t1)

	var terminated, open, double, zero, items, itemsDone int
	must(db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status = 'TERMINATED'), count(*) FILTER (WHERE status IN ('RUNNING', 'QUEUED'))
		FROM runs WHERE ns = $1 AND workflow_id LIKE $2`, ns, prefix+"%").Scan(&terminated, &open))
	// Exactly one close event per run (more = acted on twice, none = missed).
	must(db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE n > 1), count(*) FILTER (WHERE n = 0) FROM (
		SELECT r.run_id, (SELECT count(*) FROM run_events e WHERE e.run_id = r.run_id AND e.type = 'WorkflowTerminated') n
		FROM runs r WHERE r.ns = $1 AND r.workflow_id LIKE $2) x`, ns, prefix+"%").Scan(&double, &zero))
	must(db.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status = 'SUCCEEDED') FROM bulk_operation_items WHERE op_id = $1`,
		res.Operation.ID).Scan(&items, &itemsDone))
	rate := float64(op.Succeeded) / took.Seconds()
	pass := op.Status == api.BulkCompleted && op.Succeeded == bulkRuns && terminated == bulkRuns && open == 0 &&
		double == 0 && zero == 0 && items == bulkRuns && itemsDone == bulkRuns && restarted
	fmt.Fprintf(&report, "### L14a bulk terminate %d open runs (rate limit %d/s, sutra-1 killed at 1/3)\n\n", bulkRuns, api.BulkMaxRate)
	fmt.Fprintf(&report, "| check | value |\n|---|---|\n")
	fmt.Fprintf(&report, "| preview count | %d |\n| snapshot (create) took | %v after start of seeding |\n", pv.Count, created.Round(time.Millisecond))
	fmt.Fprintf(&report, "| operation | %s, %d succeeded / %d skipped / %d failed |\n", op.Status, op.Succeeded, op.Skipped, op.Failed)
	fmt.Fprintf(&report, "| processing time | %v (**%.0f items/s** across 2 replicas, incl. the restart) |\n", took.Round(time.Millisecond), rate)
	fmt.Fprintf(&report, "| runs TERMINATED / still open | %d / %d |\n", terminated, open)
	fmt.Fprintf(&report, "| runs acted on twice (>1 terminate event) | %d |\n| runs missed (0 terminate events) | %d |\n", double, zero)
	fmt.Fprintf(&report, "| result | %s |\n\n", passFail(pass))
	return pass
}

func l14Search(ctx context.Context) bool {
	ns := scenarioNS(fmt.Sprintf("load-l14s-%d", time.Now().Unix()))
	c, err := sutra.NewClient(sutra.ClientOptions{URL: *url, APIKey: *apiKey, Namespace: ns})
	must(err)
	seedPrefix := fmt.Sprintf("seed-%d-", time.Now().Unix()) // seeded rows only; cleanup never touches other runs
	t0 := time.Now()
	// Seed closed runs straight into the table (fast); a few open ones too.
	must2(db.Exec(ctx, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, created_at, closed_at, tags, task_error)
		SELECT gen_random_uuid(), $1, $3 || 'order-' || (g % 1000) || '-' || g, 'Type' || (g % 20), 'queue-' || (g % 10),
			CASE WHEN g % 100 < 88 THEN 'COMPLETED' WHEN g % 100 < 92 THEN 'FAILED' WHEN g % 100 < 97 THEN 'RUNNING' ELSE 'TERMINATED' END,
			now() - (($2 - g) * interval '10 seconds'),
			CASE WHEN g % 100 < 92 OR g % 100 >= 97 THEN now() - (($2 - g) * interval '10 seconds') + (g % 600) * interval '1 second' END,
			jsonb_build_object('org', 'org' || (g % 50)),
			CASE WHEN g % 5000 = 0 THEN '{"type":"NonDeterminism","message":"seed"}'::jsonb END
		FROM generate_series(1, $2) g`, ns, searchRows, seedPrefix))
	must2(db.Exec(ctx, `ANALYZE runs`))
	fmt.Printf("  seeded %d runs in %v\n", searchRows, time.Since(t0).Round(time.Millisecond))
	defer func() {
		// Seeded rows have no tasks or steps; remove them so other scenarios and metrics don't see them.
		must2(db.Exec(context.Background(), `DELETE FROM runs WHERE ns = $1 AND workflow_id LIKE $2`, ns, seedPrefix+"%"))
	}()

	day := time.Now().Add(-10 * 24 * time.Hour)
	cases := []struct {
		name string
		o    sutra.ListOptions
	}{
		{"newest 100", sutra.ListOptions{}},
		{"status=FAILED", sutra.ListOptions{Status: "FAILED"}},
		{"status=RUNNING,TERMINATED", sutra.ListOptions{SearchOptions: sutra.SearchOptions{Statuses: []string{"RUNNING", "TERMINATED"}}}},
		{"type=Type9 & status=FAILED", sutra.ListOptions{Status: "FAILED", WorkflowType: "Type9"}},
		{"queue=queue-3 oldest first", sutra.ListOptions{SearchOptions: sutra.SearchOptions{Queue: "queue-3", Order: api.OrderCreatedAsc}}},
		{"id_prefix=<seed>order-77-", sutra.ListOptions{SearchOptions: sutra.SearchOptions{IDPrefix: seedPrefix + "order-77-"}}},
		{"tag org=org7", sutra.ListOptions{Tags: map[string]string{"org": "org7"}}},
		{"closed in one day, closed_desc", sutra.ListOptions{SearchOptions: sutra.SearchOptions{ClosedAfter: day, ClosedBefore: day.Add(24 * time.Hour), Order: api.OrderClosedDesc}}},
		{"status=BLOCKED", sutra.ListOptions{SearchOptions: sutra.SearchOptions{Statuses: []string{"BLOCKED"}}}},
		{"type=Type3 + count", sutra.ListOptions{WorkflowType: "Type3", SearchOptions: sutra.SearchOptions{Count: true}}},
		{"page 50 deep (cursor)", sutra.ListOptions{}},
	}
	pass := true
	fmt.Fprintf(&report, "### L14b search latency on %d runs (HTTP, through nginx, 100 runs/page, 100 calls each)\n\n", searchRows)
	fmt.Fprintf(&report, "| search | p50 | p99 | matches |\n|---|---|---|---|\n")
	for _, tc := range cases {
		o := tc.o
		o.Limit = 100
		if tc.name == "page 50 deep (cursor)" {
			for range 50 {
				page, err := c.SearchWorkflows(ctx, o)
				must(err)
				o.Cursor = page.Next
			}
		}
		var times []time.Duration
		matches := ""
		for i := range 100 {
			s := time.Now()
			page, err := c.SearchWorkflows(ctx, o)
			if err != nil {
				fmt.Println("  search:", err)
				pass = false
				break
			}
			times = append(times, time.Since(s))
			if i == 0 {
				matches = fmt.Sprintf("%d on page", len(page.Runs))
				if page.Count != nil {
					matches = fmt.Sprintf("count %d", *page.Count)
					if page.CountCapped {
						matches += "+"
					}
				}
			}
		}
		if len(times) == 0 {
			continue
		}
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		p50, p99 := times[len(times)/2], times[len(times)*99/100]
		fmt.Fprintf(&report, "| %s | %.1f ms | %.1f ms | %s |\n", tc.name, msf(p50), msf(p99), matches)
		if p99 > time.Second {
			pass = false
		}
	}
	fmt.Fprintf(&report, "\nresult: %s (fails if any p99 is over 1s)\n\n", passFail(pass))
	return pass
}

func msf(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func passFail(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}
