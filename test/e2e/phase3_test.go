//go:build e2e

package e2e

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/store"
	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// call does a raw API call with a key and returns the status and body.
func call(t *testing.T, method, path, key string, body any) (int, []byte) {
	t.Helper()
	status, data, err := callAPI(context.Background(), sutraURL, method, path, key, body)
	if err != nil {
		t.Fatal(err)
	}
	return status, data
}

// callAPI can target an individual server and return failures to a concurrent test.
func callAPI(ctx context.Context, server, method, path, key string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, server+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return resp.StatusCode, data, err
}

func newKey(t *testing.T, ns, role string) (id, key string) {
	t.Helper()
	code, body := call(t, "POST", "/api/v1/namespaces/"+ns+"/api-keys", adminKey, api.CreateAPIKeyRequest{Name: t.Name() + "-" + role, Role: role})
	if code != 200 {
		t.Fatalf("create key: %d %s", code, body)
	}
	var out api.CreateAPIKeyResponse
	json.Unmarshal(body, &out) //nolint:errcheck
	return out.ID, out.Key
}

// A1: API keys and roles. Missing/bad keys get 401; each role can do only its part;
// a key works only in its namespace; a revoked key stops working.
func TestA1_AuthAndRoles(t *testing.T) {
	ns := "auth-" + fmt.Sprint(time.Now().UnixNano())
	start := map[string]any{"workflow_id": "x-" + ns, "workflow_type": "ThreeStep", "queue": "q-" + ns}

	if code, _ := call(t, "GET", "/api/v1/namespaces/"+ns+"/workflows", "", nil); code != 401 {
		t.Fatalf("no key: want 401, got %d", code)
	}
	if code, _ := call(t, "GET", "/api/v1/namespaces/"+ns+"/workflows", "sutra_not_a_real_key_000000", nil); code != 401 {
		t.Fatalf("bad key: want 401, got %d", code)
	}
	_, worker := newKey(t, ns, api.RoleWorker)
	clientID, clientKey := newKey(t, ns, api.RoleClient)

	if code, _ := call(t, "POST", "/api/v1/namespaces/"+ns+"/workflows", worker, start); code != 403 {
		t.Fatalf("worker starting a workflow: want 403, got %d", code)
	}
	if code, b := call(t, "POST", "/api/v1/namespaces/"+ns+"/workflows", clientKey, start); code != 200 {
		t.Fatalf("client starting a workflow: want 200, got %d %s", code, b)
	}
	if code, _ := call(t, "POST", "/api/v1/namespaces/"+ns+"/queues/q/workflow-tasks/poll", clientKey, map[string]string{}); code != 403 {
		t.Fatalf("client polling: want 403, got %d", code)
	}
	if code, _ := call(t, "POST", "/api/v1/namespaces/"+ns+"/api-keys", clientKey, api.CreateAPIKeyRequest{Name: "x", Role: "admin"}); code != 403 {
		t.Fatalf("client creating keys: want 403, got %d", code)
	}
	if code, _ := call(t, "GET", "/api/v1/namespaces/other-ns/workflows", clientKey, nil); code != 403 {
		t.Fatalf("key used in another namespace: want 403, got %d", code)
	}
	code, b := call(t, "GET", "/api/v1/whoami", clientKey, nil)
	var who api.WhoAmI
	json.Unmarshal(b, &who) //nolint:errcheck
	if code != 200 || who.Role != api.RoleClient || who.Namespace != ns {
		t.Fatalf("whoami: %d %+v", code, who)
	}
	if code, _ := call(t, "DELETE", "/api/v1/namespaces/"+ns+"/api-keys/"+clientID, adminKey, nil); code != 200 {
		t.Fatalf("revoke: %d", code)
	}
	time.Sleep(1500 * time.Millisecond) // cache TTL is 1s in e2e
	if code, _ := call(t, "GET", "/api/v1/namespaces/"+ns+"/workflows", clientKey, nil); code != 401 {
		t.Fatalf("revoked key: want 401, got %d", code)
	}
	call(t, "POST", "/api/v1/namespaces/"+ns+"/workflows/x-"+ns+"/terminate", adminKey, map[string]string{"reason": "cleanup"})
}

func makeSchedule(t *testing.T, s api.Schedule) {
	t.Helper()
	if _, err := client.CreateSchedule(bg, s); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.DeleteSchedule(context.Background(), s.ID) }) //nolint:errcheck
}

func scheduleRuns(t *testing.T, id string) []api.Run {
	t.Helper()
	d, err := client.GetSchedule(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	return d.RecentRuns
}

// maxOpenAtOnce measures overlap for schedules whose runs finish successfully.
// Run row timestamps come from transaction start, which can precede a lock wait.
// The history events are stamped after the start or completion has been applied.
func maxOpenAtOnce(t *testing.T, scheduleID string) int {
	var n int
	err := db.QueryRow(bg, `WITH lifetimes AS (
		SELECT r.run_id,
			min(e.at) FILTER (WHERE e.type = 'WorkflowStarted') AS started_at,
			min(e.at) FILTER (WHERE e.type = 'WorkflowCompleted') AS finished_at
		FROM runs r JOIN run_events e USING (run_id)
		WHERE r.schedule_id = $1 AND e.type IN ('WorkflowStarted', 'WorkflowCompleted')
		GROUP BY r.run_id
	)
	SELECT coalesce(max(c), 0) FROM (
		SELECT (SELECT count(*) FROM lifetimes b WHERE b.started_at <= a.started_at
			AND (b.finished_at IS NULL OR b.finished_at > a.started_at)) AS c
		FROM lifetimes a) x`, scheduleID).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// S1: an interval schedule with SKIP never overlaps runs, and counts the skipped fires.
func TestS1_ScheduleSkipOverlap(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	makeSchedule(t, api.Schedule{ID: id, Spec: api.ScheduleSpec{Interval: api.Duration(time.Second)},
		Action: api.ScheduleAction{WorkflowType: "SleepWF", Queue: q, Input: json.RawMessage(`{"sleep_ms":2500}`)}})
	time.Sleep(7 * time.Second)
	client.PauseSchedule(bg, id, true, "test over") //nolint:errcheck
	d, _ := client.GetSchedule(bg, id)
	if d.FiresTotal < 2 || d.SkippedTotal < 2 {
		t.Fatalf("want >=2 fires and >=2 skips, got %d / %d", d.FiresTotal, d.SkippedTotal)
	}
	if n := maxOpenAtOnce(t, id); n > 1 {
		t.Fatalf("SKIP must never overlap; saw %d open at once", n)
	}
	for _, r := range d.RecentRuns {
		if r.ScheduleID != id || !strings.HasPrefix(r.WorkflowID, id+"-") {
			t.Fatalf("run not linked to schedule: %+v", r)
		}
	}
}

// S2: BUFFER_ONE starts the next run right after the current one finishes.
func TestS2_ScheduleBufferOne(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	makeSchedule(t, api.Schedule{ID: id, Spec: api.ScheduleSpec{Cron: "@every 1s"}, Overlap: api.OverlapBufferOne,
		Action: api.ScheduleAction{WorkflowType: "SleepWF", Queue: q, Input: json.RawMessage(`{"sleep_ms":2000}`)}})
	time.Sleep(6500 * time.Millisecond)
	client.PauseSchedule(bg, id, true, "") //nolint:errcheck
	if n := maxOpenAtOnce(t, id); n > 1 {
		t.Fatalf("BUFFER_ONE must not overlap; saw %d", n)
	}
	var gaps []float64
	rows, _ := db.Query(bg, `SELECT extract(epoch FROM b.created_at - a.closed_at) FROM runs a JOIN runs b
		ON b.schedule_id = a.schedule_id AND b.created_at > a.created_at
		AND b.created_at = (SELECT min(created_at) FROM runs c WHERE c.schedule_id = a.schedule_id AND c.created_at > a.created_at)
		WHERE a.schedule_id = $1 AND a.closed_at IS NOT NULL`, id)
	for rows.Next() {
		var g float64
		rows.Scan(&g) //nolint:errcheck
		gaps = append(gaps, g)
	}
	rows.Close()
	if len(gaps) == 0 {
		t.Fatal("expected back-to-back runs")
	}
	for _, g := range gaps {
		if g > 1.0 {
			t.Errorf("buffered run should start right after the previous one closed; gap %.2fs", g)
		}
	}
}

// S3: pause stops fires; trigger starts a run now; resume fires again.
func TestS3_SchedulePauseTriggerResume(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	makeSchedule(t, api.Schedule{ID: id, Spec: api.ScheduleSpec{Interval: api.Duration(time.Second)}, Overlap: api.OverlapAllowAll,
		Action: api.ScheduleAction{WorkflowType: "SleepWF", Queue: q, Input: json.RawMessage(`{"sleep_ms":10}`)}})
	time.Sleep(2500 * time.Millisecond)
	if err := client.PauseSchedule(bg, id, true, "maintenance"); err != nil {
		t.Fatal(err)
	}
	before, _ := client.GetSchedule(bg, id)
	time.Sleep(3 * time.Second)
	paused, _ := client.GetSchedule(bg, id)
	if paused.FiresTotal != before.FiresTotal {
		t.Fatalf("paused schedule fired: %d -> %d", before.FiresTotal, paused.FiresTotal)
	}
	wid, err := client.TriggerSchedule(bg, id)
	if err != nil || !strings.Contains(wid, "-manual-") {
		t.Fatalf("trigger: %q %v", wid, err)
	}
	waitStatus(t, wid, api.StatusCompleted, 10*time.Second)
	if err := client.PauseSchedule(bg, id, false, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2500 * time.Millisecond)
	after, _ := client.GetSchedule(bg, id)
	if after.FiresTotal < paused.FiresTotal+2 {
		t.Fatalf("resumed schedule should fire again: %d -> %d", paused.FiresTotal, after.FiresTotal)
	}
}

// S4: with two server replicas, every fire starts exactly one run (1/s, not 2/s).
func TestS4_ScheduleExactlyOncePerFire(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	makeSchedule(t, api.Schedule{ID: id, Spec: api.ScheduleSpec{Interval: api.Duration(time.Second)}, Overlap: api.OverlapAllowAll,
		Action: api.ScheduleAction{WorkflowType: "SleepWF", Queue: q, Input: json.RawMessage(`{"sleep_ms":10}`)}})
	time.Sleep(6 * time.Second)
	client.PauseSchedule(bg, id, true, "") //nolint:errcheck
	var runs, distinct int
	db.QueryRow(bg, `SELECT count(*), count(DISTINCT workflow_id) FROM runs WHERE schedule_id = $1`, id).Scan(&runs, &distinct) //nolint:errcheck
	if runs < 4 || runs > 8 || runs != distinct {
		t.Fatalf("6s at 1/s should give ~6 unique runs, got %d (%d distinct)", runs, distinct)
	}
}

// S5: fires missed while every server was down are caught up only inside the
// catch-up window; older ones are skipped.
func TestS5_ScheduleCatchupAfterDowntime(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	makeSchedule(t, api.Schedule{ID: id, Spec: api.ScheduleSpec{Interval: api.Duration(time.Second)}, Overlap: api.OverlapAllowAll,
		CatchupWindow: api.Duration(2 * time.Second),
		Action:        api.ScheduleAction{WorkflowType: "SleepWF", Queue: q, Input: json.RawMessage(`{"sleep_ms":10}`)}})
	time.Sleep(1500 * time.Millisecond)
	before, _ := client.GetSchedule(bg, id)
	compose(t, "stop", "-t", "1", "sutra-1", "sutra-2")
	downFrom := time.Now()
	time.Sleep(8 * time.Second)
	downTo := time.Now()
	compose(t, "start", "sutra-1", "sutra-2")
	waitReady(t, 60*time.Second)
	// Wait until the scheduler has run after the outage (a fire after downTo), instead of
	// a fixed sleep: on small pods (0.25 CPU) a just-restarted server can take a few
	// seconds before its first scheduler pass.
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if s, err := client.GetSchedule(bg, id); err == nil && s.LastFireAt != nil && s.LastFireAt.After(downTo) {
			break
		}
	}
	client.PauseSchedule(bg, id, true, "") //nolint:errcheck
	after, err := client.GetSchedule(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	if after.SkippedTotal <= before.SkippedTotal {
		t.Fatalf("fires older than the 2s catch-up window should be skipped: %d -> %d", before.SkippedTotal, after.SkippedTotal)
	}
	// Count runs whose fire time (in the workflow ID) is inside the outage. With a 2s
	// catch-up window only the last ~2-3 of the ~8 missed fires may run.
	rows, _ := db.Query(bg, `SELECT workflow_id FROM runs WHERE schedule_id = $1`, id)
	inOutage := 0
	for rows.Next() {
		var wid string
		rows.Scan(&wid) //nolint:errcheck
		ts, err := time.Parse("2006-01-02T15:04:05Z", strings.TrimPrefix(wid, id+"-"))
		if err == nil && ts.After(downFrom) && ts.Before(downTo) {
			inOutage++
		}
	}
	rows.Close()
	if inOutage > 3 {
		t.Fatalf("%d fires from the 8s outage ran; the 2s catch-up window allows at most ~3", inOutage)
	}
}

// R1: closed runs past retention are written to GCS, recorded, and deleted from Postgres.
func TestR1_RetentionArchive(t *testing.T) {
	ns := "ret-" + fmt.Sprint(time.Now().UnixNano())
	nsClient, _ := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, Namespace: ns, APIKey: adminKey})
	id := uniq(t)
	if code, b := call(t, "PUT", "/api/v1/namespaces/"+ns, adminKey, api.Namespace{RetentionDays: 1}); code != 200 {
		t.Fatalf("set retention: %d %s", code, b)
	}
	// A finished run, made to look 2 days old.
	run, err := nsClient.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: "nobody"}, "ThreeStep", strings.Repeat("z", 5000))
	if err != nil {
		t.Fatal(err)
	}
	nsClient.TerminateWorkflow(bg, id, "done") //nolint:errcheck
	// An older run with an unreadable object must survive and must not block this run.
	var brokenID string
	if err := db.QueryRow(bg, `INSERT INTO runs (run_id,ns,workflow_id,workflow_type,queue,status,input,closed_at)
        VALUES(gen_random_uuid(),$1,'broken','ThreeStep','nobody','COMPLETED',$2,now()-interval '3 days') RETURNING run_id`,
		ns, []byte("\x00sutra-ref:missing/"+id)).Scan(&brokenID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(bg, "DELETE FROM runs WHERE run_id=$1", brokenID) })
	if _, err := db.Exec(bg, `UPDATE runs SET closed_at = now() - interval '2 days' WHERE run_id = $1`, run.RunID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		var published bool
		if err := db.QueryRow(bg, `SELECT EXISTS (SELECT 1 FROM archived_runs WHERE run_id = $1 AND parquet_object IS NOT NULL)
		    AND NOT EXISTS (SELECT 1 FROM runs WHERE run_id = $1)`, run.RunID).Scan(&published); err != nil {
			t.Fatal(err)
		}
		if published {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run was not archived and published")
		}
		time.Sleep(500 * time.Millisecond)
	}
	var retained bool
	if err := db.QueryRow(bg, "SELECT EXISTS(SELECT 1 FROM runs WHERE run_id=$1)", brokenID).Scan(&retained); err != nil || !retained {
		t.Fatalf("unreadable run retained=%v, err=%v", retained, err)
	}
	code, b := call(t, "GET", "/api/v1/namespaces/"+ns+"/workflows/"+id+"/archived", adminKey, nil)
	var out struct{ Runs []api.ArchivedRun }
	json.Unmarshal(b, &out) //nolint:errcheck
	if code != 200 || len(out.Runs) != 1 || out.Runs[0].Object == "" {
		t.Fatalf("archived list: %d %s", code, b)
	}
	resp, err := http.Get("http://localhost:4443/storage/v1/b/sutra-e2e/o/" + url.PathEscape(out.Runs[0].Object) + "?alt=media")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("archive object missing in GCS: %d", resp.StatusCode)
	}
	// The archive keeps the run's event history too.
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Events []api.Event `json:"events"`
	}
	if err := json.NewDecoder(zr).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Events) < 2 || doc.Events[0].Type != api.EventWorkflowStarted || doc.Events[len(doc.Events)-1].Type != api.EventWorkflowTerminated {
		t.Fatalf("archived events: %+v", doc.Events)
	}
	object := out.Runs[0].ParquetObject
	if !strings.HasPrefix(object, "analytics/v1/closed_date=") || !strings.HasSuffix(object, "/"+run.RunID+".parquet") {
		t.Fatalf("unexpected Parquet object: %q", object)
	}
	pq, err := http.Get("http://localhost:4443/storage/v1/b/sutra-e2e/o/" + url.PathEscape(object) + "?alt=media")
	if err != nil {
		t.Fatal(err)
	}
	defer pq.Body.Close()
	data, err := io.ReadAll(pq.Body)
	if err != nil {
		t.Fatal(err)
	}
	type record struct {
		Kind string `parquet:"record_type"`
		JSON string `parquet:"record_json"`
	}
	records, err := parquet.Read[record](bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Kind != "run" {
		t.Fatalf("unexpected archive rows: %d", len(records))
	}
	var archived api.Run
	if err := json.Unmarshal([]byte(records[0].JSON), &archived); err != nil || archived.RunID != run.RunID || string(archived.Input) != fmt.Sprintf("%q", strings.Repeat("z", 5000)) {
		t.Fatal("Parquet run or resolved payload mismatch", err)
	}

	// Pause the background pass and simulate a pending publication whose
	// authoritative JSON could not be read. A later pass must pick it up.
	guard, err := db.Begin(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Rollback(bg)
	if _, err := guard.Exec(bg, "SELECT pg_advisory_xact_lock(72330002)"); err != nil {
		t.Fatal(err)
	}
	setPending := func(source string) {
		t.Helper()
		if _, err := db.Exec(bg, "UPDATE archived_runs SET object=$2, parquet_object=NULL, parquet_pending=true WHERE run_id=$1", run.RunID, source); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("STORAGE_EMULATOR_HOST", "localhost:4443")
	bucket, err := payload.New(bg, "sutra-e2e", 1024, 10<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer bucket.Close()
	eng := &engine.Engine{DB: &store.DB{Pool: db}, Payloads: bucket, Log: slog.Default()}
	defer func() {
		_, _ = db.Exec(bg, "UPDATE archived_runs SET object=$2 WHERE run_id=$1", run.RunID, out.Runs[0].Object)
	}()
	setPending("missing/" + run.RunID)
	if err := eng.PublishArchives(bg, 1); err == nil {
		t.Fatal("expected publish failure with missing source")
	}
	var pending bool
	if err := db.QueryRow(bg, "SELECT parquet_pending AND parquet_object IS NULL FROM archived_runs WHERE run_id=$1", run.RunID).Scan(&pending); err != nil || !pending {
		t.Fatalf("failed publication lost its pending state: pending=%v err=%v", pending, err)
	}
	setPending(out.Runs[0].Object)
	if err := eng.PublishArchives(bg, 1); err != nil {
		t.Fatal(err)
	}
	var retriedPath string
	if err := db.QueryRow(bg, "SELECT parquet_object FROM archived_runs WHERE run_id=$1 AND NOT parquet_pending", run.RunID).Scan(&retriedPath); err != nil || retriedPath != object {
		t.Fatalf("retry path=%q err=%v, want %q", retriedPath, err, object)
	}

}

// M1: Prometheus metrics are exported. U1: the console is served at /ui/.
func TestM1_MetricsAndUI(t *testing.T) {
	queue := uniq(t)
	startWorker(t, queue, "metrics-worker")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id := uniq(t)
	opts := sutra.StartOptions{ID: id, Queue: queue, RequestID: id, ReusePolicy: api.ReuseRejectDuplicate}
	input := map[string]bool{"no_ledger": true}
	run, err := client.StartWorkflow(ctx, opts, "ThreeStep", input)
	if err != nil || !run.Started {
		t.Fatalf("start: run=%v, err=%v", run, err)
	}
	var out []string
	if err := result(t, run, &out, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	replay, err := client.StartWorkflow(ctx, opts, "ThreeStep", input)
	if err != nil || replay.Started || replay.RunID != run.RunID {
		t.Fatalf("replay: run=%v, err=%v", replay, err)
	}
	opts.RequestID += "-conflict"
	if _, err := client.StartWorkflow(ctx, opts, "ThreeStep", input); !sutra.IsAlreadyStarted(err) {
		t.Fatalf("reuse conflict: got %v, want already started", err)
	}
	// /metrics is per pod and nginx round-robins. A pod restarted by an earlier test
	// may not have claimed a task yet, so its claim counter does not exist yet. Ask
	// several times (reaching both replicas) and require each metric from at least one.
	var all strings.Builder
	for range 6 {
		resp, err := http.Get(sutraURL + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		all.Write(body)
	}
	for _, m := range []string{
		"sutra_tasks_claimed_total", "sutra_http_requests_total", "sutra_timer_lag_seconds",
		"sutra_archive_lag_seconds", "sutra_runs_closed_total",
		`sutra_workflow_start_duration_seconds_count{result="started"}`,
		`sutra_workflow_start_duration_seconds_count{result="replayed"}`,
		`sutra_workflow_start_duration_seconds_count{result="already_started"}`,
		"sutra_workflow_start_transaction_duration_seconds_count",
		`sutra_db_pool_max_connections{pool="primary"}`,
		`sutra_db_pool_max_connections{pool="namespace_locks"}`,
	} {
		if !strings.Contains(all.String(), m) {
			t.Errorf("metric %s missing on every replica", m)
		}
	}
	resp, err := http.Get(sutraURL + "/sutra-con/console/workflows")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(strings.ToLower(string(page)), "<html") {
		t.Fatalf("console not served: %d", resp.StatusCode)
	}
}

// S6: schedules with a timezone work in the server image (timezone data is built in).
func TestS6_ScheduleTimezone(t *testing.T) {
	id := uniq(t)
	s, err := client.CreateSchedule(bg, api.Schedule{ID: id, Spec: api.ScheduleSpec{Cron: "30 2 * * *", Timezone: "Asia/Kolkata"},
		Action: api.ScheduleAction{WorkflowType: "ThreeStep", Queue: "nobody"}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.DeleteSchedule(bg, id) //nolint:errcheck
	if s.NextFireAt == nil || s.NextFireAt.UTC().Hour() != 21 || s.NextFireAt.UTC().Minute() != 0 {
		t.Fatalf("02:30 Asia/Kolkata should be 21:00 UTC, got %v", s.NextFireAt)
	}
}

// M2: console and API under /sutra-con (the one prefix the admin gateway routes).
// Runs through nginx with 2 replicas, like the Istio gateway in front of the pods.
func TestM2_ConsoleUnderSutraCon(t *testing.T) {
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string) (*http.Response, string) {
		t.Helper()
		resp, err := noRedirect.Get(sutraURL + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(b)
	}

	// 1. The page and deep links (including IDs with dots) return the app, never cached.
	var page string
	for _, p := range []string{"/sutra-con/", "/sutra-con/console/workflows/order-1.v2", "/sutra-con/login"} {
		resp, body := get(p)
		if resp.StatusCode != 200 || !strings.Contains(strings.ToLower(body), "<html") {
			t.Fatalf("%s: status %d, want the console page", p, resp.StatusCode)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: index must not be cached, got %q", p, resp.Header.Get("Cache-Control"))
		}
		page = body
	}

	// 2. Every asset the page links to is served from /sutra-con/assets/ by every replica
	//    (nginx round-robins, so ask several times), with a long immutable cache.
	assets := regexp.MustCompile(`/sutra-con/assets/[^"]+`).FindAllString(page, -1)
	if len(assets) == 0 {
		t.Fatalf("no /sutra-con/assets/ links in the page: the console was built with the wrong base path")
	}
	for _, a := range assets {
		for i := 0; i < 4; i++ {
			resp, _ := get(a)
			if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
				t.Fatalf("%s: status %d cache %q", a, resp.StatusCode, resp.Header.Get("Cache-Control"))
			}
		}
	}

	// 3. Rolling-deploy safety: an asset this pod does not have is a 404, not the HTML page.
	if resp, body := get("/sutra-con/assets/index-NOT-BUILT-YET.js"); resp.StatusCode != 404 || strings.Contains(strings.ToLower(body), "<html") {
		t.Fatalf("missing asset: status %d, want a plain 404", resp.StatusCode)
	}

	// 4. The API works under the prefix, with the same key checks.
	if code, _ := call(t, "GET", "/sutra-con/api/v1/whoami", "", nil); code != 401 {
		t.Fatalf("whoami without key under /sutra-con: want 401, got %d", code)
	}
	if code, body := call(t, "GET", "/sutra-con/api/v1/whoami", adminKey, nil); code != 200 {
		t.Fatalf("whoami under /sutra-con: %d %s", code, body)
	}
	// A write and a delete through the prefix (path values like {ns} and {id} must still resolve).
	ns := "con-" + fmt.Sprint(time.Now().UnixNano())
	code, body := call(t, "POST", "/sutra-con/api/v1/namespaces/"+ns+"/api-keys", adminKey, api.CreateAPIKeyRequest{Name: "m2", Role: api.RoleClient})
	if code != 200 {
		t.Fatalf("create key under /sutra-con: %d %s", code, body)
	}
	var created api.CreateAPIKeyResponse
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if code, body := call(t, "GET", "/sutra-con/api/v1/whoami", created.Key, nil); code != 200 {
		t.Fatalf("new key under /sutra-con: %d %s", code, body)
	}
	if code, body := call(t, "DELETE", "/sutra-con/api/v1/namespaces/"+ns+"/api-keys/"+created.ID, adminKey, nil); code != 200 && code != 204 {
		t.Fatalf("revoke key under /sutra-con: %d %s", code, body)
	}
	time.Sleep(6 * time.Second) // auth cache TTL
	if code, _ := call(t, "GET", "/sutra-con/api/v1/whoami", created.Key, nil); code != 401 {
		t.Fatalf("revoked key still works under /sutra-con: %d", code)
	}

	// 5. Unknown API paths under the prefix are 404s from the API, not the console page.
	if resp, body := get("/sutra-con/api/v1/no-such-thing"); resp.StatusCode != 404 && resp.StatusCode != 401 || strings.Contains(strings.ToLower(body), "<html") {
		t.Fatalf("unknown API path: status %d", resp.StatusCode)
	}

	// 6. Internal-only endpoints are NOT reachable under the public prefix.
	for _, p := range []string{"/sutra-con/metrics", "/sutra-con/healthz"} {
		if resp, body := get(p); strings.Contains(body, "sutra_http_requests_total") || body == "ok" {
			t.Fatalf("%s leaked an internal endpoint (status %d)", p, resp.StatusCode)
		}
	}

	// 7. Old links and the root redirect to the new place.
	if resp, _ := get("/ui/console/workflows?x=1"); resp.StatusCode != 301 || resp.Header.Get("Location") != "/sutra-con/console/workflows?x=1" {
		t.Fatalf("/ui redirect: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := get("/"); resp.StatusCode != 302 || resp.Header.Get("Location") != "/sutra-con/" {
		t.Fatalf("root redirect: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := get("/sutra-con"); (resp.StatusCode != 301 && resp.StatusCode != 307) || resp.Header.Get("Location") != "/sutra-con/" {
		t.Fatalf("/sutra-con without slash: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// 8. The console page itself only accepts GET/HEAD.
	if code, _ := call(t, "POST", "/sutra-con/console", adminKey, nil); code != 405 {
		t.Fatalf("POST to console page: want 405, got %d", code)
	}
}
