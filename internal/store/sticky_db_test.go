package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/sdk/api"
)

// stickyRun starts a run whose cache is held by owner (as after a completed task).
func stickyRun(t *testing.T, db *DB, ns, owner string) *RunRow {
	t.Helper()
	ctx := context.Background()
	r := newRun(ns, api.StatusRunning)
	if err := db.InTx(ctx, func(tx *Tx) error {
		if err := tx.InsertRun(ctx, r); err != nil {
			return err
		}
		return tx.FinishTaskBookkeeping(ctx, r.RunID, 1, nil, nil, owner, 1)
	}); err != nil {
		t.Fatal(err)
	}
	return r
}

func enqueue(t *testing.T, db *DB, r *RunRow) {
	t.Helper()
	ctx := context.Background()
	if err := db.InTx(ctx, func(tx *Tx) error { return tx.EnqueueWorkflowTask(ctx, r.NS, r.Queue, r.RunID) }); err != nil {
		t.Fatal(err)
	}
}

// A task of a cached run goes to its owner at once; other workers get it only after
// the sticky timeout (owner crashed or gone); the owner never takes others' tasks early.
func TestStickyRoutingDB(t *testing.T) {
	db := openTestDB(t, "store")
	db.StickyTimeout = 1500 * time.Millisecond
	ctx := context.Background()
	ns := "sticky-" + uuid.NewString()[:8]

	a := stickyRun(t, db, ns, "cache-A")
	enqueue(t, db, a)
	if _, err := db.ClaimWorkflowTask(ctx, ns, "q", "w-B", "cache-B", time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another worker took a sticky task before the timeout: %v", err)
	}
	task, err := db.ClaimWorkflowTask(ctx, ns, "q", "w-A", "cache-A", time.Minute)
	if err != nil || !task.StickyClaim || task.StickyPrev != "cache-A" {
		t.Fatalf("owner claim: %+v, %v", task, err)
	}
	if time.Since(task.ReadyAt) > time.Second || task.ReadyAt.After(time.Now()) {
		t.Fatalf("claim must restore ready_at to the enqueue time (queue latency), got %v", task.ReadyAt)
	}

	// Owner gone: B gets the task after the timeout, as a normal (full) claim.
	b := stickyRun(t, db, ns, "cache-A")
	enqueue(t, db, b)
	start := time.Now()
	var got *TaskRow
	for time.Since(start) < 5*time.Second {
		if got, err = db.ClaimWorkflowTask(ctx, ns, "q", "w-B", "cache-B", time.Minute); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got == nil || got.StickyClaim || got.StickyPrev != "cache-A" {
		t.Fatalf("fallback claim: %+v, %v", got, err)
	}
	if waited := time.Since(start); waited < 1300*time.Millisecond || waited > 3*time.Second {
		t.Fatalf("fallback after %v, want about the 1.5s sticky timeout", waited)
	}

	// A run without a cache owner is ready at once for anyone.
	c := newRun(ns, api.StatusRunning)
	if err := db.InTx(ctx, func(tx *Tx) error { return tx.InsertRun(ctx, c) }); err != nil {
		t.Fatal(err)
	}
	enqueue(t, db, c)
	if got, err := db.ClaimWorkflowTask(ctx, ns, "q", "w-B", "", time.Minute); err != nil || got.StickyPrev != "" {
		t.Fatalf("plain claim: %+v %v", got, err)
	}

	// A requeued (failed / lease lost) task is not sticky any more.
	d := stickyRun(t, db, ns, "cache-A")
	enqueue(t, db, d)
	td, err := db.ClaimWorkflowTask(ctx, ns, "q", "w-A", "cache-A", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InTx(ctx, func(tx *Tx) error {
		if err := tx.SetRunTaskError(ctx, d.RunID, &api.Error{Message: "x"}); err != nil {
			return err
		}
		return tx.RequeueTask(ctx, td, 0, true)
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := db.ClaimWorkflowTask(ctx, ns, "q", "w-B", "cache-B", time.Minute); err != nil || got.RunID != d.RunID || got.StickyPrev != "" {
		t.Fatalf("requeued task: %+v %v", got, err)
	}
	run, err := db.GetRun(ctx, d.RunID)
	if err != nil || run.StickyWorker != nil {
		t.Fatalf("a task error must clear the run's cache owner: %+v %v", run, err)
	}

	// Finishing a task with new work routes the next task to the new owner.
	e := stickyRun(t, db, ns, "")
	enqueue(t, db, e)
	te, err := db.ClaimWorkflowTask(ctx, ns, "q", "w-A", "cache-A", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	enqueue(t, db, e) // something happened while the task ran: rerun
	if err := db.InTx(ctx, func(tx *Tx) error {
		if err := tx.FinishTaskBookkeeping(ctx, e.RunID, 2, nil, nil, "cache-A", 1); err != nil {
			return err
		}
		return tx.FinishWorkflowTask(ctx, te)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimWorkflowTask(ctx, ns, "q", "w-B", "cache-B", time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rerun task not routed to its owner: %v", err)
	}
	if got, err := db.ClaimWorkflowTask(ctx, ns, "q", "w-A", "cache-A", time.Minute); err != nil || !got.StickyClaim || got.RunID != e.RunID {
		t.Fatalf("owner rerun claim: %+v %v", got, err)
	}
}

// Many workers racing for sticky and normal tasks: every task is claimed exactly once.
func TestStickyClaimRaceDB(t *testing.T) {
	db := openTestDB(t, "store")
	db.StickyTimeout = 300 * time.Millisecond
	ctx := context.Background()
	ns := "sticky-race-" + uuid.NewString()[:8]
	const runs = 200
	owners := []string{"c0", "c1", "c2", "c3", ""}
	for i := 0; i < runs; i++ {
		enqueue(t, db, stickyRun(t, db, ns, owners[i%len(owners)]))
	}
	var claimed sync.Map
	var dup, total atomic.Int64
	var wg sync.WaitGroup
	deadline := time.Now().Add(10 * time.Second)
	for w := 0; w < 12; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			id := owners[w%4] // c0..c3; workers 0,4,8 share a cache ID like replicas would not, worst case
			for total.Load() < runs && time.Now().Before(deadline) {
				task, err := db.ClaimWorkflowTask(ctx, ns, "q", "w", id, time.Minute)
				if errors.Is(err, ErrNotFound) {
					time.Sleep(10 * time.Millisecond)
					continue
				}
				if err != nil {
					t.Error(err)
					return
				}
				if _, loaded := claimed.LoadOrStore(task.ID, true); loaded {
					dup.Add(1)
				}
				total.Add(1)
			}
		}(w)
	}
	wg.Wait()
	if dup.Load() != 0 || total.Load() != runs {
		t.Fatalf("claimed %d of %d, %d twice", total.Load(), runs, dup.Load())
	}
}

// Staged bytes are capped per lease: over the cap is refused (nothing reserved), a
// lost lease is refused, and a new claim starts a new budget.
func TestReserveStagedBytesDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "stage-cap-" + uuid.NewString()[:8]
	r := stickyRun(t, db, ns, "")
	enqueue(t, db, r)
	task, err := db.ClaimWorkflowTask(ctx, ns, "q", "w", "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	tok := *task.LeaseToken
	if err := db.ReserveStagedBytes(ctx, ns, task.ID, tok, 600, 1000); err != nil {
		t.Fatal(err)
	}
	if err := db.ReserveStagedBytes(ctx, ns, task.ID, tok, 500, 1000); !errors.Is(err, ErrStageCap) {
		t.Fatalf("over the cap: %v", err)
	}
	if err := db.ReserveStagedBytes(ctx, ns, task.ID, tok, 400, 1000); err != nil {
		t.Fatalf("exactly the cap (refused bytes must not count): %v", err)
	}
	if err := db.ReserveStagedBytes(ctx, ns, task.ID, uuid.New(), 1, 1000); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong lease: %v", err)
	}
	if err := db.ReserveStagedBytes(ctx, ns, task.ID, tok, 1<<40, 0); err != nil {
		t.Fatalf("no cap: %v", err)
	}
	// Lease lost, claimed again: a fresh budget.
	if err := db.InTx(ctx, func(tx *Tx) error { return tx.RequeueTask(ctx, task, 0, false) }); err != nil {
		t.Fatal(err)
	}
	again, err := db.ClaimWorkflowTask(ctx, ns, "q", "w2", "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReserveStagedBytes(ctx, ns, again.ID, *again.LeaseToken, 1000, 1000); err != nil {
		t.Fatalf("new lease must have a new budget: %v", err)
	}
	if err := db.ReserveStagedBytes(ctx, ns, again.ID, tok, 1, 1000); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old lease after re-claim: %v", err)
	}
}

// Continuous cache hits must not indefinitely delay already eligible work.
func TestStickyBacklogDB(t *testing.T) {
	db := openTestDB(t, "store")
	db.StickyTimeout = time.Minute
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ns := "backlog-" + uuid.NewString()
	add := func(owner string) *RunRow {
		r := stickyRun(t, db, ns, owner)
		enqueue(t, db, r)
		return r
	}
	old := add("")
	own := add("owner")
	add("other")
	claim := func(ctx context.Context, want *RunRow, hit bool) {
		t.Helper()
		task, err := db.ClaimWorkflowTask(ctx, ns, "q", "w", "owner", time.Minute)
		if err != nil || task.RunID != want.RunID || task.StickyClaim != hit {
			t.Fatalf("want run %s, sticky=%v, got %+v (%v)", want.RunID, hit, task, err)
		}
	}
	claim(ctx, own, true)
	if _, err := db.Pool.Exec(ctx, "UPDATE tasks SET ready_at=now()-interval '2 minutes' WHERE run_id=$1", old.RunID); err != nil {
		t.Fatal(err)
	}
	next := add("owner")
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, "SELECT id FROM tasks WHERE run_id=$1 FOR UPDATE", old.RunID); err != nil {
		t.Fatal(err)
	}
	claim(ctx, next, true)
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE runs SET workflow_type='other' WHERE run_id=$1", old.RunID); err != nil {
		t.Fatal(err)
	}
	scoped := WithTaskScope(ctx, &api.AccessRole{Queues: []string{"q"}, WorkflowTypes: []string{"T"}})
	claim(scoped, add("owner"), true)
	claim(scoped, add(""), false)
	if _, err := db.ClaimWorkflowTask(scoped, ns, "q", "w", "owner", time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("only restricted or reserved tasks remain, got %v", err)
	}
	for range 8 {
		add("owner")
	}
	claim(ctx, old, false)

	// An overdue task can still be a cache hit for its original owner.
	for _, owner := range []string{"owner", "other"} {
		r := add(owner)
		if _, err := db.Pool.Exec(ctx, `UPDATE tasks SET ready_at=now()-interval '2 minutes',
			sticky_ready_at=now()-interval '3 minutes' WHERE run_id=$1`, r.RunID); err != nil {
			t.Fatal(err)
		}
		claim(ctx, r, owner == "owner")
	}
}

// A sticky poll can see all three candidates in the same snapshot. It must
// lock only the winner and leave the other tasks available to other pollers.
func TestWorkflowClaimLocksOneCandidateDB(t *testing.T) {
	db := openTestDB(t, "store")
	db.StickyTimeout = time.Minute
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ns := "one-claim-" + uuid.NewString()
	add := func(owner string) *RunRow {
		r := stickyRun(t, db, ns, owner)
		enqueue(t, db, r)
		return r
	}
	overdue := add("")
	cached := add("owner")
	shared := add("")
	// Rewrite the row before polling. The lease must use the current version
	// and continue to identify the task by its original ID.
	var id int64
	if err := db.Pool.QueryRow(ctx, "UPDATE tasks SET ready_at=now()-interval '2 minutes' WHERE run_id=$1 RETURNING id", overdue.RunID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	held, err := scanClaimed(tx.QueryRow(ctx, unscopedStickyClaimSQL, ns, "q", "first", time.Minute.Milliseconds(), "owner", db.StickyTimeout.Milliseconds()))
	if err != nil || held.ID != id || held.RunID != overdue.RunID || held.LeaseToken == nil {
		t.Fatalf("overdue claim: %+v %v", held, err)
	}
	for _, want := range []*RunRow{cached, shared} {
		got, err := db.ClaimWorkflowTask(ctx, ns, "q", "second", "owner", time.Minute)
		if err != nil || got.RunID != want.RunID {
			t.Fatalf("want %s while overdue task locked, got %+v %v", want.RunID, got, err)
		}
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := db.ClaimWorkflowTask(ctx, ns, "q", "third", "", time.Minute)
	if err != nil || got.ID != id || got.RunID != overdue.RunID || got.LeaseToken == nil || *got.LeaseToken == *held.LeaseToken {
		t.Fatalf("claim after rollback: %+v %v", got, err)
	}
}
