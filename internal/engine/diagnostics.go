package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// RunSummary builds the run page header: facts about the run and, for an open run,
// the list of things it is waiting on right now ("blockers"), most urgent first.
func (e *Engine) RunSummary(ctx context.Context, run *store.RunRow) (*api.RunSummary, error) {
	facts, err := e.DB.RunFacts(ctx, run)
	if err != nil {
		return nil, err
	}
	out := &api.RunSummary{
		Run: run.API(), ParentWorkflowID: facts.ParentWorkflowID, EventCount: facts.EventCount,
		HistoryBytes: facts.HistoryBytes, StepCounts: facts.StepCounts, OpenChildren: facts.OpenChildren,
		Actions: facts.Actions, WorkflowTask: facts.WorkflowTask, AttemptEventCap: e.DB.History.MaxAttemptEvents,
		Blockers: []api.Blocker{}, PendingActivities: []api.PendingActivity{},
	}
	out.Run.Input, out.Run.Result, out.Run.State = nil, nil, nil
	if !run.Open() {
		return out, nil
	}
	if out.PendingActivities, err = e.DB.PendingActivitiesOf(ctx, run.RunID); err != nil {
		return nil, err
	}
	out.Blockers = Blockers(run, facts, out.PendingActivities, time.Now())
	return out, nil
}

// Blockers explains, in plain sentences, what an open run waits on.
func Blockers(run *store.RunRow, f *store.RunFacts, pending []api.PendingActivity, _ time.Time) []api.Blocker {
	out := []api.Blocker{}
	if run.Status == api.StatusQueued {
		key := ""
		if run.ConcurrencyKey != nil {
			key = *run.ConcurrencyKey
		}
		out = append(out, api.Blocker{Kind: "concurrency", State: "QUEUED", Since: &run.CreatedAt,
			Detail: fmt.Sprintf("Waiting for a free slot in concurrency group %q.", key)})
		return out
	}
	if wt := f.WorkflowTask; wt != nil {
		b := api.Blocker{Kind: "workflow_task", State: wt.State}
		switch wt.State {
		case "RUNNING":
			b.Since, b.Until = wt.StartedAt, wt.LeaseExpiresAt
			b.Detail = fmt.Sprintf("Workflow code is running on worker %s.", deref(wt.Worker))
		case "RETRY_WAIT":
			b.Until = &wt.ReadyAt
			msg := "the last workflow task failed"
			if run.TaskError != nil {
				msg = "the last workflow task failed: " + run.TaskError.Error()
			}
			if run.TaskError != nil && run.TaskError.Type == "NonDeterminism" {
				b.State = "BLOCKED"
				b.Detail = "Blocked: the workflow code no longer matches this run's history. Deploy a fix, then press Retry now."
			} else {
				b.Detail = fmt.Sprintf("Attempt %d of the workflow task waits to retry (%s).", wt.Attempt, msg)
			}
		default:
			b.Since = &wt.ReadyAt
			b.Detail = fmt.Sprintf("Workflow task is waiting for a worker on queue %q.", run.Queue)
		}
		out = append(out, b)
	}
	for _, p := range pending {
		b := api.Blocker{Kind: "activity", Seq: ptr(p.Seq), Name: p.Name, State: p.State}
		attempt := attemptText(p.Attempt, p.MaxAttempts)
		switch p.State {
		case api.PendingRetryWait:
			b.Until = p.NextAttemptAt
			last := ""
			if p.LastFailure != nil {
				last = " Last failure: " + p.LastFailure.Error()
			}
			b.Detail = fmt.Sprintf("%s is waiting to retry: attempt %s starts at the next retry time.%s", p.Name, attempt, last)
		case api.PendingStarted, api.PendingCancelRequested:
			b.Since = p.LastStartedAt
			b.Until = p.LeaseExpiresAt
			b.Detail = fmt.Sprintf("%s attempt %s is running on worker %s.", p.Name, attempt, deref(p.Worker))
			if p.State == api.PendingCancelRequested {
				b.Detail += " The workflow asked it to stop; the worker learns this on its next heartbeat."
			}
		default:
			b.Since = &p.ReadyAt
			b.Detail = fmt.Sprintf("%s attempt %s is waiting for a worker on queue %q.", p.Name, attempt, p.Queue)
			if p.QueuePaused {
				b.Detail += " The queue is paused."
			}
		}
		out = append(out, b)
	}
	for _, t := range f.OpenTimers {
		b := api.Blocker{Kind: "timer", Seq: ptr(t.Seq), Name: t.Name, State: "WAITING", Until: t.FireAt}
		if t.FireAt != nil {
			b.Detail = fmt.Sprintf("Timer %s fires at %s.", nameOr(t.Name, "#"+fmt.Sprint(t.Seq)), t.FireAt.UTC().Format("2006-01-02 15:04:05 UTC"))
		}
		out = append(out, b)
	}
	for _, c := range f.OpenChildSteps {
		b := api.Blocker{Kind: "child", Seq: ptr(c.Seq), Name: c.Name, State: "RUNNING", Since: c.StartedAt,
			Detail: fmt.Sprintf("Waiting for child workflow %s to finish.", c.Name)}
		out = append(out, b)
	}
	if len(out) == 0 {
		out = append(out, api.Blocker{Kind: "idle", State: "IDLE",
			Detail: "Nothing is scheduled. The workflow is waiting for a signal or a condition in its code."})
	}
	return out
}

func attemptText(attempt, max int) string {
	if max <= 0 {
		return fmt.Sprintf("%d / ∞", attempt)
	}
	return fmt.Sprintf("%d / %d", attempt, max)
}

func deref(s *string) string {
	if s == nil || *s == "" {
		return "(unknown)"
	}
	return *s
}

func nameOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func ptr[T any](v T) *T { return &v }
