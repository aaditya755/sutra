package store

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/migrations"
)

// Migration 0019 (per-table autovacuum settings) must not block writes: it takes
// SHARE UPDATE EXCLUSIVE, which does not conflict with the ROW EXCLUSIVE lock of
// INSERT/UPDATE/DELETE. The test re-applies the real file while 16 writers hit every
// hot table and a long transaction holds uncommitted writes on them; the migration
// must finish at once and no writer may wait. (Mutation check: a migration that takes
// SHARE ROW EXCLUSIVE instead waits behind the long transaction, retries, and the
// test fails.)
func TestAutovacuumMigrationDoesNotBlockWritesDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	body, err := migrations.FS.ReadFile("0019_autovacuum.sql")
	if err != nil {
		t.Fatal(err)
	}
	runAutovacuumMigrationTest(t, db, string(body))

	var opts string
	if err := db.Pool.QueryRow(ctx, `SELECT array_to_string(reloptions, ',') FROM pg_class WHERE oid = 'tasks'::regclass`).Scan(&opts); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"autovacuum_vacuum_scale_factor=0", "autovacuum_vacuum_threshold=2000", "autovacuum_vacuum_cost_delay=0"} {
		if !strings.Contains(opts, want) {
			t.Fatalf("tasks reloptions %q lack %s", opts, want)
		}
	}
	for _, table := range HotTables {
		var n int
		if err := db.Pool.QueryRow(ctx, `SELECT coalesce(array_length(reloptions, 1), 0) FROM pg_class WHERE oid = $1::regclass`, table).Scan(&n); err != nil || n == 0 {
			t.Fatalf("%s has no per-table settings (%v)", table, err)
		}
	}
}

func runAutovacuumMigrationTest(t *testing.T, db *DB, sql string) {
	t.Helper()
	ctx := context.Background()
	version := "9019_autovacuum_again"
	exec(t, db, `DELETE FROM schema_migrations WHERE version = '`+version+`'`)
	t.Cleanup(func() { exec(t, db, `DELETE FROM schema_migrations WHERE version = '`+version+`'`) })
	for _, table := range HotTables {
		exec(t, db, `ALTER TABLE `+table+` RESET (autovacuum_vacuum_scale_factor, autovacuum_vacuum_threshold, autovacuum_analyze_scale_factor)`)
	}

	// The long transaction: uncommitted writes on runs, steps and tasks.
	long, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer long.Rollback(ctx) //nolint:errcheck
	run := newRun("autovac-"+uuid.NewString()[:8], "RUNNING")
	if _, err := long.Exec(ctx, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status) VALUES ($1, $2, $3, 'T', 'q', 'RUNNING')`,
		run.RunID, run.NS, run.WorkflowID); err != nil {
		t.Fatal(err)
	}
	if _, err := long.Exec(ctx, `INSERT INTO steps (run_id, seq, kind, name, status) VALUES ($1, 1, 'activity', 'A', 'SCHEDULED')`, run.RunID); err != nil {
		t.Fatal(err)
	}
	if _, err := long.Exec(ctx, `INSERT INTO tasks (ns, queue, kind, run_id) VALUES ($1, 'q', 'workflow', $2)`, run.NS, run.RunID); err != nil {
		t.Fatal(err)
	}

	// Writers on the hot tables until the migration is done.
	stop := make(chan struct{})
	var worst atomic.Int64
	var writes atomic.Int64
	var wg sync.WaitGroup
	ns := "autovac-w-" + uuid.NewString()[:8]
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				id := uuid.New()
				t0 := time.Now()
				wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				_, err := db.Pool.Exec(wctx, `WITH r AS (INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status)
						VALUES ($1, $2, $3, 'T', 'q', 'RUNNING') RETURNING run_id),
					s AS (INSERT INTO steps (run_id, seq, kind, name, status) SELECT run_id, 1, 'activity', 'A', 'SCHEDULED' FROM r),
					k AS (INSERT INTO tasks (ns, queue, kind, run_id) SELECT $2, 'q', 'workflow', run_id FROM r RETURNING id)
					DELETE FROM tasks WHERE id IN (SELECT id FROM k)`, id, ns, id.String())
				cancel()
				if err != nil {
					t.Errorf("writer: %v", err)
					return
				}
				d := int64(time.Since(t0))
				for {
					cur := worst.Load()
					if d <= cur || worst.CompareAndSwap(cur, d) {
						break
					}
				}
				writes.Add(1)
			}
		}(w)
	}
	time.Sleep(200 * time.Millisecond)
	began := time.Now()
	_, err = db.migrateFrom(ctx, fstest.MapFS{version + ".sql": {Data: []byte(sql)}},
		MigrateOptions{LockTimeout: 500 * time.Millisecond, Attempts: 3, Backoff: 50 * time.Millisecond})
	took := time.Since(began)
	time.Sleep(200 * time.Millisecond)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatalf("migration with a long writing transaction open: %v (took %s)", err, took)
	}
	t.Logf("migration took %s with a long writer open; %d writes meanwhile, slowest %s", took.Round(time.Millisecond),
		writes.Load(), time.Duration(worst.Load()).Round(time.Millisecond))
	if took > time.Second {
		t.Fatalf("migration took %s: it waited for a lock", took)
	}
	if w := time.Duration(worst.Load()); w > 300*time.Millisecond {
		t.Fatalf("a writer waited %s", w)
	}
}
