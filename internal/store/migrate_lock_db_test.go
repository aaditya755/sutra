package store

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A migration that needs a lock held by a long open transaction must not hold every
// writer of that table behind it in the lock queue: each attempt gives up after
// lock_timeout (releasing the queue) and retries, and the migration completes once
// the long transaction ends. (Mutation check: with a lock timeout of an hour, the
// writers wait for the whole long transaction and this test fails.)
func TestMigrationLockTimeoutRetriesDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	exec(t, db, `DROP TABLE IF EXISTS mig_lock_t, mig_lock_done`)
	exec(t, db, `CREATE TABLE mig_lock_t (id int)`)
	exec(t, db, `DELETE FROM schema_migrations WHERE version LIKE '9001_%'`)
	t.Cleanup(func() {
		exec(t, db, `DROP TABLE IF EXISTS mig_lock_t, mig_lock_done`)
		exec(t, db, `DELETE FROM schema_migrations WHERE version LIKE '9001_%'`)
	})

	// The long transaction: holds ROW EXCLUSIVE on mig_lock_t (an uncommitted insert).
	long, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer long.Rollback(ctx) //nolint:errcheck
	if _, err := long.Exec(ctx, `INSERT INTO mig_lock_t VALUES (0)`); err != nil {
		t.Fatal(err)
	}

	const lockTimeout = 200 * time.Millisecond
	files := fstest.MapFS{"9001_lock_test.sql": {Data: []byte(
		"LOCK TABLE mig_lock_t IN SHARE ROW EXCLUSIVE MODE;\nCREATE TABLE mig_lock_done (x int);\n")}}
	var logs lockedBuffer
	opts := MigrateOptions{LockTimeout: lockTimeout, Attempts: 100, Backoff: 50 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(&logs, nil))}
	migDone := make(chan error, 1)
	go func() { _, err := db.migrateFrom(ctx, files, opts); migDone <- err }()

	// Writers arrive for 2 seconds while the long transaction stays open.
	time.Sleep(50 * time.Millisecond)
	var worst time.Duration
	writes := 0
	for start := time.Now(); time.Since(start) < 2*time.Second; {
		t0 := time.Now()
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_, err := db.Pool.Exec(wctx, `INSERT INTO mig_lock_t VALUES (1)`)
		cancel()
		if err != nil {
			t.Fatalf("writer: %v", err)
		}
		worst = max(worst, time.Since(t0))
		writes++
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case err := <-migDone:
		t.Fatalf("migration finished while the long transaction was open: %v", err)
	default:
	}
	if err := long.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-migDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("migration did not finish after the long transaction ended")
	}
	retries := strings.Count(logs.String(), "retrying")
	t.Logf("%d writes during the wait, slowest %s (lock timeout %s); migration retried %d times", writes, worst, lockTimeout, retries)
	if worst > lockTimeout+400*time.Millisecond {
		t.Fatalf("a writer waited %s behind the migration (lock timeout %s)", worst, lockTimeout)
	}
	if retries < 2 {
		t.Fatalf("want the migration to time out and retry while the long transaction was open, got %d retries", retries)
	}
	var applied bool
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '9001_lock_test')
		AND to_regclass('mig_lock_done') IS NOT NULL`).Scan(&applied); err != nil || !applied {
		t.Fatalf("migration not applied: %v %v", applied, err)
	}
}

// When the lock never comes within the attempts, the migration fails with the lock
// error (the server's startup retry then tries again later) and applies nothing.
func TestMigrationLockGivesUpAfterAttemptsDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	exec(t, db, `DROP TABLE IF EXISTS mig_lock_t2, mig_lock_done2`)
	exec(t, db, `CREATE TABLE mig_lock_t2 (id int)`)
	t.Cleanup(func() {
		exec(t, db, `DROP TABLE IF EXISTS mig_lock_t2, mig_lock_done2`)
		exec(t, db, `DELETE FROM schema_migrations WHERE version LIKE '9002_%'`)
	})
	long, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer long.Rollback(ctx) //nolint:errcheck
	if _, err := long.Exec(ctx, `INSERT INTO mig_lock_t2 VALUES (0)`); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"9002_lock_test.sql": {Data: []byte(
		"LOCK TABLE mig_lock_t2 IN SHARE ROW EXCLUSIVE MODE;\nCREATE TABLE mig_lock_done2 (x int);\n")}}
	_, err = db.migrateFrom(ctx, files, MigrateOptions{LockTimeout: 100 * time.Millisecond, Attempts: 3, Backoff: 10 * time.Millisecond})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" || !strings.Contains(err.Error(), "attempt 3 of 3") {
		t.Fatalf("want lock_not_available after 3 attempts, got %v", err)
	}
	var exists bool
	db.Pool.QueryRow(ctx, `SELECT to_regclass('mig_lock_done2') IS NOT NULL OR EXISTS (SELECT 1 FROM schema_migrations WHERE version = '9002_lock_test')`).Scan(&exists) //nolint:errcheck
	if exists {
		t.Fatal("a failed migration left changes behind")
	}
}

// A failed concurrent build leaves an invalid index. A different schema may
// already have a healthy index with the same name, earlier on search_path.
func TestMigrationIndexRecoveryDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	run := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	run("CREATE SCHEMA mig_other")
	defer run("DROP SCHEMA mig_other CASCADE")
	run("CREATE TABLE mig_other.unrelated (id int)")
	run("CREATE INDEX mig_shared ON mig_other.unrelated (id)")
	run("CREATE TABLE public.mig_target (id int)")
	defer run("DROP TABLE public.mig_target")
	run("SET search_path TO mig_other, public")
	defer run("RESET search_path")
	run("INSERT INTO mig_target VALUES (1), (1)")
	const stmt = "CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS mig_shared ON mig_target (id);"
	var pgErr *pgconn.PgError
	if _, err := conn.Exec(ctx, stmt); !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Fatalf("expected unique violation during index creation, got %v", err)
	}
	run("TRUNCATE mig_target")
	for range 2 {
		if err := applyWithoutTransaction(ctx, conn, "test.sql", stmt); err != nil {
			t.Fatal(err)
		}
		var valid int
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_index
		WHERE indexrelid IN (to_regclass('mig_other.mig_shared'), to_regclass('public.mig_shared'))
		AND indisvalid`).Scan(&valid); err != nil {
			t.Fatal(err)
		}
		if valid != 2 {
			t.Fatalf("expected both indexes to be valid after retry, got %d", valid)
		}
	}
}
