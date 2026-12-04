package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// Workflow timeouts (see docs/concepts/timeouts-and-deadlines.md):
//   - execution timeout: the whole workflow, across continue-as-new runs.
//   - run timeout: one run; a continue-as-new run gets a fresh one.
//
// A run still open at its deadline closes as TIMED_OUT, with every consequence of
// closing (children follow their parent-close policy, the parent's child step fails,
// the concurrency slot is freed). Running activities are abandoned like on terminate.

// setTimeouts fills a new run's execution deadline and run timeout. inherited is the
// execution deadline of the run this one continues (continue-as-new), if any.
func setTimeouts(ctx context.Context, tx *store.Tx, run *store.RunRow, execution, perRun api.Duration, inherited *time.Time) error {
	if execution.D() < 0 || perRun.D() < 0 {
		return errf(CodeBadRequest, "execution_timeout and run_timeout must not be negative")
	}
	run.ExecutionDeadline = inherited
	if d := execution.D(); d > 0 && inherited == nil {
		now, err := tx.Now(ctx)
		if err != nil {
			return err
		}
		at := now.Add(d)
		run.ExecutionDeadline = &at
	}
	if d := perRun.D(); d > 0 {
		ms := max(d.Milliseconds(), 1)
		run.RunTimeoutMS = &ms
	}
	return nil
}

// FireDeadlines closes open runs whose deadline has passed. Safe on every replica
// (runs are locked with SKIP LOCKED). Returns how many runs timed out.
func (e *Engine) FireDeadlines(ctx context.Context, batch int) (int, error) {
	ids, err := e.DB.DueDeadlineRuns(ctx, batch)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	done := 0
	err = e.DB.InTx(ctx, func(tx *store.Tx) error {
		done = 0
		locked, err := tx.TryLockRuns(ctx, ids)
		if err != nil {
			return err
		}
		now, err := tx.Now(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			r := locked[id]
			if r == nil || !r.Open() || r.Deadline == nil || r.Deadline.After(now) {
				continue // someone else has it, or it closed meanwhile
			}
			failure := timeoutError(r)
			if err := e.closeRun(ctx, tx, r, api.StatusTimedOut, nil, failure, closeOpts{
				details: map[string]any{"deadline": *r.Deadline, "late_ms": now.Sub(*r.Deadline).Milliseconds()}}); err != nil {
				return err
			}
			done++
		}
		return nil
	})
	if err == nil && done > 0 {
		metrics.RunsTimedOut.Add(float64(done))
	}
	return done, err
}

func timeoutError(r *store.RunRow) *api.Error {
	if r.ExecutionDeadline != nil && r.Deadline != nil && !r.ExecutionDeadline.After(*r.Deadline) {
		return &api.Error{Type: "WorkflowExecutionTimeout", NonRetryable: true,
			Message: fmt.Sprintf("workflow passed its execution timeout (deadline %s)", r.ExecutionDeadline.UTC().Format(time.RFC3339))}
	}
	msg := "run passed its run timeout"
	if r.RunTimeoutMS != nil {
		msg = fmt.Sprintf("run passed its run timeout of %s", time.Duration(*r.RunTimeoutMS)*time.Millisecond)
	}
	return &api.Error{Type: "WorkflowRunTimeout", Message: msg, NonRetryable: true}
}

var _ = uuid.Nil
