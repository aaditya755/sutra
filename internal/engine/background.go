package engine

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/safego"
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

// reapParallel is how many runs the reaper handles at once. A crashed worker can leave
// hundreds of leases expiring together; one transaction per task, one after another,
// is slow when the database is a network hop away.
const reapParallel = 8

// ReapExpiredLeases handles tasks whose worker stopped heartbeating or ran past its deadline.
// Workflow tasks are handed out again; activity attempts count as a timeout and follow the retry policy.
// Tasks are grouped by run and runs are handled in parallel; the tasks of one run are
// handled one after another, so they never compete for the run's lock.
func (e *Engine) ReapExpiredLeases(ctx context.Context, batch int) (int, error) {
	expired, err := e.DB.ExpiredLeases(ctx, batch)
	if err != nil || len(expired) == 0 {
		return 0, err
	}
	byRun := map[uuid.UUID][]store.ExpiredTask{}
	var order []uuid.UUID
	for _, x := range expired {
		if _, ok := byRun[x.RunID]; !ok {
			order = append(order, x.RunID)
		}
		byRun[x.RunID] = append(byRun[x.RunID], x)
	}
	var (
		mu       sync.Mutex
		n        int
		firstErr error
		next     atomic.Int64
		wg       sync.WaitGroup
	)
	for range min(reapParallel, len(order)) {
		wg.Add(1)
		// A panic while handling one run is recorded as this pass's error (the run is
		// picked up again next pass); it never takes the server down.
		safego.GoWith("reaper-worker", func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= len(order) || ctx.Err() != nil {
					return
				}
				for _, x := range byRun[order[i]] {
					done, err := e.reapOne(ctx, x)
					mu.Lock()
					if done {
						n++
					}
					if err != nil && firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					if err != nil {
						break // the next pass picks the run up again
					}
				}
			}
		}, func(pe *safego.PanicError) {
			mu.Lock()
			if firstErr == nil {
				firstErr = pe
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	return n, firstErr
}

// reapOne handles one expired task in its own transaction. It returns whether the
// task was handled (false when another replica or a late heartbeat got there first).
func (e *Engine) reapOne(ctx context.Context, x store.ExpiredTask) (bool, error) {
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
	if err != nil || processed == nil {
		return false, err
	}
	if processed.LeaseToken != nil {
		metrics.LeasesExpired.WithLabelValues(processed.Kind).Inc()
	}
	return true, nil
}
