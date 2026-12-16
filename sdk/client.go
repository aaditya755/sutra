// Package sutra is the Go SDK for Sutra, a self-hosted durable workflow engine backed by PostgreSQL.
//
// Use a [Client] to start and signal workflows, and a [Worker] to run workflow
// and activity code. Sutra records each step, so a workflow resumes after a
// crash, deploy or restart.
//
//	import sutra "github.com/debrajrout/sutra/sdk"
//
// See [Get started] and [Writing workflows].
//
// [Get started]: https://debrajrout.github.io/sutra/guides/getting-started/
// [Writing workflows]: https://debrajrout.github.io/sutra/guides/writing-workflows/
package sutra

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/debrajrout/sutra/sdk/api"
)

// ClientOptions configure a Client.
type ClientOptions struct {
	// URL of the Sutra server, e.g. "http://sutra.internal:7233".
	URL string
	// Namespace keeps one project's workflows apart from another's. Default "default".
	Namespace string
	// APIKey authenticates every call (create keys in the console or via the API).
	// Use a "worker" key for workers and a "client" key for services that start workflows.
	APIKey string
	// RetryFor is how long calls keep retrying while the server is unreachable. Default 2m.
	RetryFor time.Duration
	// HTTPClient lets you set TLS or proxies. Default: a client with no overall timeout
	// (long polls wait up to a minute).
	HTTPClient *http.Client
}

// Client starts, signals and inspects workflows. It is safe for concurrent use.
type Client struct {
	ns string
	t  *transport
}

func NewClient(opts ClientOptions) (*Client, error) {
	if opts.URL == "" {
		return nil, fmt.Errorf("sutra: ClientOptions.URL is required")
	}
	if opts.Namespace == "" {
		opts.Namespace = "default"
	}
	if opts.RetryFor <= 0 {
		opts.RetryFor = 2 * time.Minute
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Transport: &http.Transport{
			MaxIdleConnsPerHost: 64, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 90 * time.Second,
		}}
	}
	return &Client{ns: opts.Namespace, t: &transport{apiKey: opts.APIKey, base: opts.URL, http: opts.HTTPClient, maxElapsed: opts.RetryFor}}, nil
}

func (c *Client) path(format string, a ...any) string {
	return "/api/v1/namespaces/" + url.PathEscape(c.ns) + fmt.Sprintf(format, a...)
}

// StartOptions say how to start a workflow.
type StartOptions struct {
	// ID is your workflow ID. Only one run with this ID can be open at a time.
	ID string
	// Queue is the task queue whose workers run this workflow.
	Queue string
	// ReusePolicy: what to do if a closed run with this ID exists. Default api.ReuseAllowDuplicate.
	ReusePolicy string
	// RequestID makes retries of this call safe. If empty, a random one is used for this call's retries.
	RequestID string
	// Tags are searchable labels (see ListWorkflows). The workflow can change them with SetTags.
	Tags map[string]any
	// ConcurrencyKey puts the run in a concurrency group (limit set with SetConcurrencyLimit).
	// If the group is full the run waits as QUEUED and starts when a slot frees up.
	ConcurrencyKey string
	// Priority orders QUEUED runs of a group: higher starts first.
	Priority int
	// ExecutionTimeout limits the whole workflow, across continue-as-new runs.
	// RunTimeout limits one run. A run past either closes as TIMED_OUT. 0 = none.
	ExecutionTimeout time.Duration
	RunTimeout       time.Duration
}

// WorkflowRun points to one run of a workflow.
type WorkflowRun struct {
	ID    string
	RunID string
	// Started is false when this call found the run an earlier identical call (same RequestID) started.
	Started bool
	c       *Client
}

// StartWorkflow starts a run of workflowType with input. If a run with the same ID is
// already open it returns an error you can check with IsAlreadyStarted.
func (c *Client) StartWorkflow(ctx context.Context, opts StartOptions, workflowType string, input any) (*WorkflowRun, error) {
	in, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("sutra: encode input: %w", err)
	}
	if opts.RequestID == "" {
		opts.RequestID = uuid.NewString()
	}
	ctx, span := tracer().Start(ctx, "sutra.StartWorkflow "+workflowType, trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("sutra.workflow_id", opts.ID), attribute.String("sutra.queue", opts.Queue)))
	defer span.End()
	var resp api.StartWorkflowResponse
	_, err = c.t.do(ctx, http.MethodPost, c.path("/workflows"), api.StartWorkflowRequest{
		WorkflowID: opts.ID, WorkflowType: workflowType, Queue: opts.Queue, Input: in,
		RequestID: opts.RequestID, ReusePolicy: opts.ReusePolicy,
		Tags: opts.Tags, ConcurrencyKey: opts.ConcurrencyKey, Priority: opts.Priority,
		ExecutionTimeout: api.Duration(opts.ExecutionTimeout), RunTimeout: api.Duration(opts.RunTimeout),
	}, &resp)
	if err != nil {
		return nil, err
	}
	return &WorkflowRun{ID: opts.ID, RunID: resp.RunID, Started: resp.Started, c: c}, nil
}

// GetWorkflow returns a handle to the newest run of a workflow ID.
func (c *Client) GetWorkflow(ctx context.Context, workflowID string) (*WorkflowRun, error) {
	r, err := c.Describe(ctx, workflowID, "")
	if err != nil {
		return nil, err
	}
	return &WorkflowRun{ID: workflowID, RunID: r.RunID, c: c}, nil
}

// SignalWorkflow sends a named signal with a payload to the open run of workflowID.
func (c *Client) SignalWorkflow(ctx context.Context, workflowID, name string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("sutra: encode signal: %w", err)
	}
	_, err = c.t.do(ctx, http.MethodPost, c.path("/workflows/%s/signals", url.PathEscape(workflowID)),
		api.SignalRequest{Name: name, Payload: b, RequestID: uuid.NewString()}, nil)
	return err
}

// SignalWithStart sends a signal to the open run of opts.ID, or starts a run (with input)
// and sends the signal to it, in one safe step. Concurrent calls for one ID start at
// most one run; every signal is delivered once. Retries reuse opts.RequestID.
func (c *Client) SignalWithStart(ctx context.Context, opts StartOptions, workflowType string, input any, signalName string, payload any) (*WorkflowRun, error) {
	in, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("sutra: encode input: %w", err)
	}
	sig, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("sutra: encode signal: %w", err)
	}
	if opts.RequestID == "" {
		opts.RequestID = uuid.NewString()
	}
	var resp api.SignalWithStartResponse
	_, err = c.t.do(ctx, http.MethodPost, c.path("/workflows/%s/signal-with-start", url.PathEscape(opts.ID)), api.SignalWithStartRequest{
		WorkflowType: workflowType, Queue: opts.Queue, Input: in, SignalName: signalName, SignalPayload: sig,
		RequestID: opts.RequestID, ReusePolicy: opts.ReusePolicy, Tags: opts.Tags, ConcurrencyKey: opts.ConcurrencyKey,
		Priority: opts.Priority, ExecutionTimeout: api.Duration(opts.ExecutionTimeout), RunTimeout: api.Duration(opts.RunTimeout),
	}, &resp)
	if err != nil {
		return nil, err
	}
	return &WorkflowRun{ID: opts.ID, RunID: resp.RunID, Started: resp.Started, c: c}, nil
}

// PreviewBackfill shows which fire times of a schedule a backfill would start or skip. Nothing is started.
func (c *Client) PreviewBackfill(ctx context.Context, scheduleID string, req api.BackfillRequest) (*api.BackfillPreview, error) {
	var out api.BackfillPreview
	_, err := c.t.do(ctx, http.MethodPost, c.path("/schedules/%s/backfill-preview", url.PathEscape(scheduleID)), req, &out)
	return &out, err
}

// Backfill starts a schedule's workflow for past fire times (see api.BackfillRequest).
// Set req.RequestID to make retries safe; set req.ExpectedCount to the preview's WillStart.
func (c *Client) Backfill(ctx context.Context, scheduleID string, req api.BackfillRequest) (*api.Backfill, error) {
	if req.RequestID == "" {
		req.RequestID = uuid.NewString()
	}
	var out api.Backfill
	_, err := c.t.do(ctx, http.MethodPost, c.path("/schedules/%s/backfills", url.PathEscape(scheduleID)), req, &out)
	return &out, err
}

func (c *Client) GetBackfill(ctx context.Context, scheduleID, id string) (*api.Backfill, error) {
	var out api.Backfill
	_, err := c.t.do(ctx, http.MethodGet, c.path("/schedules/%s/backfills/%s", url.PathEscape(scheduleID), url.PathEscape(id)), nil, &out)
	return &out, err
}

func (c *Client) ListBackfills(ctx context.Context, scheduleID string) ([]api.Backfill, error) {
	var out api.ListBackfillsResponse
	_, err := c.t.do(ctx, http.MethodGet, c.path("/schedules/%s/backfills", url.PathEscape(scheduleID)), nil, &out)
	return out.Backfills, err
}

// CancelBackfill stops a backfill from starting more runs; runs already started continue.
func (c *Client) CancelBackfill(ctx context.Context, scheduleID, id string) (*api.Backfill, error) {
	var out api.Backfill
	_, err := c.t.do(ctx, http.MethodPost, c.path("/schedules/%s/backfills/%s/cancel", url.PathEscape(scheduleID), url.PathEscape(id)), nil, &out)
	return &out, err
}

// TerminateWorkflow force-stops the open run of workflowID.
func (c *Client) TerminateWorkflow(ctx context.Context, workflowID, reason string) error {
	_, err := c.t.do(ctx, http.MethodPost, c.path("/workflows/%s/terminate", url.PathEscape(workflowID)),
		api.TerminateRequest{Reason: reason}, nil)
	return err
}

// CancelWorkflow asks the open run of workflowID to cancel. The workflow's context is
// canceled; it can clean up and then closes as CANCELED.
func (c *Client) CancelWorkflow(ctx context.Context, workflowID, reason string) error {
	_, err := c.t.do(ctx, http.MethodPost, c.path("/workflows/%s/cancel", url.PathEscape(workflowID)),
		api.CancelRequest{Reason: reason}, nil)
	return err
}

// RetryWorkflowTask runs a waiting workflow task now instead of after its backoff
// (e.g. a BLOCKED run, right after deploying fixed code).
func (c *Client) RetryWorkflowTask(ctx context.Context, workflowID string) error {
	_, err := c.t.do(ctx, http.MethodPost, c.path("/workflows/%s/retry-task", url.PathEscape(workflowID)), struct{}{}, nil)
	return err
}

// ListOptions filter ListWorkflows (more filters and paging: see search.go).
type ListOptions struct {
	Status       string // e.g. api.StatusRunning; a comma list or Statuses for several
	WorkflowType string
	Tags         map[string]string // runs whose tags have all of these values
	Limit        int               // default 100, max 1000
	SearchOptions
}

// ListWorkflows returns one page of runs (newest first unless Order is set).
// Use SearchWorkflows for the next-page cursor and count, or Workflows to iterate all.
func (c *Client) ListWorkflows(ctx context.Context, o ListOptions) ([]api.Run, error) {
	resp, err := c.SearchWorkflows(ctx, o)
	if err != nil {
		return nil, err
	}
	return resp.Runs, nil
}

// SetConcurrencyLimit sets how many runs of a concurrency group may be RUNNING at once.
func (c *Client) SetConcurrencyLimit(ctx context.Context, key string, maxRunning int) error {
	_, err := c.t.do(ctx, http.MethodPut, c.path("/concurrency-groups/%s", url.PathEscape(key)),
		api.ConcurrencyGroup{Key: key, MaxRunning: maxRunning}, nil)
	return err
}

// ListConcurrencyGroups returns every group with its running and queued counts.
func (c *Client) ListConcurrencyGroups(ctx context.Context) ([]api.ConcurrencyGroup, error) {
	var resp struct {
		Groups []api.ConcurrencyGroup `json:"groups"`
	}
	_, err := c.t.do(ctx, http.MethodGet, c.path("/concurrency-groups"), nil, &resp)
	return resp.Groups, err
}

// SetQueueLimits sets a queue's activity limits: max running at once, max starts per
// second (with burst), or pause it. Nil fields mean no limit.
func (c *Client) SetQueueLimits(ctx context.Context, q api.QueueSettings) error {
	_, err := c.t.do(ctx, http.MethodPut, c.path("/queues/%s", url.PathEscape(q.Name)), q, nil)
	return err
}

// PauseQueue pauses or resumes activity work on a queue, keeping its other limits.
func (c *Client) PauseQueue(ctx context.Context, queue string, paused bool) error {
	_, err := c.t.do(ctx, http.MethodPatch, c.path("/queues/%s", url.PathEscape(queue)), map[string]bool{"paused": paused}, nil)
	return err
}

// ---- schedules ----

// CreateSchedule creates a schedule that starts a workflow on a cron expression or interval.
func (c *Client) CreateSchedule(ctx context.Context, s api.Schedule) (*api.Schedule, error) {
	var out api.Schedule
	_, err := c.t.do(ctx, http.MethodPost, c.path("/schedules"), s, &out)
	return &out, err
}

// UpdateSchedule replaces a schedule's settings (its counters and history are kept).
func (c *Client) UpdateSchedule(ctx context.Context, s api.Schedule) (*api.Schedule, error) {
	var out api.Schedule
	_, err := c.t.do(ctx, http.MethodPut, c.path("/schedules/%s", url.PathEscape(s.ID)), s, &out)
	return &out, err
}

// GetSchedule returns a schedule with its next fire times and recent runs.
func (c *Client) GetSchedule(ctx context.Context, id string) (*api.ScheduleDetail, error) {
	var out api.ScheduleDetail
	_, err := c.t.do(ctx, http.MethodGet, c.path("/schedules/%s", url.PathEscape(id)), nil, &out)
	return &out, err
}

func (c *Client) ListSchedules(ctx context.Context) ([]api.Schedule, error) {
	var out struct {
		Schedules []api.Schedule `json:"schedules"`
	}
	_, err := c.t.do(ctx, http.MethodGet, c.path("/schedules"), nil, &out)
	return out.Schedules, err
}

// PauseSchedule pauses or resumes a schedule. Fires missed while paused are not made up.
func (c *Client) PauseSchedule(ctx context.Context, id string, paused bool, note string) error {
	_, err := c.t.do(ctx, http.MethodPost, c.path("/schedules/%s/pause", url.PathEscape(id)),
		api.PauseScheduleRequest{Paused: paused, Note: note}, nil)
	return err
}

// TriggerSchedule starts the schedule's workflow now and returns its workflow ID.
func (c *Client) TriggerSchedule(ctx context.Context, id string) (string, error) {
	var out struct {
		WorkflowID string `json:"workflow_id"`
	}
	_, err := c.t.do(ctx, http.MethodPost, c.path("/schedules/%s/trigger", url.PathEscape(id)), struct{}{}, &out)
	return out.WorkflowID, err
}

func (c *Client) DeleteSchedule(ctx context.Context, id string) error {
	_, err := c.t.do(ctx, http.MethodDelete, c.path("/schedules/%s", url.PathEscape(id)), nil, nil)
	return err
}

// Describe returns a run (the newest one if runID is empty).
func (c *Client) Describe(ctx context.Context, workflowID, runID string) (*api.Run, error) {
	var r api.Run
	p := c.path("/workflows/%s", url.PathEscape(workflowID))
	if runID != "" {
		p += "?run_id=" + url.QueryEscape(runID)
	}
	_, err := c.t.do(ctx, http.MethodGet, p, nil, &r)
	return &r, err
}

// History returns a run and its journal (every step).
func (c *Client) History(ctx context.Context, workflowID, runID string) (*api.HistoryResponse, error) {
	var h api.HistoryResponse
	p := c.path("/workflows/%s/history", url.PathEscape(workflowID))
	if runID != "" {
		p += "?run_id=" + url.QueryEscape(runID)
	}
	_, err := c.t.do(ctx, http.MethodGet, p, nil, &h)
	return &h, err
}

// EventsOptions selects a page of a run's event history.
type EventsOptions struct {
	RunID  string   // "" = the newest run
	Cursor string   // from a previous page's Next
	Limit  int      // 1..1000 (default 100)
	Desc   bool     // newest first
	Types  []string // only these event types
}

// Events returns one page of a run's event history (see docs/concepts/event-history.md).
func (c *Client) Events(ctx context.Context, workflowID string, o EventsOptions) (*api.EventsResponse, error) {
	q := url.Values{}
	if o.RunID != "" {
		q.Set("run_id", o.RunID)
	}
	if o.Cursor != "" {
		q.Set("cursor", o.Cursor)
	}
	if o.Limit > 0 {
		q.Set("limit", fmt.Sprint(o.Limit))
	}
	if o.Desc {
		q.Set("order", "desc")
	}
	if len(o.Types) > 0 {
		q.Set("type", strings.Join(o.Types, ","))
	}
	var out api.EventsResponse
	_, err := c.t.do(ctx, http.MethodGet, c.path("/workflows/%s/events", url.PathEscape(workflowID))+"?"+q.Encode(), nil, &out)
	return &out, err
}

// AllEvents reads every event of a run, oldest first.
func (c *Client) AllEvents(ctx context.Context, workflowID, runID string) ([]api.Event, error) {
	var out []api.Event
	o := EventsOptions{RunID: runID, Limit: 1000}
	for {
		page, err := c.Events(ctx, workflowID, o)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Events...)
		if page.Next == "" {
			return out, nil
		}
		o.Cursor = page.Next
	}
}

// PendingActivities returns the run's unfinished activities: state, attempt, next retry, last failure and worker.
func (c *Client) PendingActivities(ctx context.Context, workflowID, runID string) ([]api.PendingActivity, error) {
	p := c.path("/workflows/%s/pending-activities", url.PathEscape(workflowID))
	if runID != "" {
		p += "?run_id=" + url.QueryEscape(runID)
	}
	var out api.PendingActivitiesResponse
	_, err := c.t.do(ctx, http.MethodGet, p, nil, &out)
	return out.PendingActivities, err
}

// RunSummary returns the run header: what it waits on now, its size and its actions.
func (c *Client) RunSummary(ctx context.Context, workflowID, runID string) (*api.RunSummary, error) {
	p := c.path("/workflows/%s/summary", url.PathEscape(workflowID))
	if runID != "" {
		p += "?run_id=" + url.QueryEscape(runID)
	}
	var out api.RunSummary
	_, err := c.t.do(ctx, http.MethodGet, p, nil, &out)
	return &out, err
}

// Usage returns daily usage for the client's namespace between two UTC dates (YYYY-MM-DD; "" = this month).
func (c *Client) Usage(ctx context.Context, from, to string) (*api.UsageResponse, error) {
	q := url.Values{}
	if from != "" {
		q.Set("from", from)
	}
	if to != "" {
		q.Set("to", to)
	}
	var out api.UsageResponse
	_, err := c.t.do(ctx, http.MethodGet, c.path("/usage")+"?"+q.Encode(), nil, &out)
	return &out, err
}

// WorkflowFailedError is returned by WorkflowRun.Get when the run did not complete.
type WorkflowFailedError struct {
	Status string // FAILED or TERMINATED
	Err    *api.Error
}

func (e *WorkflowFailedError) Error() string {
	return fmt.Sprintf("workflow %s: %v", e.Status, e.Err)
}

func (e *WorkflowFailedError) Unwrap() error { return e.Err }

// Get waits until the run closes and decodes its result into out (may be nil).
func (r *WorkflowRun) Get(ctx context.Context, out any) error {
	for {
		var run api.Run
		p := r.c.path("/workflows/%s?run_id=%s&wait=30s", url.PathEscape(r.ID), url.QueryEscape(r.RunID))
		if _, err := r.c.t.do(ctx, http.MethodGet, p, nil, &run); err != nil {
			return err
		}
		switch run.Status {
		case api.StatusRunning, api.StatusQueued:
			continue
		case api.StatusContinuedAsNew:
			// Follow the chain to the run that continued this one.
			latest, err := r.c.Describe(ctx, r.ID, "")
			if err != nil {
				return err
			}
			r.RunID = latest.RunID
			continue
		case api.StatusCompleted:
			if out != nil && len(run.Result) > 0 {
				return json.Unmarshal(run.Result, out)
			}
			return nil
		default:
			return &WorkflowFailedError{Status: run.Status, Err: run.Error}
		}
	}
}
