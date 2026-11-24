package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// ---- workflow tasks ----

// TryClaimWorkflowTask leases one ready workflow task and loads everything the
// worker needs to replay it. Returns nil when the queue is empty.
func (e *Engine) TryClaimWorkflowTask(ctx context.Context, ns, queue, worker string) (*api.WorkflowTask, error) {
	t, err := e.DB.ClaimWorkflowTask(ctx, ns, queue, worker, e.WorkflowTaskLease)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	metrics.TasksClaimed.WithLabelValues("workflow").Inc()
	run, err := e.DB.GetRun(ctx, t.RunID)
	if err != nil {
		return nil, err
	}
	steps, err := e.DB.ReplaySteps(ctx, t.RunID)
	if err != nil {
		return nil, err
	}
	signals, err := e.DB.AllSignals(ctx, t.RunID)
	if err != nil {
		return nil, err
	}
	out := &api.WorkflowTask{
		TaskID: t.ID, LeaseToken: t.LeaseToken.String(), Attempt: t.Attempt, TaskNumber: run.TaskCount + 1,
		Run: run.API(), Signals: signals, Steps: make([]api.Step, 0, len(steps)),
	}
	if err := e.ResolveRun(ctx, &out.Run); err != nil {
		return nil, err
	}
	for i := range steps {
		st := steps[i].API()
		if st.Output, err = e.get(ctx, st.Output); err != nil {
			return nil, err
		}
		out.Steps = append(out.Steps, st)
	}
	for i := range out.Signals {
		if out.Signals[i].Payload, err = e.get(ctx, out.Signals[i].Payload); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// CompleteWorkflowTask applies the commands a worker produced, all in one transaction.
// It is rejected with LEASE_LOST if the worker's lease has expired (fencing).
func (e *Engine) CompleteWorkflowTask(ctx context.Context, ns string, taskID int64, req api.CompleteWorkflowTaskRequest) error {
	token, err := parseToken(req.LeaseToken)
	if err != nil {
		return err
	}
	// Move big payloads to GCS before the transaction.
	for i := range req.Commands {
		c := &req.Commands[i]
		if c.Input, err = e.put(ctx, ns, c.Input); err != nil {
			return err
		}
		if c.Output, err = e.put(ctx, ns, c.Output); err != nil {
			return err
		}
	}
	err = e.DB.InTx(ctx, func(tx *store.Tx) error {
		run, task, err := lockRunAndTask(ctx, tx, ns, taskID, token)
		if err != nil {
			return err
		}
		n := run.TaskCount + 1
		if req.TaskNumber != n {
			return errf(CodeConflict, "task number %d does not match the run (expected %d)", req.TaskNumber, n)
		}
		if err := tx.FinishTaskBookkeeping(ctx, run.RunID, n, req.SeenSteps, req.SeenSignals); err != nil {
			return err
		}
		for _, c := range req.Commands {
			if !run.Open() {
				return errf(CodeBadRequest, "commands after the workflow closed")
			}
			if err := e.applyCommand(ctx, tx, run, c, n); err != nil {
				if store.IsUniqueViolation(err) {
					return errf(CodeConflict, "seq %d already exists in the journal", c.Seq)
				}
				return err
			}
		}
		if !run.Open() {
			return nil // closing removed every task of the run
		}
		return tx.FinishWorkflowTask(ctx, task)
	})
	if err == nil {
		metrics.WorkflowTasks.WithLabelValues("completed").Inc()
	}
	return err
}

func (e *Engine) applyCommand(ctx context.Context, tx *store.Tx, run *store.RunRow, c api.Command, n int) error {
	switch c.Kind {
	case api.CmdScheduleActivity:
		if c.Activity == nil || c.Activity.Queue == "" || c.Name == "" {
			return errf(CodeBadRequest, "schedule_activity needs name and activity.queue")
		}
		return tx.InsertActivityStep(ctx, run.NS, run.RunID, c.Seq, c.Name, c.Input, *c.Activity)

	case api.CmdStartTimer:
		return tx.InsertTimerStep(ctx, run.NS, run.RunID, c.Seq, c.Name, c.Duration.D())

	case api.CmdRecordLocal:
		return tx.InsertClosedStep(ctx, run.RunID, c.Seq, api.KindLocal, c.Name, c.Output, c.Error, nil, n)

	case api.CmdConsumeSignal:
		name, payload, err := tx.ConsumeSignal(ctx, run.RunID, c.SignalID, c.Seq)
		if errors.Is(err, store.ErrNotFound) {
			return errf(CodeConflict, "signal %d is not waiting to be consumed", c.SignalID)
		} else if err != nil {
			return err
		}
		id := c.SignalID
		return tx.InsertClosedStep(ctx, run.RunID, c.Seq, api.KindSignal, name, payload, nil, &id, n)

	case api.CmdCancelActivity, api.CmdCancelTimer:
		return e.cancelStep(ctx, tx, run, c.Seq)

	case api.CmdStartChild:
		return e.startChild(ctx, tx, run, c)

	case api.CmdCancelChild:
		step, err := tx.GetStep(ctx, run.RunID, c.Seq)
		if err != nil || step.ChildRunID == nil || api.StepClosed(step.Status) {
			return ignoreNotFound(err)
		}
		child, err := tx.LockRun(ctx, *step.ChildRunID)
		if err != nil || !child.Open() {
			return ignoreNotFound(err)
		}
		return e.requestCancel(ctx, tx, child, "parent canceled the child")

	case api.CmdSetVersion:
		return tx.SetRunVersion(ctx, run.RunID, c.Name, c.Version)
	case api.CmdSetTags:
		return tx.SetRunTags(ctx, run.RunID, c.Tags)
	case api.CmdSetState:
		return tx.SetRunState(ctx, run.RunID, c.Output)

	case api.CmdCompleteWorkflow:
		return e.closeRun(ctx, tx, run, api.StatusCompleted, c.Output, nil, closeOpts{})
	case api.CmdFailWorkflow:
		if c.Error == nil {
			c.Error = &api.Error{Type: "WorkflowFailed", Message: "workflow failed"}
		}
		return e.closeRun(ctx, tx, run, api.StatusFailed, nil, c.Error, closeOpts{})
	case api.CmdCancelWorkflow:
		if c.Error == nil {
			c.Error = &api.Error{Type: "Canceled", Message: "workflow canceled"}
		}
		return e.closeRun(ctx, tx, run, api.StatusCanceled, nil, c.Error, closeOpts{})
	case api.CmdContinueAsNew:
		return e.continueAsNew(ctx, tx, run, c.Input)

	default:
		return errf(CodeBadRequest, "unknown command %q", c.Kind)
	}
}

// cancelStep cancels an activity or timer. Not yet started: removed and marked CANCELED.
// Running activity: flagged; the worker learns it on its next heartbeat.
func (e *Engine) cancelStep(ctx context.Context, tx *store.Tx, run *store.RunRow, seq int) error {
	task, err := tx.TaskForStep(ctx, run.RunID, seq)
	if errors.Is(err, store.ErrNotFound) {
		return nil // already finished
	} else if err != nil {
		return err
	}
	if task.Kind == "activity" && task.LeaseToken != nil {
		return tx.RequestStepCancel(ctx, run.RunID, seq)
	}
	if err := tx.DeleteTask(ctx, task.ID); err != nil {
		return err
	}
	_, err = tx.CloseStepIfOpen(ctx, run.RunID, seq, api.StepCanceled, nil, &api.Error{Type: "Canceled", Message: "canceled by the workflow"})
	return err
}

// startChild starts a child workflow run linked to this step. If its ID is already
// in use, the step fails at once with type ChildAlreadyStarted.
func (e *Engine) startChild(ctx context.Context, tx *store.Tx, parent *store.RunRow, c api.Command) error {
	if c.Child == nil || c.Child.WorkflowID == "" || c.Name == "" {
		return errf(CodeBadRequest, "start_child needs name and child.workflow_id")
	}
	queue := c.Child.Queue
	if queue == "" {
		queue = parent.Queue
	}
	if _, err := tx.LockOpenRun(ctx, parent.NS, c.Child.WorkflowID); err == nil {
		if err := tx.InsertChildStep(ctx, parent.RunID, c.Seq, c.Name, c.Input, nil); err != nil {
			return err
		}
		if _, err := tx.CloseStepIfOpen(ctx, parent.RunID, c.Seq, api.StepFailed, nil, &api.Error{Type: "ChildAlreadyStarted",
			Message: "a workflow with ID " + strconv.Quote(c.Child.WorkflowID) + " is already running", NonRetryable: true}); err != nil {
			return err
		}
		return tx.EnqueueWorkflowTask(ctx, parent.NS, parent.Queue, parent.RunID)
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	seq := c.Seq
	child := &store.RunRow{RunID: uuid.New(), NS: parent.NS, WorkflowID: c.Child.WorkflowID, WorkflowType: c.Name,
		Queue: queue, Input: c.Input, Tags: c.Child.Tags, ParentRunID: &parent.RunID, ParentSeq: &seq}
	if c.Child.ParentClosePolicy != "" {
		p := c.Child.ParentClosePolicy
		child.ParentClosePolicy = &p
	}
	if err := tx.InsertChildStep(ctx, parent.RunID, c.Seq, c.Name, c.Input, &child.RunID); err != nil {
		return err
	}
	return e.createRun(ctx, tx, child)
}

// continueAsNew closes the run and starts a fresh run with the same workflow ID and a
// new input. It keeps the concurrency slot, the parent link and unread signals.
func (e *Engine) continueAsNew(ctx context.Context, tx *store.Tx, run *store.RunRow, input json.RawMessage) error {
	if err := e.closeRun(ctx, tx, run, api.StatusContinuedAsNew, nil, nil, closeOpts{keepSlot: true, skipParent: true}); err != nil {
		return err
	}
	next := &store.RunRow{RunID: uuid.New(), NS: run.NS, WorkflowID: run.WorkflowID, WorkflowType: run.WorkflowType,
		Queue: run.Queue, Status: api.StatusRunning, Input: input, Tags: run.Tags, ConcurrencyKey: run.ConcurrencyKey,
		Priority: run.Priority, ParentRunID: run.ParentRunID, ParentSeq: run.ParentSeq, ParentClosePolicy: run.ParentClosePolicy,
		ContinuedFrom: &run.RunID}
	if err := tx.InsertRun(ctx, next); err != nil {
		return err
	}
	if err := tx.MoveUnconsumedSignals(ctx, run.RunID, next.RunID); err != nil {
		return err
	}
	if run.ParentRunID != nil && run.ParentSeq != nil {
		if err := tx.SetChildRun(ctx, *run.ParentRunID, *run.ParentSeq, next.RunID); err != nil {
			return err
		}
	}
	return tx.EnqueueWorkflowTask(ctx, next.NS, next.Queue, next.RunID)
}

// FailWorkflowTask records that the workflow code could not run (a panic, or code
// that no longer matches the journal). The run stays open and the task is retried
// with backoff, so a fixed deploy picks it up again.
func (e *Engine) FailWorkflowTask(ctx context.Context, ns string, taskID int64, req api.FailWorkflowTaskRequest) error {
	token, err := parseToken(req.LeaseToken)
	if err != nil {
		return err
	}
	return e.DB.InTx(ctx, func(tx *store.Tx) error {
		run, task, err := lockRunAndTask(ctx, tx, ns, taskID, token)
		if err != nil {
			return err
		}
		failure := req.Error
		if err := tx.SetRunTaskError(ctx, run.RunID, &failure); err != nil {
			return err
		}
		e.Log.Warn("workflow task failed", "ns", ns, "workflow_id", run.WorkflowID, "run_id", run.RunID,
			"attempt", task.Attempt, "error", failure.Error())
		metrics.WorkflowTasks.WithLabelValues(failure.Type).Inc()
		return tx.RequeueTask(ctx, task, WorkflowTaskBackoff(task.Attempt), true)
	})
}

// HeartbeatWorkflowTask keeps a workflow task's lease alive while slow workflow code runs.
func (e *Engine) HeartbeatWorkflowTask(ctx context.Context, ns string, taskID int64, req api.WorkflowTaskHeartbeatRequest) error {
	token, err := parseToken(req.LeaseToken)
	if err != nil {
		return err
	}
	return leaseLost(e.DB.HeartbeatWorkflowTask(ctx, ns, taskID, token, e.WorkflowTaskLease))
}

// ---- activity tasks ----

// TryClaimActivityTask leases one ready activity task. Returns nil when the queue is empty.
func (e *Engine) TryClaimActivityTask(ctx context.Context, ns, queue, worker string) (*api.ActivityTask, error) {
	c, err := e.DB.ClaimActivityTask(ctx, ns, queue, worker)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	metrics.TasksClaimed.WithLabelValues("activity").Inc()
	if c.Input, err = e.get(ctx, c.Input); err != nil {
		return nil, err
	}
	if c.Heartbeat, err = e.get(ctx, c.Heartbeat); err != nil {
		return nil, err
	}
	return &api.ActivityTask{
		TaskID: c.Task.ID, LeaseToken: c.Task.LeaseToken.String(),
		RunID: c.Task.RunID.String(), WorkflowID: c.WorkflowID, WorkflowType: c.WorkflowType,
		Seq: c.Task.Seq, Name: c.Name, Input: c.Input, Attempt: c.Task.Attempt,
		Heartbeat: c.Heartbeat, Options: c.Options, Deadline: c.Task.AttemptDeadline,
		IdempotencyKey: c.Task.RunID.String() + "/" + strconv.Itoa(c.Task.Seq),
	}, nil
}

func (e *Engine) Heartbeat(ctx context.Context, ns string, taskID int64, req api.HeartbeatRequest) (api.HeartbeatResponse, error) {
	token, err := parseToken(req.LeaseToken)
	if err != nil {
		return api.HeartbeatResponse{}, err
	}
	if req.Details, err = e.put(ctx, ns, req.Details); err != nil {
		return api.HeartbeatResponse{}, err
	}
	cancel, err := e.DB.Heartbeat(ctx, ns, taskID, token, req.Details)
	if err != nil {
		return api.HeartbeatResponse{}, leaseLost(err)
	}
	return api.HeartbeatResponse{CancelRequested: cancel}, nil
}

func (e *Engine) CompleteActivity(ctx context.Context, ns string, taskID int64, req api.CompleteActivityRequest) error {
	token, err := parseToken(req.LeaseToken)
	if err != nil {
		return err
	}
	if req.Output, err = e.put(ctx, ns, req.Output); err != nil {
		return err
	}
	return e.DB.InTx(ctx, func(tx *store.Tx) error {
		run, task, err := lockRunAndTask(ctx, tx, ns, taskID, token)
		if err != nil {
			return err
		}
		if err := tx.CloseStep(ctx, run.RunID, task.Seq, req.Output, nil); err != nil {
			return err
		}
		if err := tx.DeleteTask(ctx, task.ID); err != nil {
			return err
		}
		metrics.Activities.WithLabelValues("completed").Inc()
		return tx.EnqueueWorkflowTask(ctx, run.NS, run.Queue, run.RunID)
	})
}

func (e *Engine) FailActivity(ctx context.Context, ns string, taskID int64, req api.FailActivityRequest) error {
	token, err := parseToken(req.LeaseToken)
	if err != nil {
		return err
	}
	return e.DB.InTx(ctx, func(tx *store.Tx) error {
		run, task, err := lockRunAndTask(ctx, tx, ns, taskID, token)
		if err != nil {
			return err
		}
		failure := req.Error
		return e.failActivityAttempt(ctx, tx, run, task, &failure)
	})
}

// failActivityAttempt either schedules the next attempt or fails the step and wakes
// the workflow. A nil failure means the reaper observed an expired task.
// An activity the workflow asked to cancel ends as CANCELED, never retried.
func (e *Engine) failActivityAttempt(ctx context.Context, tx *store.Tx, run *store.RunRow, task *store.TaskRow, failure *api.Error) error {
	step, err := tx.GetStep(ctx, run.RunID, task.Seq)
	if err != nil {
		return err
	}
	if step.CancelRequested {
		if err := tx.DeleteTask(ctx, task.ID); err != nil {
			return err
		}
		_, err := tx.CloseStepIfOpen(ctx, run.RunID, task.Seq, api.StepCanceled, nil, &api.Error{Type: "Canceled", Message: "canceled by the workflow"})
		metrics.Activities.WithLabelValues("canceled").Inc()
		return err
	}
	now, err := tx.Now(ctx)
	if err != nil {
		return err
	}
	if failure == nil {
		switch {
		case task.ScheduleDeadline != nil && !task.ScheduleDeadline.After(now):
			failure = &api.Error{Type: "ScheduleToCloseTimeout", Message: "activity exceeded its total time from scheduling", NonRetryable: true}
		case task.AttemptDeadline != nil && !task.AttemptDeadline.After(now):
			failure = &api.Error{Type: "StartToCloseTimeout", Message: "activity attempt ran past its start-to-close timeout"}
		default:
			failure = &api.Error{Type: "HeartbeatTimeout", Message: "activity did not heartbeat in time"}
		}
		e.Log.Info("activity timed out", "workflow_id", run.WorkflowID, "run_id", run.RunID, "seq", task.Seq, "attempt", task.Attempt, "reason", failure.Type)
	}
	opts := api.ActivityOptions{}
	if step.Options != nil {
		opts = *step.Options
	}
	if delay, ok := NextRetry(opts, task.Attempt, failure, step.ScheduledAt, now); ok {
		if err := tx.MarkStepRetrying(ctx, run.RunID, task.Seq, failure); err != nil {
			return err
		}
		metrics.Activities.WithLabelValues("retried").Inc()
		return tx.RequeueTask(ctx, task, delay, true)
	}
	if err := tx.CloseStep(ctx, run.RunID, task.Seq, nil, failure); err != nil {
		return err
	}
	if err := tx.DeleteTask(ctx, task.ID); err != nil {
		return err
	}
	metrics.Activities.WithLabelValues("failed").Inc()
	return tx.EnqueueWorkflowTask(ctx, run.NS, run.Queue, run.RunID)
}

// ReleaseTask gives a task back without counting a failure (worker shutting down).
func (e *Engine) ReleaseTask(ctx context.Context, ns string, taskID int64, req api.ReleaseTaskRequest) error {
	token, err := parseToken(req.LeaseToken)
	if err != nil {
		return err
	}
	return leaseLost(e.DB.ReleaseTask(ctx, ns, taskID, token))
}

// lockRunAndTask locks the run (first, per the locking rule) and then the task,
// checking the caller still holds the task's lease.
func lockRunAndTask(ctx context.Context, tx *store.Tx, ns string, taskID int64, token uuid.UUID) (*store.RunRow, *store.TaskRow, error) {
	runID, err := tx.TaskRunID(ctx, ns, taskID)
	if err != nil {
		return nil, nil, leaseLost(err)
	}
	run, err := tx.LockRun(ctx, runID)
	if err != nil {
		return nil, nil, leaseLost(err)
	}
	task, err := tx.LockLeasedTask(ctx, ns, taskID, token)
	if err != nil {
		return nil, nil, leaseLost(err)
	}
	return run, task, nil
}

func ignoreNotFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}
