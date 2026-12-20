package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestStoragePause(t *testing.T) {
	for _, tc := range []struct{ elapsed, want time.Duration }{
		{time.Millisecond, 20 * time.Millisecond},
		{80 * time.Millisecond, 80 * time.Millisecond},
		{2 * time.Second, 500 * time.Millisecond},
	} {
		if got := storagePause(20*time.Millisecond, tc.elapsed); got != tc.want {
			t.Fatalf("elapsed %s: got %s, want %s", tc.elapsed, got, tc.want)
		}
	}
}

// Hold the first chunk after the upper ID has been read. A later start
// belongs in the next measurement, even when this pass crosses a page.
func TestStoragePassBoundDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ns := "storage-" + uuid.NewString()
	if err := db.EnsureNamespace(ctx, ns); err != nil {
		t.Fatal(err)
	}
	_, err := db.Pool.Exec(ctx, `INSERT INTO runs(run_id, ns, workflow_id, workflow_type,queue,status)
	SELECT gen_random_uuid(), $1, i::text, 'T','q','RUNNING' FROM generate_series(1,$2::int) i`, ns, storageChunk+1)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `LOCK TABLE steps IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- db.MeasureStorage(ctx, time.Millisecond) }()
	for {
		var waiting bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE relation='steps'::regclass AND NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("measurement ended before reading steps: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO runs(run_id, ns, workflow_id, workflow_type,queue,status)
	VALUES ('ffffffff-ffff-ffff-ffff-ffffffffffff',$1,'late','T','q','RUNNING')`, ns); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Exec(context.Background(), `DELETE FROM runs WHERE ns=$1`, ns)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	check := func(want int64) {
		t.Helper()
		var got int64
		if err := db.Pool.QueryRow(ctx, `SELECT open_runs FROM namespace_storage WHERE ns=$1`, ns).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("got %d open runs, want %d", got, want)
		}
	}
	check(storageChunk + 1)
	if err = db.MeasureStorage(ctx, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	check(storageChunk + 2)
}
