package engine

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// FireDueTimers completes timers that are due and wakes their workflows.
// Safe to run on every replica at once: runs are locked with SKIP LOCKED.
// Returns how many runs were woken.
func (e *Engine) FireDueTimers(ctx context.Context, batch int) (int, error) {
	runIDs, err := e.DB.DueTimerRuns(ctx, batch)
	if err != nil || len(runIDs) == 0 {
		return 0, err
	}
	woken := 0
	err = e.DB.InTx(ctx, func(tx *store.Tx) error {
		woken = 0
		locked, err := tx.TryLockRuns(ctx, runIDs)
		if err != nil || len(locked) == 0 {
			return err
		}
		ids := make([]uuid.UUID, 0, len(locked))
		for id, r := range locked {
			if r.Status == api.StatusRunning {
				ids = append(ids, id)
			}
		}
		fired, err := tx.FireDueTimers(ctx, ids)
		if err != nil {
			return err
		}
		for _, id := range fired {
			r := locked[id]
			if err := tx.EnqueueWorkflowTask(ctx, r.NS, r.Queue, r.RunID); err != nil {
				return err
			}
		}
		woken = len(fired)
		return nil
	})
	if err == nil {
		metrics.TimersFired.Add(float64(woken))
	}
	return woken, err
}

// ReapExpiredLeases handles tasks whose worker stopped heartbeating or ran past its deadline.
// Workflow tasks are handed out again; activity attempts count as a timeout and follow the retry policy.
func (e *Engine) ReapExpiredLeases(ctx context.Context, batch int) (int, error) {
	expired, err := e.DB.ExpiredLeases(ctx, batch)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, x := range expired {
		err := e.DB.InTx(ctx, func(tx *store.Tx) error {
			locked, err := tx.TryLockRuns(ctx, []uuid.UUID{x.RunID})
			if err != nil || len(locked) == 0 {
				return err // someone else is working on this run; try next round
			}
			run := locked[x.RunID]
			task, deadlinePassed, err := tx.LockExpiredTask(ctx, x.ID)
			if errors.Is(err, store.ErrNotFound) {
				return nil // finished or heartbeated meanwhile
			} else if err != nil {
				return err
			}
			n++
			metrics.LeasesExpired.WithLabelValues(task.Kind).Inc()
			if task.Kind == "workflow" {
				e.Log.Info("workflow task lease expired", "workflow_id", run.WorkflowID, "run_id", run.RunID, "attempt", task.Attempt)
				return tx.RequeueTask(ctx, task, 0, true)
			}
			failure := &api.Error{Type: "HeartbeatTimeout", Message: "activity did not heartbeat in time (worker died or stalled)"}
			if deadlinePassed {
				failure = &api.Error{Type: "StartToCloseTimeout", Message: "activity attempt ran past its start-to-close timeout"}
			}
			e.Log.Info("activity lease expired", "workflow_id", run.WorkflowID, "run_id", run.RunID,
				"seq", task.Seq, "attempt", task.Attempt, "reason", failure.Type)
			return e.failActivityAttempt(ctx, tx, run, task, failure)
		})
		if err != nil {
			return n, err
		}
	}
	return n, nil
}
