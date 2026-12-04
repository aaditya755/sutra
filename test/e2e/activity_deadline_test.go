//go:build e2e

package e2e

import (
	"errors"
	"fmt"
	"io/fs"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/migrations"
)

func TestScheduleToClose(t *testing.T) {
	queue := uniq(t)
	startWorker(t, queue, "deadline-worker")
	for _, tc := range []struct {
		name, activityQueue string
		starts              int
	}{
		{"queued", uniq(t), 0}, {"heartbeating", queue, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uniq(t)
			run := start(t, queue, id, "LongWF", map[string]any{"total_ms": 1200, "hb_timeout_ms": 800, "seconds": 10, "activity_queue": tc.activityQueue})
			assertFailType(t, result(t, run, nil, 8*time.Second), "ScheduleToCloseTimeout")
			var elapsed float64
			var heartbeated bool
			if err := db.QueryRow(bg, `SELECT extract(epoch FROM closed_at-scheduled_at),last_heartbeat_at IS NOT NULL FROM steps WHERE run_id=$1 AND kind='activity'`, run.RunID).Scan(&elapsed, &heartbeated); err != nil {
				t.Fatal(err)
			}
			if elapsed < 1.2 || elapsed > 4 {
				t.Fatalf("1.2s budget closed after %.3fs", elapsed)
			}
			if heartbeated != (tc.starts > 0) {
				t.Fatalf("unexpected heartbeat state %v", heartbeated)
			}
			starts := count(ledger(t, id), func(r ledgerRow) bool { return r.Note == "start from 0" })
			if starts != tc.starts {
				t.Fatalf("started %d times, want %d", starts, tc.starts)
			}
			t.Logf("budget=1.2s recorded terminal after %.3fs; starts=%d", elapsed, starts)
		})
	}
	t.Run("worker-loss-and-retry", func(t *testing.T) {
		q := uniq(t)
		w := startWorker(t, q, "lost-worker")
		id := uniq(t)
		run := start(t, q, id, "LongWF", map[string]any{"total_ms": 3500, "hb_timeout_ms": 700, "seconds": 15, "max_tries": 8})
		waitLedger(t, id, 5*time.Second, func(r ledgerRow) bool { return r.Worker == "lost-worker" })
		w.kill()
		startWorker(t, q, "replacement")
		assertFailType(t, result(t, run, nil, 8*time.Second), "ScheduleToCloseTimeout")
		var elapsed float64
		var attempt int
		if err := db.QueryRow(bg, `SELECT extract(epoch FROM closed_at-scheduled_at),attempt FROM steps WHERE run_id=$1 AND kind='activity'`, run.RunID).Scan(&elapsed, &attempt); err != nil {
			t.Fatal(err)
		}
		if attempt != 2 || elapsed < 3.5 || elapsed > 5.5 {
			t.Fatalf("attempt=%d elapsed=%.3fs", attempt, elapsed)
		}
		t.Logf("budget=3.5s across %d attempts; terminal after %.3fs", attempt, elapsed)
	})
	t.Run("success-before-deadline", func(t *testing.T) {
		id := uniq(t)
		run := start(t, queue, id, "LongWF", map[string]any{"total_ms": 3500, "seconds": 1, "hb_timeout_ms": 800})
		var who string
		if err := result(t, run, &who, 6*time.Second); err != nil || who != "deadline-worker" {
			t.Fatalf("on-time activity returned %q, %v", who, err)
		}
	})
	t.Run("late-claim-before-reaper", func(t *testing.T) {
		aq := uniq(t)
		run := start(t, queue, uniq(t), "LongWF", map[string]any{"total_ms": 1200, "seconds": 1, "activity_queue": aq})
		var deadline time.Time
		for end := time.Now().Add(3 * time.Second); ; {
			err := db.QueryRow(bg, `SELECT schedule_deadline FROM tasks WHERE run_id=$1 AND kind='activity'`, run.RunID).Scan(&deadline)
			if err == nil {
				break
			}
			if !errors.Is(err, pgx.ErrNoRows) || time.Now().After(end) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		guard, err := db.Begin(bg)
		if err != nil {
			t.Fatal(err)
		}
		defer guard.Rollback(bg)
		if _, err := guard.Exec(bg, "SELECT run_id FROM runs WHERE run_id=$1 FOR UPDATE", run.RunID); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Until(deadline) + 30*time.Millisecond)
		storage := &store.DB{Pool: db}
		if _, err := storage.ClaimActivityTask(bg, "default", aq, "late-worker"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("late claim: %v", err)
		}
		var stillQueued bool
		if err := guard.QueryRow(bg, `SELECT lease_token IS NULL FROM tasks WHERE run_id=$1 AND kind='activity'`, run.RunID).Scan(&stillQueued); err != nil || !stillQueued {
			t.Fatalf("expected expired task still queued: %v, %v", stillQueued, err)
		}
		if err := guard.Rollback(bg); err != nil {
			t.Fatal(err)
		}
		assertFailType(t, result(t, run, nil, 5*time.Second), "ScheduleToCloseTimeout")
	})
	t.Run("fenced-before-reaper", func(t *testing.T) {
		aq := uniq(t)
		id := uniq(t)
		run := start(t, queue, id, "LongWF", map[string]any{"total_ms": 1500, "hb_timeout_ms": 6000, "seconds": 10, "activity_queue": aq})
		storage := &store.DB{Pool: db}
		var c *store.ClaimedActivity
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			var err error
			c, err = storage.ClaimActivityTask(bg, "default", aq, "manual")
			if err == nil {
				break
			}
			if !errors.Is(err, store.ErrNotFound) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if c == nil {
			t.Fatal("activity not claimed")
		}
		if c.Task.AttemptDeadline == nil || c.Task.ScheduleDeadline == nil || !c.Task.AttemptDeadline.Equal(*c.Task.ScheduleDeadline) {
			t.Fatal("worker was not given the overall deadline")
		}
		guard, err := db.Begin(bg)
		if err != nil {
			t.Fatal(err)
		}
		defer guard.Rollback(bg)
		if _, err := guard.Exec(bg, "SELECT run_id FROM runs WHERE run_id=$1 FOR UPDATE", run.RunID); err != nil {
			t.Fatal(err)
		}
		// A backfilled lease handed out by an older replica may extend past the
		// overall deadline. Its previously issued token must still be fenced.
		if _, err := db.Exec(bg, `UPDATE tasks SET lease_expires_at=now()+interval '1 minute', attempt_deadline=now()+interval '1 minute' WHERE id=$1`, c.Task.ID); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Until(*c.Task.ScheduleDeadline) + 30*time.Millisecond)
		token := *c.Task.LeaseToken
		err = storage.InTx(bg, func(tx *store.Tx) error { _, err := tx.LockLeasedTask(bg, "default", c.Task.ID, token); return err })
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("late completion fence: %v", err)
		}
		if _, err := storage.Heartbeat(bg, "default", c.Task.ID, token, nil); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("late heartbeat: %v", err)
		}
		if err := storage.ReleaseTask(bg, "default", c.Task.ID, token); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("late release: %v", err)
		}
		if err := guard.Rollback(bg); err != nil {
			t.Fatal(err)
		}
		assertFailType(t, result(t, run, nil, 5*time.Second), "ScheduleToCloseTimeout")
	})
}

// Apply the actual migrations to pre-existing queued and leased activities.
// Roll back this isolated schema after checking both the backfill and legacy inserts.
func TestScheduleToCloseMigration(t *testing.T) {
	tx, err := db.Begin(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(bg)
	schema := fmt.Sprintf("deadline_%x", uuid.New().ID())
	if _, err := tx.Exec(bg, "CREATE SCHEMA "+schema+"; SET LOCAL search_path TO "+schema); err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	apply := func(name string) {
		t.Helper()
		data, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(bg, string(data)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range names {
		if name < "0006" {
			apply(name)
		}
	}
	id := uuid.New()
	if _, err := tx.Exec(bg, `INSERT INTO runs(run_id, ns,workflow_id,workflow_type,queue,status)
		VALUES ($1,'n','legacy','wf','q','RUNNING')`, id); err != nil {
		t.Fatal(err)
	}
	type fixture struct {
		seq        int
		options    string
		wantMicros int64
	}
	// -1 denotes no deadline.
	cases := []fixture{{1, `{"schedule_to_close":"1h2m3.004005s"}`, 3723004005},
		{2, `{"schedule_to_close":1500000}`, 1500}, {3, `{}`, -1}, {4, `{"schedule_to_close":"0s"}`, -1},
		{5, `{"schedule_to_close":"-1s"}`, -1}, {6, `{"schedule_to_close":"1ns"}`, 1},
		{7, `{"schedule_to_close":"2.5µs"}`, 3}, {8, `{"schedule_to_close":"1.2ms"}`, 1200}}
	for _, c := range cases {
		if _, err := tx.Exec(bg, `INSERT INTO steps(run_id,seq,kind,name,status,options,scheduled_at) VALUES ($1,$2,'activity','a','SCHEDULED',$3::jsonb,now()-interval '1 day')`, id, c.seq, c.options); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(bg, `INSERT INTO tasks(ns,queue,kind,run_id,seq) VALUES('n','q','activity',$1,$2)`, id, c.seq); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(bg, `UPDATE tasks SET lease_token=gen_random_uuid(),lease_expires_at=now()+interval '1 hour' WHERE seq=1`); err != nil {
		t.Fatal(err)
	}
	apply("0006_activity_deadlines.sql")
	check := func() {
		t.Helper()
		for _, c := range cases {
			var got int64
			if err := tx.QueryRow(bg, `SELECT coalesce(extract(epoch FROM (t.schedule_deadline-s.scheduled_at))*1000000,-1)::bigint FROM tasks t JOIN steps s USING(run_id,seq) WHERE t.run_id=$1 AND t.seq=$2`, id, c.seq).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != c.wantMicros {
				t.Fatalf("seq %d: got %dµs want %dµs", c.seq, got, c.wantMicros)
			}
		}
	}
	check()
	if _, err := tx.Exec(bg, `DELETE FROM tasks; INSERT INTO tasks(ns,queue,kind,run_id,seq) SELECT 'n','q','activity',run_id,seq FROM steps`); err != nil {
		t.Fatal(err)
	}
	check()
}
