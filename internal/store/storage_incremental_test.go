package store

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/debrajrout/sutra/sdk/api"
)

func settleStorage(t *testing.T, d time.Duration) {
	old := storageSettle
	storageSettle = d
	t.Cleanup(func() { storageSettle = old })
}

func storageNS(t *testing.T, db *DB) string {
	t.Helper()
	ns := "storage-" + uuid.NewString()
	if err := db.EnsureNamespace(t.Context(), ns); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `DELETE FROM runs WHERE ns = $1`, ns)
	})
	return ns
}

// addRuns inserts n runs with one step, signal and event each. A closed run closed `ago` before now.
func addRuns(t *testing.T, db *DB, ns string, n int, closed bool, ago time.Duration) {
	t.Helper()
	status := "RUNNING"
	if closed {
		status = "COMPLETED"
	}
	if _, err := db.Pool.Exec(t.Context(), `WITH r AS (
		INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, input, closed_at)
		SELECT gen_random_uuid(), $1, gen_random_uuid()::text, 'T', 'q', $3::text, convert_to(repeat('x', i % 50), 'UTF8'),
			CASE WHEN $4 THEN clock_timestamp() - $5::bigint * interval '1 microsecond' END
		FROM generate_series(1, $2::int) i RETURNING run_id
	), s AS (INSERT INTO steps (run_id, seq, kind, name, status, output) SELECT run_id, 0, 'activity', 'a', 'COMPLETED', 'abc' FROM r
	), g AS (INSERT INTO signals (run_id, name, payload) SELECT run_id, 's', 'hello' FROM r)
	INSERT INTO run_events (run_id, type, details) SELECT run_id, 'X', '{"a":1}' FROM r`, ns, n, status, closed, ago.Microseconds()); err != nil {
		t.Fatal(err)
	}
}

func stored(t *testing.T, db *DB, ns string) [5]int64 {
	t.Helper()
	var v [5]int64
	if err := db.Pool.QueryRow(t.Context(), `SELECT open_runs, closed_runs, active_bytes, retained_bytes, events FROM namespace_storage WHERE ns = $1`, ns).
		Scan(&v[0], &v[1], &v[2], &v[3], &v[4]); err != nil {
		t.Fatal(err)
	}
	return v
}

// fullWalk is the beta.5 calculation, written out separately from sutra_run_size.
func fullWalk(t *testing.T, db *DB, ns string) [5]int64 {
	t.Helper()
	var v [5]int64
	if err := db.Pool.QueryRow(t.Context(), `WITH z AS (SELECT r.closed_at IS NULL AS open,
			coalesce(octet_length(r.input), 0) + coalesce(octet_length(r.result), 0) + coalesce(octet_length(r.state), 0)
				+ coalesce(pg_column_size(r.error), 0) + coalesce(pg_column_size(r.task_error), 0) + 200
			+ coalesce((SELECT sum(coalesce(octet_length(s.input), 0) + coalesce(octet_length(s.output), 0)
				+ coalesce(octet_length(s.heartbeat), 0) + coalesce(pg_column_size(s.error), 0)
				+ coalesce(pg_column_size(s.options), 0) + 100) FROM steps s WHERE s.run_id = r.run_id), 0)
			+ coalesce((SELECT sum(coalesce(octet_length(g.payload), 0) + 60) FROM signals g WHERE g.run_id = r.run_id), 0)
			+ coalesce((SELECT sum(coalesce(pg_column_size(details), 0) + 60) FROM run_events ev WHERE ev.run_id = r.run_id), 0) AS bytes,
			(SELECT count(*) FROM run_events ev WHERE ev.run_id = r.run_id) AS events
		FROM runs r WHERE r.ns = $1)
		SELECT count(*) FILTER (WHERE open), count(*) FILTER (WHERE NOT open), coalesce(sum(bytes) FILTER (WHERE open), 0)::bigint,
			coalesce(sum(bytes) FILTER (WHERE NOT open), 0)::bigint, coalesce(sum(events), 0)::bigint FROM z`, ns).
		Scan(&v[0], &v[1], &v[2], &v[3], &v[4]); err != nil {
		t.Fatal(err)
	}
	return v
}

func measureAndCompare(t *testing.T, db *DB, ns, step string) {
	t.Helper()
	if err := db.MeasureStorage(t.Context(), 0); err != nil {
		t.Fatalf("%s: %v", step, err)
	}
	if got, want := stored(t, db, ns), fullWalk(t, db, ns); got != want {
		t.Fatalf("%s: got %v, want %v (open, closed, active, retained, events)", step, got, want)
	}
}

func TestStorageMatchesFullWalkDB(t *testing.T) {
	db := openTestDB(t, "store")
	ns := storageNS(t, db)
	measureAndCompare(t, db, ns, "empty")
	addRuns(t, db, ns, 2*storageChunk, true, time.Hour) // a whole number of chunks
	addRuns(t, db, ns, storageChunk+7, false, 0)
	addRuns(t, db, ns, storageChunk+3, true, 0) // too recent to save
	measureAndCompare(t, db, ns, "first")
	measureAndCompare(t, db, ns, "unchanged")

	var saved int64
	if err := db.Pool.QueryRow(t.Context(), `SELECT runs FROM closed_run_storage WHERE ns = $1`, ns).Scan(&saved); err != nil || saved != 2*storageChunk {
		t.Fatalf("saved %d runs, want %d: %v", saved, 2*storageChunk, err)
	}
	// Delete some saved, some recent and some open runs.
	if _, err := db.Pool.Exec(t.Context(), `DELETE FROM runs WHERE ns = $1 AND abs(hashtext(run_id::text)) % 3 = 0`, ns); err != nil {
		t.Fatal(err)
	}
	measureAndCompare(t, db, ns, "after deletes")
	if _, err := db.Pool.Exec(t.Context(), `UPDATE runs SET status = 'COMPLETED', closed_at = now() WHERE ns = $1 AND closed_at IS NULL`, ns); err != nil {
		t.Fatal(err)
	}
	measureAndCompare(t, db, ns, "after closes")
	if _, err := db.Pool.Exec(t.Context(), `DELETE FROM runs WHERE ns = $1`, ns); err != nil {
		t.Fatal(err)
	}
	measureAndCompare(t, db, ns, "after deleting all")
	var left int
	if err := db.Pool.QueryRow(t.Context(), `SELECT count(*) FROM closed_run_deletions WHERE ns = $1`, ns).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d deletion records left: %v", left, err)
	}
}

// Old closed runs must not be read again. That reading is what filled the disk in the VM run.
func TestStorageReadsClosedRunsOnceDB(t *testing.T) {
	db := openTestDB(t, "store")
	ns := storageNS(t, db)
	addRuns(t, db, ns, 50, true, time.Hour)
	measureAndCompare(t, db, ns, "first")
	before := stored(t, db, ns)
	if _, err := db.Pool.Exec(t.Context(), `UPDATE steps SET output = convert_to(repeat('y', 5000), 'UTF8') WHERE run_id IN (SELECT run_id FROM runs WHERE ns = $1)`, ns); err != nil {
		t.Fatal(err)
	}
	if err := db.MeasureStorage(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if got := stored(t, db, ns); got != before {
		t.Fatalf("closed runs were read again: %v, then %v", before, got)
	}
}

// A close can commit after a close with a later closed_at. It must not be skipped.
func TestStorageLateCommitDB(t *testing.T) {
	settleStorage(t, 0)
	db := openTestDB(t, "store")
	ns := storageNS(t, db)
	addRuns(t, db, ns, 1, false, 0)
	tx, err := db.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background()) //nolint:errcheck
	if _, err := tx.Exec(t.Context(), `UPDATE runs SET status = 'COMPLETED', closed_at = now() WHERE ns = $1`, ns); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	addRuns(t, db, ns, 5, true, 0) // closed later, committed first
	if err := db.MeasureStorage(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	measureAndCompare(t, db, ns, "after the late commit")
}

// A delete that is still uncommitted during a pass is counted, then subtracted.
func TestStorageDeleteDuringPassDB(t *testing.T) {
	db := openTestDB(t, "store")
	ns := storageNS(t, db)
	addRuns(t, db, ns, 20, true, time.Hour)
	tx, err := db.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background()) //nolint:errcheck
	if _, err := tx.Exec(t.Context(), `DELETE FROM runs WHERE run_id IN (SELECT run_id FROM runs WHERE ns = $1 LIMIT 5)`, ns); err != nil {
		t.Fatal(err)
	}
	measureAndCompare(t, db, ns, "delete uncommitted")
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	measureAndCompare(t, db, ns, "delete committed")
}

// Runs are started, closed and deleted while passes run back to back, some cut short.
func TestStorageUnderChurnDB(t *testing.T) {
	settleStorage(t, 0)
	db := openTestDB(t, "store")
	ns := storageNS(t, db)
	addRuns(t, db, ns, 3*storageChunk, true, time.Minute)
	ctx, stop := context.WithTimeout(t.Context(), 6*time.Second)
	defer stop()
	var wg sync.WaitGroup
	var changed, passes, cut atomic.Int64
	for w := range 8 {
		wg.Go(func() {
			for ctx.Err() == nil {
				err := pgx.BeginFunc(context.Background(), db.Pool, func(tx pgx.Tx) error {
					q := []string{
						`INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, input) VALUES (gen_random_uuid(), $1, gen_random_uuid()::text, 'T', 'q', 'RUNNING', 'abcdef')`,
						`UPDATE runs SET status = 'COMPLETED', closed_at = now(), result = 'xyz' WHERE run_id = (SELECT run_id FROM runs WHERE ns = $1 AND closed_at IS NULL LIMIT 1 FOR UPDATE SKIP LOCKED)`,
						`DELETE FROM runs WHERE run_id IN (SELECT run_id FROM runs WHERE ns = $1 AND closed_at IS NOT NULL ORDER BY random() LIMIT 2 FOR UPDATE SKIP LOCKED)`,
					}[(w+rand.IntN(3))%3]
					if _, err := tx.Exec(context.Background(), q, ns); err != nil {
						return err
					}
					time.Sleep(time.Duration(rand.IntN(15)) * time.Millisecond) // hold the transaction open
					return nil
				})
				if err != nil {
					t.Error(err)
					return
				}
				changed.Add(1)
			}
		})
	}
	for ctx.Err() == nil {
		pctx, cancel := context.WithTimeout(t.Context(), time.Duration(5+rand.IntN(300))*time.Millisecond)
		if err := db.MeasureStorage(pctx, 0); err != nil {
			cut.Add(1)
			if pctx.Err() == nil {
				t.Errorf("pass failed: %v", err)
			}
		} else {
			passes.Add(1)
		}
		cancel()
	}
	wg.Wait()
	measureAndCompare(t, db, ns, fmt.Sprintf("after %d changes, %d passes and %d cut short", changed.Load(), passes.Load(), cut.Load()))
	t.Logf("changes=%d passes=%d cut=%d", changed.Load(), passes.Load(), cut.Load())
}

// Many servers asking at once and again later must share one schedule.
func TestStorageSharedScheduleDB(t *testing.T) {
	db := openTestDB(t, "store")
	ns := storageNS(t, db)
	at := func() (at time.Time) {
		t.Helper()
		if err := db.Pool.QueryRow(t.Context(), `SELECT measured_at FROM namespace_storage WHERE ns = $1`, ns).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if err := db.MeasureStorage(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	first := at()
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			wait, err := db.MeasureStorageIfDue(t.Context(), 0, time.Hour)
			if err != nil || wait <= 0 || wait > time.Hour {
				t.Errorf("wait=%s err=%v", wait, err)
			}
		})
	}
	wg.Wait()
	if got := at(); !got.Equal(first) {
		t.Fatalf("measured again after %s", got.Sub(first))
	}
	if _, err := db.Pool.Exec(t.Context(), `UPDATE namespace_storage SET measured_at = now() - interval '61 minutes'`); err != nil {
		t.Fatal(err)
	}
	if wait, err := db.MeasureStorageIfDue(t.Context(), 0, time.Hour); err != nil || wait != time.Hour || time.Since(at()) > time.Minute {
		t.Fatalf("overdue: wait=%s err=%v measured=%s", wait, err, at())
	}
}

// With a long interval, storage over time must count the whole gap between measurements.
func TestStorageByteHoursLongIntervalDB(t *testing.T) {
	db := openTestDB(t, "store")
	ns := storageNS(t, db)
	for _, tc := range []struct {
		interval, gap time.Duration
		hours         int64
	}{{time.Hour, 24 * time.Hour, 2}, {24 * time.Hour, 24 * time.Hour, 24}, {24 * time.Hour, 200 * time.Hour, 48}} {
		if _, err := db.Pool.Exec(t.Context(), `UPDATE namespace_storage SET measured_at = now() - interval '300 hours'`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(t.Context(), `INSERT INTO namespace_storage (ns, measured_at, open_runs, closed_runs, active_bytes, retained_bytes, events)
			VALUES ($1, now() - $2::bigint * interval '1 second', 0, 0, 0, 2000000, 0)
			ON CONFLICT (ns) DO UPDATE SET measured_at = EXCLUDED.measured_at, retained_bytes = EXCLUDED.retained_bytes`, ns, int64(tc.gap.Seconds())); err != nil {
			t.Fatal(err)
		}
		db.Usage.take()
		if _, err := db.MeasureStorageIfDue(t.Context(), 0, tc.interval); err != nil {
			t.Fatal(err)
		}
		var got int64
		for k, v := range db.Usage.take() {
			if k.ns == ns && k.metric == api.UsageStorageRetainedByteHours {
				got += v
			}
		}
		if want := tc.hours * 1_000_000; got < want-1000 || got > want+1000 {
			t.Fatalf("interval %s, gap %s: %d byte-hours, want about %d", tc.interval, tc.gap, got, want)
		}
	}
}

func TestForgetStorageTotalsDB(t *testing.T) {
	db := openTestDB(t, "store")
	ns := storageNS(t, db)
	addRuns(t, db, ns, 10, true, time.Hour)
	measureAndCompare(t, db, ns, "first")
	count := func() (n int) {
		t.Helper()
		if err := db.Pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM closed_run_storage) + (SELECT count(*) FROM closed_run_deletions)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := db.ForgetStorageTotals(t.Context()); err != nil || count() == 0 {
		t.Fatalf("recent totals were cleared: %v", err)
	}
	if _, err := db.Pool.Exec(t.Context(), `UPDATE closed_run_storage SET updated_at = now() - interval '8 days'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(t.Context(), `DELETE FROM runs WHERE run_id IN (SELECT run_id FROM runs WHERE ns = $1 LIMIT 3)`, ns); err != nil {
		t.Fatal(err)
	}
	if err := db.ForgetStorageTotals(t.Context()); err != nil || count() != 0 {
		t.Fatalf("old totals left: %d %v", count(), err)
	}
	measureAndCompare(t, db, ns, "switched on again")
}

// A cancelled namespace deletion keeps its totals right. A purge leaves nothing behind.
func TestStorageNamespacePurgeDB(t *testing.T) {
	db := openTestDB(t, "store")
	ns := storageNS(t, db)
	addRuns(t, db, ns, 10, true, time.Hour)
	measureAndCompare(t, db, ns, "first")
	set := func(q string) {
		t.Helper()
		if _, err := db.Pool.Exec(t.Context(), q, ns); err != nil {
			t.Fatal(err)
		}
	}
	set(`UPDATE namespaces SET deletion_protected = false, deleting_at = now() WHERE name = $1`)
	set(`DELETE FROM runs WHERE run_id IN (SELECT run_id FROM runs WHERE ns = $1 LIMIT 4)`)
	set(`UPDATE namespaces SET deleting_at = NULL WHERE name = $1`)
	measureAndCompare(t, db, ns, "deletion cancelled")
	set(`UPDATE namespaces SET deletion_protected = false, deleting_at = now(), purge_started_at = now() WHERE name = $1`)
	if err := db.FinishNamespaceDeletion(t.Context(), ns); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.Pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM closed_run_storage WHERE ns = $1) + (SELECT count(*) FROM closed_run_deletions WHERE ns = $1)`, ns).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left: %v", left, err)
	}
}
