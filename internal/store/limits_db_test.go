package store

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/sdk/api"
)

func newRun(ns, status string) *RunRow {
	return &RunRow{RunID: uuid.New(), NS: ns, WorkflowID: "wf-" + uuid.NewString(), WorkflowType: "T", Queue: "q", Status: status}
}

var errRollback = errors.New("rollback on purpose")

// The open-run counter must equal the runs table after any mix of concurrent starts,
// queued starts, promotions, closes, continue-as-new, rolled-back transactions,
// deletes of open runs, and recounts running in the middle of it all.
func TestOpenRunCounterNeverDriftsDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "count-mix-" + uuid.NewString()[:8]
	var mu sync.Mutex
	open := map[uuid.UUID]string{} // run -> status, as this test believes
	pick := func() (uuid.UUID, string, bool) {
		mu.Lock()
		defer mu.Unlock()
		for id, st := range open {
			delete(open, id) // one goroutine owns it now
			return id, st, true
		}
		return uuid.Nil, "", false
	}
	put := func(id uuid.UUID, st string) { mu.Lock(); open[id] = st; mu.Unlock() }
	var ops [8]atomic.Int64
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := 0; g < 24; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 120; i++ {
				op := rand.IntN(8)
				var err error
				switch op {
				case 0, 1: // start RUNNING or QUEUED
					r := newRun(ns, []string{api.StatusRunning, api.StatusQueued}[op])
					err = db.InTx(ctx, func(tx *Tx) error { return tx.InsertRun(ctx, r) })
					if err == nil {
						put(r.RunID, r.Status)
					}
				case 2: // close (complete / terminate / time out)
					if id, _, ok := pick(); ok {
						err = db.InTx(ctx, func(tx *Tx) error {
							_, _, err := tx.SetRunClosed(ctx, id, []string{api.StatusCompleted, api.StatusTerminated, api.StatusTimedOut}[rand.IntN(3)], nil, nil)
							return err
						})
					}
				case 3: // continue-as-new: close and start in one transaction
					if id, _, ok := pick(); ok {
						next := newRun(ns, api.StatusRunning)
						err = db.InTx(ctx, func(tx *Tx) error {
							if _, _, err := tx.SetRunClosed(ctx, id, api.StatusContinuedAsNew, nil, nil); err != nil {
								return err
							}
							return tx.InsertRun(ctx, next)
						})
						if err == nil {
							put(next.RunID, api.StatusRunning)
						}
					}
				case 4: // QUEUED -> RUNNING (promotion): still open, no change
					if id, st, ok := pick(); ok {
						err = db.InTx(ctx, func(tx *Tx) error { return tx.SetRunStatus(ctx, id, api.StatusRunning) })
						if err == nil {
							st = api.StatusRunning
						}
						put(id, st)
					}
				case 5: // a start whose transaction fails after the insert: never counted
					r := newRun(ns, api.StatusRunning)
					if err2 := db.InTx(ctx, func(tx *Tx) error {
						if err := tx.InsertRun(ctx, r); err != nil {
							return err
						}
						return errRollback
					}); !errors.Is(err2, errRollback) {
						err = err2
					}
				case 6: // an open run deleted outright
					if id, st, ok := pick(); ok {
						err = db.InTx(ctx, func(tx *Tx) error {
							_, err := tx.tx.Exec(ctx, `DELETE FROM runs WHERE run_id = $1`, id)
							return err
						})
						if err != nil {
							put(id, st)
						}
					}
				case 7: // closed runs deleted (archive): no change
					err = db.InTx(ctx, func(tx *Tx) error {
						// Give each concurrent cleaner its own batch. Overlapping deletes
						// can deadlock before the test gets to check the counter.
						_, err := tx.tx.Exec(ctx, `WITH batch AS MATERIALIZED (
							SELECT run_id FROM runs WHERE ns = $1 AND closed_at IS NOT NULL
							ORDER BY run_id LIMIT 3 FOR UPDATE SKIP LOCKED
						)
						DELETE FROM runs USING batch WHERE runs.run_id = batch.run_id`, ns)
						return err
					})
				}
				if err != nil {
					t.Errorf("op %d: %v", op, err)
					return
				}
				ops[op].Add(1)
			}
		}()
	}
	var recounts atomic.Int64
	recountDone := make(chan struct{})
	go func() { // repair running in the middle of the load must not break the count
		defer close(recountDone)
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			if _, _, err := db.RecountOpenRuns(ctx, ns); err != nil {
				t.Errorf("recount: %v", err)
				return
			}
			recounts.Add(1)
		}
	}()
	wg.Wait()
	close(stop)
	<-recountDone
	counted, err := db.OpenRunCount(ctx, ns)
	if err != nil {
		t.Fatal(err)
	}
	real, err := db.CountOpenRunsSlow(ctx, ns)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	believed := int64(len(open))
	mu.Unlock()
	t.Logf("ops start=%d queued=%d close=%d can=%d promote=%d rollback=%d delete-open=%d delete-closed=%d recounts=%d; open runs %d",
		ops[0].Load(), ops[1].Load(), ops[2].Load(), ops[3].Load(), ops[4].Load(), ops[5].Load(), ops[6].Load(), ops[7].Load(), recounts.Load(), real)
	if counted != real || real != believed {
		t.Fatalf("counter %d, runs table %d, test believes %d", counted, real, believed)
	}
	drift, err := db.OpenRunDrift(ctx)
	if err != nil || drift[ns] != 0 {
		t.Fatalf("drift %v %v", drift, err)
	}
}

// A counter that was broken by hand is repaired by RecountOpenRuns.
func TestRecountOpenRunsRepairsDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "count-repair-" + uuid.NewString()[:8]
	for i := 0; i < 5; i++ {
		if err := db.InTx(ctx, func(tx *Tx) error { return tx.InsertRun(ctx, newRun(ns, api.StatusRunning)) }); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE namespace_open_runs SET n = n + 7 WHERE ns = $1 AND shard = (SELECT min(shard) FROM namespace_open_runs WHERE ns = $1)`, ns); err != nil {
		t.Fatal(err)
	}
	drift, _ := db.OpenRunDrift(ctx)
	if drift[ns] != 7 {
		t.Fatalf("want drift 7, got %v", drift)
	}
	before, after, err := db.RecountOpenRuns(ctx, ns)
	if err != nil || before != 12 || after != 5 {
		t.Fatalf("recount: before %d after %d %v", before, after, err)
	}
	if n, _ := db.OpenRunCount(ctx, ns); n != 5 {
		t.Fatalf("want 5 after recount, got %d", n)
	}
}

// The shared bucket never hands out more than burst + rate x time, however many
// callers race for it, and says how long to wait when it is empty.
func TestStartBucketDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "bucket-" + uuid.NewString()[:8]
	if _, _, limited, err := db.TakeStartTokens(ctx, ns, 5); err != nil || limited {
		t.Fatalf("no limit set: want unlimited, got limited=%v %v", limited, err)
	}
	rate, burst := 200.0, 20
	if err := db.SetNamespaceLimits(ctx, ns, api.NamespaceLimits{MaxStartRate: &rate, StartBurst: &burst}); err != nil {
		t.Fatal(err)
	}
	var granted atomic.Int64
	var calls atomic.Int64
	began := time.Now()
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for first := true; first || time.Since(began) < time.Second; first = false {
				n, _, limited, err := db.TakeStartTokens(ctx, ns, 3)
				if err != nil || !limited {
					t.Errorf("take: %v limited=%v", err, limited)
					return
				}
				granted.Add(int64(n))
				calls.Add(1)
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(began).Seconds()
	maxAllowed := float64(burst) + rate*elapsed
	t.Logf("granted %d tokens in %.2fs over %d calls (max allowed %.0f)", granted.Load(), elapsed, calls.Load(), maxAllowed)
	// The burst is available from the start. Beyond that, callers can
	// miss refills while the bucket sits full on a busy machine.
	if float64(granted.Load()) > maxAllowed+1 || granted.Load() < int64(burst) {
		t.Fatalf("granted %d, want at least the burst %d and at most %.0f", granted.Load(), burst, maxAllowed)
	}

	// A newer timestamp can be observed after waiting for another
	// transaction. With no available tokens the wait is exactly 1/rate.
	if _, err := db.Pool.Exec(ctx, `UPDATE namespace_start_buckets
		SET tokens=0, updated_at=clock_timestamp()+interval '1 minute' WHERE ns=$1`, ns); err != nil {
		t.Fatal(err)
	}
	if n, wait, limited, err := db.TakeStartTokens(ctx, ns, 3); err != nil || !limited || n != 0 || wait != 5*time.Millisecond {
		t.Fatalf("empty bucket at 200/s: granted=%d wait=%v limited=%v err=%v", n, wait, limited, err)
	}

	// Move the bucket clock back instead of assuming a minimum request
	// rate. At one token per 100s the next whole token is 75s away.
	rate = 0.01
	if err := db.SetNamespaceLimits(ctx, ns, api.NamespaceLimits{MaxStartRate: &rate, StartBurst: &burst}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ seconds, want int }{{525, 5}, {1025, 10}, {3025, burst}} {
		if _, err := db.Pool.Exec(ctx, `UPDATE namespace_start_buckets
			SET tokens=0, updated_at=clock_timestamp()-($2 * interval '1 second') WHERE ns=$1`, ns, tc.seconds); err != nil {
			t.Fatal(err)
		}
		granted.Store(0)
		for range 16 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				n, wait, limited, err := db.TakeStartTokens(ctx, ns, 3)
				if err != nil || !limited || n < 0 || n > 3 || (n == 0 && (wait <= 0 || wait > 100*time.Second)) {
					t.Errorf("take: granted=%d wait=%v limited=%v err=%v", n, wait, limited, err)
				}
				granted.Add(int64(n))
			}()
		}
		wg.Wait()
		if got := granted.Load(); got != int64(tc.want) {
			t.Fatalf("after %ds granted %d, want %d", tc.seconds, got, tc.want)
		}
	}
	// Clearing the limit makes the bucket unlimited again.
	if err := db.SetNamespaceLimits(ctx, ns, api.NamespaceLimits{}); err != nil {
		t.Fatal(err)
	}
	if _, _, limited, _ := db.TakeStartTokens(ctx, ns, 1); limited {
		t.Fatal("cleared limit must be unlimited")
	}
}

func TestNamespaceLimitsRoundTripDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	rate, burst, open, bytes := 2.5, 4, int64(10), int64(1<<30)
	ns := "limits-rt-" + uuid.NewString()[:8]
	in := api.NamespaceLimits{MaxStartRate: &rate, StartBurst: &burst, MaxOpenRuns: &open, MaxStorageBytes: &bytes}
	if err := db.SetNamespaceLimits(ctx, ns, in); err != nil {
		t.Fatal(err)
	}
	snap, err := db.NamespaceLimits(ctx, ns)
	if err != nil || !snap.Limited() || *snap.Limits.MaxStartRate != rate || *snap.Limits.StartBurst != burst ||
		*snap.Limits.MaxOpenRuns != open || *snap.Limits.MaxStorageBytes != bytes || snap.StorageBytes != nil {
		t.Fatalf("round trip: %+v %v", snap, err)
	}
	if snap, err := db.NamespaceLimits(ctx, "no-such-ns"); err != nil || snap.Limited() {
		t.Fatalf("missing namespace: %+v %v", snap, err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_storage (ns, measured_at, open_runs, closed_runs, active_bytes, retained_bytes, events)
		VALUES ($1, now(), 0, 0, 100, 23, 0)`, ns); err != nil {
		t.Fatal(err)
	}
	if snap, _ := db.NamespaceLimits(ctx, ns); snap.StorageBytes == nil || *snap.StorageBytes != 123 {
		t.Fatalf("storage bytes: %+v", snap)
	}
}

func TestOpenRunGaugesDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "gauges-" + uuid.NewString()
	add := func(namespace, status, kind string) {
		t.Helper()
		r := newRun(namespace, status)
		if err := db.InTx(ctx, func(tx *Tx) error {
			if err := tx.InsertRun(ctx, r); err != nil {
				return err
			}
			if kind != "" {
				_, err := tx.tx.Exec(ctx, `UPDATE runs SET task_error=jsonb_build_object('type',$2::text) WHERE run_id=$1`, r.RunID, kind)
				return err
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(running, queued, blocked int) {
		t.Helper()
		g, err := db.Gauges(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for status, want := range map[string]int{api.StatusRunning: running, api.StatusQueued: queued} {
			if got, ok := g.Open[[2]string{ns, status}]; got != want || ok != (want > 0) {
				t.Fatalf("%s got %d present=%v, want %d", status, got, ok, want)
			}
		}
		if got, ok := g.Blocked[ns]; got != blocked || ok != (running+queued > 0) {
			t.Fatalf("blocked got %d present=%v, want %d", got, ok, blocked)
		}
	}
	add(ns+"-other", api.StatusRunning, "NonDeterminism")
	add(ns, api.StatusQueued, "NonDeterminism")
	check(0, 1, 1)
	add(ns, api.StatusRunning, "Other")
	add(ns, api.StatusRunning, "NonDeterminism")
	check(2, 1, 2)
	if _, err := db.Pool.Exec(ctx, `UPDATE runs SET status='RUNNING' WHERE ns=$1 AND status='QUEUED'`, ns); err != nil {
		t.Fatal(err)
	}
	check(3, 0, 2)
	if _, err := db.Pool.Exec(ctx, `UPDATE runs SET status='COMPLETED', closed_at=now() WHERE ns=$1 AND task_error->>'type'='NonDeterminism'`, ns); err != nil {
		t.Fatal(err)
	}
	check(1, 0, 0)
	if _, err := db.Pool.Exec(ctx, `DELETE FROM runs WHERE ns=$1`, ns); err != nil {
		t.Fatal(err)
	}
	check(0, 0, 0)
}
