package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

// Run separately so pool counters measure only this sequential poll loop.
func TestDispatchLoadDB(t *testing.T) {
	if os.Getenv("SUTRA_DISPATCH_LOAD") != "1" {
		t.Skip("set SUTRA_DISPATCH_LOAD=1 to seed large queues")
	}
	db := openTestDB(t, "store")
	db.StickyTimeout = time.Minute
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	for _, tc := range []struct {
		mode     string
		owners   []string
		wantHits int
	}{
		{"mixed", []string{"", "owner"}, 0},
		{"overdue", []string{""}, 0},
		{"shared", []string{""}, 0},
		{"sticky", []string{"owner"}, 1000},
		{"empty", nil, 0},
	} {
		mode := tc.mode
		ns := fmt.Sprintf("probe-%s-%d", mode, time.Now().UnixNano())
		for _, owner := range tc.owners {
			_, err := db.Pool.Exec(ctx, `WITH r AS (
				INSERT INTO runs(run_id, ns, workflow_id, workflow_type, queue, status)
				SELECT gen_random_uuid(), $1, $2::text || i, 'T', 'q', 'RUNNING'
				FROM generate_series(1, 5000) i RETURNING run_id
			)
			INSERT INTO tasks(ns, queue, kind, run_id, ready_at, sticky_worker, sticky_ready_at)
			SELECT $1, 'q', 'workflow', run_id,
				CASE WHEN $3::boolean THEN now()
				     WHEN $2='' THEN now()-interval '2 minutes'
				     ELSE now()+interval '1 minute' END,
				NULLIF($2,''), CASE WHEN $2<>'' THEN now() END
			FROM r`, ns, owner, mode == "shared")
			if err != nil {
				t.Fatal(err)
			}
		}
		before := db.Pool.Stat().AcquireCount()
		start := time.Now()
		hits := 0
		for range 1000 {
			task, err := db.ClaimWorkflowTask(ctx, ns, "q", "w", "owner", time.Minute)
			if mode == "empty" && errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "empty" {
				t.Fatal("claimed from empty queue")
			}
			if task.StickyClaim {
				hits++
			}
		}
		acquires := db.Pool.Stat().AcquireCount() - before
		t.Logf("%s: 1000 attempts, %d cache hits, %d pool acquisitions, %s", mode, hits, acquires, time.Since(start))
		if acquires != 1000 || hits != tc.wantHits {
			t.Errorf("unexpected poll counts for %s", mode)
		}
	}
}
