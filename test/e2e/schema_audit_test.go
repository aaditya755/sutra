//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

func TestSchemaAuditWorkflowIdentity(t *testing.T) {
	c, ns := nsClient(t)
	nsPath := "/api/v1/namespaces/" + ns
	if status, body := call(t, http.MethodPut, nsPath, adminKey, api.Namespace{RetentionDays: 1}); status != http.StatusOK {
		t.Fatalf("configure retention: %d %s", status, body)
	}
	ctx := t.Context()
	start := func(id, request, policy string) (*sutra.WorkflowRun, error) {
		return c.StartWorkflow(ctx, sutra.StartOptions{ID: id, Queue: ns, RequestID: request, ReusePolicy: policy}, "audit", nil)
	}
	// Two replicas can race the start. Both callers must receive one run ID.
	const callers = 16
	var wg sync.WaitGroup
	results := make(chan *sutra.WorkflowRun, callers)
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run, err := start("normal", "normal-request", "")
			if err != nil {
				t.Errorf("concurrent start: %v", err)
				return
			}
			results <- run
		}()
	}
	wg.Wait()
	close(results)
	first, started := "", 0
	for run := range results {
		if first == "" {
			first = run.RunID
		}
		if run.RunID != first {
			t.Fatalf("different run for the same request: %s vs %s", first, run.RunID)
		}
		if run.Started {
			started++
		}
	}
	if t.Failed() || started != 1 {
		t.Fatalf("%d starts, want one", started)
	}
	// Simulate a run that predates receipt creation. The archiver must preserve it.
	if _, err := db.Exec(ctx, `DELETE FROM workflow_request_receipts WHERE run_id = $1`, first); err != nil {
		t.Fatal(err)
	}
	signalWithStart := func(id, request string) (*sutra.WorkflowRun, error) {
		return c.SignalWithStart(ctx, sutra.StartOptions{ID: id, Queue: ns, RequestID: request}, "audit", nil, "sample", 42)
	}
	signaled, err := signalWithStart("from-signal", "signal-created")
	if err != nil || !signaled.Started {
		t.Fatalf("signal with start: run=%+v error=%v", signaled, err)
	}
	existing, err := signalWithStart("normal", "signal-existing")
	if err != nil || existing.Started || existing.RunID != first {
		t.Fatalf("signal to open run: run=%+v error=%v", existing, err)
	}
	for _, id := range []string{"normal", "from-signal"} {
		if err := c.TerminateWorkflow(ctx, id, "archive regression"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `UPDATE runs SET closed_at = now() - interval '2 days' WHERE ns = $1`, ns); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(25 * time.Second)
	for {
		var archived int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM archived_runs WHERE ns = $1 AND object IS NOT NULL`, ns).Scan(&archived); err != nil {
			t.Fatal(err)
		}
		if archived == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("archived %d/2 runs", archived)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if run, err := start("normal", "normal-request", ""); err != nil || run.RunID != first || run.Started {
		t.Fatalf("retry after archive: run=%+v error=%v", run, err)
	}
	if _, err := start("normal", "other-request", api.ReuseRejectDuplicate); !sutra.IsAlreadyStarted(err) {
		t.Fatalf("expected archived run to block reuse, got %v", err)
	}
	if run, err := signalWithStart("from-signal", "signal-created"); err != nil || run.RunID != signaled.RunID || !run.Started {
		t.Fatalf("retry archived signal-created run: run=%+v error=%v", run, err)
	}
	if run, err := signalWithStart("normal", "signal-existing"); err != nil || run.RunID != first || run.Started {
		t.Fatalf("retry archived signal to existing run: run=%+v error=%v", run, err)
	}
	if run, err := start("normal", "allow-failed", api.ReuseAllowDuplicateFailedOnly); err != nil || !run.Started {
		t.Fatalf("a terminated run allows failed-only reuse: run=%+v error=%v", run, err)
	}
	for _, status := range []string{api.StatusCompleted, api.StatusCanceled, api.StatusTimedOut, api.StatusContinuedAsNew, api.StatusFailed} {
		if _, err := db.Exec(ctx, `INSERT INTO archived_runs (ns, workflow_id, run_id, workflow_type, status, created_at, closed_at)
			VALUES ($1, $2, gen_random_uuid(), 'audit', $2, now() - interval '10 days', now() - interval '10 days')`, ns, status); err != nil {
			t.Fatal(err)
		}
		run, err := start(status, "failed-only", api.ReuseAllowDuplicateFailedOnly)
		if status == api.StatusFailed {
			if err != nil || !run.Started {
				t.Fatalf("failed archived run: run=%+v error=%v", run, err)
			}
		} else if !sutra.IsAlreadyStarted(err) {
			t.Fatalf("archived %s should block failed-only reuse, got %v", status, err)
		}
	}
}

func TestSchemaAuditIdentifiers(t *testing.T) {
	const prefix = "/api/v1/namespaces/default/workflows"
	for _, tc := range []struct{ field, value string }{
		{"workflow_id", strings.Repeat("界", 171)}, {"workflow_type", strings.Repeat("a", 513)},
		{"queue", "bad\x00queue"}, {"request_id", strings.Repeat("r", 513)}, {"concurrency_key", strings.Repeat("x", 513)},
	} {
		t.Run(tc.field, func(t *testing.T) {
			in := map[string]string{"workflow_id": uniq(t), "workflow_type": "audit", "queue": "audit"}
			in[tc.field] = tc.value
			status, body := call(t, http.MethodPost, prefix, adminKey, in)
			if status != http.StatusBadRequest || !strings.Contains(string(body), tc.field) {
				t.Fatalf("bad identifier: %d %s", status, body)
			}
		})
	}
	if status, _ := call(t, http.MethodPatch, "/api/v1/namespaces/default/queues/"+strings.Repeat("q", 513), adminKey, map[string]int{"max_running": 5}); status != http.StatusBadRequest {
		t.Fatalf("oversized queue patch returned %d", status)
	}
	id := fmt.Sprintf("%s-%s", uniq(t), strings.Repeat("é", 200))
	in := api.StartWorkflowRequest{WorkflowID: id, WorkflowType: "audit", Queue: "audit", ReusePolicy: "BAD_POLICY"}
	if status, _ := call(t, http.MethodPost, prefix, adminKey, in); status != http.StatusBadRequest {
		t.Fatalf("unknown reuse policy: %d", status)
	}
	in.ReusePolicy = ""
	if status, body := call(t, http.MethodPost, prefix, adminKey, in); status != http.StatusOK {
		t.Fatalf("valid multibyte ID: %d %s", status, body)
	}
}

func TestSchemaAuditNamespaceReceiptCleanup(t *testing.T) {
	c, ns := nsClient(t)
	ctx := t.Context()
	if _, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: "fixture", Queue: ns, RequestID: "request"}, "audit", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.TerminateWorkflow(ctx, "fixture", "cleanup regression"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM workflow_request_receipts WHERE ns = $1`, ns).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one receipt before deletion: %d %v", count, err)
	}
	allowImmediateDeletion(t, ns)
	status, body := call(t, http.MethodDelete, "/api/v1/namespaces/"+ns, adminKey, map[string]string{"confirm": ns})
	if status != http.StatusAccepted {
		t.Fatalf("delete namespace: %d %s", status, body)
	}
	deadline := time.Now().Add(12 * time.Second)
	for {
		var deleted bool
		if err := db.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM namespaces WHERE name = $1`, ns).Scan(&deleted); err != nil {
			t.Fatal(err)
		}
		if deleted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("namespace deletion did not finish")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM workflow_request_receipts WHERE ns = $1`, ns).Scan(&count); err != nil || count != 0 {
		t.Fatalf("receipts after deletion: %d %v", count, err)
	}
}

func TestSchemaAuditEventOrdinals(t *testing.T) {
	id := uniq(t)
	run := start(t, id, id, "audit", nil)
	if _, err := db.Exec(t.Context(), `INSERT INTO run_events(run_id,type,seq)
		SELECT $1, CASE WHEN n % 3 = 0 THEN 'Selected' ELSE 'Other' END, n
		FROM generate_series(1,3000) AS g(n) ORDER BY n`, run.RunID); err != nil {
		t.Fatal(err)
	}
	fetch := func(query string) api.EventsResponse {
		t.Helper()
		status, body := call(t, http.MethodGet, "/api/v1/namespaces/default/workflows/"+id+"/events?"+query, adminKey, nil)
		var out api.EventsResponse
		if err := json.Unmarshal(body, &out); status != http.StatusOK || err != nil {
			t.Fatalf("events: %d %s", status, body)
		}
		return out
	}
	page := fetch("order=desc&type=Selected&limit=2")
	if page.Total != 3001 || len(page.Events) != 2 || page.Events[0].Number != 3001 || page.Events[1].Number != 2998 || page.Next == "" {
		t.Fatalf("incorrect descending ordinals: %+v", page)
	}
	page = fetch("order=desc&type=Selected&limit=2&cursor=" + page.Next)
	if page.Total != 3001 || len(page.Events) != 2 || page.Events[0].Number != 2995 || page.Events[1].Number != 2992 {
		t.Fatalf("incorrect cursor ordinals: %+v", page)
	}
	page = fetch("seq=125")
	if page.Total != 3001 || len(page.Events) != 1 || page.Events[0].Number != 126 {
		t.Fatalf("incorrect single-step ordinal: %+v", page)
	}
	page = fetch("type=Missing")
	if page.Total != 3001 || len(page.Events) != 0 {
		t.Fatalf("incorrect empty-page total: %+v", page)
	}
}
