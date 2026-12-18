//go:build e2e

package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/storage"
	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

func TestNamespaceDeletion(t *testing.T) {
	ns := fmt.Sprintf("delete-%d", time.Now().UnixNano())
	other := ns + "-other"
	root := "/api/v1/namespaces/" + ns
	confirmation := map[string]string{"confirm": ns}
	_, scopedAdmin := newKey(t, ns, api.RoleAdmin)
	expect := func(method, path, key string, body any, want int) []byte {
		t.Helper()
		code, data := call(t, method, path, key, body)
		if code != want {
			t.Fatalf("%s %s: got %d %s, want %d", method, path, code, data, want)
		}
		return data
	}

	start := api.StartWorkflowRequest{WorkflowID: "large", WorkflowType: "unused", Queue: "limits",
		Input: json.RawMessage(fmt.Sprintf("%q", strings.Repeat("a", 3000))), ConcurrencyKey: "capacity"}
	expect("PUT", root+"/queues/limits", adminKey, map[string]int{"max_running": 1}, 200)
	expect("PUT", root+"/concurrency-groups/capacity", adminKey, map[string]int{"max_running": 1}, 200)
	var run api.StartWorkflowResponse
	if err := json.Unmarshal(expect("POST", root+"/workflows", adminKey, start, 200), &run); err != nil {
		t.Fatal(err)
	}
	expect("DELETE", root, scopedAdmin, confirmation, 403)
	expect("DELETE", root, adminKey, map[string]string{"confirm": other}, 400)
	expect("DELETE", "/api/v1/namespaces/default", adminKey, map[string]string{"confirm": "default"}, 400)
	allowImmediateDeletion(t, ns)
	expect("DELETE", root, adminKey, confirmation, 409)
	expect("POST", root+"/workflows/large/terminate", adminKey, map[string]string{"reason": "test"}, 200)
	expect("POST", root+"/schedules", adminKey, api.Schedule{ID: "sample", Spec: api.ScheduleSpec{Interval: api.Duration(time.Hour)},
		Action: api.ScheduleAction{WorkflowType: "unused", Queue: "limits"}}, 200)
	expect("DELETE", root, adminKey, confirmation, 409)
	expect("POST", root+"/schedules/sample/pause", adminKey, api.PauseScheduleRequest{Paused: true}, 200)

	storageDB := &store.DB{Pool: db}
	if external, err := storageDB.NamespaceHasExternalData(bg, ns); err != nil || !external {
		t.Fatalf("missing-bucket preflight should find the large input: external=%v err=%v", external, err)
	}
	if external, err := storageDB.NamespaceHasExternalData(bg, other); err != nil || external {
		t.Fatalf("missing-bucket preflight should find no references for the other namespace: external=%v err=%v", external, err)
	}

	var ref string
	if err := db.QueryRow(bg, "SELECT convert_from(substring(input from 12), 'UTF8') FROM runs WHERE run_id=$1", run.RunID).Scan(&ref); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(bg, "UPDATE runs SET closed_at=now()-interval '31 days' WHERE run_id=$1", run.RunID); err != nil {
		t.Fatal(err)
	}
	waitFor := func(message string, predicate func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			if predicate() {
				return
			}
		}
		t.Fatal(message)
	}
	var archive, parquet string
	waitFor("archive and Parquet were not published", func() bool {
		return db.QueryRow(bg, "SELECT object, parquet_object FROM archived_runs WHERE run_id=$1 AND NOT parquet_pending", run.RunID).Scan(&archive, &parquet) == nil
	})

	t.Setenv("STORAGE_EMULATOR_HOST", "localhost:4443")
	bucket, err := payload.New(bg, "sutra-e2e", 1024, 10<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer bucket.Close()
	survivor, err := bucket.Put(bg, other, start.Input)
	if err != nil {
		t.Fatal(err)
	}
	objects := []string{ref, archive, parquet}
	for _, object := range objects {
		r, err := bucket.OpenObject(bg, object)
		if err != nil {
			t.Fatalf("expected storage fixture %s: %v", object, err)
		}
		r.Close()
	}

	// Simulate a transient database failure after GCS cleanup. The job must
	// remain retryable while namespace writers and old credentials are fenced.
	if _, err := db.Exec(bg, `CREATE FUNCTION test_namespace_delete_failure() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION 'test deletion failure';
		END; $$`); err != nil {
		t.Fatal(err)
	}
	drop := func() { _, _ = db.Exec(bg, "DROP FUNCTION IF EXISTS test_namespace_delete_failure() CASCADE") }
	defer drop()
	if _, err := db.Exec(bg, fmt.Sprintf(`CREATE TRIGGER test_namespace_delete_failure BEFORE DELETE ON schedules
		FOR EACH ROW WHEN (OLD.ns = '%s') EXECUTE FUNCTION test_namespace_delete_failure()`, ns)); err != nil {
		t.Fatal(err)
	}
	expect(http.MethodDelete, root, adminKey, confirmation, 202)
	var deletionError string
	waitFor("cleanup failure was not persisted", func() bool {
		return db.QueryRow(bg, "SELECT deletion_error FROM namespaces WHERE name=$1", ns).Scan(&deletionError) == nil && deletionError != ""
	})
	expect("POST", root+"/workflows", adminKey, start, 409)
	expect("GET", "/api/v1/whoami", scopedAdmin, nil, 401)
	drop()
	expect("DELETE", root, adminKey, confirmation, 202)
	waitFor("namespace deletion did not finish", func() bool {
		var done bool
		return db.QueryRow(bg, "SELECT deleted_at IS NOT NULL FROM namespaces WHERE name=$1", ns).Scan(&done) == nil && done
	})
	expect("DELETE", root, adminKey, confirmation, 200)
	expect("POST", "/api/v1/namespaces", adminKey, api.Namespace{Name: ns, RetentionDays: 30}, 409)
	for _, tbl := range []string{"api_keys", "runs", "tasks", "schedules", "queues", "concurrency_groups", "archived_runs", "usage_daily", "namespace_storage"} {
		var n int
		if err := db.QueryRow(bg, "SELECT count(*) FROM "+tbl+" WHERE ns=$1", ns).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s count = %d, err = %v", tbl, n, err)
		}
	}
	for _, object := range objects {
		reader, err := bucket.OpenObject(bg, object)
		if err == nil {
			reader.Close()
		}
		if !errors.Is(err, storage.ErrObjectNotExist) {
			t.Fatalf("expected deleted object %s: %v", object, err)
		}
	}
	if _, err := bucket.Get(bg, survivor); err != nil {
		t.Fatalf("unrelated namespace payload did not survive: %v", err)
	}
}
