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
		nsOf := make(map[uuid.UUID]string, len(locked))
		for id, r := range locked {
			if r.Status == api.StatusRunning {
				ids = append(ids, id)
				nsOf[id] = r.NS
			}
		}
		fired, err := tx.FireDueTimers(ctx, ids, nsOf)
		if err != nil {
			return err
		}
		wake := make([]*store.RunRow, 0, len(fired))
		for _, id := range fired {
			wake = append(wake, locked[id])
		}
		// One statement for the whole batch: a burst of timers firing together stays cheap.
		if err := tx.EnqueueWorkflowTasks(ctx, wake); err != nil {
			return err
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
		var processed *store.TaskRow
		err := e.DB.InTx(ctx, func(tx *store.Tx) error {
			processed = nil // InTx can retry a deadlock. Count only a committed result.
			locked, err := tx.TryLockRuns(ctx, []uuid.UUID{x.RunID})
			if err != nil || len(locked) == 0 {
				return err // someone else is working on this run; try next round
			}
			run := locked[x.RunID]
			task, err := tx.LockExpiredTask(ctx, x.ID)
			if errors.Is(err, store.ErrNotFound) {
				return nil // finished or heartbeated meanwhile
			} else if err != nil {
				return err
			}
			processed = task
			if task.Kind == "workflow" {
				e.Log.Info("workflow task lease expired", "workflow_id", run.WorkflowID, "run_id", run.RunID, "attempt", task.Attempt)
				if task.LeaseToken != nil && tx.RecordAttempt(task.Attempt) {
					d := map[string]any{"task": run.TaskCount + 1}
					if task.ClaimedAt != nil {
						d["started_at"] = *task.ClaimedAt
					}
					tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventWorkflowTaskTimedOut, Attempt: store.Ptr(task.Attempt),
						Worker: store.StrPtr(task.LeaseOwner), Details: d})
				}
				return tx.RequeueTask(ctx, task, 0, true)
			}
			return e.failActivityAttempt(ctx, tx, run, task, nil)
		})
		if err != nil {
			return n, err
		}
		if processed != nil {
			n++
			if processed.LeaseToken != nil {
				metrics.LeasesExpired.WithLabelValues(processed.Kind).Inc()
			}
		}
	}
	return n, nil
}
