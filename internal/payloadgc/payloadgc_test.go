package payloadgc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/store"
)

// ---- pure unit tests ----

func TestEffectiveMode(t *testing.T) {
	week := 7 * 24 * time.Hour
	for _, tc := range []struct {
		mode          string
		grace, pitr   time.Duration
		want          string
		wantComplaint bool
	}{
		{"off", week, week, ModeOff, false},
		{"", week, week, ModeOff, false},
		{"dry-run", 0, week, ModeDryRun, false},
		{"on", 9 * 24 * time.Hour, week, ModeOn, false}, // the defaults
		{"on", 8 * 24 * time.Hour, week, ModeOn, false}, // exactly window + 1 day
		{"on", 8*24*time.Hour - time.Second, week, ModeDryRun, true},
		{"on", week, week, ModeDryRun, true},           // equal to the window: no margin, refuse to delete
		{"on", 24 * time.Hour, week, ModeDryRun, true}, // grace shorter than the restore window
		{"on", 24 * time.Hour, 0, ModeDryRun, true},    // no restore window, but staged refs can be 48h old
		{"on", 72 * time.Hour, 0, ModeOn, false},       // no restore window: the staging minimum
		{"on", time.Hour, 0, ModeDryRun, true},
		{"bogus", week, week, ModeOff, true},
	} {
		got, why := Config{Mode: tc.mode, Grace: tc.grace, PITRWindow: tc.pitr}.EffectiveMode()
		if got != tc.want || (why != "") != tc.wantComplaint {
			t.Errorf("%+v: got %s %q", tc, got, why)
		}
	}
}

type fakeSoftDelete struct {
	d   time.Duration
	err error
}

func (f fakeSoftDelete) SoftDeleteRetention(context.Context) (time.Duration, error) {
	return f.d, f.err
}

func TestCheckSoftDelete(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	week := 7 * 24 * time.Hour
	if got := CheckSoftDelete(context.Background(), fakeSoftDelete{d: week}, week, log); got != week {
		t.Fatalf("enough retention: %s", got)
	}
	if got := CheckSoftDelete(context.Background(), fakeSoftDelete{d: 0}, week, log); got != 0 {
		t.Fatalf("soft delete off: %s", got)
	}
	if got := CheckSoftDelete(context.Background(), fakeSoftDelete{err: payload.ErrNoBucketAccess}, week, log); got != -1 {
		t.Fatalf("no permission must warn and go on: %s", got)
	}
	if got := CheckSoftDelete(context.Background(), fakeSoftDelete{err: errors.New("boom")}, 0, log); got != -1 {
		t.Fatalf("no PITR window: %s", got)
	}
}

// ---- real-database tests (SUTRA_TEST_DB, see internal/store/testdb_test.go) ----

var (
	dbOnce sync.Once
	dbURL  string
	dbErr  error
)

func openTestDB(t *testing.T) *store.DB {
	t.Helper()
	base := os.Getenv("SUTRA_TEST_DB")
	if base == "" {
		t.Skip("SUTRA_TEST_DB not set")
	}
	ctx := context.Background()
	dbOnce.Do(func() {
		conn, err := pgx.Connect(ctx, base)
		if err != nil {
			dbErr = err
			return
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, `DROP DATABASE IF EXISTS sutra_test_payloadgc WITH (FORCE)`); err != nil {
			dbErr = err
			return
		}
		if _, dbErr = conn.Exec(ctx, `CREATE DATABASE sutra_test_payloadgc`); dbErr != nil {
			return
		}
		parts := strings.Fields(base)
		for i, p := range parts {
			if strings.HasPrefix(p, "dbname=") {
				parts[i] = "dbname=sutra_test_payloadgc"
			}
		}
		dbURL = strings.Join(parts, " ")
	})
	if dbErr != nil {
		t.Fatal(dbErr)
	}
	db, err := store.Open(ctx, dbURL, 20, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// Each test starts with a fresh cleanup state and no orphans.
	if _, err := db.Pool.Exec(ctx, `DELETE FROM payload_orphans; UPDATE payload_gc_state SET scan_cursor = '', backfill_table = 'runs', backfill_cursor = '', backfill_done_at = NULL`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// fakeBucket is an in-memory bucket.
type fakeBucket struct {
	mu        sync.Mutex
	objs      map[string]store.PayloadObject
	deleted   []string
	failNext  int                              // fail this many deletes
	afterList func(objs []store.PayloadObject) // hook: runs after a page is listed
	listDelay time.Duration
}

func newBucket() *fakeBucket { return &fakeBucket{objs: map[string]store.PayloadObject{}} }

func (b *fakeBucket) put(name string, created time.Time) store.PayloadObject {
	b.mu.Lock()
	defer b.mu.Unlock()
	o := store.PayloadObject{Name: name, Generation: time.Now().UnixNano(), Size: 100, Created: created}
	b.objs[name] = o
	return o
}

func (b *fakeBucket) has(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.objs[name]
	return ok
}

func (b *fakeBucket) ListPayloads(ctx context.Context, after string, max int) ([]store.PayloadObject, bool, error) {
	time.Sleep(b.listDelay)
	b.mu.Lock()
	var names []string
	for n := range b.objs {
		if strings.HasPrefix(n, payload.PayloadPrefix) && n > after {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	done := len(names) <= max
	if !done {
		names = names[:max]
	}
	out := make([]store.PayloadObject, 0, len(names))
	for _, n := range names {
		out = append(out, b.objs[n])
	}
	hook := b.afterList
	b.mu.Unlock()
	if hook != nil {
		hook(out)
	}
	return out, done, nil
}

func (b *fakeBucket) DeleteIfGeneration(ctx context.Context, name string, gen int64) (payload.DeleteResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failNext > 0 {
		b.failNext--
		return 0, errors.New("injected delete failure")
	}
	o, ok := b.objs[name]
	if !ok {
		return payload.Gone, nil
	}
	if o.Generation != gen {
		return payload.Changed, nil
	}
	delete(b.objs, name)
	b.deleted = append(b.deleted, name)
	return payload.Deleted, nil
}

func pname(ns string) string {
	return fmt.Sprintf("payloads/%s/%s/%s", ns, time.Now().UTC().Format("2006-01-02"), uuid.NewString())
}

func refBytes(object string) []byte { return append([]byte("\x00sutra-ref:"), object...) }

// testGrace is the grace period of tests that check a first pass deletes nothing yet.
// A pass includes the barrier, which waits for every older transaction on the Postgres
// server (other packages' tests run in parallel against it), so the grace must be
// longer than such a wait could plausibly be, or the marks age past it within the pass.
const testGrace = 5 * time.Second

func newJob(db *store.DB, b Objects, mode string, grace time.Duration) *Job {
	return &Job{DB: db, Objects: b, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config: Config{Mode: mode, Grace: grace, Interval: time.Second, Slice: 30 * time.Second, Page: 3}}
}

func insertRun(t *testing.T, db *store.DB, ns string, input []byte) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := db.Pool.Exec(context.Background(), `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, input)
		VALUES ($1, $2, $3, 'T', 'q', 'RUNNING', $4)`, id, ns, "w-"+id.String(), input); err != nil {
		t.Fatal(err)
	}
	return id
}

// setup builds a bucket with every kind of object the job must tell apart.
type scene struct {
	ns                                                      string
	orphan, referenced, young, unknown, signalRef, archived string
	runDuringScan                                           string
	runs                                                    []uuid.UUID
}

func buildScene(t *testing.T, db *store.DB, b *fakeBucket) *scene {
	t.Helper()
	ctx := context.Background()
	s := &scene{ns: "gc-" + uuid.NewString()[:8]}
	old := time.Now().Add(-time.Hour)
	s.orphan = b.put(pname(s.ns), old).Name     // no row refers to it: deleted after grace
	s.referenced = b.put(pname(s.ns), old).Name // a run's input
	s.runs = append(s.runs, insertRun(t, db, s.ns, refBytes(s.referenced)))
	s.young = b.put(pname(s.ns), time.Now()).Name // just uploaded (its transaction may still be running)
	s.unknown = b.put("payloads/"+s.ns+"/not-a-date/x", old).Name
	b.put("archive/"+s.ns+"/2026-01-01/w/r.json.gz", old) // never listed: not under payloads/
	s.signalRef = b.put(pname(s.ns), old).Name            // a signal's payload
	run := insertRun(t, db, s.ns, []byte(`"inline"`))
	s.runs = append(s.runs, run)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO signals (run_id, name, payload) VALUES ($1, 's', $2)`, run, refBytes(s.signalRef)); err != nil {
		t.Fatal(err)
	}
	// An archived run: its rows are gone (the archive file holds the payload), so its
	// object is an orphan like any other.
	s.archived = b.put(pname(s.ns), old).Name
	arch := insertRun(t, db, s.ns, refBytes(s.archived))
	if _, err := db.Pool.Exec(ctx, `DELETE FROM runs WHERE run_id = $1`, arch); err != nil {
		t.Fatal(err)
	}
	// A run whose start transaction commits while the scan is running: its object is
	// listed as unreferenced, then a reference appears before the job marks it.
	s.runDuringScan = b.put(pname(s.ns), old).Name
	b.afterList = func(page []store.PayloadObject) {
		for _, o := range page {
			if o.Name == s.runDuringScan {
				s.runs = append(s.runs, insertRun(t, db, s.ns, refBytes(s.runDuringScan)))
			}
		}
	}
	return s
}

// A transaction older than the marks (here: open for the whole pass) keeps the barrier
// from passing: candidates stay unconfirmed and nothing is deleted. Once it ends, the
// next pass confirms them.
func TestBarrierTimeoutDefersConfirmDB(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	b := newBucket()
	ns := "gc-" + uuid.NewString()[:8]
	o := b.put(pname(ns), time.Now().Add(-time.Hour)).Name
	long, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer long.Rollback(ctx)                                                 //nolint:errcheck
	if _, err := long.Exec(ctx, `SELECT pg_current_xact_id()`); err != nil { // holds a transaction ID
		t.Fatal(err)
	}
	j := newJob(db, b, ModeOn, 0)
	j.BarrierTimeout = 200 * time.Millisecond
	r1, err := j.Pass(ctx, ModeOn)
	if err != nil {
		t.Fatal(err)
	}
	if !r1.BarrierTimeout || r1.Confirmed != 0 || r1.Deleted != 0 || len(b.deleted) != 0 {
		t.Fatalf("pass with an older open transaction: %+v, deleted %v", r1, b.deleted)
	}
	long.Rollback(ctx) //nolint:errcheck
	// The barrier waits for every transaction on the Postgres server, including other
	// packages' tests running in parallel: give it the production timeout now.
	j.BarrierTimeout = DefaultBarrierTimeout
	r2, err := j.Pass(ctx, ModeOn)
	if err != nil {
		t.Fatal(err)
	}
	if r2.BarrierTimeout || r2.Confirmed < 1 {
		t.Fatalf("pass after it ended: %+v", r2)
	}
	r3, err := j.Pass(ctx, ModeOn)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range b.deleted {
		found = found || d == o
	}
	if !found {
		t.Fatalf("confirmed orphan not deleted: %+v %+v %v", r2, r3, b.deleted)
	}
}

func TestPassDryRunDeletesNothingDB(t *testing.T) {
	db := openTestDB(t)
	b := newBucket()
	s := buildScene(t, db, b)
	j := newJob(db, b, ModeDryRun, testGrace)
	r1, err := j.Pass(context.Background(), ModeDryRun)
	if err != nil {
		t.Fatal(err)
	}
	if !r1.BackfillDone || r1.Unknown != 1 || r1.Young != 1 || r1.WouldDelete != 0 {
		t.Fatalf("first pass: %+v", r1)
	}
	time.Sleep(testGrace + 200*time.Millisecond)
	r2, err := j.Pass(context.Background(), ModeDryRun)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(r2.WouldDeleteSample)
	want := []string{s.archived, s.orphan}
	sort.Strings(want)
	if r2.WouldDelete != 2 || fmt.Sprint(r2.WouldDeleteSample) != fmt.Sprint(want) {
		t.Fatalf("dry run: would delete %d %v, want %v", r2.WouldDelete, r2.WouldDeleteSample, want)
	}
	if len(b.deleted) != 0 {
		t.Fatalf("dry run deleted %v", b.deleted)
	}
}

func TestPassDeletesOnlyOrphansDB(t *testing.T) {
	db := openTestDB(t)
	b := newBucket()
	s := buildScene(t, db, b)
	// The grace is long enough that a slow barrier (it waits for every older
	// transaction in the Postgres cluster, other databases too) cannot use it up.
	const grace = 5 * time.Second
	j := newJob(db, b, ModeOn, grace)
	if r, err := j.Pass(context.Background(), ModeOn); err != nil || r.Deleted != 0 {
		t.Fatalf("first pass must only mark (grace not passed): %+v %v", r, err)
	}
	time.Sleep(grace + 200*time.Millisecond)
	r, err := j.Pass(context.Background(), ModeOn)
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(b.deleted)
	want := []string{s.archived, s.orphan}
	sort.Strings(want)
	if fmt.Sprint(b.deleted) != fmt.Sprint(want) || r.Deleted != 2 {
		t.Fatalf("deleted %v (result %+v), want %v", b.deleted, r, want)
	}
	for _, kept := range []string{s.referenced, s.young, s.unknown, s.signalRef, s.runDuringScan, "archive/" + s.ns + "/2026-01-01/w/r.json.gz"} {
		if !b.has(kept) {
			t.Fatalf("%s must be kept", kept)
		}
	}
	// Later the run during the scan is archived (rows deleted): its object becomes an
	// orphan and goes after its own grace period, not before.
	b.afterList = nil
	if _, err := db.Pool.Exec(context.Background(), `DELETE FROM runs WHERE ns = $1`, s.ns); err != nil {
		t.Fatal(err)
	}
	if r, _ := j.Pass(context.Background(), ModeOn); r.Deleted != 0 {
		t.Fatalf("objects unreferenced just now must wait for the grace period: %+v", r)
	}
	time.Sleep(grace + 200*time.Millisecond)
	// The 3 now-unreferenced objects, plus the "young" one, which has no reference and
	// is past the grace period by now.
	if r, _ := j.Pass(context.Background(), ModeOn); r.Deleted != 4 || b.has(s.young) || b.has(s.referenced) || !b.has(s.unknown) {
		t.Fatalf("after grace: want 4 deleted (3 unreferenced now + the young one), got %+v", r)
	}
}

// A reference written after the orphan was marked, but before the delete, saves it.
func TestReferenceBeforeDeleteKeepsObjectDB(t *testing.T) {
	db := openTestDB(t)
	b := newBucket()
	ns := "gc-" + uuid.NewString()[:8]
	o := b.put(pname(ns), time.Now().Add(-time.Hour))
	j := newJob(db, b, ModeOn, testGrace)
	j.Pass(context.Background(), ModeOn) //nolint:errcheck // marks it
	time.Sleep(testGrace + 200*time.Millisecond)
	insertRun(t, db, ns, refBytes(o.Name)) // e.g. a child run copying its parent's input
	r, err := j.Pass(context.Background(), ModeOn)
	if err != nil || r.Deleted != 0 || !b.has(o.Name) {
		t.Fatalf("referenced just before the delete must be kept: %+v %v", r, err)
	}
}

func TestGenerationChangedAndGoneDB(t *testing.T) {
	db := openTestDB(t)
	b := newBucket()
	ns := "gc-" + uuid.NewString()[:8]
	old := time.Now().Add(-time.Hour)
	changed, gone := b.put(pname(ns), old), b.put(pname(ns), old)
	j := newJob(db, b, ModeOn, testGrace)
	j.Pass(context.Background(), ModeOn) //nolint:errcheck
	time.Sleep(testGrace + 200*time.Millisecond)
	b.mu.Lock()
	c := b.objs[changed.Name]
	c.Generation++ // rewritten since it was seen
	b.objs[changed.Name] = c
	delete(b.objs, gone.Name) // deleted by someone else (e.g. namespace deletion)
	b.mu.Unlock()
	b.afterList = func([]store.PayloadObject) {}
	r, err := j.Pass(context.Background(), ModeOn)
	if err != nil || r.GenerationChanged != 1 || r.Gone != 1 || r.Deleted != 0 || !b.has(changed.Name) {
		t.Fatalf("changed/gone: %+v %v", r, err)
	}
}

// A failed delete lifts the fence (the object can be referenced again) and is retried.
func TestDeleteFailureIsRetriedDB(t *testing.T) {
	db := openTestDB(t)
	b := newBucket()
	ns := "gc-" + uuid.NewString()[:8]
	o := b.put(pname(ns), time.Now().Add(-time.Hour))
	j := newJob(db, b, ModeOn, testGrace)
	j.Pass(context.Background(), ModeOn) //nolint:errcheck
	time.Sleep(testGrace + 200*time.Millisecond)
	b.failNext = 1
	r, err := j.Pass(context.Background(), ModeOn)
	if err != nil || r.DeleteFailed != 1 || !b.has(o.Name) {
		t.Fatalf("failed delete: %+v %v", r, err)
	}
	var deleting bool
	db.Pool.QueryRow(context.Background(), `SELECT deleting_at IS NOT NULL FROM payload_orphans WHERE object = $1`, o.Name).Scan(&deleting) //nolint:errcheck
	if deleting {
		t.Fatal("the fence must be lifted after a failed delete")
	}
	if r, _ := j.Pass(context.Background(), ModeOn); r.Deleted != 1 || b.has(o.Name) {
		t.Fatalf("retry: %+v", r)
	}
}

// Two replicas: only one runs a pass at a time.
func TestOneLeaderDB(t *testing.T) {
	db := openTestDB(t)
	b := newBucket()
	for i := 0; i < 5; i++ {
		b.put(pname("gc-lead"), time.Now().Add(-time.Hour))
	}
	b.listDelay = 300 * time.Millisecond
	j1, j2 := newJob(db, b, ModeOn, time.Second), newJob(db, b, ModeOn, time.Second)
	var r1, r2 *PassResult
	var e1, e2 error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); r1, e1 = j1.Pass(context.Background(), ModeOn) }()
	go func() {
		defer wg.Done()
		time.Sleep(50 * time.Millisecond)
		r2, e2 = j2.Pass(context.Background(), ModeOn)
	}()
	wg.Wait()
	if e1 != nil || e2 != nil || r1.NotLeader == r2.NotLeader {
		t.Fatalf("want exactly one leader: r1 %+v %v, r2 %+v %v", r1, e1, r2, e2)
	}
}

// A pass stops at its time slice and the next one continues where it stopped.
func TestSliceAndResumeDB(t *testing.T) {
	db := openTestDB(t)
	b := newBucket()
	for i := 0; i < 12; i++ {
		b.put(pname("gc-slice"), time.Now().Add(-time.Hour))
	}
	j := newJob(db, b, ModeOn, time.Second)
	j.Config.Slice = 150 * time.Millisecond
	b.listDelay = 100 * time.Millisecond // page 3: 12 objects need 4+ list calls
	listed := int64(0)
	for i := 0; i < 20; i++ {
		r, err := j.Pass(context.Background(), ModeOn)
		if err != nil {
			t.Fatal(err)
		}
		listed += r.Listed
		if r.ListingDone {
			break
		}
		if !r.SliceUsed {
			t.Fatalf("pass ended early without finishing the listing: %+v", r)
		}
	}
	if listed < 12 {
		t.Fatalf("listing did not resume across passes: listed %d", listed)
	}
}

func TestIsPayloadName(t *testing.T) {
	good := "payloads/acme/2026-12-08/0b0f8a7e-7a43-4a54-8f63-0f3c6e1d2b11"
	for name, want := range map[string]bool{
		good: true,
		"payloads/a/b/2026-12-08/0b0f8a7e-7a43-4a54-8f63-0f3c6e1d2b11":  true, // legacy namespace with a slash
		"payloads//2026-12-08/0b0f8a7e-7a43-4a54-8f63-0f3c6e1d2b11":     false,
		"payloads/acme/2026-13-08/0b0f8a7e-7a43-4a54-8f63-0f3c6e1d2b11": false,
		"payloads/acme/2026-12-08/not-a-uuid":                           false,
		"payloads/acme/2026-12-08/0B0F8A7E-7A43-4A54-8F63-0F3C6E1D2B11": false,
		"payloads/acme/2026-12-08/" + uuid.NewString() + "/x":           false,
		"archive/acme/2026-12-08/w/r.json.gz":                           false,
		"analytics/v1/closed_date=2026-12-08/r.parquet":                 false,
		"payloads/acme/2026-12-08/":                                     false,
	} {
		if got := payload.IsPayloadName(name); got != want {
			t.Errorf("%q: got %v want %v", name, got, want)
		}
	}
}

// Staged references may name objects up to 48h old: "on" needs a grace of at least 72h
// even when the restore window is 0.
func TestEffectiveModeNeedsGraceForStaging(t *testing.T) {
	for grace, want := range map[time.Duration]string{48 * time.Hour: ModeDryRun, 71 * time.Hour: ModeDryRun, 72 * time.Hour: ModeOn} {
		if got, _ := (Config{Mode: ModeOn, Grace: grace}).EffectiveMode(); got != want {
			t.Fatalf("grace %s: %s, want %s", grace, got, want)
		}
	}
}
