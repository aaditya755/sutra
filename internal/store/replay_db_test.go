package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/debrajrout/sutra/sdk/api"
)

func TestWorkflowCancellationProvenanceDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	r := newRun("cancel-"+uuid.NewString()[:8], api.StatusRunning)
	if err := db.InTx(ctx, func(tx *Tx) error {
		if err := tx.InsertRun(ctx, r); err != nil {
			return err
		}
		// Old unflagged children may have received cancellation before the upgrade.
		for i, n := range []int{0, 1} {
			if err := tx.InsertChildStep(ctx, r.RunID, i+1, "child", nil, nil, n); err != nil {
				return err
			}
		}
		if err := tx.RecordCancellations(ctx, r.RunID, 2, []int{1, 2}); err != nil {
			return err
		}
		return tx.RecordCancellations(ctx, r.RunID, 3, []int{1, 2})
	}); err != nil {
		t.Fatal(err)
	}
	steps, err := db.ReplaySteps(ctx, r.RunID)
	if err != nil || len(steps) != 2 || steps[0].CancelTask != 0 || steps[1].CancelTask != 2 {
		t.Fatalf("legacy or duplicate cancellation changed task: %+v %v", steps, err)
	}
}
