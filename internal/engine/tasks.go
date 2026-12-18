package engine

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/tracing"
	"github.com/debrajrout/sutra/sdk/api"
)

// ---- workflow tasks ----

// PreparedWorkflowTask keeps preparation times with the task until the API writes it.
type PreparedWorkflowTask struct {
	Task              api.WorkflowTask
	JournalLoad       time.Duration
	PayloadResolution time.Duration
}

// TryClaimWorkflowTask leases one ready workflow task and loads everything the
// worker needs to replay it. Returns nil when the queue is empty.
//
// Sticky workers (docs/concepts/sticky-workers.md): with req.StickyID set and sticky
// workers on, a task routed to that worker cache is taken first, and when the run's
// last task was completed by that same cache the task is partial: only the steps and
// signals no task has seen yet. The worker checks it still holds the run at task
// TaskNumber-1 and otherwise asks for the full task (FullWorkflowTask).
func (e *Engine) TryClaimWorkflowTask(ctx context.Context, ns, queue string, req api.PollRequest) (*PreparedWorkflowTask, error) {
	stickyID := ""
	if e.Sticky {
		stickyID = req.StickyID
	}
	t, err := e.DB.ClaimWorkflowTask(ctx, ns, queue, req.WorkerID, stickyID, e.WorkflowTaskLease)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	metrics.TasksClaimed.WithLabelValues("workflow").Inc()
	switch {
	case t.StickyClaim:
		metrics.StickyTasks.WithLabelValues("hit").Inc()
	case t.StickyPrev != "":
		metrics.StickyTasks.WithLabelValues("fallback").Inc()
	}
	return e.prepareWorkflowTask(ctx, t, req.OmitConsumedSignalPayloads, stickyID)
}

// prepareWorkflowTask loads the run and its journal for a claimed task. stickyID != ""
// allows a partial task when that worker cache completed the run's last task.
func (e *Engine) prepareWorkflowTask(ctx context.Context, t *store.TaskRow, omitConsumed bool, stickyID string) (*PreparedWorkflowTask, error) {
	loadStarted := time.Now()
	run, err := e.DB.GetRun(ctx, t.RunID)
	if err != nil {
		return nil, err
	}
	partial := stickyID != "" && run.StickyWorker != nil && *run.StickyWorker == stickyID && run.TaskCount > 0
	var steps []store.StepRow
	var signals []api.Signal
	if partial {
		steps, err = e.DB.UnseenReplaySteps(ctx, t.RunID)
		if err == nil {
			signals, err = e.DB.UnseenReplaySignals(ctx, t.RunID)
		}
	} else {
		steps, err = e.DB.ReplaySteps(ctx, t.RunID)
		if err == nil {
			signals, err = e.DB.ReplaySignals(ctx, t.RunID, omitConsumed)
		}
	}
	if err != nil {
		return nil, err
	}
	resolveStarted := time.Now()
	prepared := &PreparedWorkflowTask{
		Task: api.WorkflowTask{
			TaskID: t.ID, LeaseToken: t.LeaseToken.String(), Attempt: t.Attempt, TaskNumber: run.TaskCount + 1,
			Run: run.API(), Signals: signals, Steps: make([]api.Step, 0, len(steps)), Partial: partial,
		},
		JournalLoad: resolveStarted.Sub(loadStarted),
	}
	out := &prepared.Task
	if run.TraceCtx != nil {
		out.TraceParent = *run.TraceCtx
	}
	if partial {
		out.Run.Input = nil          // the worker's cached workflow already has it
		out.Run.ReplayAttempts = nil // cached continuations do not replay past rounds
	}
	// Every payload of the task, downloaded in parallel.
	items := []*[]byte{(*[]byte)(&out.Run.Input), (*[]byte)(&out.Run.Result), (*[]byte)(&out.Run.State)}
	for i := range steps {
		out.Steps = append(out.Steps, steps[i].API())
	}
	for i := range out.Steps {
		items = append(items, (*[]byte)(&out.Steps[i].Output))
	}
	for i := range out.Signals {
		items = append(items, (*[]byte)(&out.Signals[i].Payload))
	}
	if err := e.getAll(ctx, items); err != nil {
		return nil, err
	}
	prepared.PayloadResolution = time.Since(resolveStarted)
	return prepared, nil
}

// FullWorkflowTask returns the full journal of a workflow task the caller holds
// (a sticky worker that got a partial task but no longer has the run cached).
func (e *Engine) FullWorkflowTask(ctx context.Context, ns string, taskID int64, req api.FullWorkflowTaskRequest) (*PreparedWorkflowTask, error) {
	token, err := parseToken(req.LeaseToken)
	if err != nil {
		return nil, err
	}
	t, err := e.DB.LeasedWorkflowTask(ctx, ns, taskID, token)
	if err != nil {
		return nil, leaseLost(err)
	}
	metrics.StickyTasks.WithLabelValues("full").Inc()
	return e.prepareWorkflowTask(ctx, t, true, "")
}

// StagePayloads uploads big payloads for a workflow task before it completes, so the
// completion request can carry references (big fan-outs; see
// docs/concepts/payloads-and-gcs.md#big-fan-outs). It needs a live lease on the task.
// Nothing is written to Postgres: until a completion references them, the objects are
// unreferenced and the payload cleanup job removes them after its grace period.
func (e *Engine) StagePayloads(ctx context.Context, ns string, taskID int64, req api.StagePayloadsRequest) (api.StagePayloadsResponse, error) {
	token, err := parseToken(req.LeaseToken)
	if err != nil {
		return api.StagePayloadsResponse{}, err
	}
	data := make([][]byte, len(req.Payloads))
	var total int64
	for i, p := range req.Payloads {
		data[i] = p
		total += int64(len(p))
	}
	// Reserve the bytes against this lease's budget before uploading anything: a
	// worker cannot fill the bucket by staging again and again (objects nobody
	// references stay until the payload cleanup's grace has passed).
	if err := e.DB.ReserveStagedBytes(ctx, ns, taskID, token, total, e.StageMaxBytes); errors.Is(err, store.ErrStageCap) {
		metrics.PayloadsStaged.WithLabelValues("over_cap").Add(float64(len(data)))
		return api.StagePayloadsResponse{}, errf(CodePayloadTooLarge, "this task has staged more than SUTRA_STAGE_MAX_BYTES (%d bytes) under its lease", e.StageMaxBytes)
	} else if err != nil {
		return api.StagePayloadsResponse{}, leaseLost(err)
	}
	names, err := e.Payloads.Stage(ctx, ns, data, e.PayloadConcurrency)
	if errors.Is(err, payload.ErrTooLarge) {
		metrics.PayloadsStaged.WithLabelValues("error").Add(float64(len(data)))
		return api.StagePayloadsResponse{}, errf(CodePayloadTooLarge, "a payload is over the limit of %d bytes", e.Payloads.Max)
	} else if err != nil {
		metrics.PayloadsStaged.WithLabelValues("error").Add(float64(len(data)))
		return api.StagePayloadsResponse{}, err
	}
	resp := api.StagePayloadsResponse{Payloads: make([]api.StagedPayload, len(data))}
	var uploaded int64
	for i, name := range names {
		resp.Payloads[i] = api.StagedPayload{Ref: name, Size: len(data[i])}
		if name != "" {
			uploaded += int64(len(data[i]))
			metrics.PayloadsStaged.WithLabelValues("uploaded").Inc()
		} else {
			metrics.PayloadsStaged.WithLabelValues("inline").Inc()
		}
	}
	if uploaded > 0 {
		// Usage is charged when a completion commits the references, not here:
		// uploads of a retried or crashed attempt are never charged.
		metrics.PayloadsStagedBytes.Add(float64(uploaded))
	}
	return resp, nil
}

// useStagedRefs turns the staged references of a completion into stored references.
// Only references to objects of this namespace, written today or yesterday, in the
// exact form the server writes, are accepted (payload.StagedRefOK).
//
// allowRefs is false on the plain /complete route: references are accepted only on
// /complete-staged, a route old servers do not have (they answer 404 and the SDK sends
// the payloads inline instead), so an old server can never commit a completion whose
// payloads it does not understand. It returns the bytes the references stand for.
func useStagedRefs(ns string, cmds []api.Command, now time.Time, allowRefs bool, maxSize int) (int64, error) {
	var staged int64
	for i := range cmds {
		c := &cmds[i]
		for _, f := range []struct {
			ref  string
			data *json.RawMessage
			size *int
			what string
		}{{c.InputRef, &c.Input, &c.InputSize, "input"}, {c.OutputRef, &c.Output, &c.OutputSize, "output"}} {
			if f.ref == "" {
				// Measure JSON before PutAll replaces it with compressed bytes or a reference.
				*f.size = len(*f.data)
				continue
			}
			if !allowRefs {
				metrics.StagedRefsUsed.WithLabelValues("rejected").Inc()
				return 0, errf(CodeBadRequest, "command %d (seq %d) has %s_ref: send completions with staged references to .../complete-staged", i, c.Seq, f.what)
			}
			if len(*f.data) > 0 {
				metrics.StagedRefsUsed.WithLabelValues("rejected").Inc()
				return 0, errf(CodeBadRequest, "command %d (seq %d) has both %s and %s_ref", i, c.Seq, f.what, f.what)
			}
			if !payload.StagedRefOK(ns, f.ref, now) {
				metrics.StagedRefsUsed.WithLabelValues("rejected").Inc()
				return 0, errf(CodeBadRequest, "command %d (seq %d): %s_ref is not a payload staged for this namespace in the last day", i, c.Seq, f.what)
			}
			if *f.size <= 0 || (maxSize > 0 && *f.size > maxSize) {
				metrics.StagedRefsUsed.WithLabelValues("rejected").Inc()
				return 0, errf(CodeBadRequest, "command %d (seq %d): %s_size %d is not a valid payload size", i, c.Seq, f.what, *f.size)
			}
			*f.data = payload.MakeRef(f.ref)
			staged += int64(*f.size)
			metrics.StagedRefsUsed.WithLabelValues("accepted").Inc()
		}
	}
	return staged, nil
}

// CompleteWorkflowTask applies the commands a worker produced, all in one transaction.
// It is rejected with LEASE_LOST if the worker's lease has expired (fencing).
func (e *Engine) CompleteWorkflowTask(ctx context.Context, ns string, taskID int64, req api.CompleteWorkflowTaskRequest) error {
	return e.completeWorkflowTask(ctx, ns, taskID, req, false)
}

// CompleteStagedWorkflowTask is CompleteWorkflowTask for completions that carry staged
// payload references (POST .../complete-staged).
func (e *Engine) CompleteStagedWorkflowTask(ctx context.Context, ns string, taskID int64, req api.CompleteWorkflowTaskRequest) error {
	return e.completeWorkflowTask(ctx, ns, taskID, req, true)
}

func (e *Engine) completeWorkflowTask(ctx context.Context, ns string, taskID int64, req api.CompleteWorkflowTaskRequest, allowRefs bool) error {
	token, err := parseToken(req.LeaseToken)
	if err != nil {
		return err
	}
	if err := ValidStickyID(req.StickyID); err != nil {
		return err
	}
	maxSize := 0
	if e.Payloads != nil {
		maxSize = e.Payloads.Max
	}
	stagedBytes, err := useStagedRefs(ns, req.Commands, time.Now(), allowRefs, maxSize)
	if err != nil {
		return err
	}
	// Move big payloads to GCS before the transaction: in parallel, all or nothing.
	items := make([]*[]byte, 0, 2*len(req.Commands))
	needsUpload := false
	for i := range req.Commands {
		c := &req.Commands[i]
		items = append(items, (*[]byte)(&c.Input), (*[]byte)(&c.Output))
		needsUpload = needsUpload || e.Payloads.NeedsUpload(c.Input) || e.Payloads.NeedsUpload(c.Output)
	}
	if needsUpload {
		// Skip GCS work for a lease that is already expired. Check the lease
		// again in the completion transaction because it can expire mid-upload.
		if _, err := e.DB.LeasedWorkflowTask(ctx, ns, taskID, token); err != nil {
			return leaseLost(err)
		}
	}
	if err := e.putAll(ctx, ns, items); err != nil {
		return err
	}
	stickyID := ""
	if e.Sticky {
		stickyID = req.StickyID
	}
	traceCtx := tracing.TraceParent(ctx)
	err = e.DB.InTx(ctx, func(tx *store.Tx) error {
		run, task, err := lockRunAndTask(ctx, tx, ns, taskID, token, "workflow")
		if err != nil {
			return err
		}
		n := run.TaskCount + 1
		if req.TaskNumber != n {
			return errf(CodeConflict, "task number %d does not match the run (expected %d)", req.TaskNumber, n)
		}
		if err := tx.FinishTaskBookkeeping(ctx, run.RunID, n, req.SeenSteps, req.SeenSignals, stickyID, task.Attempt); err != nil {
			return err
		}
		d := map[string]any{"task": n, "commands": len(req.Commands), "scheduled_at": task.ReadyAt}
		if task.ClaimedAt != nil {
			d["started_at"] = *task.ClaimedAt
		}
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventWorkflowTaskCompleted, Attempt: store.Ptr(task.Attempt),
			Worker: store.StrPtr(task.LeaseOwner), Details: d})
		tx.Count(run.NS, api.UsageWorkflowTasks, 1)
		if stagedBytes > 0 {
			tx.Count(run.NS, api.UsagePayloadBytesOffloaded, stagedBytes) // charged once, with the commit
		}
		// Consecutive schedule_activity commands (a fan-out) are written together.
		var cancellations []int
		var acts []api.Command
		flush := func() error {
			if len(acts) == 0 {
				return nil
			}
			err := e.scheduleActivities(ctx, tx, run, acts, traceCtx)
			if store.IsUniqueViolation(err) {
				err = errf(CodeConflict, "seq %d..%d: a step already exists in the journal", acts[0].Seq, acts[len(acts)-1].Seq)
			}
			acts = acts[:0]
			return err
		}
		for _, c := range req.Commands {
			if !run.Open() {
				return errf(CodeBadRequest, "commands after the workflow closed")
			}
			if c.Kind == api.CmdScheduleActivity {
				if c.Activity == nil || c.Activity.Queue == "" || c.Name == "" {
					return errf(CodeBadRequest, "schedule_activity needs name and activity.queue")
				}
				acts = append(acts, c)
				continue
			}
			if err := flush(); err != nil {
				return err
			}
			switch c.Kind {
			case api.CmdCancelActivity, api.CmdCancelTimer, api.CmdCancelChild:
				cancellations = append(cancellations, c.Seq)
			}
			if err := e.applyCommand(ctx, tx, run, c, n); err != nil {
				if store.IsUniqueViolation(err) {
					return errf(CodeConflict, "seq %d already exists in the journal", c.Seq)
				}
				return err
			}
		}
		if err := flush(); err != nil {
			return err
		}
		if len(cancellations) > 0 {
			if err := tx.RecordCancellations(ctx, run.RunID, n, cancellations); err != nil {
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
		if err := tx.InsertActivityStep(ctx, run.NS, run.RunID, c.Seq, c.Name, c.Input, *c.Activity, tracing.TraceParent(ctx), n); err != nil {
			return err
		}
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventActivityScheduled, Seq: store.Ptr(c.Seq),
			Details: activityScheduledDetails(c)})
		return nil

	case api.CmdStartTimer:
		if err := tx.InsertTimerStep(ctx, run.NS, run.RunID, c.Seq, c.Name, c.Duration.D(), n); err != nil {
			return err
		}
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventTimerStarted, Seq: store.Ptr(c.Seq),
			Details: map[string]any{"name": c.Name, "duration": c.Duration.D().String()}})
		tx.Count(run.NS, api.UsageTimers, 1)
		return nil

	case api.CmdRecordLocal:
		if err := tx.InsertClosedStep(ctx, run.RunID, c.Seq, api.KindLocal, c.Name, c.Output, c.Error, nil, n); err != nil {
			return err
		}
		d := map[string]any{"name": c.Name, "output_bytes": c.OutputSize}
		if c.Error != nil {
			d["error"] = store.ErrDetail(c.Error)
		}
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventLocalStepRecorded, Seq: store.Ptr(c.Seq), Details: d})
		tx.Count(run.NS, api.UsageLocalSteps, 1)
		return nil

	case api.CmdConsumeSignal:
		name, payload, err := tx.ConsumeSignal(ctx, run.RunID, c.SignalID, c.Seq)
		if errors.Is(err, store.ErrNotFound) {
			return errf(CodeConflict, "signal %d is not waiting to be consumed", c.SignalID)
		} else if err != nil {
			return err
		}
		id := c.SignalID
		if err := tx.InsertClosedStep(ctx, run.RunID, c.Seq, api.KindSignal, name, payload, nil, &id, n); err != nil {
			return err
		}
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventSignalConsumed, Seq: store.Ptr(c.Seq),
			Details: map[string]any{"name": name, "signal_id": id}})
		return nil

	case api.CmdCancelActivity, api.CmdCancelTimer:
		return e.cancelStep(ctx, tx, run, c.Seq)

	case api.CmdStartChild:
		return e.startChild(ctx, tx, run, c)

	case api.CmdCancelChild:
		step, err := tx.GetStep(ctx, run.RunID, c.Seq)
		if err != nil || step.ChildRunID == nil || step.CancelRequested || api.StepClosed(step.Status) {
			return ignoreNotFound(err)
		}
		// Keep the cancellation visible to a replaying parent while its child
		// is still shutting down.
		if err := tx.RequestStepCancel(ctx, run.RunID, c.Seq); err != nil {
			return err
		}
		child, err := tx.LockRun(ctx, *step.ChildRunID)
		if err != nil || !child.Open() {
			return ignoreNotFound(err)
		}
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventChildWorkflowCancelRequested, Seq: store.Ptr(c.Seq),
			Details: map[string]any{"child_workflow_id": child.WorkflowID, "child_run_id": child.RunID.String()}})
		return e.requestCancel(ctx, tx, child, "parent canceled the child")

	case api.CmdSetVersion:
		// The run is locked for this transaction. Remember new choices here too
		// so two commands in the same completion cannot overwrite each other.
		if v, ok := run.Versions[c.Name]; ok {
			if v != c.Version {
				return errf(CodeConflict, "version %q already recorded as %d", c.Name, v)
			}
			return nil
		}
		if run.Versions == nil {
			run.Versions = make(map[string]int)
		}
		run.Versions[c.Name] = c.Version
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventVersionRecorded, Details: map[string]any{"change_id": c.Name, "version": c.Version}})
		return tx.SetRunVersion(ctx, run.RunID, c.Name, c.Version)
	case api.CmdSetTags:
		keys := make([]string, 0, len(c.Tags))
		for k := range c.Tags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventTagsUpdated, Details: map[string]any{"keys": keys}})
		return tx.SetRunTags(ctx, run.RunID, c.Tags)
	case api.CmdSetState:
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventStateUpdated, Details: map[string]any{"bytes": c.OutputSize}})
		return tx.SetRunState(ctx, run.RunID, c.Output)

	case api.CmdCompleteWorkflow:
		return e.closeRun(ctx, tx, run, api.StatusCompleted, c.Output, nil, closeOpts{resultBytes: c.OutputSize})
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
		return e.continueAsNew(ctx, tx, run, c.Input, c.InputSize)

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
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventActivityCancelRequested, Seq: store.Ptr(seq),
			Attempt: store.Ptr(task.Attempt), Worker: store.StrPtr(task.LeaseOwner)})
		return tx.RequestStepCancel(ctx, run.RunID, seq)
	}
	if err := tx.DeleteTask(ctx, task.ID); err != nil {
		return err
	}
	changed, err := tx.CloseStepIfOpen(ctx, run.RunID, seq, api.StepCanceled, nil, &api.Error{Type: "Canceled", Message: "canceled by the workflow"})
	if changed {
		t := api.EventActivityCanceled
		if task.Kind == "timer" {
			t = api.EventTimerCanceled
		}
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: t, Seq: store.Ptr(seq), Details: map[string]any{"before_start": true}})
	}
	return err
}

// startChild starts a child workflow run linked to this step. If its ID is already
// in use, the step fails at once with type ChildAlreadyStarted.
func (e *Engine) startChild(ctx context.Context, tx *store.Tx, parent *store.RunRow, c api.Command) error {
	if c.Child == nil || c.Child.WorkflowID == "" || c.Name == "" {
		return errf(CodeBadRequest, "start_child needs name and child.workflow_id")
	}
	if err := validateWorkflowIdentifiers(c.Child.WorkflowID, c.Name, c.Child.Queue, "", ""); err != nil {
		return err
	}
	queue := c.Child.Queue
	if queue == "" {
		queue = parent.Queue
	}
	if _, err := tx.LockOpenRun(ctx, parent.NS, c.Child.WorkflowID); err == nil {
		if err := tx.InsertChildStep(ctx, parent.RunID, c.Seq, c.Name, c.Input, nil, parent.TaskCount+1); err != nil {
			return err
		}
		startErr := &api.Error{Type: "ChildAlreadyStarted",
			Message: "a workflow with ID " + strconv.Quote(c.Child.WorkflowID) + " is already running", NonRetryable: true}
		if _, err := tx.CloseStepIfOpen(ctx, parent.RunID, c.Seq, api.StepFailed, nil, startErr); err != nil {
			return err
		}
		tx.AddEvent(store.Event{NS: parent.NS, RunID: parent.RunID, Type: api.EventChildWorkflowStartFailed, Seq: store.Ptr(c.Seq),
			Details: map[string]any{"child_workflow_id": c.Child.WorkflowID, "workflow_type": c.Name, "error": store.ErrDetail(startErr)}})
		return tx.EnqueueWorkflowTask(ctx, parent.NS, parent.Queue, parent.RunID)
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	seq := c.Seq
	child := &store.RunRow{RunID: store.NewID(), NS: parent.NS, WorkflowID: c.Child.WorkflowID, WorkflowType: c.Name,
		Queue: queue, Input: c.Input, Tags: c.Child.Tags, ParentRunID: &parent.RunID, ParentSeq: &seq}
	if c.Child.ParentClosePolicy != "" {
		p := c.Child.ParentClosePolicy
		child.ParentClosePolicy = &p
	}
	if err := setTimeouts(ctx, tx, child, c.Child.ExecutionTimeout, c.Child.RunTimeout, nil); err != nil {
		return err
	}
	if err := tx.InsertChildStep(ctx, parent.RunID, c.Seq, c.Name, c.Input, &child.RunID, parent.TaskCount+1); err != nil {
		return err
	}
	tx.AddEvent(store.Event{NS: parent.NS, RunID: parent.RunID, Type: api.EventChildWorkflowStarted, Seq: store.Ptr(c.Seq),
		Details: map[string]any{"child_workflow_id": child.WorkflowID, "child_run_id": child.RunID.String(), "workflow_type": c.Name, "queue": queue}})
	return e.createRun(ctx, tx, child, c.InputSize)
}

// continueAsNew closes the run and starts a fresh run with the same workflow ID and a
// new input. It keeps the concurrency slot, the parent link and unread signals.
func (e *Engine) continueAsNew(ctx context.Context, tx *store.Tx, run *store.RunRow, input json.RawMessage, inputBytes int) error {
	nextID := store.NewID()
	if err := e.closeRun(ctx, tx, run, api.StatusContinuedAsNew, nil, nil, closeOpts{keepSlot: true, skipParent: true,
		details: map[string]any{"next_run_id": nextID.String(), "input_bytes": inputBytes}}); err != nil {
		return err
	}
	next := &store.RunRow{RunID: nextID, NS: run.NS, WorkflowID: run.WorkflowID, WorkflowType: run.WorkflowType,
		Queue: run.Queue, Status: api.StatusRunning, Input: input, Tags: run.Tags, ConcurrencyKey: run.ConcurrencyKey,
		Priority: run.Priority, ParentRunID: run.ParentRunID, ParentSeq: run.ParentSeq, ParentClosePolicy: run.ParentClosePolicy,
		ContinuedFrom: &run.RunID, ExecutionDeadline: run.ExecutionDeadline, RunTimeoutMS: run.RunTimeoutMS,
		ScheduleID: run.ScheduleID, ScheduledFor: run.ScheduledFor, BackfillID: run.BackfillID, TraceCtx: run.TraceCtx}
	if err := tx.InsertRun(ctx, next); err != nil {
		return err
	}
	tx.AddEvent(startedEvent(next, inputBytes))
	tx.Count(next.NS, api.UsageContinueAsNew, 1)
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
		run, task, err := lockRunAndTask(ctx, tx, ns, taskID, token, "workflow")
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
		delay := WorkflowTaskBackoff(task.Attempt)
		if tx.RecordAttempt(task.Attempt) {
			d := map[string]any{"error": store.ErrDetail(&failure), "retry_in_ms": delay.Milliseconds(), "task": run.TaskCount + 1}
			if task.ClaimedAt != nil {
				d["started_at"] = *task.ClaimedAt
			}
			tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventWorkflowTaskFailed, Attempt: store.Ptr(task.Attempt),
				Worker: store.StrPtr(task.LeaseOwner), Details: d})
		}
		return tx.RequeueTask(ctx, task, delay, true)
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
	if err := e.getAll(ctx, []*[]byte{&c.Input, &c.Heartbeat}); err != nil {
		return nil, err
	}
	return &api.ActivityTask{
		TaskID: c.Task.ID, LeaseToken: c.Task.LeaseToken.String(),
		RunID: c.Task.RunID.String(), WorkflowID: c.WorkflowID, WorkflowType: c.WorkflowType,
		Seq: c.Task.Seq, Name: c.Name, Input: c.Input, Attempt: c.Task.Attempt,
		Heartbeat: c.Heartbeat, Options: c.Options, Deadline: c.Task.AttemptDeadline,
		IdempotencyKey: c.Task.RunID.String() + "/" + strconv.Itoa(c.Task.Seq),
		TraceParent:    c.TraceCtx,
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
	outputBytes := len(req.Output)
	if req.Output, err = e.put(ctx, ns, req.Output); err != nil {
		return err
	}
	return e.DB.InTx(ctx, func(tx *store.Tx) error {
		run, task, err := lockRunAndTask(ctx, tx, ns, taskID, token, "activity")
		if err != nil {
			return err
		}
		if err := tx.CloseStep(ctx, run.RunID, task.Seq, req.Output, nil); err != nil {
			return err
		}
		if err := tx.DeleteTask(ctx, task.ID); err != nil {
			return err
		}
		tx.AddEvent(attemptEvent(run, task, api.EventActivityCompleted, map[string]any{"output_bytes": outputBytes}))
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
		run, task, err := lockRunAndTask(ctx, tx, ns, taskID, token, "activity")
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
		changed, err := tx.CloseStepIfOpen(ctx, run.RunID, task.Seq, api.StepCanceled, nil, &api.Error{Type: "Canceled", Message: "canceled by the workflow"})
		if changed {
			d := map[string]any{}
			if failure != nil {
				d["error"] = store.ErrDetail(failure)
			}
			tx.AddEvent(attemptEvent(run, task, api.EventActivityCanceled, d))
		}
		metrics.Activities.WithLabelValues("canceled").Inc()
		return err
	}
	now, err := tx.Now(ctx)
	if err != nil {
		return err
	}
	// When this attempt's deadline was the overall (schedule-to-close) deadline, the
	// worker's StartToCloseTimeout is really the total time running out. Record it the
	// same way the reaper would, so the result does not depend on who reports first.
	if failure != nil && failure.Type == "StartToCloseTimeout" && task.ScheduleDeadline != nil &&
		task.AttemptDeadline != nil && !task.AttemptDeadline.Before(*task.ScheduleDeadline) {
		failure = &api.Error{Type: "ScheduleToCloseTimeout", Message: "activity exceeded its total time from scheduling", NonRetryable: true}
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
		if tx.RecordAttempt(task.Attempt) {
			tx.AddEvent(attemptEvent(run, task, api.EventActivityAttemptFailed, map[string]any{
				"error": store.ErrDetail(failure), "retry_in_ms": delay.Milliseconds(), "next_attempt_at": now.Add(delay)}))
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
	final := api.EventActivityFailed
	if strings.HasSuffix(failure.Type, "Timeout") {
		final = api.EventActivityTimedOut
	}
	tx.AddEvent(attemptEvent(run, task, final, map[string]any{"error": store.ErrDetail(failure)}))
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

// scheduleActivities journals activities and queues their first attempts in one go.
func (e *Engine) scheduleActivities(ctx context.Context, tx *store.Tx, run *store.RunRow, cmds []api.Command, traceCtx string) error {
	acts := make([]store.NewActivity, len(cmds))
	for i, c := range cmds {
		if c.Activity.Queue != run.Queue {
			if err := ValidateIndexedIdentifier("activity.queue", c.Activity.Queue); err != nil {
				return err
			}
		}
		acts[i] = store.NewActivity{Seq: c.Seq, Name: c.Name, Input: c.Input, Opts: *c.Activity}
	}
	if err := tx.InsertActivitySteps(ctx, run.NS, run.RunID, acts, traceCtx, run.TaskCount+1); err != nil {
		return err
	}
	for _, c := range cmds {
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventActivityScheduled, Seq: store.Ptr(c.Seq),
			Details: activityScheduledDetails(c)})
	}
	return nil
}

// attemptEvent describes the end of one activity attempt: who ran it and when it started.
// A task that never started (e.g. its overall deadline passed while queued) has no worker.
func attemptEvent(run *store.RunRow, task *store.TaskRow, typ string, d map[string]any) store.Event {
	if d == nil {
		d = map[string]any{}
	}
	worker := ""
	if task.LeaseToken != nil {
		worker = task.LeaseOwner
		if task.ClaimedAt != nil {
			d["started_at"] = *task.ClaimedAt
		}
	} else {
		d["never_started"] = true
	}
	return store.Event{NS: run.NS, RunID: run.RunID, Type: typ, Seq: store.Ptr(task.Seq), Attempt: store.Ptr(task.Attempt),
		Worker: store.StrPtr(worker), Details: d}
}

func activityScheduledDetails(c api.Command) map[string]any {
	o := c.Activity
	d := map[string]any{"name": c.Name, "queue": o.Queue, "input_bytes": c.InputSize}
	if o.StartToClose.D() > 0 {
		d["start_to_close"] = o.StartToClose.D().String()
	}
	if o.ScheduleToClose.D() > 0 {
		d["schedule_to_close"] = o.ScheduleToClose.D().String()
	}
	if o.HeartbeatTimeout.D() > 0 {
		d["heartbeat_timeout"] = o.HeartbeatTimeout.D().String()
	}
	max := 0
	if o.RetryPolicy != nil {
		max = o.RetryPolicy.MaxAttempts
	}
	d["max_attempts"] = max
	return d
}

// lockRunAndTask locks the run (first, per the locking rule) and then the task,
// checking that the lease belongs to the kind of task being completed or failed.
func lockRunAndTask(ctx context.Context, tx *store.Tx, ns string, taskID int64, token uuid.UUID, kind string) (*store.RunRow, *store.TaskRow, error) {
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
	if task.Kind != kind {
		return nil, nil, leaseLost(store.ErrNotFound)
	}
	return run, task, nil
}

func ignoreNotFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// ValidStickyID checks a worker's sticky ID: empty, or a UUID (what the SDK sends). It
// is stored on the run and sent in NOTIFY payloads, so it must stay short.
func ValidStickyID(id string) error {
	if id == "" {
		return nil
	}
	if _, err := uuid.Parse(id); err != nil || len(id) != 36 {
		return errf(CodeBadRequest, "sticky_id must be a UUID")
	}
	return nil
}
