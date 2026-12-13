package store

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestSingleAndBulkHistoryDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	r := stickyRun(t, db, "events-"+uuid.NewString(), "")
	before := db.Usage.Pending()
	seq, attempt, worker := 3, 2, "worker"
	event := Event{NS: r.NS, RunID: r.RunID, Type: "step", Seq: &seq, Attempt: &attempt, Worker: &worker, Details: map[string]any{"count": 42}}
	empty := Event{NS: r.NS, RunID: r.RunID, Type: "empty"}
	for _, group := range [][]Event{{event}, {empty}, {event, empty}} {
		if err := db.InTx(ctx, func(tx *Tx) error {
			for _, e := range group {
				tx.AddEvent(e)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	abort := errors.New("abort after insert")
	err := db.InTx(ctx, func(tx *Tx) error {
		tx.AddEvent(event)
		if err := tx.flushEvents(ctx); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) || db.Usage.Pending()-before != 4 {
		t.Fatalf("usage delta=%d rollback=%v", db.Usage.Pending()-before, err)
	}
	var matches bool
	if err := db.Pool.QueryRow(ctx, `SELECT array_agg(type ORDER BY id)=ARRAY['step','empty','step','empty']
  AND count(*) FILTER (WHERE type='step' AND seq=3 AND attempt=2 AND worker='worker' AND details='{"count":42}'::jsonb)=2
  AND count(*) FILTER (WHERE type='empty' AND seq IS NULL AND attempt IS NULL AND worker IS NULL AND details IS NULL)=2
  FROM run_events WHERE run_id=$1`, r.RunID).Scan(&matches); err != nil || !matches {
		t.Fatalf("event order or fields differed: %v", err)
	}
}
