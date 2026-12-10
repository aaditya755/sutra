//go:build e2e

// Restore-safe payload cleanup (docs/concepts/payload-cleanup.md) against real Postgres
// and fake GCS: orphans deleted, referenced objects kept (runs created during the scan,
// signals, archived runs), dry run deletes nothing, a reference written just before the
// delete, two replicas, the server loop in dry-run, and a simulated database restore
// found by the verify tool. What fake GCS cannot show is listed in the concept doc.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/payloadgc"
	"github.com/debrajrout/sutra/internal/store"
	sutra "github.com/debrajrout/sutra/sdk"
)

const gcBucket = "sutra-e2e-gc" // its own bucket: the cleanup tests never touch other tests' objects

func gcStore(t *testing.T) *payload.Store {
	t.Helper()
	t.Setenv("STORAGE_EMULATOR_HOST", "localhost:4443")
	resp, err := http.Post("http://localhost:4443/storage/v1/b?project=e2e", "application/json", strings.NewReader(`{"name":"`+gcBucket+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 409 {
		t.Fatalf("create bucket: %d", resp.StatusCode)
	}
	s, err := payload.New(bg, gcBucket, 1024, 10<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func bigPayload(tag string) []byte {
	b, _ := json.Marshal(strings.Repeat(tag, 3000/len(tag)+1))
	return b
}

func objOf(t *testing.T, stored []byte) string {
	t.Helper()
	o, ok := payload.RefObject(stored)
	if !ok {
		t.Fatalf("not a reference: %q", stored[:min(len(stored), 20)])
	}
	return o
}

func gcInsertRun(t *testing.T, ns string, input []byte) string {
	t.Helper()
	var id string
	if err := db.QueryRow(bg, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, input)
		VALUES (gen_random_uuid(), $1, 'gc-' || gen_random_uuid(), 'T', 'nobody', 'COMPLETED', $2) RETURNING run_id::text`, ns, input).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func exists(t *testing.T, s *payload.Store, name string) bool {
	t.Helper()
	ok, err := s.Exists(bg, name)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func gcJob(s *payload.Store, mode string, grace time.Duration) *payloadgc.Job {
	return &payloadgc.Job{DB: &store.DB{Pool: db}, Objects: s, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config: payloadgc.Config{Mode: mode, Grace: grace, Interval: time.Second, Slice: time.Minute, Page: 50}}
}

func resetGC(t *testing.T) {
	t.Helper()
	// Start a fresh listing; forget orphans other tests' runs (in another bucket) left.
	if _, err := db.Exec(bg, `UPDATE payload_gc_state SET scan_cursor = ''; DELETE FROM payload_orphans`); err != nil {
		t.Fatal(err)
	}
}

// PG1: dry run, then on, with two replicas racing; every kind of object.
func TestPG1_CleanupDeletesOnlyOrphans(t *testing.T) {
	s := gcStore(t)
	resetGC(t)
	ns := fmt.Sprintf("gc-%d", time.Now().UnixNano()%10_000_000_000)
	put := func(tag string) string {
		ref, err := s.Put(bg, ns, bigPayload(tag))
		if err != nil {
			t.Fatal(err)
		}
		return objOf(t, ref)
	}
	orphan := put("orphan")         // uploaded, its transaction never committed
	referenced := put("referenced") // a run's input
	runID := gcInsertRun(t, ns, append([]byte("\x00sutra-ref:"), referenced...))
	signalRef := put("signal") // a signal's payload
	if _, err := db.Exec(bg, `INSERT INTO signals (run_id, name, payload) VALUES ($1, 's', $2)`, runID, append([]byte("\x00sutra-ref:"), signalRef...)); err != nil {
		t.Fatal(err)
	}
	archived := put("archived") // its run was archived: rows gone, the archive file has the payload
	archRun := gcInsertRun(t, ns, append([]byte("\x00sutra-ref:"), archived...))
	if _, err := db.Exec(bg, `DELETE FROM runs WHERE run_id = $1`, archRun); err != nil {
		t.Fatal(err)
	}
	savedLate := put("late") // referenced after it was marked, just before the delete
	unknown := "payloads/" + ns + "/manual-upload.json"
	archiveFile := "archive/" + ns + "/2026-12-08/w/r.json.gz"
	for _, n := range []string{unknown, archiveFile} {
		if err := s.PutObject(bg, n, "application/json", []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
	}
	const grace = 3 * time.Second
	time.Sleep(grace + 200*time.Millisecond) // every object above is now older than grace

	// Dry run: marks and reports, deletes nothing.
	dry := gcJob(s, payloadgc.ModeDryRun, grace)
	r, err := dry.Pass(bg, payloadgc.ModeDryRun)
	if err != nil || !r.BackfillDone || r.Unknown < 1 {
		t.Fatalf("dry pass 1: %+v %v", r, err)
	}
	young := put("young") // uploaded now: its start transaction may still be running
	time.Sleep(grace + 200*time.Millisecond)
	if r, err = dry.Pass(bg, payloadgc.ModeDryRun); err != nil {
		t.Fatal(err)
	}
	if r.WouldDelete < 3 { // orphan, archived, savedLate (plus maybe young, marked this pass)
		t.Fatalf("dry pass 2: would delete %d: %+v", r.WouldDelete, r)
	}
	for _, n := range []string{orphan, archived, savedLate, referenced, signalRef, unknown, archiveFile, young} {
		if !exists(t, s, n) {
			t.Fatalf("dry run deleted %s", n)
		}
	}
	// savedLate gets a reference (e.g. a child run copying its parent's input).
	gcInsertRun(t, ns, append([]byte("\x00sutra-ref:"), savedLate...))

	// On, two replicas at once: exactly one does the pass.
	a, b := gcJob(s, payloadgc.ModeOn, grace), gcJob(s, payloadgc.ModeOn, grace)
	var ra, rb *payloadgc.PassResult
	var ea, eb error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); ra, ea = a.Pass(bg, payloadgc.ModeOn) }()
	go func() { defer wg.Done(); rb, eb = b.Pass(bg, payloadgc.ModeOn) }()
	wg.Wait()
	if ea != nil || eb != nil {
		t.Fatalf("passes: %v %v", ea, eb)
	}
	done := ra
	if ra.NotLeader {
		done = rb
	}
	t.Logf("replica A leader=%v, replica B leader=%v; deleted %d, kept at recheck %d, failed %d",
		!ra.NotLeader, !rb.NotLeader, done.Deleted, done.KeptReferenced, done.DeleteFailed)
	if done.DeleteFailed != 0 {
		t.Fatalf("deletes failed against fake GCS: %+v", done)
	}
	for _, n := range []string{orphan, archived} {
		if exists(t, s, n) {
			t.Fatalf("orphan %s was not deleted", n)
		}
	}
	for _, n := range []string{referenced, signalRef, savedLate, unknown, archiveFile} {
		if !exists(t, s, n) {
			t.Fatalf("%s must be kept", n)
		}
	}
	_ = young // past grace and unreferenced: it may or may not be gone yet, never before it waited
}

// PG2: the server loop in dry-run mode on the main bucket (wiring, supervisor, metrics,
// the soft-delete startup check). It must delete nothing.
func TestPG2_ServerLoopDryRun(t *testing.T) {
	t.Setenv("STORAGE_EMULATOR_HOST", "localhost:4443")
	main, err := payload.New(bg, "sutra-e2e", 1024, 10<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	ns := fmt.Sprintf("gc-loop-%d", time.Now().UnixNano()%10_000_000_000)
	ref, err := main.Put(bg, ns, bigPayload("loop"))
	if err != nil {
		t.Fatal(err)
	}
	orphan := objOf(t, ref)
	compose(t, "--profile", "gc", "up", "-d", "--wait", "sutra-gc")
	t.Cleanup(func() { compose(t, "--profile", "gc", "stop", "sutra-gc") })
	metric := func(name string) (float64, bool) {
		resp, err := http.Get("http://localhost:7240/metrics")
		if err != nil {
			return 0, false
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		for _, line := range strings.Split(string(body), "\n") {
			if strings.HasPrefix(line, name+" ") {
				var v float64
				fmt.Sscan(strings.TrimPrefix(line, name+" "), &v) //nolint:errcheck
				return v, true
			}
		}
		return 0, false
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		mode, _ := metric(`sutra_payload_gc_mode{mode="dry-run"}`)
		last, _ := metric("sutra_payload_gc_last_pass_timestamp_seconds")
		would, _ := metric(`sutra_payload_gc_objects_total{result="would_delete"}`)
		var due bool
		db.QueryRow(bg, `SELECT EXISTS (SELECT 1 FROM payload_orphans WHERE object = $1)`, orphan).Scan(&due) //nolint:errcheck
		if mode == 1 && last > 0 && would > 0 && due {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server loop: mode=%v last=%v would=%v marked=%v", mode, last, would, due)
		}
		time.Sleep(500 * time.Millisecond)
	}
	// Fake GCS has no soft-delete policy: the startup check must flag it (warning + metric).
	if short, ok := metric("sutra_payload_bucket_soft_delete_short"); !ok || short != 1 {
		t.Fatalf("soft-delete check metric: %v %v", short, ok)
	}
	if !exists(t, main, orphan) {
		t.Fatal("dry run deleted an object")
	}
}

// PG3: simulated restore. Snapshot the database, then (after the snapshot) runs are
// archived, cleanup deletes their objects and one object is lost by hand. The verify
// tool, run against the restored snapshot, lists exactly the references whose objects
// are gone, by run; against the live database it finds nothing missing.
func TestPG3_RestoreVerify(t *testing.T) {
	s := gcStore(t)
	resetGC(t)
	ns := fmt.Sprintf("gc-restore-%d", time.Now().UnixNano()%10_000_000_000)
	var runs []string
	var objects []string
	for i := 0; i < 3; i++ {
		ref, err := s.Put(bg, ns, bigPayload(fmt.Sprint("restore", i)))
		if err != nil {
			t.Fatal(err)
		}
		objects = append(objects, objOf(t, ref))
		runs = append(runs, gcInsertRun(t, ns, ref))
	}
	keepRef, err := s.Put(bg, ns, bigPayload("survivor"))
	if err != nil {
		t.Fatal(err)
	}
	survivor := gcInsertRun(t, ns, keepRef)
	lostRef, err := s.Put(bg, ns, bigPayload("lost"))
	if err != nil {
		t.Fatal(err)
	}
	lostRun := gcInsertRun(t, ns, lostRef)

	// Snapshot ("backup") into a new database.
	snap := fmt.Sprintf("sutra_snap_%d", time.Now().Unix())
	began := time.Now()
	dump := exec.Command("docker", "compose", "-f", "deploy/compose/docker-compose.yml", "exec", "-T", "postgres", "sh", "-c",
		fmt.Sprintf("createdb -U sutra %s && pg_dump -U sutra -Fc sutra | pg_restore -U sutra -d %s --no-owner", snap, snap))
	dump.Dir = repoRoot
	if out, err := dump.CombinedOutput(); err != nil {
		t.Fatalf("snapshot: %v\n%s", err, out)
	}
	t.Logf("snapshot of the e2e database took %s", time.Since(began).Round(time.Millisecond))
	t.Cleanup(func() { db.Exec(context.Background(), "DROP DATABASE IF EXISTS "+snap+" WITH (FORCE)") }) //nolint:errcheck

	// After the snapshot: the 3 runs are archived (rows deleted) and cleanup deletes
	// their objects once the grace period passes; one object is lost by hand.
	if _, err := db.Exec(bg, `DELETE FROM runs WHERE run_id = ANY($1::uuid[])`, runs); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("DELETE", "http://localhost:4443/storage/v1/b/"+gcBucket+"/o/"+url.PathEscape(objOf(t, lostRef)), nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode/100 != 2 {
		t.Fatalf("lose an object by hand: %v %v", resp, err)
	}
	const grace = 2 * time.Second
	j := gcJob(s, payloadgc.ModeOn, grace)
	time.Sleep(grace + 200*time.Millisecond)
	j.Pass(bg, payloadgc.ModeOn) //nolint:errcheck // marks the 3 orphans
	time.Sleep(grace + 200*time.Millisecond)
	if r, err := j.Pass(bg, payloadgc.ModeOn); err != nil || r.Deleted < 3 {
		t.Fatalf("cleanup after the snapshot: %+v %v", r, err)
	}
	for _, o := range objects {
		if exists(t, s, o) {
			t.Fatalf("%s should be deleted", o)
		}
	}

	// "Restore": the snapshot. Verify lists the 4 missing references by run.
	snapDSN := replaceDB(dbURL, snap)
	snapDB, err := store.Open(bg, snapDSN, 20, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer snapDB.Close()
	res, err := payloadgc.Verify(bg, snapDB, s, ns, 8, nil)
	if err != nil {
		t.Fatal(err)
	}
	missingRuns := map[string]bool{}
	for _, m := range res.Missing {
		missingRuns[m.RunID] = true
	}
	if len(res.Missing) != 4 || missingRuns[survivor] || !missingRuns[lostRun] {
		t.Fatalf("verify on the restored database: %+v", res)
	}
	for _, r := range runs {
		if !missingRuns[r] {
			t.Fatalf("run %s should be reported missing", r)
		}
	}
	// The live database: the archived runs are gone, the lost object's run remains.
	live, err := payloadgc.Verify(bg, &store.DB{Pool: db}, s, ns, 8, nil)
	if err != nil || len(live.Missing) != 1 || live.Missing[0].RunID != lostRun {
		t.Fatalf("verify on the live database: %+v %v", live, err)
	}

	// The CLI does the same and exits 1.
	cli := exec.Command("go", "run", "./cmd/sutra", "verify-payloads", "-ns", ns, "-json")
	cli.Dir = repoRoot
	cli.Env = append(os.Environ(), "SUTRA_DATABASE_URL="+snapDSN, "SUTRA_GCS_BUCKET="+gcBucket, "STORAGE_EMULATOR_HOST=localhost:4443")
	var stdout bytes.Buffer
	cli.Stdout, cli.Stderr = &stdout, os.Stderr
	err = cli.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Fatalf("CLI exit: %v", err)
	}
	var out payloadgc.VerifyResult
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil || len(out.Missing) != 4 {
		t.Fatalf("CLI output: %v %s", err, stdout.String())
	}
}

func replaceDB(dsn, name string) string {
	parts := strings.Fields(dsn)
	for i, p := range parts {
		if strings.HasPrefix(p, "dbname=") {
			parts[i] = "dbname=" + name
		}
	}
	return strings.Join(parts, " ")
}

// nsOnly limits a bucket listing to some namespaces' payload prefixes, so a cleanup
// job in "on" mode can run against the servers' bucket without touching other tests.
// It lists each prefix directly (starting at the prefix, not paging through the rest
// of the bucket), in name order, so the job's cursor keeps working.
type nsOnly struct {
	*payload.Store
	prefixes []string // sorted
}

func (f nsOnly) ListPayloads(ctx context.Context, after string, max int) ([]store.PayloadObject, bool, error) {
	for i, p := range f.prefixes {
		if after != "" && !strings.HasPrefix(after, p) && after > p {
			continue // this prefix is done
		}
		start := after
		if start < p {
			start = p // names after the prefix itself
		}
		objs, _, err := f.Store.ListPayloads(ctx, start, max)
		if err != nil {
			return nil, false, err
		}
		var out []store.PayloadObject
		for _, o := range objs {
			if strings.HasPrefix(o.Name, p) {
				out = append(out, o)
			}
		}
		if len(out) > 0 {
			last := i == len(f.prefixes)-1 && len(out) < len(objs) // past this (last) prefix
			return out, last, nil
		}
		after = "" // nothing left under p: next prefix
	}
	return nil, true, nil
}

// passAsLeader runs one pass, waiting while another replica (the sutra-gc service of
// PG2, if still up) holds the leader lock.
func passAsLeader(t *testing.T, j *payloadgc.Job, mode string) *payloadgc.PassResult {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		r, err := j.Pass(bg, mode)
		if err != nil {
			t.Fatal(err)
		}
		if !r.NotLeader {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatal("never became the cleanup leader")
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// PG4: namespaces may hold any UTF-8 (they are created on first use). Through the
// real servers: references written by the server for namespaces like "été", "a\b" and
// emoji are registered under the exact object name, so the cleanup in "on" mode keeps
// them and deletes only true orphans, and verify finds nothing missing.
func TestPG4_NonASCIINamespaces(t *testing.T) {
	t.Setenv("STORAGE_EMULATOR_HOST", "localhost:4443")
	main, err := payload.New(bg, "sutra-e2e", 1024, 10<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	resetGC(t)
	stamp := time.Now().UnixNano() % 1_000_000_000
	nss := []string{fmt.Sprintf("été-%d", stamp), fmt.Sprintf(`a\b-%d`, stamp), fmt.Sprintf("emoji-🚀-%d", stamp), fmt.Sprintf("日本語-%d", stamp)}
	var orphans, kept []string
	var prefixes []string
	for _, ns := range nss {
		prefixes = append(prefixes, payload.PayloadPrefix+ns+"/")
		c, err := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey, Namespace: ns})
		if err != nil {
			t.Fatal(err)
		}
		wid := "pg4-" + fmt.Sprint(stamp)
		if _, err := c.StartWorkflow(bg, sutra.StartOptions{ID: wid, Queue: "nobody"}, "SleepWF", strings.Repeat("é", 2000)); err != nil {
			t.Fatalf("%s: start: %v", ns, err)
		}
		if err := c.SignalWorkflow(bg, wid, "big", strings.Repeat("🚀", 1000)); err != nil {
			t.Fatalf("%s: signal: %v", ns, err)
		}
		// The names the server wrote, read as UTF-8, must be the registered names and exist.
		rows, err := db.Query(bg, `SELECT convert_from(substring(r.input FROM 12), 'UTF8') FROM runs r WHERE r.ns = $1
			UNION ALL SELECT convert_from(substring(g.payload FROM 12), 'UTF8') FROM signals g JOIN runs r USING (run_id) WHERE r.ns = $1`, ns)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for rows.Next() {
			var n string
			rows.Scan(&n) //nolint:errcheck
			names = append(names, n)
		}
		rows.Close()
		if len(names) != 2 {
			t.Fatalf("%s: want 2 references, got %q", ns, names)
		}
		for _, n := range names {
			if !strings.HasPrefix(n, payload.PayloadPrefix+ns+"/") || !payload.IsPayloadName(n) || !exists(t, main, n) {
				t.Fatalf("%s: reference %q is not a stored payload name", ns, n)
			}
			var registered bool
			if err := db.QueryRow(bg, `SELECT EXISTS (SELECT 1 FROM payload_refs WHERE object = $1)`, n).Scan(&registered); err != nil || !registered {
				t.Fatalf("%s: %q not registered (%v)", ns, n, err)
			}
			kept = append(kept, n)
		}
		ref, err := main.Put(bg, ns, bigPayload("orphan"))
		if err != nil {
			t.Fatal(err)
		}
		orphans = append(orphans, objOf(t, ref))
	}
	sort.Strings(prefixes)
	const grace = 3 * time.Second
	time.Sleep(grace + 300*time.Millisecond)
	j := &payloadgc.Job{DB: &store.DB{Pool: db}, Objects: nsOnly{main, prefixes}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config: payloadgc.Config{Mode: payloadgc.ModeOn, Grace: grace, Interval: time.Second, Slice: time.Minute, Page: 50}}
	r1 := passAsLeader(t, j, payloadgc.ModeOn) // marks + confirms
	time.Sleep(grace + 300*time.Millisecond)
	r2 := passAsLeader(t, j, payloadgc.ModeOn) // deletes
	t.Logf("pass 1: listed %d marked %d confirmed %d; pass 2: deleted %d kept-at-recheck %d failed %d",
		r1.Listed, r1.Marked, r1.Confirmed, r2.Deleted, r2.KeptReferenced, r2.DeleteFailed)
	for _, n := range orphans {
		if exists(t, main, n) {
			t.Fatalf("orphan %q was not deleted", n)
		}
	}
	for _, n := range kept {
		if !exists(t, main, n) {
			t.Fatalf("referenced object %q was deleted", n)
		}
	}
	for _, ns := range nss {
		v, err := payloadgc.Verify(bg, &store.DB{Pool: db}, main, ns, 4, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(v.Missing) != 0 || v.Refs != 2 {
			t.Fatalf("%s: verify: %d refs, missing %+v", ns, v.Refs, v.Missing)
		}
	}
}
