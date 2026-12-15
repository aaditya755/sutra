package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/debrajrout/sutra/migrations"
)

// Run IDs are UUIDv7: version 7, and an ID made later never sorts before one made
// earlier in a different millisecond (what keeps run_id indexes compact).
func TestNewIDIsTimeOrdered(t *testing.T) {
	prev := NewID()
	if prev.Version() != 7 {
		t.Fatalf("version %d, want 7", prev.Version())
	}
	seen := map[uuid.UUID]bool{prev: true}
	for i := 0; i < 2000; i++ {
		if i%200 == 0 {
			time.Sleep(2 * time.Millisecond)
		}
		id := NewID()
		if seen[id] {
			t.Fatalf("duplicate ID %s", id)
		}
		seen[id] = true
		if id.String() < prev.String() {
			t.Fatalf("ID %s sorts before the earlier %s", id, prev)
		}
		prev = id
	}
}

// legacyDB returns a new database migrated with the files named before `before` only.
func legacyDB(t *testing.T, before string) (*DB, func(t *testing.T)) {
	t.Helper()
	dsn := os.Getenv("SUTRA_TEST_DB")
	if dsn == "" {
		t.Skip("SUTRA_TEST_DB not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "sutra_harden_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, replaceDBName(dsn, name), 8, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		admin.Close(ctx)
	})
	prior := fstest.MapFS{}
	files, err := migrations.FS.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".sql") || f.Name() >= before {
			continue
		}
		data, err := migrations.FS.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		prior[f.Name()] = &fstest.MapFile{Data: data}
	}
	if _, err = db.migrateFrom(ctx, prior, MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	upgrade := func(t *testing.T) {
		t.Helper()
		if _, err := db.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return db, upgrade
}

const insertLegacyRun = `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, request_id)
	VALUES ($1, 'billing', $2, 'Order', 'q', $3, $4)`

// Upgrading a populated database: old rows keep unknown times as NULL (never the
// migration date), new rows get times, usage flushes from old and new servers stamp
// updated_at, and the unused lease index is gone.
func TestSchemaHardeningUpgradeDB(t *testing.T) {
	db, upgrade := legacyDB(t, "0026")
	ctx := context.Background()
	exec(t, db, `INSERT INTO namespaces(name) VALUES ('billing')`)
	exec(t, db, insertLegacyRun, uuid.New(), "old-order", "COMPLETED", "req-old")
	exec(t, db, `INSERT INTO usage_daily (ns, day, metric, value) VALUES ('billing', '2026-01-01', 'starts', 5)`)

	upgrade(t)

	var oldReceipt *time.Time
	if err := db.Pool.QueryRow(ctx, `SELECT r.created_at FROM workflow_request_receipts r JOIN runs USING (run_id)
		WHERE runs.workflow_id = 'old-order'`).Scan(&oldReceipt); err != nil {
		t.Fatal(err)
	}
	if oldReceipt != nil {
		t.Fatalf("a receipt written before the upgrade got created_at %v; its real time is unknown and must stay NULL", oldReceipt)
	}
	before := time.Now().Add(-time.Second)
	exec(t, db, insertLegacyRun, NewID(), "new-order", "RUNNING", "req-new")
	var newReceipt *time.Time
	if err := db.Pool.QueryRow(ctx, `SELECT r.created_at FROM workflow_request_receipts r JOIN runs USING (run_id)
		WHERE runs.workflow_id = 'new-order'`).Scan(&newReceipt); err != nil {
		t.Fatal(err)
	}
	if newReceipt == nil || newReceipt.Before(before) {
		t.Fatalf("new receipt created_at = %v, want a time after %v", newReceipt, before)
	}

	var usageAt *time.Time
	if err := db.Pool.QueryRow(ctx, `SELECT updated_at FROM usage_daily WHERE metric = 'starts'`).Scan(&usageAt); err != nil {
		t.Fatal(err)
	}
	if usageAt != nil {
		t.Fatalf("old usage row got updated_at %v, want NULL until its next flush", usageAt)
	}
	// The exact upsert an older server runs (it does not mention updated_at).
	exec(t, db, `INSERT INTO usage_daily (ns, day, metric, value) VALUES ('billing', '2026-01-01', 'starts', 2)
		ON CONFLICT (ns, day, metric) DO UPDATE SET value = usage_daily.value + EXCLUDED.value`)
	var value int64
	if err := db.Pool.QueryRow(ctx, `SELECT value, updated_at FROM usage_daily WHERE metric = 'starts'`).Scan(&value, &usageAt); err != nil {
		t.Fatal(err)
	}
	if value != 7 || usageAt == nil || usageAt.Before(before) {
		t.Fatalf("after a flush: value %d updated_at %v, want 7 and a fresh time", value, usageAt)
	}
	// The current server's flush path.
	db.Usage.Add("billing", "starts", 1)
	if _, err := db.FlushUsage(ctx); err != nil {
		t.Fatal(err)
	}

	var leasedIndex bool
	if err := db.Pool.QueryRow(ctx, `SELECT to_regclass('tasks_leased') IS NOT NULL`).Scan(&leasedIndex); err != nil {
		t.Fatal(err)
	}
	if leasedIndex {
		t.Fatal("tasks_leased still exists after the upgrade")
	}
}

// Unknown statuses and kinds are refused with a check violation that names the rule.
// (Mutation check: without 0027 every insert below succeeds.)
func TestValueChecksRejectUnknownValuesDB(t *testing.T) {
	db, upgrade := legacyDB(t, "0026")
	upgrade(t)
	ctx := context.Background()
	exec(t, db, `INSERT INTO namespaces(name) VALUES ('billing')`)
	runID := NewID()
	exec(t, db, insertLegacyRun, runID, "wf", "RUNNING", nil)
	exec(t, db, `INSERT INTO steps (run_id, seq, kind, name, status) VALUES ($1, 1, 'activity', 'charge', 'SCHEDULED')`, runID)

	for _, tc := range []struct{ name, sql, constraint string }{
		{"run status", `UPDATE runs SET status = 'DONE' WHERE run_id = $1`, "runs_status_known"},
		{"blocked is search-only", `UPDATE runs SET status = 'BLOCKED' WHERE run_id = $1`, "runs_status_known"},
		{"task kind", `INSERT INTO tasks (ns, queue, kind, run_id, seq) VALUES ('billing', 'q', 'cron', $1, 9)`, "tasks_kind_known"},
		{"step kind", `UPDATE steps SET kind = 'sleep' WHERE run_id = $1`, "steps_kind_known"},
		{"step status", `UPDATE steps SET status = 'DONE' WHERE run_id = $1`, "steps_status_known"},
		{"open run archived", `INSERT INTO archived_runs (ns, workflow_id, run_id, workflow_type, status, created_at, closed_at)
			VALUES ('billing', 'wf', $1, 'Order', 'RUNNING', now(), now())`, "archived_runs_status_known"},
	} {
		_, err := db.Pool.Exec(ctx, tc.sql, runID)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != tc.constraint {
			t.Errorf("%s: got %v, want check violation of %s", tc.name, err, tc.constraint)
		}
	}
	// Every value the code writes is accepted.
	for _, s := range []string{"QUEUED", "RUNNING", "COMPLETED", "FAILED", "CANCELED", "TERMINATED", "CONTINUED_AS_NEW", "TIMED_OUT"} {
		exec(t, db, `UPDATE runs SET status = $2 WHERE run_id = $1`, runID, s)
	}
	for _, k := range []string{"activity", "timer", "local", "signal", "child"} {
		exec(t, db, `UPDATE steps SET kind = $2 WHERE run_id = $1`, runID, k)
	}
	for _, s := range []string{"SCHEDULED", "STARTED", "COMPLETED", "FAILED", "CANCELED"} {
		exec(t, db, `UPDATE steps SET status = $2 WHERE run_id = $1`, runID, s)
	}
	for i, k := range []string{"workflow", "activity", "timer"} {
		exec(t, db, `INSERT INTO tasks (ns, queue, kind, run_id, seq) VALUES ('billing', 'q', $2, $1, $3)`, runID, k, 10+i)
	}
}

// A database holding a row the new rules refuse: the validating migration fails,
// leaves the row as it was, and succeeds once the row is fixed. While VALIDATE scans,
// writers of the same table are not blocked.
func TestValueChecksValidationDB(t *testing.T) {
	db, _ := legacyDB(t, "0026")
	ctx := context.Background()
	exec(t, db, `INSERT INTO namespaces(name) VALUES ('billing')`)
	bad := uuid.New()
	exec(t, db, insertLegacyRun, bad, "odd", "LEGACY_STATE", nil)

	_, err := db.Migrate(ctx)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || !strings.Contains(err.Error(), "0028") {
		t.Fatalf("got %v, want 0028 to fail with a check violation", err)
	}
	var status string
	var applied0027, applied0028 bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT status FROM runs WHERE run_id = $1),
		EXISTS (SELECT 1 FROM schema_migrations WHERE version = '0027_value_checks'),
		EXISTS (SELECT 1 FROM schema_migrations WHERE version = '0028_validate_value_checks')`, bad).
		Scan(&status, &applied0027, &applied0028); err != nil {
		t.Fatal(err)
	}
	if status != "LEGACY_STATE" || !applied0027 || applied0028 {
		t.Fatalf("status %q, 0027 applied %v, 0028 applied %v; want the row untouched, 0027 in, 0028 out", status, applied0027, applied0028)
	}

	// VALIDATE must not block writers: hold it open in a transaction and write.
	exec(t, db, `UPDATE runs SET status = 'FAILED' WHERE run_id = $1`, bad)
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE runs VALIDATE CONSTRAINT runs_status_known`); err != nil {
		t.Fatal(err)
	}
	wctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	_, werr := db.Pool.Exec(wctx, insertLegacyRun, NewID(), "during-validate", "RUNNING", nil)
	cancel()
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if werr != nil {
		t.Fatalf("a run insert waited on VALIDATE: %v", werr)
	}

	if _, err := db.Migrate(ctx); err != nil {
		t.Fatalf("after fixing the row: %v", err)
	}
	var valid int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_constraint WHERE convalidated AND conname IN
		('runs_status_known', 'archived_runs_status_known', 'tasks_kind_known', 'steps_kind_known', 'steps_status_known')`).Scan(&valid); err != nil {
		t.Fatal(err)
	}
	if valid != 5 {
		t.Fatalf("%d of 5 checks validated", valid)
	}
}

func TestBulkSignalSizeUpgradeDB(t *testing.T) {
	db, upgrade := legacyDB(t, "0030")
	ctx := context.Background()
	exec(t, db, "INSERT INTO namespaces(name) VALUES ('billing')")
	const oldInsert = `INSERT INTO bulk_operations (id, ns, action, signal_name, signal_payload, status, total, rate, max_runs, request_id)
		VALUES ($1, 'billing', 'signal', 'item', $2, 'PENDING', 1, 1, 1, $3)`
	exec(t, db, oldInsert, NewID(), []byte("123"), "before")
	upgrade(t)
	exec(t, db, oldInsert, NewID(), []byte("123"), "during")
	for _, id := range []string{"before", "during"} {
		op, err := db.FindBulkOpByRequestID(ctx, "billing", id)
		if err != nil || op.SignalBytes != nil || string(op.SignalPayload) != "123" {
			t.Fatalf("%s: %+v, %v", id, op, err)
		}
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE bulk_operations SET signal_bytes = -1"); err == nil {
		t.Fatal("negative size accepted")
	}
}
