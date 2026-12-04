package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// ---- Sutra workflows and activities (same logic as the Temporal ones) ----

func sStep(ctx context.Context, in Input) (string, error) {
	time.Sleep(50 * time.Millisecond)
	return "ok", nil
}

func sFail(ctx context.Context, typ string) (string, error) {
	return "", sutra.NewError(typ, "always fails")
}

// sLong works for in.Seconds, heartbeating a tick count every 200ms; it resumes from
// the last heartbeat of an earlier attempt.
func sLong(ctx context.Context, in Input) (string, error) {
	var done int
	sutra.HeartbeatDetails(ctx, &done)
	for done < in.Seconds*5 {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		done++
		sutra.RecordHeartbeat(ctx, done)
	}
	return "long-done", nil
}

func sWebhookWF(ctx sutra.Context, in Input) (string, error) {
	if _, err := sutra.ExecuteActivity[string](ctx, "InitWebhook", in, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(ctx); err != nil {
		return "", err
	}
	return sutra.ExecuteActivity[string](ctx, "PostWebhookData", "WebhookDown", sutra.ActivityOptions{
		Queue: in.ActivityQueue, StartToClose: 10 * time.Second,
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: ms(in.InitialMS), BackoffCoefficient: 2, MaxInterval: ms(in.MaxMS), MaxAttempts: in.MaxAttempts},
	}).Get(ctx)
}

func sLongWF(ctx sutra.Context, in Input) (string, error) {
	return sutra.ExecuteActivity[string](ctx, "Long", in, sutra.ActivityOptions{
		Queue: in.ActivityQueue, StartToClose: 2 * time.Minute, HeartbeatTimeout: ms(in.HBTimeoutMS),
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: 100 * time.Millisecond, BackoffCoefficient: 2, MaxInterval: 10 * time.Second, MaxAttempts: in.MaxAttempts},
	}).Get(ctx)
}

func sFailWF(ctx sutra.Context, in Input) (string, error) {
	return sutra.ExecuteActivity[string](ctx, "Fail", "Boom", sutra.ActivityOptions{StartToClose: 10 * time.Second,
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: 100 * time.Millisecond, BackoffCoefficient: 2, MaxInterval: time.Second, MaxAttempts: in.MaxAttempts}}).Get(ctx)
}

// sFlowWF: activity, timer, signal, child workflow, complete.
func sFlowWF(ctx sutra.Context, in Input) (string, error) {
	if _, err := sutra.ExecuteActivity[string](ctx, "Step", in, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(ctx); err != nil {
		return "", err
	}
	if err := sutra.Sleep(ctx, ms(in.TimerMS)); err != nil {
		return "", err
	}
	var sig string
	sutra.GetSignalChannel(ctx, "go").Receive(ctx, &sig)
	child, err := sutra.ExecuteChildWorkflow[string](ctx, sutra.ChildOptions{ID: in.ChildID}, "ChildWF", in).Get(ctx)
	if err != nil {
		return "", err
	}
	return sig + "+" + child, nil
}

func sChildWF(ctx sutra.Context, in Input) (string, error) {
	if err := sutra.Sleep(ctx, ms(in.ChildSleepMS)); err != nil {
		return "", err
	}
	return "child-done", nil
}

// sCancelWF runs a long activity; when the workflow is canceled it returns the cancel error.
func sCancelWF(ctx sutra.Context, in Input) (string, error) {
	return sutra.ExecuteActivity[string](ctx, "Long", in, sutra.ActivityOptions{
		StartToClose: 2 * time.Minute, HeartbeatTimeout: ms(in.HBTimeoutMS),
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: 100 * time.Millisecond, MaxAttempts: 1},
	}).Get(ctx)
}

// sSigWF receives in.Count "item" signals and returns them in arrival order.
func sSigWF(ctx sutra.Context, in Input) ([]int, error) {
	ch := sutra.GetSignalChannel(ctx, "item")
	var got []int
	for range in.Count {
		var v int
		ch.Receive(ctx, &v)
		got = append(got, v)
	}
	return got, nil
}

func sSleepWF(ctx sutra.Context, in Input) (string, error) {
	if err := sutra.Sleep(ctx, ms(in.SleepMS)); err != nil {
		return "", err
	}
	return "slept", nil
}

// sLoopWF sleeps, then continues as new, forever.
func sLoopWF(ctx sutra.Context, in Input) (string, error) {
	if err := sutra.Sleep(ctx, ms(in.SleepMS)); err != nil {
		return "", err
	}
	return "", sutra.NewContinueAsNewError(ctx, in)
}

// sTimeoutParentWF runs a child with a run timeout and returns how the child failed.
func sTimeoutParentWF(ctx sutra.Context, in Input) (string, error) {
	_, err := sutra.ExecuteChildWorkflow[string](ctx, sutra.ChildOptions{ID: in.ChildID, RunTimeout: ms(in.ChildRunTimeoutMS)},
		"SleepWF", Input{SleepMS: in.ChildSleepMS}).Get(ctx)
	var e *sutra.Error
	if errors.As(err, &e) {
		return "error:" + e.Type, nil
	}
	return fmt.Sprintf("other:%v", err), nil
}

// sReportWF sleeps 1s and returns the schedule fire time it stands for.
func sReportWF(ctx sutra.Context, in Input) (string, error) {
	if err := sutra.Sleep(ctx, ms(in.SleepMS)); err != nil {
		return "", err
	}
	if t := sutra.GetWorkflowInfo(ctx).ScheduledFor; t != nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	return "none", nil
}

func registerSutraActivities(w *sutra.Worker) {
	sutra.RegisterActivity(w, "InitWebhook", sStep)
	sutra.RegisterActivity(w, "Step", sStep)
	sutra.RegisterActivity(w, "PostWebhookData", sFail)
	sutra.RegisterActivity(w, "Fail", sFail)
	sutra.RegisterActivity(w, "Long", sLong)
}

func registerSutraWorkflows(w *sutra.Worker) {
	sutra.RegisterWorkflow(w, "WebhookWF", sWebhookWF)
	sutra.RegisterWorkflow(w, "LongWF", sLongWF)
	sutra.RegisterWorkflow(w, "FailWF", sFailWF)
	sutra.RegisterWorkflow(w, "FlowWF", sFlowWF)
	sutra.RegisterWorkflow(w, "ChildWF", sChildWF)
	sutra.RegisterWorkflow(w, "CancelWF", sCancelWF)
	sutra.RegisterWorkflow(w, "SigWF", sSigWF)
	sutra.RegisterWorkflow(w, "SleepWF", sSleepWF)
	sutra.RegisterWorkflow(w, "LoopWF", sLoopWF)
	sutra.RegisterWorkflow(w, "TimeoutParentWF", sTimeoutParentWF)
	sutra.RegisterWorkflow(w, "ReportWF", sReportWF)
}

// ---- adapter ----

type sutraEngine struct {
	url, key, ns string
	c            *sutra.Client
}

func newSutra(url, key, ns string) (*sutraEngine, error) {
	c, err := sutra.NewClient(sutra.ClientOptions{URL: url, APIKey: key, Namespace: ns, RetryFor: 20 * time.Second})
	if err != nil {
		return nil, err
	}
	return &sutraEngine{url: url, key: key, ns: ns, c: c}, nil
}

// ensureNamespace creates the namespace (409 = already there).
func (e *sutraEngine) ensureNamespace(ctx context.Context) error {
	body := fmt.Sprintf(`{"name":%q,"retention_days":1}`, e.ns)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, e.url+"/api/v1/namespaces", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+e.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusConflict {
		return fmt.Errorf("create namespace %s: %d %s", e.ns, resp.StatusCode, b)
	}
	return nil
}

func (e *sutraEngine) Name() string { return "sutra" }

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func (e *sutraEngine) StartWorker(queue, identity string) (func(), error) {
	w := sutra.NewWorker(e.c, queue, sutra.WorkerOptions{Identity: identity, ShutdownGrace: time.Second, Logger: quietLogger(), WorkflowTaskHeartbeat: time.Second})
	registerSutraActivities(w)
	registerSutraWorkflows(w)
	w.Start()
	return w.Stop, nil
}

func (e *sutraEngine) StartActivityWorker(queue, identity string) (func(), error) {
	w := sutra.NewWorker(e.c, queue, sutra.WorkerOptions{Identity: identity, ShutdownGrace: time.Second, Logger: quietLogger()})
	registerSutraActivities(w)
	w.Start()
	return w.Stop, nil
}

func (e *sutraEngine) Start(ctx context.Context, id, queue, wfType string, in Input) (string, error) {
	r, err := e.c.StartWorkflow(ctx, sutra.StartOptions{ID: id, Queue: queue}, wfType, in)
	if err != nil {
		return "", err
	}
	return r.RunID, nil
}

func (e *sutraEngine) Signal(ctx context.Context, id, _, name string, v any) error {
	return e.c.SignalWorkflow(ctx, id, name, v)
}

func (e *sutraEngine) Cancel(ctx context.Context, id, _ string) error {
	return e.c.CancelWorkflow(ctx, id, "compare: cancel")
}

func (e *sutraEngine) Terminate(ctx context.Context, id, _, reason string) error {
	return e.c.TerminateWorkflow(ctx, id, reason)
}

func (e *sutraEngine) Wait(ctx context.Context, id, runID string) (Closed, error) {
	h, err := e.c.GetWorkflow(ctx, id)
	if err != nil {
		return Closed{}, err
	}
	_ = h.Get(ctx, nil)
	r, err := e.c.Describe(ctx, id, runID)
	if err != nil {
		return Closed{}, err
	}
	out := Closed{Status: r.Status}
	if r.Error != nil {
		out.ErrType, out.ErrMsg = r.Error.Type, r.Error.Message
	}
	return out, nil
}

func (e *sutraEngine) Pending(ctx context.Context, id, runID string) ([]Pending, error) {
	list, err := e.c.PendingActivities(ctx, id, runID)
	if err != nil {
		return nil, err
	}
	var out []Pending
	for _, p := range list {
		n := Pending{Name: p.Name, RawState: p.State, State: p.State, Attempt: p.Attempt, MaxAttempts: p.MaxAttempts,
			LastWorker: p.LastWorker, NextAttemptAt: p.NextAttemptAt, LastStartedAt: p.LastStartedAt,
			LastFailedAt: p.LastAttemptFailedAt, LastHeartbeatAt: p.LastHeartbeatAt, ScheduledAt: p.ScheduledAt}
		if p.Worker != nil {
			n.LastWorker = *p.Worker // the worker holding the attempt now
		}
		if p.LastFailure != nil {
			n.FailType, n.FailMsg = p.LastFailure.Type, p.LastFailure.Message
		}
		if p.CurrentRetryIntervalMS != nil {
			d := time.Duration(*p.CurrentRetryIntervalMS) * time.Millisecond
			n.RetryInterval = &d
		}
		if p.HeartbeatTimeoutMS != nil {
			d := time.Duration(*p.HeartbeatTimeoutMS) * time.Millisecond
			n.HeartbeatTimeout = &d
		}
		if len(p.HeartbeatDetails) > 0 {
			n.HeartbeatDetails = string(p.HeartbeatDetails)
		}
		out = append(out, n)
	}
	return out, nil
}

// RunSummary and Usage are Sutra-only views the scenarios also check.
func (e *sutraEngine) Summary(ctx context.Context, id, runID string) (*api.RunSummary, error) {
	return e.c.RunSummary(ctx, id, runID)
}

func (e *sutraEngine) Usage(ctx context.Context) (*api.UsageResponse, error) {
	return e.c.Usage(ctx, "", "")
}

func (e *sutraEngine) RawEvents(ctx context.Context, id, runID string) ([]api.Event, error) {
	return e.c.AllEvents(ctx, id, runID)
}

// sutraCanon maps Sutra event types to the canonical list. Sutra names ARE the
// canonical names; only events with no Temporal counterpart are dropped.
var sutraCanon = map[string]struct{ canon, drop string }{
	api.EventActivityAttemptFailed: {"", "ED3"},
	api.EventSignalConsumed:        {"", "ED4"},
}

func (e *sutraEngine) Events(ctx context.Context, id, runID string) ([]Ev, error) {
	raw, err := e.c.AllEvents(ctx, id, runID)
	if err != nil {
		return nil, err
	}
	out := make([]Ev, 0, len(raw))
	for _, r := range raw {
		ev := Ev{Raw: r.Type, Canon: r.Type, At: r.At, Worker: r.Worker, Extra: r.Details}
		if m, ok := sutraCanon[r.Type]; ok {
			ev.Canon, ev.DropWhy = m.canon, m.drop
		}
		if r.Attempt != nil {
			ev.Attempt = *r.Attempt
		}
		if er, ok := r.Details["error"].(map[string]any); ok {
			ev.ErrType, _ = er["type"].(string)
			ev.ErrMsg, _ = er["message"].(string)
		}
		if s, ok := r.Details["started_at"].(string); ok {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				ev.StartedAt = &t
			}
		}
		out = append(out, ev)
	}
	return out, nil
}

func (e *sutraEngine) ChildRunID(ctx context.Context, parentID, parentRunID string) (string, string, error) {
	evs, err := e.c.AllEvents(ctx, parentID, parentRunID)
	if err != nil {
		return "", "", err
	}
	for _, ev := range evs {
		if ev.Type == api.EventChildWorkflowStarted {
			return fmt.Sprint(ev.Details["child_workflow_id"]), fmt.Sprint(ev.Details["child_run_id"]), nil
		}
	}
	return "", "", errors.New("no ChildWorkflowStarted event")
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

var _ = json.Marshal
