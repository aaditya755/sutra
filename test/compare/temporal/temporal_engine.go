package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	commonpb "go.temporal.io/api/common/v1"
	enumspb "go.temporal.io/api/enums/v1"
	failurepb "go.temporal.io/api/failure/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	tlog "go.temporal.io/sdk/log"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/debrajrout/sutra/sdk/api"
)

// ---- Temporal workflows and activities (same logic as the Sutra ones) ----

func tStep(ctx context.Context, in Input) (string, error) {
	time.Sleep(50 * time.Millisecond)
	return "ok", nil
}

func tFail(ctx context.Context, typ string) (string, error) {
	return "", temporal.NewApplicationError("always fails", typ)
}

func tLong(ctx context.Context, in Input) (string, error) {
	var done int
	if activity.HasHeartbeatDetails(ctx) {
		_ = activity.GetHeartbeatDetails(ctx, &done)
	}
	for done < in.Seconds*5 {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		done++
		activity.RecordHeartbeat(ctx, done)
	}
	return "long-done", nil
}

func retry(initialMS, maxMS, maxAttempts int) *temporal.RetryPolicy {
	return &temporal.RetryPolicy{InitialInterval: ms(initialMS), BackoffCoefficient: 2, MaximumInterval: ms(maxMS), MaximumAttempts: int32(maxAttempts)}
}

func tWebhookWF(ctx workflow.Context, in Input) (string, error) {
	c1 := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 10 * time.Second})
	if err := workflow.ExecuteActivity(c1, "InitWebhook", in).Get(c1, nil); err != nil {
		return "", err
	}
	c2 := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{TaskQueue: in.ActivityQueue, StartToCloseTimeout: 10 * time.Second,
		RetryPolicy: retry(in.InitialMS, in.MaxMS, in.MaxAttempts)})
	var out string
	err := workflow.ExecuteActivity(c2, "PostWebhookData", "WebhookDown").Get(c2, &out)
	return out, err
}

func tLongWF(ctx workflow.Context, in Input) (string, error) {
	c := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{TaskQueue: in.ActivityQueue, StartToCloseTimeout: 2 * time.Minute,
		HeartbeatTimeout: ms(in.HBTimeoutMS), RetryPolicy: retry(100, 10000, in.MaxAttempts)})
	var out string
	err := workflow.ExecuteActivity(c, "Long", in).Get(c, &out)
	return out, err
}

func tFailWF(ctx workflow.Context, in Input) (string, error) {
	c := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 10 * time.Second, RetryPolicy: retry(100, 1000, in.MaxAttempts)})
	var out string
	err := workflow.ExecuteActivity(c, "Fail", "Boom").Get(c, &out)
	return out, err
}

func tFlowWF(ctx workflow.Context, in Input) (string, error) {
	c := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 10 * time.Second})
	if err := workflow.ExecuteActivity(c, "Step", in).Get(c, nil); err != nil {
		return "", err
	}
	if err := workflow.Sleep(ctx, ms(in.TimerMS)); err != nil {
		return "", err
	}
	var sig string
	workflow.GetSignalChannel(ctx, "go").Receive(ctx, &sig)
	cc := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{WorkflowID: in.ChildID})
	var child string
	if err := workflow.ExecuteChildWorkflow(cc, "ChildWF", in).Get(cc, &child); err != nil {
		return "", err
	}
	return sig + "+" + child, nil
}

func tChildWF(ctx workflow.Context, in Input) (string, error) {
	if err := workflow.Sleep(ctx, ms(in.ChildSleepMS)); err != nil {
		return "", err
	}
	return "child-done", nil
}

func tCancelWF(ctx workflow.Context, in Input) (string, error) {
	c := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 2 * time.Minute,
		HeartbeatTimeout: ms(in.HBTimeoutMS), RetryPolicy: retry(100, 1000, 1)})
	var out string
	err := workflow.ExecuteActivity(c, "Long", in).Get(c, &out)
	return out, err
}

func tSigWF(ctx workflow.Context, in Input) ([]int, error) {
	ch := workflow.GetSignalChannel(ctx, "item")
	var got []int
	for range in.Count {
		var v int
		ch.Receive(ctx, &v)
		got = append(got, v)
	}
	return got, nil
}

func tSleepWF(ctx workflow.Context, in Input) (string, error) {
	if err := workflow.Sleep(ctx, ms(in.SleepMS)); err != nil {
		return "", err
	}
	return "slept", nil
}

func tLoopWF(ctx workflow.Context, in Input) (string, error) {
	if err := workflow.Sleep(ctx, ms(in.SleepMS)); err != nil {
		return "", err
	}
	return "", workflow.NewContinueAsNewError(ctx, "LoopWF", in)
}

// tTimeoutParentWF runs a child with a run timeout and returns how the child failed.
func tTimeoutParentWF(ctx workflow.Context, in Input) (string, error) {
	cc := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{WorkflowID: in.ChildID, WorkflowRunTimeout: ms(in.ChildRunTimeoutMS)})
	err := workflow.ExecuteChildWorkflow(cc, "SleepWF", Input{SleepMS: in.ChildSleepMS}).Get(cc, nil)
	var te *temporal.TimeoutError
	if errors.As(err, &te) {
		return "timeout:" + te.TimeoutType().String(), nil
	}
	return fmt.Sprintf("other:%v", err), nil
}

var scheduledStartKey = temporal.NewSearchAttributeKeyTime("TemporalScheduledStartTime")

// tReportWF sleeps and returns the schedule fire time (TemporalScheduledStartTime search attribute).
func tReportWF(ctx workflow.Context, in Input) (string, error) {
	if err := workflow.Sleep(ctx, ms(in.SleepMS)); err != nil {
		return "", err
	}
	if t, ok := workflow.GetTypedSearchAttributes(ctx).GetTime(scheduledStartKey); ok {
		return t.UTC().Format(time.RFC3339), nil
	}
	return "none", nil
}

func registerTemporalActivities(w worker.Worker) {
	for name, fn := range map[string]any{"InitWebhook": tStep, "Step": tStep, "PostWebhookData": tFail, "Fail": tFail, "Long": tLong} {
		w.RegisterActivityWithOptions(fn, activity.RegisterOptions{Name: name})
	}
}

func registerTemporalWorkflows(w worker.Worker) {
	for name, fn := range map[string]any{"WebhookWF": tWebhookWF, "LongWF": tLongWF, "FailWF": tFailWF, "FlowWF": tFlowWF,
		"ChildWF": tChildWF, "CancelWF": tCancelWF, "SigWF": tSigWF, "SleepWF": tSleepWF, "LoopWF": tLoopWF,
		"TimeoutParentWF": tTimeoutParentWF, "ReportWF": tReportWF} {
		w.RegisterWorkflowWithOptions(fn, workflow.RegisterOptions{Name: name})
	}
}

// ---- adapter ----

type temporalEngine struct {
	c client.Client
}

func newTemporal(hostPort, ns string) (*temporalEngine, error) {
	c, err := client.Dial(client.Options{HostPort: hostPort, Namespace: ns, Logger: tlog.NewStructuredLogger(quietLogger())})
	if err != nil {
		return nil, err
	}
	return &temporalEngine{c: c}, nil
}

func (e *temporalEngine) Name() string { return "temporal" }

func (e *temporalEngine) StartWorker(queue, identity string) (func(), error) {
	w := worker.New(e.c, queue, worker.Options{Identity: identity})
	registerTemporalActivities(w)
	registerTemporalWorkflows(w)
	return w.Stop, w.Start()
}

func (e *temporalEngine) StartActivityWorker(queue, identity string) (func(), error) {
	w := worker.New(e.c, queue, worker.Options{Identity: identity, DisableWorkflowWorker: true})
	registerTemporalActivities(w)
	return w.Stop, w.Start()
}

func (e *temporalEngine) Start(ctx context.Context, id, queue, wfType string, in Input) (string, error) {
	r, err := e.c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: queue}, wfType, in)
	if err != nil {
		return "", err
	}
	return r.GetRunID(), nil
}

func (e *temporalEngine) Signal(ctx context.Context, id, runID, name string, v any) error {
	return e.c.SignalWorkflow(ctx, id, runID, name, v)
}

func (e *temporalEngine) Cancel(ctx context.Context, id, runID string) error {
	return e.c.CancelWorkflow(ctx, id, runID)
}

func (e *temporalEngine) Terminate(ctx context.Context, id, runID, reason string) error {
	return e.c.TerminateWorkflow(ctx, id, runID, reason)
}

var temporalStatus = map[enumspb.WorkflowExecutionStatus]string{
	enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING:          api.StatusRunning,
	enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED:        api.StatusCompleted,
	enumspb.WORKFLOW_EXECUTION_STATUS_FAILED:           api.StatusFailed,
	enumspb.WORKFLOW_EXECUTION_STATUS_CANCELED:         api.StatusCanceled,
	enumspb.WORKFLOW_EXECUTION_STATUS_TERMINATED:       api.StatusTerminated,
	enumspb.WORKFLOW_EXECUTION_STATUS_CONTINUED_AS_NEW: api.StatusContinuedAsNew,
	enumspb.WORKFLOW_EXECUTION_STATUS_TIMED_OUT:        "TIMED_OUT",
}

func (e *temporalEngine) Wait(ctx context.Context, id, runID string) (Closed, error) {
	_ = e.c.GetWorkflow(ctx, id, runID).Get(ctx, nil)
	d, err := e.c.DescribeWorkflowExecution(ctx, id, runID)
	if err != nil {
		return Closed{}, err
	}
	out := Closed{Status: temporalStatus[d.WorkflowExecutionInfo.Status]}
	if out.Status == api.StatusFailed {
		evs, err := e.history(ctx, id, runID)
		if err != nil {
			return out, err
		}
		if a := evs[len(evs)-1].GetWorkflowExecutionFailedEventAttributes(); a != nil {
			f := a.GetFailure()
			if f.GetCause() != nil {
				out.Wrapped = failType(f) + ": " + f.GetMessage()
				f = rootCause(f)
			}
			out.ErrType, out.ErrMsg = failType(f), f.GetMessage()
		}
	}
	return out, nil
}

// failType turns a Temporal Failure into the error type Sutra would use.
func failType(f *failurepb.Failure) string {
	if f == nil {
		return ""
	}
	if a := f.GetApplicationFailureInfo(); a != nil {
		return a.GetType()
	}
	if t := f.GetTimeoutFailureInfo(); t != nil {
		switch t.GetTimeoutType() {
		case enumspb.TIMEOUT_TYPE_HEARTBEAT:
			return "HeartbeatTimeout"
		case enumspb.TIMEOUT_TYPE_START_TO_CLOSE:
			return "StartToCloseTimeout"
		case enumspb.TIMEOUT_TYPE_SCHEDULE_TO_CLOSE:
			return "ScheduleToCloseTimeout"
		case enumspb.TIMEOUT_TYPE_SCHEDULE_TO_START:
			return "ScheduleToStartTimeout"
		}
	}
	if f.GetCanceledFailureInfo() != nil {
		return "Canceled"
	}
	if f.GetTerminatedFailureInfo() != nil {
		return "Terminated"
	}
	if f.GetActivityFailureInfo() != nil {
		return "ActivityFailure"
	}
	return "Failure"
}

func rootCause(f *failurepb.Failure) *failurepb.Failure {
	for f.GetCause() != nil {
		f = f.GetCause()
	}
	return f
}

func payloadText(p *commonpb.Payloads) string {
	if p == nil || len(p.Payloads) == 0 {
		return ""
	}
	return strings.TrimSpace(string(p.Payloads[0].GetData()))
}

func tsPtr(t interface{ AsTime() time.Time }, valid bool) *time.Time {
	if !valid {
		return nil
	}
	v := t.AsTime()
	return &v
}

func (e *temporalEngine) Pending(ctx context.Context, id, runID string) ([]Pending, error) {
	d, err := e.c.DescribeWorkflowExecution(ctx, id, runID)
	if err != nil {
		return nil, err
	}
	var out []Pending
	for _, p := range d.PendingActivities {
		n := Pending{Name: p.GetActivityType().GetName(), RawState: strings.TrimPrefix(enumspb.PendingActivityState_name[int32(p.GetState())], "PENDING_ACTIVITY_STATE_"), Attempt: int(p.GetAttempt()),
			MaxAttempts: int(p.GetMaximumAttempts()), LastWorker: p.GetLastWorkerIdentity(),
			NextAttemptAt:   tsPtr(p.GetNextAttemptScheduleTime(), p.GetNextAttemptScheduleTime() != nil),
			LastStartedAt:   tsPtr(p.GetLastStartedTime(), p.GetLastStartedTime() != nil),
			LastFailedAt:    tsPtr(p.GetLastAttemptCompleteTime(), p.GetLastAttemptCompleteTime() != nil),
			LastHeartbeatAt: tsPtr(p.GetLastHeartbeatTime(), p.GetLastHeartbeatTime() != nil),
			ScheduledAt:     tsPtr(p.GetScheduledTime(), p.GetScheduledTime() != nil),
		}
		switch p.GetState() {
		case enumspb.PENDING_ACTIVITY_STATE_SCHEDULED:
			n.State = api.PendingScheduled
			if n.NextAttemptAt != nil {
				n.State = api.PendingRetryWait // ED6: Temporal has no separate backoff state
			}
		case enumspb.PENDING_ACTIVITY_STATE_STARTED:
			n.State = api.PendingStarted
		case enumspb.PENDING_ACTIVITY_STATE_CANCEL_REQUESTED:
			n.State = api.PendingCancelRequested
		default:
			n.State = n.RawState
		}
		if f := p.GetLastFailure(); f != nil {
			n.FailType, n.FailMsg = failType(f), f.GetMessage()
		}
		if r := p.GetCurrentRetryInterval(); r != nil {
			v := r.AsDuration()
			n.RetryInterval = &v
		}
		if o := p.GetActivityOptions(); o != nil && o.GetHeartbeatTimeout() != nil && o.GetHeartbeatTimeout().AsDuration() > 0 {
			v := o.GetHeartbeatTimeout().AsDuration()
			n.HeartbeatTimeout = &v
		}
		n.HeartbeatDetails = payloadText(p.GetHeartbeatDetails())
		out = append(out, n)
	}
	return out, nil
}

func (e *temporalEngine) history(ctx context.Context, id, runID string) ([]*historypb.HistoryEvent, error) {
	it := e.c.GetWorkflowHistory(ctx, id, runID, false, enumspb.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
	var out []*historypb.HistoryEvent
	for it.HasNext() {
		ev, err := it.Next()
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, nil
}

// temporalCanon is the event mapping table: Temporal event type -> Sutra event type.
// An empty canon means "no Sutra counterpart"; drop names the expected difference.
var temporalCanon = map[enumspb.EventType]struct{ canon, drop string }{
	enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_STARTED:               {api.EventWorkflowStarted, ""},
	enumspb.EVENT_TYPE_WORKFLOW_TASK_SCHEDULED:                  {"", "ED1"},
	enumspb.EVENT_TYPE_WORKFLOW_TASK_STARTED:                    {"", "ED1"},
	enumspb.EVENT_TYPE_WORKFLOW_TASK_COMPLETED:                  {api.EventWorkflowTaskCompleted, ""},
	enumspb.EVENT_TYPE_WORKFLOW_TASK_FAILED:                     {api.EventWorkflowTaskFailed, ""},
	enumspb.EVENT_TYPE_WORKFLOW_TASK_TIMED_OUT:                  {api.EventWorkflowTaskTimedOut, ""},
	enumspb.EVENT_TYPE_ACTIVITY_TASK_SCHEDULED:                  {api.EventActivityScheduled, ""},
	enumspb.EVENT_TYPE_ACTIVITY_TASK_STARTED:                    {"", "ED2"},
	enumspb.EVENT_TYPE_ACTIVITY_TASK_COMPLETED:                  {api.EventActivityCompleted, ""},
	enumspb.EVENT_TYPE_ACTIVITY_TASK_FAILED:                     {api.EventActivityFailed, ""},
	enumspb.EVENT_TYPE_ACTIVITY_TASK_TIMED_OUT:                  {api.EventActivityTimedOut, ""},
	enumspb.EVENT_TYPE_ACTIVITY_TASK_CANCEL_REQUESTED:           {api.EventActivityCancelRequested, ""},
	enumspb.EVENT_TYPE_ACTIVITY_TASK_CANCELED:                   {api.EventActivityCanceled, ""},
	enumspb.EVENT_TYPE_TIMER_STARTED:                            {api.EventTimerStarted, ""},
	enumspb.EVENT_TYPE_TIMER_FIRED:                              {api.EventTimerFired, ""},
	enumspb.EVENT_TYPE_TIMER_CANCELED:                           {api.EventTimerCanceled, ""},
	enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_SIGNALED:              {api.EventSignalReceived, ""},
	enumspb.EVENT_TYPE_START_CHILD_WORKFLOW_EXECUTION_INITIATED: {api.EventChildWorkflowStarted, ""},
	enumspb.EVENT_TYPE_START_CHILD_WORKFLOW_EXECUTION_FAILED:    {api.EventChildWorkflowStartFailed, ""},
	enumspb.EVENT_TYPE_CHILD_WORKFLOW_EXECUTION_STARTED:         {"", "ED5"},
	enumspb.EVENT_TYPE_CHILD_WORKFLOW_EXECUTION_COMPLETED:       {api.EventChildWorkflowCompleted, ""},
	enumspb.EVENT_TYPE_CHILD_WORKFLOW_EXECUTION_FAILED:          {api.EventChildWorkflowFailed, ""},
	enumspb.EVENT_TYPE_CHILD_WORKFLOW_EXECUTION_TIMED_OUT:       {api.EventChildWorkflowFailed, ""}, // ED15
	enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_TIMED_OUT:             {api.EventWorkflowTimedOut, ""},
	enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_CANCEL_REQUESTED:      {api.EventWorkflowCancelRequested, ""},
	enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_COMPLETED:             {api.EventWorkflowCompleted, ""},
	enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_FAILED:                {api.EventWorkflowFailed, ""},
	enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_CANCELED:              {api.EventWorkflowCanceled, ""},
	enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_TERMINATED:            {api.EventWorkflowTerminated, ""},
	enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_CONTINUED_AS_NEW:      {api.EventWorkflowContinuedAsNew, ""},
}

func (e *temporalEngine) Events(ctx context.Context, id, runID string) ([]Ev, error) {
	raw, err := e.history(ctx, id, runID)
	if err != nil {
		return nil, err
	}
	started := map[int64]*historypb.HistoryEvent{} // ActivityTaskStarted by event id
	for _, r := range raw {
		if r.GetEventType() == enumspb.EVENT_TYPE_ACTIVITY_TASK_STARTED {
			started[r.GetEventId()] = r
		}
	}
	out := make([]Ev, 0, len(raw))
	lastTrigger := enumspb.EVENT_TYPE_UNSPECIFIED // the last non-workflow-task event
	for _, r := range raw {
		t := r.GetEventType()
		ev := Ev{Raw: eventName(t), At: r.GetEventTime().AsTime(), Extra: map[string]any{}}
		m, ok := temporalCanon[t]
		if !ok {
			m.canon, m.drop = "UNMAPPED:"+ev.Raw, ""
		}
		ev.Canon, ev.DropWhy = m.canon, m.drop
		// ED5: the workflow task Temporal runs only because the child started has no Sutra counterpart.
		if t == enumspb.EVENT_TYPE_WORKFLOW_TASK_COMPLETED && lastTrigger == enumspb.EVENT_TYPE_CHILD_WORKFLOW_EXECUTION_STARTED {
			ev.Canon, ev.DropWhy = "", "ED5"
		}
		switch t {
		case enumspb.EVENT_TYPE_WORKFLOW_TASK_SCHEDULED, enumspb.EVENT_TYPE_WORKFLOW_TASK_STARTED, enumspb.EVENT_TYPE_WORKFLOW_TASK_COMPLETED:
		default:
			lastTrigger = t
		}
		fromStarted := func(id int64) {
			if s := started[id]; s != nil {
				a := s.GetActivityTaskStartedEventAttributes()
				ev.Attempt, ev.Worker = int(a.GetAttempt()), a.GetIdentity()
				st := s.GetEventTime().AsTime()
				ev.StartedAt = &st
				if lf := a.GetLastFailure(); lf != nil {
					ev.Extra["last_failure_type"], ev.Extra["last_failure_message"] = failType(lf), lf.GetMessage()
				}
			}
		}
		switch t {
		case enumspb.EVENT_TYPE_WORKFLOW_TASK_COMPLETED:
			ev.Worker = r.GetWorkflowTaskCompletedEventAttributes().GetIdentity()
		case enumspb.EVENT_TYPE_ACTIVITY_TASK_STARTED:
			a := r.GetActivityTaskStartedEventAttributes()
			ev.Attempt, ev.Worker = int(a.GetAttempt()), a.GetIdentity()
		case enumspb.EVENT_TYPE_ACTIVITY_TASK_COMPLETED:
			a := r.GetActivityTaskCompletedEventAttributes()
			fromStarted(a.GetStartedEventId())
		case enumspb.EVENT_TYPE_ACTIVITY_TASK_FAILED:
			a := r.GetActivityTaskFailedEventAttributes()
			fromStarted(a.GetStartedEventId())
			ev.ErrType, ev.ErrMsg = failType(a.GetFailure()), a.GetFailure().GetMessage()
			ev.Extra["retry_state"] = a.GetRetryState().String()
		case enumspb.EVENT_TYPE_ACTIVITY_TASK_TIMED_OUT:
			a := r.GetActivityTaskTimedOutEventAttributes()
			fromStarted(a.GetStartedEventId())
			ev.ErrType, ev.ErrMsg = failType(a.GetFailure()), a.GetFailure().GetMessage()
		case enumspb.EVENT_TYPE_ACTIVITY_TASK_CANCELED:
			fromStarted(r.GetActivityTaskCanceledEventAttributes().GetStartedEventId())
		case enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_FAILED:
			f := r.GetWorkflowExecutionFailedEventAttributes().GetFailure()
			ev.ErrType, ev.ErrMsg = failType(rootCause(f)), rootCause(f).GetMessage()
		case enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_TERMINATED:
			ev.ErrMsg = r.GetWorkflowExecutionTerminatedEventAttributes().GetReason()
		}
		out = append(out, ev)
	}
	return out, nil
}

func (e *temporalEngine) ChildRunID(ctx context.Context, parentID, parentRunID string) (string, string, error) {
	raw, err := e.history(ctx, parentID, parentRunID)
	if err != nil {
		return "", "", err
	}
	for _, r := range raw {
		if a := r.GetChildWorkflowExecutionStartedEventAttributes(); a != nil {
			return a.GetWorkflowExecution().GetWorkflowId(), a.GetWorkflowExecution().GetRunId(), nil
		}
	}
	return "", "", errors.New("no ChildWorkflowExecutionStarted event")
}

// ActionsFromHistory counts Temporal actions the way the brief defines them: the
// workflow start, every activity attempt (attempt number on the activity's started
// event, or the pending attempt), timers, signals and child starts.
func temporalActions(raw []*historypb.HistoryEvent, countStart bool) map[string]int {
	a := map[string]int{}
	if countStart {
		a["workflow"] = 1
	}
	for _, r := range raw {
		switch r.GetEventType() {
		case enumspb.EVENT_TYPE_ACTIVITY_TASK_STARTED:
			a["activity_attempts"] += int(r.GetActivityTaskStartedEventAttributes().GetAttempt())
		case enumspb.EVENT_TYPE_TIMER_STARTED:
			a["timers"]++
		case enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_SIGNALED:
			a["signals"]++
		case enumspb.EVENT_TYPE_START_CHILD_WORKFLOW_EXECUTION_INITIATED:
			a["child_workflows"]++
		}
	}
	for _, k := range []string{"workflow", "activity_attempts", "timers", "signals", "child_workflows"} {
		a["total"] += a[k]
	}
	a["total"] += a["child_workflows"] // Temporal Cloud bills a child start as 2 actions

	return a
}

func (e *temporalEngine) Actions(ctx context.Context, id, runID string, countStart bool) (map[string]int, error) {
	raw, err := e.history(ctx, id, runID)
	if err != nil {
		return nil, err
	}
	return temporalActions(raw, countStart), nil
}

var _ = fmt.Sprint

// eventName is the proto name without its prefix, e.g. ACTIVITY_TASK_STARTED.
func eventName(t enumspb.EventType) string {
	return strings.TrimPrefix(enumspb.EventType_name[int32(t)], "EVENT_TYPE_")
}
