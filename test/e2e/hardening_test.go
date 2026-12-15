//go:build e2e

// Production hardening: concurrent index migration, bulk items never waiting on a busy
// run, no duplicate payload upload on a retried bulk signal, storage measured in chunks
// with storage-over-time, and child starts counted as 2 actions.
package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

func hardeningNS(t *testing.T) (*sutra.Client, string) {
	t.Helper()
	ns := fmt.Sprintf("hard-%d", time.Now().UnixNano()%10_000_000_000)
	c, err := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey, Namespace: ns})
	if err != nil {
		t.Fatal(err)
	}
	return c, ns
}

func TestHB1_ConcurrentIndexMigration(t *testing.T) {
	var applied bool
	if err := db.QueryRow(bg, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '0011_concurrent_indexes')`).Scan(&applied); err != nil || !applied {
		t.Fatalf("0011 applied=%v err=%v", applied, err)
	}
	for _, idx := range []string{"runs_search_created", "runs_search_type_status", "runs_search_closed", "runs_search_wid_prefix", "signals_by_run"} {
		var valid bool
		if err := db.QueryRow(bg, `SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = $1`, idx).Scan(&valid); err != nil || !valid {
			t.Fatalf("index %s valid=%v err=%v", idx, valid, err)
		}
	}
	for _, old := range []string{"runs_by_status", "runs_closed_at"} {
		var n int
		if err := db.QueryRow(bg, `SELECT count(*) FROM pg_class WHERE relname = $1`, old).Scan(&n); err != nil || n != 0 {
			t.Fatalf("old index %s still exists", old)
		}
	}
}

// A bulk item whose run is locked by another transaction is put back (no failed try)
// and done once the lock is gone; the bulk loop does not stall on it.
func TestHB2_BulkSkipsBusyRun(t *testing.T) {
	c, _ := hardeningNS(t)
	q := uniq(t)
	var ids []string
	for i := range 3 {
		r, err := c.StartWorkflow(bg, sutra.StartOptions{ID: fmt.Sprintf("busy-%d", i), Queue: q}, "SleepWF", map[string]int{"sleep_ms": 600000})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.RunID)
	}
	lock, err := db.Begin(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(bg) //nolint:errcheck
	if _, err := lock.Exec(bg, `SELECT 1 FROM runs WHERE run_id = $1 FOR UPDATE`, ids[0]); err != nil {
		t.Fatal(err)
	}
	resp, err := c.StartBulkOperation(bg, api.CreateBulkOperationRequest{Action: api.BulkActionTerminate, RunIDs: ids,
		Reason: "hb2", RequestID: uniq(t), Rate: 100})
	if err != nil {
		t.Fatal(err)
	}
	opID := resp.Operation.ID
	// The two free runs finish while the busy one waits, without using up its tries.
	deadline := time.Now().Add(10 * time.Second)
	for {
		op, err := c.GetBulkOperation(bg, opID)
		if err != nil {
			t.Fatal(err)
		}
		if op.Succeeded == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("free runs not done while one run is busy: %+v", op)
		}
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(time.Second)
	var status string
	var attempts int
	if err := db.QueryRow(bg, `SELECT i.status, i.attempts FROM bulk_operation_items i WHERE i.op_id = $1 AND i.run_id = $2`, opID, ids[0]).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != api.BulkItemPending || attempts != 0 {
		t.Fatalf("busy item: status %s attempts %d", status, attempts)
	}
	_ = lock.Rollback(bg)
	deadline = time.Now().Add(10 * time.Second)
	for {
		op, _ := c.GetBulkOperation(bg, opID)
		if op.Status == api.BulkCompleted && op.Succeeded == 3 && op.Failed == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not completed after the lock was released: %+v", op)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func gcsCount(t *testing.T, prefix string) int {
	t.Helper()
	resp, err := http.Get("http://localhost:4443/storage/v1/b/sutra-e2e/o?prefix=" + url.QueryEscape(prefix))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Items []struct{ Name string } `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return len(out.Items)
}

// Retrying a bulk signal create (same request ID) returns the same operation and does
// not upload its large payload again.
func TestHB3_BulkSignalRetryNoExtraPayload(t *testing.T) {
	c, ns := hardeningNS(t)
	r, err := c.StartWorkflow(bg, sutra.StartOptions{ID: "sig-target", Queue: uniq(t)}, "SignalWF", map[string]int{"count": 1})
	if err != nil {
		t.Fatal(err)
	}
	big, _ := json.Marshal(strings.Repeat("p", 5000)) // over the 1 KiB inline limit: goes to GCS
	req := api.CreateBulkOperationRequest{Action: api.BulkActionSignal, RunIDs: []string{r.RunID}, Reason: "hb3",
		Signal: &api.BulkSignal{Name: "item", Payload: big}, RequestID: "hb3-" + ns}
	first, err := c.StartBulkOperation(bg, req)
	if err != nil || !first.Created {
		t.Fatalf("create: %+v %v", first, err)
	}
	before := gcsCount(t, "payloads/"+ns+"/")
	for range 3 {
		again, err := c.StartBulkOperation(bg, req)
		if err != nil || again.Created || again.Operation.ID != first.Operation.ID {
			t.Fatalf("retry: %+v %v", again, err)
		}
	}
	if after := gcsCount(t, "payloads/"+ns+"/"); after != before || before < 1 {
		t.Fatalf("payload objects before %d after %d", before, after)
	}
	waitBulk(t, c, first.Operation.ID, 15*time.Second)
	evs, err := c.AllEvents(bg, "sig-target", r.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got := firstOf(t, evs, api.EventSignalReceived).Details["payload_bytes"]; got != float64(len(big)) {
		t.Fatalf("bulk signal payload_bytes = %v, want %d", got, len(big))
	}
}

// Storage is measured in chunks; each pass after the first adds storage byte-hours.
func TestHB4_StorageOverTime(t *testing.T) {
	c, ns := hardeningNS(t)
	q := uniq(t)
	for i := range 5 {
		if _, err := c.StartWorkflow(bg, sutra.StartOptions{ID: fmt.Sprintf("st-%d", i), Queue: q}, "SleepWF", map[string]int{"sleep_ms": 600000}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		u, err := c.Usage(bg, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if u.Storage != nil && u.Storage.OpenRuns == 5 && u.Totals[api.UsageStorageActiveByteHours] > 0 {
			if u.Actions != 5 { // byte-hours are not actions
				t.Fatalf("actions %d", u.Actions)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ns %s: storage %+v totals %v", ns, u.Storage, u.Totals)
		}
		time.Sleep(time.Second)
	}
}

// A child start counts as 2 actions, like Temporal Cloud.
func TestHB5_ChildStartIsTwoActions(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "hb5-worker")
	id, child := uniq(t), uniq(t)+"-child"
	r := start(t, q, id, "ParentWF", map[string]any{"child_id": child, "child_type": "SleepWF", "child_in": map[string]int{"sleep_ms": 50}})
	if err := result(t, r, nil, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	sum, err := client.RunSummary(bg, id, r.RunID)
	if err != nil || sum.Actions.ChildWorkflows != 1 || sum.Actions.Total != 3 {
		t.Fatalf("parent actions: %+v %v", sum.Actions, err)
	}
}
