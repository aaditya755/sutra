// Package engine holds Sutra's core rules: starting runs, signals, handing out
// tasks, applying workflow commands, retrying activities and closing runs.
// Every state change happens inside one database transaction (store.InTx).
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/limits"
	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/tracing"
	"github.com/debrajrout/sutra/sdk/api"
)

// Error codes returned to API callers.
const (
	CodeNotFound       = "NOT_FOUND"
	CodeAlreadyStarted = "ALREADY_STARTED"
	CodeLeaseLost      = "LEASE_LOST" // the caller no longer owns this task (expired, or the run closed)
	CodeBadRequest     = "BAD_REQUEST"
	CodeConflict       = "CONFLICT"
)

// Error is an engine error with a code the API maps to an HTTP status.
type Error struct {
	Code string
	Msg  string
	// RetryAfter is set on namespace-limit errors (HTTP 429 + Retry-After).
	RetryAfter time.Duration
}

func (e *Error) Error() string { return e.Code + ": " + e.Msg }

func errf(code, format string, a ...any) *Error {
	return &Error{Code: code, Msg: fmt.Sprintf(format, a...)}
}

type Engine struct {
	DB                *store.DB
	Log               *slog.Logger
	WorkflowTaskLease time.Duration
	Payloads          *payload.Store // nil = keep every payload inline
	// Limits checks per-namespace limits on external starts (nil = no limits).
	Limits *limits.Limiter
	// UsageFlushInterval is how often usage counts are written (shown on the usage page).
	UsageFlushInterval time.Duration
	// PayloadConcurrency is how many GCS uploads/downloads one request runs at once
	// (SUTRA_PAYLOAD_CONCURRENCY; 0 = payload.DefaultConcurrency).
	PayloadConcurrency int
	// StageMaxBytes caps the payload bytes one workflow-task lease may stage (0 = none).
	StageMaxBytes int64
	// Sticky turns sticky workers on (SUTRA_STICKY=on; DB.StickyTimeout must be > 0 too).
	Sticky bool

	knownNS sync.Map // namespaces this replica already made sure exist
}

// EnsureNamespace creates the namespace row on first use (cached per replica).
func (e *Engine) EnsureNamespace(ctx context.Context, ns string) error {
	if err := ValidateIndexedIdentifier("namespace", ns); err != nil {
		return err
	}
	if _, ok := e.knownNS.Load(ns); ok {
		return nil
	}
	if err := e.DB.EnsureNamespace(ctx, ns); err != nil {
		return err
	}
	e.knownNS.Store(ns, true)
	return nil
}

// CodePayloadTooLarge is returned when a payload is over the size limit.
const CodePayloadTooLarge = "PAYLOAD_TOO_LARGE"

// put stores a payload inline or in GCS and returns what goes into Postgres.
func (e *Engine) put(ctx context.Context, ns string, b []byte) ([]byte, error) {
	if len(b) == 0 || payload.IsRef(b) || payload.IsCompressed(b) {
		return b, nil // already in stored form
	}
	out, err := e.Payloads.Put(ctx, ns, b)
	if errors.Is(err, payload.ErrTooLarge) {
		return nil, errf(CodePayloadTooLarge, "payload of %d bytes is over the limit", len(b))
	}
	if err == nil && payload.IsRef(out) {
		e.DB.Usage.Add(ns, api.UsagePayloadBytesOffloaded, int64(len(b)))
	}
	return out, err
}

// putAll is put for many payloads at once (parallel uploads, all or nothing; see
// payload.Store.PutAll). Staged references (already refs) are left as they are.
func (e *Engine) putAll(ctx context.Context, ns string, items []*[]byte) error {
	sizes := make([]int, len(items))
	for i, it := range items {
		if it != nil && !payload.IsRef(*it) {
			sizes[i] = len(*it)
		}
	}
	err := e.Payloads.PutAll(ctx, ns, items, e.PayloadConcurrency)
	if errors.Is(err, payload.ErrTooLarge) {
		return errf(CodePayloadTooLarge, "a payload is over the limit of %d bytes", e.Payloads.Max)
	}
	if err != nil {
		return err
	}
	var offloaded int64
	for i, it := range items {
		if sizes[i] > 0 && payload.IsRef(*it) {
			offloaded += int64(sizes[i])
		}
	}
	if offloaded > 0 {
		e.DB.Usage.Add(ns, api.UsagePayloadBytesOffloaded, offloaded)
	}
	return nil
}

// getAll is get for many stored payloads at once (parallel downloads).
func (e *Engine) getAll(ctx context.Context, items []*[]byte) error {
	return e.Payloads.GetAll(ctx, items, e.PayloadConcurrency)
}

// get turns a stored payload back into the real bytes.
func (e *Engine) get(ctx context.Context, b []byte) ([]byte, error) {
	if !payload.IsRef(b) && !payload.IsCompressed(b) {
		return b, nil
	}
	return e.Payloads.Get(ctx, b)
}

// ListState is a run's state for list views: decoded when it is stored in Postgres
// (raw or compressed), nil when it is in GCS (lists never download objects).
func (e *Engine) ListState(ctx context.Context, b []byte) ([]byte, error) {
	if payload.IsRef(b) {
		return nil, nil
	}
	return e.get(ctx, b)
}

// Resolve turns one stored payload into the real bytes.
func (e *Engine) Resolve(ctx context.Context, b []byte) ([]byte, error) { return e.get(ctx, b) }

// ResolveRun replaces payload references in a run with the real payloads.
func (e *Engine) ResolveRun(ctx context.Context, r *api.Run) error {
	var err error
	if r.Input, err = e.get(ctx, r.Input); err != nil {
		return err
	}
	if r.Result, err = e.get(ctx, r.Result); err != nil {
		return err
	}
	r.State, err = e.get(ctx, r.State)
	return err
}

// ResolveStep replaces payload references in a step with the real payloads.
func (e *Engine) ResolveStep(ctx context.Context, s *api.Step) error {
	var err error
	if s.Input, err = e.get(ctx, s.Input); err != nil {
		return err
	}
	if s.Output, err = e.get(ctx, s.Output); err != nil {
		return err
	}
	s.Heartbeat, err = e.get(ctx, s.Heartbeat)
	return err
}

// ---- client calls ----

// StartWorkflow creates a run and queues its first workflow task. If the run is in a
// full concurrency group it is created as QUEUED and starts when a slot frees up.
func (e *Engine) StartWorkflow(ctx context.Context, ns string, req api.StartWorkflowRequest) (api.StartWorkflowResponse, error) {
	if req.WorkflowID == "" || req.WorkflowType == "" || req.Queue == "" {
		return api.StartWorkflowResponse{}, errf(CodeBadRequest, "workflow_id, workflow_type and queue are required")
	}
	if err := validateWorkflowIdentifiers(req.WorkflowID, req.WorkflowType, req.Queue, req.RequestID, req.ConcurrencyKey); err != nil {
		return api.StartWorkflowResponse{}, err
	}
	if err := validateReusePolicy(req.ReusePolicy); err != nil {
		return api.StartWorkflowResponse{}, err
	}
	if err := e.EnsureNamespace(ctx, ns); err != nil {
		return api.StartWorkflowResponse{}, err
	}
	// Namespace limits are checked before the payload upload, so a flood that is
	// refused costs no GCS writes. A retry of a start that already succeeded gets its
	// run back, never a 429.
	permit, limited, err := e.checkStartLimits(ctx, ns, func() (*api.StartWorkflowResponse, error) {
		return e.earlierStart(ctx, ns, req.WorkflowID, req.RequestID)
	})
	if err != nil || limited != nil {
		if limited != nil {
			return *limited, nil
		}
		return api.StartWorkflowResponse{}, err
	}
	created := false
	defer func() {
		if !created {
			e.refundStart(permit)
		}
	}()
	inputBytes := len(req.Input)
	if req.Input, err = e.put(ctx, ns, req.Input); err != nil {
		return api.StartWorkflowResponse{}, err
	}
	var resp api.StartWorkflowResponse
	attempt := func() error {
		return e.DB.InTx(ctx, func(tx *store.Tx) error {
			if err := tx.LockWorkflowStart(ctx, ns, req.WorkflowID); err != nil {
				return err
			}
			// A retried call with the same request ID returns the run it already created.
			if req.RequestID != "" {
				if id, err := tx.FindRunByRequestID(ctx, ns, req.WorkflowID, req.RequestID); err == nil {
					resp = api.StartWorkflowResponse{RunID: id.String(), Started: false}
					return nil
				} else if !errors.Is(err, store.ErrNotFound) {
					return err
				}
			}
			if r, err := tx.LockOpenRun(ctx, ns, req.WorkflowID); err == nil {
				// The first attempt of this same call may have committed between the request-ID
				// lookup above and this lock (a retry during a restart): that is our run.
				if req.RequestID != "" && r.RequestID != nil && *r.RequestID == req.RequestID {
					resp = api.StartWorkflowResponse{RunID: r.RunID.String(), Started: false}
					return nil
				}
				return errf(CodeAlreadyStarted, "workflow %q is already running (run %s)", req.WorkflowID, r.RunID)
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if err := checkReusePolicy(ctx, tx, ns, req); err != nil {
				return err
			}
			run := &store.RunRow{RunID: store.NewID(), NS: ns, WorkflowID: req.WorkflowID, WorkflowType: req.WorkflowType,
				Queue: req.Queue, Input: req.Input, Tags: req.Tags, Priority: req.Priority}
			if req.RequestID != "" {
				run.RequestID = &req.RequestID
			}
			if req.ConcurrencyKey != "" {
				run.ConcurrencyKey = &req.ConcurrencyKey
			}
			if err := setTimeouts(ctx, tx, run, req.ExecutionTimeout, req.RunTimeout, nil); err != nil {
				return err
			}
			if err := e.createRun(ctx, tx, run, inputBytes); err != nil {
				return err
			}
			resp = api.StartWorkflowResponse{RunID: run.RunID.String(), Started: true}
			return nil
		})
	}
	transactionStarted := time.Now()
	err = attempt()
	if store.IsUniqueViolation(err) {
		// Two starts raced for the same workflow ID. Run again: we now see the winner.
		err = attempt()
	}
	metrics.WorkflowStartTransactionDuration.Observe(time.Since(transactionStarted).Seconds())
	created = err == nil && resp.Started
	return resp, err
}

// checkStartLimits checks the namespace limits for one external start. When a limit
// refuses it, earlier (if not nil) may still answer with the response of an earlier
// identical call; otherwise the result is a 429 error. (nil, nil) = go ahead; the
// permit holds the start token taken, if any (give it back with refundStart).
func (e *Engine) checkStartLimits(ctx context.Context, ns string, earlier func() (*api.StartWorkflowResponse, error)) (limits.Permit, *api.StartWorkflowResponse, error) {
	if e.Limits == nil {
		return limits.Permit{}, nil, nil
	}
	permit, rej, err := e.Limits.CheckStart(ctx, ns)
	if err != nil || rej == nil {
		return permit, nil, err
	}
	if earlier != nil {
		if resp, err := earlier(); err != nil || resp != nil {
			return limits.Permit{}, resp, err
		}
	}
	metrics.NamespaceLimitRejections.WithLabelValues(ns, rej.Code).Inc()
	e.DB.Usage.Add(ns, api.UsageStartsRejectedPrefix+rej.Code, 1)
	return limits.Permit{}, nil, &Error{Code: rej.Code, Msg: rej.Message, RetryAfter: rej.RetryAfter}
}

// refundStart gives back the start token of a call that did not create a run.
func (e *Engine) refundStart(p limits.Permit) {
	if e.Limits != nil {
		e.Limits.Refund(p)
	}
}

// earlierStart answers a refused start the way the start transaction would have, if it
// can without creating a run: the run of an earlier call with the same request ID, or
// ALREADY_STARTED when the workflow ID is running. nil = it would create a run.
func (e *Engine) earlierStart(ctx context.Context, ns, workflowID, requestID string) (*api.StartWorkflowResponse, error) {
	var resp *api.StartWorkflowResponse
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		if requestID != "" {
			if id, err := tx.FindRunByRequestID(ctx, ns, workflowID, requestID); err == nil {
				resp = &api.StartWorkflowResponse{RunID: id.String(), Started: false}
				return nil
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		if id, err := tx.OpenRunID(ctx, ns, workflowID); err == nil {
			return errf(CodeAlreadyStarted, "workflow %q is already running (run %s)", workflowID, id)
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return nil
	})
	return resp, err
}

// createRun inserts a run as RUNNING (with its first workflow task) or as QUEUED
// when its concurrency group is full.
func (e *Engine) createRun(ctx context.Context, tx *store.Tx, run *store.RunRow, inputBytes int) error {
	run.Status = api.StatusRunning
	if run.TraceCtx == nil {
		if tp := tracing.TraceParent(ctx); tp != "" {
			run.TraceCtx = &tp
		}
	}
	if run.ConcurrencyKey != nil {
		limit, running, err := tx.LockGroup(ctx, run.NS, *run.ConcurrencyKey)
		if err != nil {
			return err
		}
		if limit >= 0 && running >= limit {
			run.Status = api.StatusQueued
		}
	}
	if err := tx.InsertRun(ctx, run); err != nil {
		return err
	}
	tx.AddEvent(startedEvent(run, inputBytes))
	if run.ParentRunID != nil {
		tx.Count(run.NS, api.UsageChildWorkflowsStarted, 1)
	} else {
		tx.Count(run.NS, api.UsageWorkflowsStarted, 1)
	}
	if run.Status == api.StatusRunning {
		return tx.EnqueueWorkflowTask(ctx, run.NS, run.Queue, run.RunID)
	}
	return nil
}

// startedEvent describes a new run (client start, schedule, child or continue-as-new).
func startedEvent(run *store.RunRow, inputBytes int) store.Event {
	d := map[string]any{"workflow_type": run.WorkflowType, "queue": run.Queue, "status": run.Status, "input_bytes": inputBytes}
	if run.ParentRunID != nil {
		d["parent_run_id"] = run.ParentRunID.String()
	}
	if run.ScheduleID != nil {
		d["schedule_id"] = *run.ScheduleID
	}
	if run.ContinuedFrom != nil {
		d["continued_from"] = run.ContinuedFrom.String()
	}
	if run.RequestID != nil {
		d["request_id"] = *run.RequestID
	}
	if run.ConcurrencyKey != nil {
		d["concurrency_key"] = *run.ConcurrencyKey
	}
	if run.Priority != 0 {
		d["priority"] = run.Priority
	}
	if len(run.Tags) > 0 {
		d["tags"] = run.Tags
	}
	if run.Deadline != nil {
		d["deadline"] = *run.Deadline
	}
	if run.ScheduledFor != nil {
		d["scheduled_for"] = *run.ScheduledFor
	}
	if run.BackfillID != nil {
		d["backfill_id"] = run.BackfillID.String()
	}
	return store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventWorkflowStarted, Details: d}
}

func validateReusePolicy(policy string) error {
	switch policy {
	case "", api.ReuseAllowDuplicate, api.ReuseRejectDuplicate, api.ReuseAllowDuplicateFailedOnly:
		return nil
	default:
		return errf(CodeBadRequest, "unknown reuse_policy %q", policy)
	}
}

func checkReusePolicy(ctx context.Context, tx *store.Tx, ns string, req api.StartWorkflowRequest) error {
	policy := req.ReusePolicy
	if policy == "" || policy == api.ReuseAllowDuplicate {
		return nil
	}
	last, err := tx.LatestClosedRunStatus(ctx, ns, req.WorkflowID)
	if err != nil || last == "" {
		return err
	}
	switch policy {
	case api.ReuseRejectDuplicate:
		return errf(CodeAlreadyStarted, "workflow %q already ran (last status %s) and reuse policy is REJECT_DUPLICATE", req.WorkflowID, last)
	case api.ReuseAllowDuplicateFailedOnly:
		if last != api.StatusFailed && last != api.StatusTerminated {
			return errf(CodeAlreadyStarted, "workflow %q already ran (last status %s) and reuse policy is ALLOW_DUPLICATE_FAILED_ONLY", req.WorkflowID, last)
		}
		return nil
	default:
		return errf(CodeBadRequest, "unknown reuse_policy %q", policy)
	}
}

// Signal stores a signal in the open run's mailbox and wakes the workflow.
// A QUEUED run keeps the signal until it starts.
func (e *Engine) Signal(ctx context.Context, ns, workflowID, expectedRun string, req api.SignalRequest) error {
	if err := ValidateIndexedIdentifier("request_id", req.RequestID); err != nil {
		return err
	}
	if req.Name == "" || req.Name == api.CancelSignal {
		return errf(CodeBadRequest, "a signal name is required (and %q is reserved)", api.CancelSignal)
	}
	var err error
	signalBytes := len(req.Payload)
	if req.Payload, err = e.put(ctx, ns, req.Payload); err != nil {
		return err
	}
	return e.DB.InTx(ctx, func(tx *store.Tx) error {
		run, err := e.lockOpenRun(ctx, tx, ns, workflowID, expectedRun)
		if err != nil {
			return err
		}
		return e.addSignal(ctx, tx, run, req.Name, req.Payload, signalBytes, req.RequestID)
	})
}

func (e *Engine) addSignal(ctx context.Context, tx *store.Tx, run *store.RunRow, name string, payload []byte, signalBytes int, requestID string) error {
	var reqID *string
	if requestID != "" {
		reqID = &requestID
	}
	inserted, err := tx.InsertSignal(ctx, run.RunID, name, payload, reqID)
	if err != nil || !inserted {
		return err // !inserted: a retried call; already stored
	}
	if name == api.CancelSignal {
		var reason string
		raw, _ := e.get(ctx, payload)
		_ = json.Unmarshal(raw, &reason)
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventWorkflowCancelRequested, Details: map[string]any{"reason": reason}})
	} else {
		d := map[string]any{"name": name}
		if signalBytes >= 0 { // Older bulk operations may only have a GCS reference.
			d["payload_bytes"] = signalBytes
		}
		if requestID != "" {
			d["request_id"] = requestID
		}
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventSignalReceived, Details: d})
		tx.Count(run.NS, api.UsageSignals, 1)
	}
	if run.Status != api.StatusRunning {
		return nil // a QUEUED run keeps the signal until it starts
	}
	return tx.EnqueueWorkflowTask(ctx, run.NS, run.Queue, run.RunID)
}

// Cancel asks a workflow to stop. The workflow code sees the request (its context is
// canceled), can clean up, and closes as CANCELED. A QUEUED run is canceled at once.
func (e *Engine) Cancel(ctx context.Context, ns, workflowID, expectedRun, reason string) error {
	return e.DB.InTx(ctx, func(tx *store.Tx) error {
		run, err := e.lockOpenRun(ctx, tx, ns, workflowID, expectedRun)
		if err != nil {
			return err
		}
		return e.requestCancel(ctx, tx, run, reason)
	})
}

func (e *Engine) requestCancel(ctx context.Context, tx *store.Tx, run *store.RunRow, reason string) error {
	if run.Status == api.StatusQueued {
		return e.closeRun(ctx, tx, run, api.StatusCanceled, nil, &api.Error{Type: "Canceled", Message: reason}, closeOpts{})
	}
	payload := []byte(fmt.Sprintf("%q", reason))
	return e.addSignal(ctx, tx, run, api.CancelSignal, payload, len(payload), "sutra-cancel")
}

// Terminate force-closes an open run. Pending activities lose their lease on the next heartbeat.
func (e *Engine) Terminate(ctx context.Context, ns, workflowID, expectedRun, reason string) error {
	return e.DB.InTx(ctx, func(tx *store.Tx) error {
		run, err := e.lockOpenRun(ctx, tx, ns, workflowID, expectedRun)
		if err != nil {
			return err
		}
		return e.closeRun(ctx, tx, run, api.StatusTerminated, nil, &api.Error{Type: "Terminated", Message: reason}, closeOpts{})
	})
}

// RetryTask makes a waiting workflow task (e.g. of a BLOCKED run) run again now, instead of after its backoff.
func (e *Engine) RetryTask(ctx context.Context, ns, workflowID, expectedRun string) error {
	return e.DB.InTx(ctx, func(tx *store.Tx) error {
		run, err := e.lockOpenRun(ctx, tx, ns, workflowID, expectedRun)
		if err != nil {
			return err
		}
		tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: api.EventWorkflowTaskRetryRequested})
		return tx.RetryWorkflowTaskNow(ctx, ns, run.Queue, run.RunID)
	})
}

// SetConcurrencyLimit creates or changes a concurrency group and starts QUEUED runs that now fit.
func (e *Engine) SetConcurrencyLimit(ctx context.Context, ns, key string, maxRunning int) error {
	if err := ValidateIndexedIdentifier("namespace", ns); err != nil {
		return err
	}
	if err := ValidateIndexedIdentifier("concurrency_key", key); err != nil {
		return err
	}
	if key == "" || maxRunning < 0 {
		return errf(CodeBadRequest, "key is required and max_running must be >= 0")
	}
	return e.DB.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.UpsertGroup(ctx, ns, key, maxRunning); err != nil {
			return err
		}
		return e.promote(ctx, tx, ns, key)
	})
}

// GetRun returns a run by run ID, or the newest run for the workflow ID.
func (e *Engine) GetRun(ctx context.Context, ns, workflowID, runID string) (*store.RunRow, error) {
	var r *store.RunRow
	var err error
	if runID != "" {
		id, perr := uuid.Parse(runID)
		if perr != nil {
			return nil, errf(CodeBadRequest, "bad run_id")
		}
		r, err = e.DB.GetRun(ctx, id)
		if err == nil && (r.NS != ns || r.WorkflowID != workflowID) {
			err = store.ErrNotFound
		}
	} else {
		r, err = e.DB.LatestRun(ctx, ns, workflowID)
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, errf(CodeNotFound, "workflow %q not found", workflowID)
	}
	return r, err
}

// ---- closing runs ----

type closeOpts struct {
	resultBytes int            // original JSON size before storage
	keepSlot    bool           // continue-as-new: the next run takes over the concurrency slot
	skipParent  bool           // don't report to the parent (continue-as-new, or the parent is closing us)
	details     map[string]any // extra facts for the close event
}

// closeRun closes a run and applies every consequence in the same transaction:
// its tasks are removed, its children follow their parent-close policy, its parent
// learns the result, and its concurrency slot goes to the next QUEUED run.
func (e *Engine) closeRun(ctx context.Context, tx *store.Tx, run *store.RunRow, status string, result []byte, failure *api.Error, o closeOpts) error {
	wasRunning := run.Status == api.StatusRunning
	abandonedActivities, abandonedTimers, err := tx.SetRunClosed(ctx, run.RunID, status, result, failure)
	if err != nil {
		return err
	}
	metrics.RunsClosed.WithLabelValues(status).Inc()
	run.Status = status
	closed := map[string]any{"result_bytes": o.resultBytes}
	if failure != nil {
		closed["error"] = store.ErrDetail(failure)
	}
	if !wasRunning {
		closed["was_queued"] = true
	}
	if abandonedActivities > 0 {
		closed["abandoned_activities"] = abandonedActivities
	}
	if abandonedTimers > 0 {
		closed["abandoned_timers"] = abandonedTimers
	}
	for k, v := range o.details {
		closed[k] = v
	}
	tx.AddEvent(store.Event{NS: run.NS, RunID: run.RunID, Type: closedEventType[status], Details: closed})

	children, err := tx.OpenChildren(ctx, run.RunID)
	if err != nil {
		return err
	}
	for i := range children {
		c := &children[i]
		policy := api.ParentCloseTerminate
		if c.ParentClosePolicy != nil && *c.ParentClosePolicy != "" {
			policy = *c.ParentClosePolicy
		}
		switch policy {
		case api.ParentCloseAbandon:
		case api.ParentCloseRequestCancel:
			if err := e.requestCancel(ctx, tx, c, "parent closed"); err != nil {
				return err
			}
		default:
			if err := e.closeRun(ctx, tx, c, api.StatusTerminated, nil,
				&api.Error{Type: "Terminated", Message: "parent workflow closed"}, closeOpts{skipParent: true}); err != nil {
				return err
			}
		}
	}

	if run.ParentRunID != nil && run.ParentSeq != nil && !o.skipParent {
		parent, err := tx.LockRun(ctx, *run.ParentRunID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil && parent.Status == api.StatusRunning {
			stepStatus, stepErr := api.StepCompleted, (*api.Error)(nil)
			if status != api.StatusCompleted {
				stepStatus = api.StepFailed
				stepErr = &api.Error{Type: "ChildWorkflowFailed", Message: fmt.Sprintf("child %s %s", run.WorkflowID, status)}
				if failure != nil {
					stepErr = &api.Error{Type: failure.Type, Message: fmt.Sprintf("child %s %s: %s", run.WorkflowID, status, failure.Message),
						NonRetryable: failure.NonRetryable}
				}
			}
			changed, err := tx.CloseStepIfOpen(ctx, parent.RunID, *run.ParentSeq, stepStatus, result, stepErr)
			if err != nil {
				return err
			}
			if changed {
				evType := api.EventChildWorkflowCompleted
				d := map[string]any{"child_workflow_id": run.WorkflowID, "child_run_id": run.RunID.String(), "status": status}
				if stepErr != nil {
					evType, d["error"] = api.EventChildWorkflowFailed, store.ErrDetail(stepErr)
				}
				tx.AddEvent(store.Event{NS: parent.NS, RunID: parent.RunID, Type: evType, Seq: run.ParentSeq, Details: d})
				if err := tx.EnqueueWorkflowTask(ctx, parent.NS, parent.Queue, parent.RunID); err != nil {
					return err
				}
			}
		}
	}

	if wasRunning && run.ConcurrencyKey != nil && !o.keepSlot {
		return e.promote(ctx, tx, run.NS, *run.ConcurrencyKey)
	}
	return nil
}

// promote starts QUEUED runs of a concurrency group while it has free slots.
func (e *Engine) promote(ctx context.Context, tx *store.Tx, ns, key string) error {
	limit, running, err := tx.LockGroup(ctx, ns, key)
	if err != nil {
		return err
	}
	free := 1000
	if limit >= 0 {
		free = limit - running
	}
	if free <= 0 {
		return nil
	}
	next, err := tx.NextQueued(ctx, ns, key, free)
	if err != nil || len(next) == 0 {
		return err
	}
	// One UPDATE and one INSERT for all of them: raising a limit can release thousands of runs.
	ids := make([]uuid.UUID, len(next))
	wake := make([]*store.RunRow, len(next))
	for i := range next {
		ids[i], wake[i] = next[i].RunID, &next[i]
		tx.AddEvent(store.Event{NS: next[i].NS, RunID: next[i].RunID, Type: api.EventWorkflowDequeued, Details: map[string]any{"concurrency_key": key}})
	}
	if err := tx.SetRunsStatus(ctx, ids, api.StatusRunning); err != nil {
		return err
	}
	return tx.EnqueueWorkflowTasks(ctx, wake)
}

var closedEventType = map[string]string{
	api.StatusCompleted:      api.EventWorkflowCompleted,
	api.StatusFailed:         api.EventWorkflowFailed,
	api.StatusCanceled:       api.EventWorkflowCanceled,
	api.StatusTerminated:     api.EventWorkflowTerminated,
	api.StatusContinuedAsNew: api.EventWorkflowContinuedAsNew,
	api.StatusTimedOut:       api.EventWorkflowTimedOut,
}

// ---- small helpers ----

func (e *Engine) lockOpenRun(ctx context.Context, tx *store.Tx, ns, workflowID, expectedRun string) (*store.RunRow, error) {
	run, err := tx.LockOpenRun(ctx, ns, workflowID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errf(CodeNotFound, "no running workflow %q", workflowID)
	}
	if err == nil && expectedRun != "" && run.RunID.String() != expectedRun {
		return nil, errf(CodeConflict, "the selected run is no longer open; refresh to view the current run")
	}
	return run, err
}

func parseToken(s string) (uuid.UUID, error) {
	t, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, errf(CodeBadRequest, "bad lease_token")
	}
	return t, nil
}

func leaseLost(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		metrics.LeaseLost.Inc()
		return errf(CodeLeaseLost, "task not found or lease expired")
	}
	return err
}
