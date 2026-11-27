//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// Search and bulk operations. Each test uses its own namespace, so counts are exact.
// Runs are started on a queue with no worker unless a test needs one: they stay RUNNING.

func nsClient(t *testing.T) (*sutra.Client, string) {
	t.Helper()
	ns := strings.ToLower(fmt.Sprintf("sb-%s-%d", strings.ReplaceAll(t.Name(), "_", "-"), time.Now().UnixNano()%1_000_000))
	c, err := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey, Namespace: ns})
	if err != nil {
		t.Fatal(err)
	}
	return c, ns
}

// startIn starts n runs (in parallel) named prefix-0..n-1 and returns their run IDs by workflow ID.
func startIn(t *testing.T, c *sutra.Client, o sutra.StartOptions, prefix string, n int, wfType string, input any) map[string]string {
	t.Helper()
	var mu sync.Mutex
	out := map[string]string{}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			oo := o
			oo.ID = fmt.Sprintf("%s-%04d", prefix, i)
			r, err := c.StartWorkflow(bg, oo, wfType, input)
			if err != nil {
				t.Errorf("start %s: %v", oo.ID, err)
				return
			}
			mu.Lock()
			out[oo.ID] = r.RunID
			mu.Unlock()
		}()
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	return out
}

func searchAll(t *testing.T, c *sutra.Client, o sutra.ListOptions) []api.Run {
	t.Helper()
	var out []api.Run
	for r, err := range c.Workflows(bg, o) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func runIDSet(runs []api.Run) map[string]bool {
	m := map[string]bool{}
	for _, r := range runs {
		m[r.RunID] = true
	}
	return m
}

func waitBulk(t *testing.T, c *sutra.Client, id string, timeout time.Duration) *api.BulkOperation {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		op, err := c.GetBulkOperation(bg, id)
		if err != nil {
			t.Fatal(err)
		}
		if op.Status != api.BulkPending && op.Status != api.BulkRunning {
			return op
		}
		if time.Now().After(deadline) {
			t.Fatalf("bulk op %s still %s after %v: %+v", id, op.Status, timeout, op)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func bulkItems(t *testing.T, c *sutra.Client, id, status string) []api.BulkItem {
	t.Helper()
	var out []api.BulkItem
	cursor := ""
	for {
		page, err := c.ListBulkItems(bg, id, status, cursor, 1000)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, page.Items...)
		if page.Next == "" {
			return out
		}
		cursor = page.Next
	}
}

func intp(n int) *int { return &n }

// closeEvents counts close events of each run (from the event history table).
func closeEvents(t *testing.T, runIDs []string) map[string]int {
	t.Helper()
	rows, err := db.Query(bg, `SELECT run_id::text, count(*) FROM run_events WHERE run_id::text = ANY($1)
		AND type IN ('WorkflowTerminated', 'WorkflowCanceled', 'WorkflowCompleted', 'WorkflowFailed') GROUP BY run_id`, runIDs)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			t.Fatal(err)
		}
		out[id] = n
	}
	return out
}

func values(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// SB1: keyset paging returns every run exactly once, in each order, while new runs
// are being created and runs are being closed.
func TestSB1_PagingExactlyOnce(t *testing.T) {
	c, _ := nsClient(t)
	q := uniq(t)
	before := startIn(t, c, sutra.StartOptions{Queue: q}, "pre", 300, "SignalWF", map[string]int{"count": 1})
	// Close 100 of them so closed_desc has something to page.
	closedBefore := map[string]bool{}
	for i := range 100 {
		wid := fmt.Sprintf("pre-%04d", i)
		if err := c.TerminateWorkflow(bg, wid, "close for paging"); err != nil {
			t.Fatal(err)
		}
		closedBefore[before[wid]] = true
	}

	stop := make(chan struct{})
	var bgWG sync.WaitGroup
	bgWG.Add(1)
	go func() { // keep creating and closing runs while we page
		defer bgWG.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := c.StartWorkflow(bg, sutra.StartOptions{ID: fmt.Sprintf("live-%05d", i), Queue: q}, "SignalWF", map[string]int{"count": 1}); err != nil {
				t.Errorf("live start: %v", err)
				return
			}
			if i%3 == 0 {
				_ = c.TerminateWorkflow(bg, fmt.Sprintf("pre-%04d", 100+i/3), "close while paging")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	for _, order := range []string{api.OrderCreatedDesc, api.OrderCreatedAsc, api.OrderClosedDesc} {
		seen := map[string]int{}
		pages := 0
		o := sutra.ListOptions{Limit: 37, SearchOptions: SearchOpts(order)}
		var lastKey time.Time
		for {
			page, err := c.SearchWorkflows(bg, o)
			if err != nil {
				t.Fatal(err)
			}
			pages++
			for _, r := range page.Runs {
				seen[r.RunID]++
				key := r.CreatedAt
				if order == api.OrderClosedDesc {
					key = *r.ClosedAt
				}
				if !lastKey.IsZero() && ((order == api.OrderCreatedAsc && key.Before(lastKey)) || (order != api.OrderCreatedAsc && key.After(lastKey))) {
					t.Errorf("%s: out of order: %v after %v", order, key, lastKey)
				}
				lastKey = key
			}
			if page.Next == "" || pages > 200 {
				break
			}
			o.Cursor = page.Next
			time.Sleep(50 * time.Millisecond) // let runs be created and closed between pages
		}
		for id, n := range seen {
			if n != 1 {
				t.Errorf("%s: run %s returned %d times", order, id, n)
			}
		}
		want := map[string]bool{}
		if order == api.OrderClosedDesc {
			want = closedBefore
		} else {
			for _, id := range before {
				want[id] = true
			}
		}
		for id := range want {
			if seen[id] != 1 {
				t.Errorf("%s: run %s that existed before paging was returned %d times", order, id, seen[id])
			}
		}
		t.Logf("%s: %d runs in %d pages (%d existed before)", order, len(seen), pages, len(want))
	}
	close(stop)
	bgWG.Wait()
}

// SearchOpts is a small helper for an order.
func SearchOpts(order string) sutra.SearchOptions { return sutra.SearchOptions{Order: order} }

// SB2: every filter, and count=true.
func TestSB2_SearchFilters(t *testing.T) {
	c, ns := nsClient(t)
	q1, q2 := uniq(t)+"-a", uniq(t)+"-b"
	startW := func() { startWorker(t, q2, "sb2-w", "SUTRA_NAMESPACE="+ns) }
	a := startIn(t, c, sutra.StartOptions{Queue: q1, Tags: map[string]any{"org": "acme", "sutra.backfill": "bf1"}}, "alpha", 6, "SignalWF", map[string]int{"count": 1})
	mid := time.Now()
	time.Sleep(50 * time.Millisecond)
	b := startIn(t, c, sutra.StartOptions{Queue: q1}, "beta", 4, "TagsWF", map[string]string{})
	if err := c.SetConcurrencyLimit(bg, "ck-sb2", 0); err != nil {
		t.Fatal(err)
	}
	queued := startIn(t, c, sutra.StartOptions{Queue: q1, ConcurrencyKey: "ck-sb2"}, "gamma", 3, "SignalWF", map[string]int{"count": 1})
	// Close two alpha runs.
	for _, wid := range []string{"alpha-0000", "alpha-0001"} {
		if err := c.TerminateWorkflow(bg, wid, "sb2"); err != nil {
			t.Fatal(err)
		}
	}
	// A child run (parent_run_id) on a queue with a worker.
	startW()
	parent := startIn(t, c, sutra.StartOptions{Queue: q2}, "parent", 1, "ParentWF",
		map[string]any{"child_id": "child-sb2", "child_type": "SignalWF", "child_in": map[string]int{"count": 1}})["parent-0000"]
	// A schedule run (schedule_id).
	sid := "sched-" + uniq(t)
	if _, err := c.CreateSchedule(bg, api.Schedule{ID: sid, Spec: api.ScheduleSpec{Interval: api.Duration(24 * time.Hour)}, Paused: true,
		Action: api.ScheduleAction{WorkflowType: "SignalWF", Queue: q1, Input: json.RawMessage(`{"count":1}`)}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.DeleteSchedule(context.Background(), sid) }) //nolint:errcheck
	schedWID, err := c.TriggerSchedule(bg, sid)
	if err != nil {
		t.Fatal(err)
	}
	// A run with a workflow-task error (set directly: this test is about the filter).
	if _, err := db.Exec(bg, `UPDATE runs SET task_error = '{"type":"NonDeterminism","message":"e2e"}' WHERE run_id = $1`, b["beta-0003"]); err != nil {
		t.Fatal(err)
	}
	var child string
	deadline := time.Now().Add(20 * time.Second)
	for child == "" && time.Now().Before(deadline) {
		if r, err := c.Describe(bg, "child-sb2", ""); err == nil {
			child = r.RunID
		}
		time.Sleep(100 * time.Millisecond)
	}
	if child == "" {
		t.Fatal("child run never started")
	}

	yes, no := true, false
	ids := func(o sutra.ListOptions) []string {
		var out []string
		for _, r := range searchAll(t, c, o) {
			out = append(out, r.WorkflowID)
		}
		return out
	}
	check := func(name string, o sutra.ListOptions, want ...string) {
		t.Helper()
		got := ids(o)
		gs, ws := map[string]bool{}, map[string]bool{}
		for _, g := range got {
			gs[g] = true
		}
		for _, w := range want {
			ws[w] = true
		}
		if len(got) != len(want) || len(gs) != len(ws) {
			t.Errorf("%s: got %v, want %v", name, got, want)
			return
		}
		for w := range ws {
			if !gs[w] {
				t.Errorf("%s: missing %s; got %v", name, w, got)
			}
		}
	}
	S := func(s sutra.SearchOptions) sutra.ListOptions { return sutra.ListOptions{SearchOptions: s} }
	alphaOpen := []string{"alpha-0002", "alpha-0003", "alpha-0004", "alpha-0005"}
	check("status=TERMINATED", sutra.ListOptions{Status: "TERMINATED"}, "alpha-0000", "alpha-0001")
	check("status=QUEUED", S(sutra.SearchOptions{Statuses: []string{"QUEUED"}}), "gamma-0000", "gamma-0001", "gamma-0002")
	check("status=TERMINATED,QUEUED", S(sutra.SearchOptions{Statuses: []string{"TERMINATED", "QUEUED"}}),
		"alpha-0000", "alpha-0001", "gamma-0000", "gamma-0001", "gamma-0002")
	check("status=BLOCKED", S(sutra.SearchOptions{Statuses: []string{"BLOCKED"}}), "beta-0003")
	running := ids(sutra.ListOptions{Status: "RUNNING"})
	check("status=RUNNING,BLOCKED (blocked runs are RUNNING too: no duplicates)",
		S(sutra.SearchOptions{Statuses: []string{"RUNNING", "BLOCKED"}}), running...)
	check("type=TagsWF", sutra.ListOptions{WorkflowType: "TagsWF"}, "beta-0000", "beta-0001", "beta-0002", "beta-0003")
	check("type=TagsWF,ParentWF", S(sutra.SearchOptions{Types: []string{"TagsWF", "ParentWF"}}),
		"beta-0000", "beta-0001", "beta-0002", "beta-0003", "parent-0000")
	check("type+status", S(sutra.SearchOptions{Types: []string{"SignalWF"}, Statuses: []string{"TERMINATED", "QUEUED"}}),
		"alpha-0000", "alpha-0001", "gamma-0000", "gamma-0001", "gamma-0002")
	check("queue", S(sutra.SearchOptions{Queue: q2}), "parent-0000", "child-sb2")
	check("id_prefix", S(sutra.SearchOptions{IDPrefix: "gam"}), "gamma-0000", "gamma-0001", "gamma-0002")
	check("run_id", S(sutra.SearchOptions{RunID: a["alpha-0003"]}), "alpha-0003")
	check("tags with dotted key", sutra.ListOptions{Tags: map[string]string{"sutra.backfill": "bf1"}}, append([]string{"alpha-0000", "alpha-0001"}, alphaOpen...)...)
	check("tags + status", sutra.ListOptions{Status: "RUNNING", Tags: map[string]string{"org": "acme"}}, alphaOpen...)
	check("created_before", S(sutra.SearchOptions{CreatedBefore: mid}), append([]string{"alpha-0000", "alpha-0001"}, alphaOpen...)...)
	allAfter := ids(S(sutra.SearchOptions{CreatedAfter: mid}))
	if len(allAfter) != 4+3+2+1 {
		t.Errorf("created_after: got %d runs %v", len(allAfter), allAfter)
	}
	check("closed_after + closed_desc", S(sutra.SearchOptions{ClosedAfter: mid, Order: api.OrderClosedDesc}), "alpha-0000", "alpha-0001")
	check("closed_before (none)", S(sutra.SearchOptions{ClosedBefore: mid}))
	check("schedule_id", S(sutra.SearchOptions{ScheduleID: sid}), schedWID)
	check("parent_run_id", S(sutra.SearchOptions{ParentRunID: parent}), "child-sb2")
	check("concurrency_key", S(sutra.SearchOptions{ConcurrencyKey: "ck-sb2"}), "gamma-0000", "gamma-0001", "gamma-0002")
	check("has_task_error=true", S(sutra.SearchOptions{HasTaskError: &yes}), "beta-0003")
	if n := len(ids(S(sutra.SearchOptions{HasTaskError: &no}))); n != 6+4+3+2+1-1 {
		t.Errorf("has_task_error=false: %d runs", n)
	}
	_ = queued

	// count=true
	resp, err := c.SearchWorkflows(bg, sutra.ListOptions{Limit: 2, SearchOptions: sutra.SearchOptions{Types: []string{"SignalWF"}, Count: true}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Count == nil || *resp.Count != 6+3+1+1 || resp.CountCapped || len(resp.Runs) != 2 || resp.Next == "" {
		t.Errorf("count: %+v", resp)
	}
	// Bad parameters are 400s.
	for _, bad := range []string{"status=DONE", "limit=5000", "order=sideways", "created_after=today", "cursor=zzz"} {
		if code, body := call(t, "GET", "/api/v1/namespaces/"+ns+"/workflows?"+bad, adminKey, nil); code != 400 {
			t.Errorf("%s: %d %s", bad, code, body)
		}
	}
}

// SB3: preview writes nothing; expected_count mismatch and max_runs are 409s;
// the same request_id returns the same operation.
func TestSB3_PreviewConfirmIdempotent(t *testing.T) {
	c, _ := nsClient(t)
	q := uniq(t)
	startIn(t, c, sutra.StartOptions{Queue: q}, "p", 30, "SignalWF", map[string]int{"count": 1})
	if err := c.TerminateWorkflow(bg, "p-0000", "closed one"); err != nil {
		t.Fatal(err)
	}
	f := &api.RunFilter{IDPrefix: "p-"}
	pv, err := c.PreviewBulkOperation(bg, api.BulkPreviewRequest{Action: "terminate", Filter: f})
	if err != nil {
		t.Fatal(err)
	}
	if pv.Count != 29 || len(pv.Runs) != 20 {
		t.Fatalf("preview: count %d, %d runs", pv.Count, len(pv.Runs))
	}
	for i, r := range pv.Runs { // open runs only, oldest first (the order items are processed in)
		if r.WorkflowID == "p-0000" || (i > 0 && r.CreatedAt.Before(pv.Runs[i-1].CreatedAt)) {
			t.Fatalf("preview runs: %d %s %v", i, r.WorkflowID, r.CreatedAt)
		}
	}
	if ops, _ := c.ListBulkOperations(bg, "", 10); len(ops.Operations) != 0 {
		t.Fatalf("preview wrote an operation: %+v", ops)
	}
	if n := len(searchAll(t, c, sutra.ListOptions{Status: "RUNNING"})); n != 29 {
		t.Fatalf("preview changed runs: %d running", n)
	}
	// expected_count missing / wrong / max_runs too small.
	for name, tc := range map[string]struct {
		req  api.CreateBulkOperationRequest
		code int
	}{
		"no expected_count": {api.CreateBulkOperationRequest{Action: "terminate", Filter: f, RequestID: "x1"}, 400},
		"wrong count":       {api.CreateBulkOperationRequest{Action: "terminate", Filter: f, ExpectedCount: intp(30), RequestID: "x2"}, 409},
		"over max_runs":     {api.CreateBulkOperationRequest{Action: "terminate", Filter: f, ExpectedCount: intp(29), MaxRuns: 10, RequestID: "x3"}, 409},
		"max_runs too high": {api.CreateBulkOperationRequest{Action: "terminate", Filter: f, ExpectedCount: intp(29), MaxRuns: 100_001, RequestID: "x4"}, 400},
		"signal no name":    {api.CreateBulkOperationRequest{Action: "signal", Filter: f, ExpectedCount: intp(29), RequestID: "x5"}, 400},
		"filter and ids":    {api.CreateBulkOperationRequest{Action: "terminate", Filter: f, RunIDs: []string{"x"}, RequestID: "x7"}, 400},
	} {
		_, err := c.StartBulkOperation(bg, tc.req)
		var apiErr *sutra.APIError
		if !errors.As(err, &apiErr) || apiErr.Status != tc.code {
			t.Errorf("%s: want %d, got %v", name, tc.code, err)
		} else {
			t.Logf("%s: %d %s", name, apiErr.Status, apiErr.Message)
		}
	}
	if code, body := call(t, "POST", "/api/v1/namespaces/"+nsOf(c)+"/bulk-operations", adminKey,
		api.CreateBulkOperationRequest{Action: "terminate", Filter: f, ExpectedCount: intp(30), RequestID: "x6"}); code != 409 {
		t.Errorf("expected_count mismatch: %d %s", code, body)
	}
	if ops, _ := c.ListBulkOperations(bg, "", 10); len(ops.Operations) != 0 {
		t.Fatalf("rejected calls created operations: %+v", ops.Operations)
	}
	req := api.CreateBulkOperationRequest{Action: "terminate", Filter: f, ExpectedCount: intp(29), Reason: "sb3", RequestID: "same-id", Rate: 1000}
	first, err := c.StartBulkOperation(bg, req)
	if err != nil || !first.Created || first.Operation.Total != 29 {
		t.Fatalf("create: %+v %v", first, err)
	}
	req.ExpectedCount = intp(5) // a retry is answered from the first call, whatever the count now
	again, err := c.StartBulkOperation(bg, req)
	if err != nil || again.Created || again.Operation.ID != first.Operation.ID {
		t.Fatalf("retry: %+v %v", again, err)
	}
	op := waitBulk(t, c, first.Operation.ID, 30*time.Second)
	if op.Status != api.BulkCompleted || op.Succeeded != 29 || op.Skipped != 0 || op.Failed != 0 || op.Pending != 0 {
		t.Fatalf("op: %+v", op)
	}
	if ops, _ := c.ListBulkOperations(bg, "", 10); len(ops.Operations) != 1 {
		t.Fatalf("want 1 operation, got %d", len(ops.Operations))
	}
	// The reason in the run shows the operation and operator.
	r, err := c.Describe(bg, "p-0005", "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != api.StatusTerminated || r.Error == nil || !strings.Contains(r.Error.Message, "bulk op "+op.ID+" by ") || !strings.HasSuffix(r.Error.Message, ": sb3") {
		t.Errorf("run: %s %+v", r.Status, r.Error)
	}
	evs, err := c.AllEvents(bg, "p-0005", "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range evs {
		if e.Type == api.EventWorkflowTerminated && fmt.Sprint(e.Details["bulk_operation_id"]) == op.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("no terminate event with bulk_operation_id: %+v", evs)
	}
}

func nsOf(c *sutra.Client) string { return c.Namespace() }

// SB4: runs started after the snapshot are untouched; a newer run with the same
// workflow ID is untouched; runs already closed are SKIPPED; unknown run IDs are SKIPPED.
func TestSB4_SnapshotAndNewerRuns(t *testing.T) {
	c, _ := nsClient(t)
	q := uniq(t)
	runs := startIn(t, c, sutra.StartOptions{Queue: q}, "s", 10, "SignalWF", map[string]int{"count": 1})
	last := runs["s-0009"]
	// Slow rate so we can change things before the processor gets to the last item.
	res, err := c.StartBulkOperation(bg, api.CreateBulkOperationRequest{Action: "terminate", Filter: &api.RunFilter{IDPrefix: "s-"},
		ExpectedCount: intp(10), Rate: 2, Reason: "sb4"})
	if err != nil {
		t.Fatal(err)
	}
	// After the snapshot: a new matching run, and s-0009 replaced by a newer run.
	late := startIn(t, c, sutra.StartOptions{Queue: q}, "s-late", 2, "SignalWF", map[string]int{"count": 1})
	if err := c.TerminateWorkflow(bg, "s-0009", "closed by hand"); err != nil {
		t.Fatal(err)
	}
	newer, err := c.StartWorkflow(bg, sutra.StartOptions{ID: "s-0009", Queue: q}, "SignalWF", map[string]int{"count": 1})
	if err != nil {
		t.Fatal(err)
	}
	op := waitBulk(t, c, res.Operation.ID, 30*time.Second)
	if op.Status != api.BulkCompleted || op.Total != 10 || op.Succeeded != 9 || op.Skipped != 1 {
		t.Fatalf("op: %+v", op)
	}
	skipped := bulkItems(t, c, op.ID, api.BulkItemSkipped)
	if len(skipped) != 1 || skipped[0].RunID != last || !strings.Contains(skipped[0].Error, "already closed") {
		t.Errorf("skipped: %+v", skipped)
	}
	if r, _ := c.Describe(bg, "s-0009", ""); r.RunID != newer.RunID || r.Status != api.StatusRunning {
		t.Errorf("newer run was touched: %s %s", r.RunID, r.Status)
	}
	for wid := range late {
		if r, _ := c.Describe(bg, wid, ""); r.Status != api.StatusRunning {
			t.Errorf("run %s started after the snapshot is %s", wid, r.Status)
		}
	}
	// run_ids: closed and unknown IDs become SKIPPED; the open one SUCCEEDED (cancel).
	unknown := "00000000-0000-4000-8000-000000000001"
	res2, err := c.StartBulkOperation(bg, api.CreateBulkOperationRequest{Action: "cancel", RunIDs: []string{last, newer.RunID, unknown, newer.RunID}, Reason: "ids"})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Operation.Total != 3 {
		t.Fatalf("run_ids total %d (duplicates must be removed)", res2.Operation.Total)
	}
	op2 := waitBulk(t, c, res2.Operation.ID, 30*time.Second)
	if op2.Succeeded != 1 || op2.Skipped != 2 {
		t.Fatalf("op2: %+v", op2)
	}
	for _, it := range bulkItems(t, c, op2.ID, "") {
		switch it.RunID {
		case unknown:
			if it.Status != api.BulkItemSkipped || it.Error != "run not found" {
				t.Errorf("unknown: %+v", it)
			}
		case last:
			if it.Status != api.BulkItemSkipped {
				t.Errorf("closed: %+v", it)
			}
		case newer.RunID:
			if it.Status != api.BulkItemSucceeded {
				t.Errorf("open: %+v", it)
			}
		}
	}
	evs, _ := c.AllEvents(bg, "s-0009", newer.RunID)
	n := 0
	for _, e := range evs {
		if e.Type == api.EventWorkflowCancelRequested {
			n++
		}
	}
	if n != 1 {
		t.Errorf("cancel requested %d times", n)
	}
}

// SB5: a bulk signal reaches each run exactly once; bulk cancel of QUEUED runs closes them.
func TestSB5_SignalOnceAndCancel(t *testing.T) {
	c, ns := nsClient(t)
	q := uniq(t)
	startWorker(t, q, "sb5-w", "SUTRA_NAMESPACE="+ns)
	runs := startIn(t, c, sutra.StartOptions{Queue: q}, "sig", 30, "SignalWF", map[string]int{"count": 1})
	pv, err := c.PreviewBulkOperation(bg, api.BulkPreviewRequest{Action: "signal", Filter: &api.RunFilter{Types: []string{"SignalWF"}}})
	if err != nil || pv.Count != 30 {
		t.Fatalf("preview %+v %v", pv, err)
	}
	res, err := c.StartBulkOperation(bg, api.CreateBulkOperationRequest{Action: "signal", Filter: &api.RunFilter{Types: []string{"SignalWF"}},
		ExpectedCount: intp(30), Signal: &api.BulkSignal{Name: "item", Payload: json.RawMessage(`7`)}, Rate: 100})
	if err != nil {
		t.Fatal(err)
	}
	op := waitBulk(t, c, res.Operation.ID, 30*time.Second)
	if op.Succeeded != 30 || op.SignalName != "item" {
		t.Fatalf("op %+v", op)
	}
	for wid, rid := range runs {
		var got []int
		h, err := c.GetWorkflow(bg, wid)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(bg, 20*time.Second)
		err = h.Get(ctx, &got)
		cancel()
		if err != nil || len(got) != 1 || got[0] != 7 {
			t.Errorf("%s: %v %v", wid, got, err)
		}
		var n int
		db.QueryRow(bg, `SELECT count(*) FROM signals WHERE run_id = $1 AND name = 'item'`, rid).Scan(&n) //nolint:errcheck
		if n != 1 {
			t.Errorf("%s got the signal %d times", wid, n)
		}
	}
	// Bulk cancel of QUEUED runs (concurrency limit 0) closes them as CANCELED at once.
	if err := c.SetConcurrencyLimit(bg, "ck-sb5", 0); err != nil {
		t.Fatal(err)
	}
	startIn(t, c, sutra.StartOptions{Queue: q, ConcurrencyKey: "ck-sb5"}, "qd", 5, "SignalWF", map[string]int{"count": 1})
	res2, err := c.StartBulkOperation(bg, api.CreateBulkOperationRequest{Action: "cancel",
		Filter: &api.RunFilter{Statuses: []string{"QUEUED"}}, ExpectedCount: intp(5), Reason: "drain"})
	if err != nil {
		t.Fatal(err)
	}
	if op2 := waitBulk(t, c, res2.Operation.ID, 30*time.Second); op2.Succeeded != 5 {
		t.Fatalf("cancel op %+v", op2)
	}
	if n := len(searchAll(t, c, sutra.ListOptions{Status: "CANCELED"})); n != 5 {
		t.Errorf("%d CANCELED runs, want 5", n)
	}
}

// SB6: canceling an operation midway stops it; the rest are SKIPPED and stay untouched.
func TestSB6_CancelMidOperation(t *testing.T) {
	c, _ := nsClient(t)
	q := uniq(t)
	startIn(t, c, sutra.StartOptions{Queue: q}, "c", 200, "SignalWF", map[string]int{"count": 1})
	res, err := c.StartBulkOperation(bg, api.CreateBulkOperationRequest{Action: "terminate", Filter: &api.RunFilter{}, ExpectedCount: intp(200), Rate: 20})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	op, err := c.CancelBulkOperation(bg, res.Operation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if op.Status != api.BulkCanceled || op.Pending != 0 || op.Succeeded+op.Skipped != 200 || op.Succeeded == 0 || op.Succeeded > 100 {
		t.Fatalf("after cancel: %+v", op)
	}
	again, err := c.CancelBulkOperation(bg, res.Operation.ID) // safe to repeat
	if err != nil || again.Status != api.BulkCanceled || again.Succeeded != op.Succeeded {
		t.Fatalf("second cancel: %+v %v", again, err)
	}
	time.Sleep(time.Second)
	running := len(searchAll(t, c, sutra.ListOptions{Status: "RUNNING"}))
	if running != op.Skipped {
		t.Errorf("%d runs still running, want %d (the skipped ones)", running, op.Skipped)
	}
	for _, it := range bulkItems(t, c, op.ID, api.BulkItemSkipped) {
		if it.Error != "operation canceled" {
			t.Errorf("skipped item: %+v", it)
			break
		}
	}
	t.Logf("canceled after %d of 200", op.Succeeded)
}

// SB7: a server replica is killed mid-operation. The operation finishes and no run is
// acted on twice (one close event per run).
func TestSB7_KillReplicaMidOperation(t *testing.T) {
	c, _ := nsClient(t)
	q := uniq(t)
	runs := startIn(t, c, sutra.StartOptions{Queue: q}, "k", 600, "SignalWF", map[string]int{"count": 1})
	res, err := c.StartBulkOperation(bg, api.CreateBulkOperationRequest{Action: "terminate", Filter: &api.RunFilter{}, ExpectedCount: intp(600), Rate: 100})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	compose(t, "kill", "sutra-1")
	time.Sleep(2 * time.Second)
	compose(t, "start", "sutra-1")
	waitReady(t, 60*time.Second)
	op := waitBulk(t, c, res.Operation.ID, 90*time.Second)
	if op.Status != api.BulkCompleted || op.Succeeded != 600 || op.Skipped != 0 || op.Failed != 0 {
		t.Fatalf("op: %+v", op)
	}
	ev := closeEvents(t, values(runs))
	for wid, rid := range runs {
		if ev[rid] != 1 {
			t.Errorf("%s: %d close events", wid, ev[rid])
		}
	}
	if n := len(searchAll(t, c, sutra.ListOptions{Status: "TERMINATED"})); n != 600 {
		t.Errorf("%d terminated, want 600", n)
	}
}

// SB8: only admin keys can preview, create or cancel; client keys can read.
func TestSB8_BulkAuth(t *testing.T) {
	c, ns := nsClient(t)
	startIn(t, c, sutra.StartOptions{Queue: uniq(t)}, "a", 1, "SignalWF", map[string]int{"count": 1})
	_, clientKey := newKey(t, ns, api.RoleClient)
	_, workerKey := newKey(t, ns, api.RoleWorker)
	base := "/api/v1/namespaces/" + ns + "/bulk-operations"
	body := api.CreateBulkOperationRequest{Action: "terminate", Filter: &api.RunFilter{}, ExpectedCount: intp(1)}
	for _, key := range []string{clientKey, workerKey} {
		if code, _ := call(t, "POST", base+"/preview", key, api.BulkPreviewRequest{Action: "terminate", Filter: &api.RunFilter{}}); code != 403 {
			t.Errorf("preview with non-admin key: %d", code)
		}
		if code, _ := call(t, "POST", base, key, body); code != 403 {
			t.Errorf("create with non-admin key: %d", code)
		}
	}
	if code, _ := call(t, "POST", base, "", body); code != 401 {
		t.Errorf("no key: %d", code)
	}
	code, raw := call(t, "POST", base, adminKey, body)
	if code != 200 {
		t.Fatalf("admin create: %d %s", code, raw)
	}
	var res api.CreateBulkOperationResponse
	json.Unmarshal(raw, &res) //nolint:errcheck
	if res.Operation.CreatedBy == "" {
		t.Errorf("created_by empty: %+v", res.Operation)
	}
	if code, _ := call(t, "POST", base+"/"+res.Operation.ID+"/cancel", clientKey, nil); code != 403 {
		t.Errorf("cancel with client key: %d", code)
	}
	if code, _ := call(t, "GET", base+"/"+res.Operation.ID, clientKey, nil); code != 200 {
		t.Errorf("read with client key: %d", code)
	}
	if code, _ := call(t, "GET", base+"/"+res.Operation.ID+"/items", clientKey, nil); code != 200 {
		t.Errorf("items with client key: %d", code)
	}
	if code, _ := call(t, "GET", "/api/v1/namespaces/other-ns/bulk-operations/"+res.Operation.ID, adminKey, nil); code != 404 {
		t.Errorf("operation visible from another namespace: %d", code)
	}
}
