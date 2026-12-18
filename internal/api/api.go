// Package api serves Sutra's HTTP/JSON API (/api/v1). Handlers only decode,
// validate and encode; all rules live in internal/engine.
// Reference: docs/reference/http-api.md.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/debrajrout/sutra/internal/auth"
	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/matcher"
	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/tracing"
	"github.com/debrajrout/sutra/sdk/api"
)

type Handler struct {
	Auth        *auth.Checker
	Engine      *engine.Engine
	Matcher     *matcher.Matcher
	Log         *slog.Logger
	PollTimeout time.Duration
	PayloadMax  int
	// Draining is closed when the server starts shutting down. Long polls (task polls,
	// getWorkflow?wait=) return at once with what they have, so the pod can stop fast.
	// Other requests are NOT cancelled: they finish normally inside the shutdown grace.
	Draining <-chan struct{}
}

// Routes registers every API route on mux. Each route names the role it needs
// ("read" includes payloads and excludes viewers and custom roles); see internal/auth.
func (h *Handler) Routes(mux *http.ServeMux) {
	r := func(pattern, need string, fn http.HandlerFunc) { mux.Handle(pattern, h.guard(pattern, need, fn)) }
	const p = "/api/v1/namespaces/{ns}"
	const client, worker, admin, read = api.RoleClient, api.RoleWorker, api.RoleAdmin, "read"

	r("GET /api/v1/whoami", "any", h.whoami)
	r("GET /api/v1/namespaces", "any", h.listNamespaces)
	r("POST /api/v1/namespaces", admin, h.createNamespace)
	r("PUT "+p, admin, h.putNamespace)
	r("DELETE "+p, admin, h.deleteNamespace)
	r("PUT "+p+"/deletion-policy", admin, h.deletionPolicy)
	r("POST "+p+"/cancel-deletion", admin, h.cancelDeletion)
	r("GET "+p+"/metadata", "metadata", h.metadata)
	r("GET "+p+"/security-events", admin, h.securityEvents)
	r("GET "+p+"/roles", admin, h.roles)
	r("POST "+p+"/roles", admin, h.createRole)
	r("DELETE "+p+"/roles/{name}", admin, h.retireRole)
	r("GET "+p+"/stats", read, h.stats)
	r("GET "+p+"/limits", read, h.getLimits)
	r("PUT "+p+"/limits", admin, h.putLimits)                // global admin only (checked in the handler)
	r("POST "+p+"/limits/recount", admin, h.recountOpenRuns) // global admin only

	// client API
	r("POST "+p+"/workflows", client, h.startWorkflow)
	r("GET "+p+"/workflows", read, h.listWorkflows)
	r("GET "+p+"/workflows/{wid}", read, h.getWorkflow)
	r("GET "+p+"/workflows/{wid}/history", read, h.getHistory)
	r("GET "+p+"/workflows/{wid}/history/export", read, h.exportHistory)
	r("GET "+p+"/workflows/{wid}/events", read, h.listEvents)
	r("GET "+p+"/workflows/{wid}/summary", read, h.runSummary)
	r("GET "+p+"/workflows/{wid}/pending-activities", read, h.runPendingActivities)
	r("GET "+p+"/pending-activities", read, h.namespacePendingActivities)
	r("GET "+p+"/usage", read, h.usage)
	r("GET "+p+"/workflows/{wid}/steps/{seq}", read, h.getStep)
	r("GET "+p+"/workflows/{wid}/runs", read, h.listRunsOfWorkflow)
	r("GET "+p+"/workflows/{wid}/children", read, h.listChildren)
	r("GET "+p+"/workflows/{wid}/signals", read, h.listSignals)
	r("GET "+p+"/workflows/{wid}/archived", read, h.listArchived)
	r("POST "+p+"/workflows/{wid}/signals", client, h.signal)
	r("POST "+p+"/workflows/{wid}/signal-with-start", client, h.signalWithStart)
	r("POST "+p+"/workflows/{wid}/runs/{rid}/signals", client, h.signal)
	r("POST "+p+"/workflows/{wid}/terminate", client, h.terminate)
	r("POST "+p+"/workflows/{wid}/runs/{rid}/terminate", client, h.terminate)
	r("POST "+p+"/workflows/{wid}/cancel", client, h.cancel)
	r("POST "+p+"/workflows/{wid}/runs/{rid}/cancel", client, h.cancel)
	r("POST "+p+"/workflows/{wid}/retry-task", admin, h.retryTask)
	r("POST "+p+"/workflows/{wid}/runs/{rid}/retry-task", admin, h.retryTask)

	// schedules
	r("GET "+p+"/schedules", read, h.listSchedules)
	r("POST "+p+"/schedules", client, h.createSchedule)
	r("GET "+p+"/schedules/{id}", read, h.getSchedule)
	r("PUT "+p+"/schedules/{id}", client, h.updateSchedule)
	r("DELETE "+p+"/schedules/{id}", client, h.deleteSchedule)
	r("POST "+p+"/schedules/{id}/pause", client, h.pauseSchedule)
	r("POST "+p+"/schedules/{id}/trigger", client, h.triggerSchedule)
	r("POST "+p+"/schedules/{id}/backfill-preview", client, h.previewBackfill)
	r("POST "+p+"/schedules/{id}/backfills", client, h.createBackfill)
	r("GET "+p+"/schedules/{id}/backfills", read, h.listBackfills)
	r("GET "+p+"/schedules/{id}/backfills/{bid}", read, h.getBackfill)
	r("POST "+p+"/schedules/{id}/backfills/{bid}/cancel", client, h.cancelBackfill)

	// admin API
	r("GET "+p+"/concurrency-groups", read, h.listGroups)
	r("PUT "+p+"/concurrency-groups/{key}", admin, h.putGroup)
	r("GET "+p+"/workers", read, h.listWorkers)
	r("GET "+p+"/queues", read, h.listQueues)
	r("GET "+p+"/queues/{queue}", read, h.getQueue)
	r("PUT "+p+"/queues/{queue}", admin, h.putQueue)
	r("PATCH "+p+"/queues/{queue}", admin, h.patchQueue)
	r("GET "+p+"/api-keys", admin, h.listKeys)
	r("POST "+p+"/api-keys", admin, h.createKey)
	r("POST "+p+"/api-keys/expiring", admin, h.createKey)
	r("POST "+p+"/api-keys/{id}/replacement", admin, h.prepareRotation)
	r("DELETE "+p+"/api-keys/{id}", admin, h.revokeKey)

	// worker API
	r("POST "+p+"/queues/{queue}/workflow-tasks/poll", worker, h.pollWorkflowTask)
	r("POST "+p+"/workflow-tasks/{id}/complete", worker, h.completeWorkflowTask)
	// Completions with staged payload references (big fan-outs). A separate route on
	// purpose: an older server answers 404 here (the SDK then sends payloads inline)
	// instead of ignoring the unknown *_ref fields and committing empty payloads.
	r("POST "+p+"/workflow-tasks/{id}/complete-staged", worker, h.completeStagedWorkflowTask)
	r("POST "+p+"/workflow-tasks/{id}/fail", worker, h.failWorkflowTask)
	r("POST "+p+"/workflow-tasks/{id}/heartbeat", worker, h.heartbeatWorkflowTask)
	r("POST "+p+"/workflow-tasks/{id}/payloads", worker, h.stagePayloads)
	r("POST "+p+"/workflow-tasks/{id}/full", worker, h.fullWorkflowTask)
	r("POST "+p+"/queues/{queue}/activity-tasks/poll", worker, h.pollActivityTask)
	r("POST "+p+"/activity-tasks/{id}/heartbeat", worker, h.heartbeat)
	r("POST "+p+"/activity-tasks/{id}/complete", worker, h.completeActivity)
	r("POST "+p+"/activity-tasks/{id}/fail", worker, h.failActivity)
	r("POST "+p+"/tasks/{id}/release", worker, h.releaseTask)

	h.searchBulkRoutes(r, p) // bulk operations (search.go)
}

// guard checks the API key and role, then records metrics for the route.
func (h *Handler) guard(pattern, need string, fn http.HandlerFunc) http.Handler {
	isPoll := strings.HasSuffix(pattern, "/poll") || strings.HasSuffix(pattern, "/workflows/{wid}")
	// Long polls get no span: they would be mostly waiting. The task they hand out
	// carries the run's trace context, and the worker's spans join that trace.
	traced := !strings.HasSuffix(pattern, "/poll")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &codeWriter{ResponseWriter: w, code: 200}
		var span trace.Span
		var actor *auth.Identity
		if traced && tracing.Enabled() {
			ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			ctx, span = tracing.Tracer().Start(ctx, pattern, trace.WithSpanKind(trace.SpanKindServer))
			r = r.WithContext(ctx)
		}
		defer func() {
			metrics.HTTPRequests.WithLabelValues(pattern, strconv.Itoa(sw.code)).Inc()
			if h.Log != nil && (sw.code == 401 || sw.code == 403 || need == api.RoleAdmin && r.Method != http.MethodGet) {
				keyID := "unknown"
				if actor != nil {
					keyID = actor.KeyID.String()
				}
				h.Log.Info("access decision", "route", pattern, "status", sw.code, "actor_key", keyID, "namespace", r.PathValue("ns"))
			}
			if !isPoll {
				metrics.HTTPDuration.WithLabelValues(pattern).Observe(time.Since(start).Seconds())
			}
			if span != nil {
				if span.IsRecording() {
					span.SetAttributes(attribute.Int("http.response.status_code", sw.code), attribute.String("sutra.namespace", r.PathValue("ns")))
					if sw.code >= 500 {
						span.SetStatus(codes.Error, http.StatusText(sw.code))
					}
				}
				span.End()
			}
		}()
		id, err := h.Auth.Identify(r)
		actor = id
		if err != nil {
			if errors.Is(err, auth.ErrNoKey) || errors.Is(err, auth.ErrBadKey) {
				h.writeErr(sw, &engine.Error{Code: "UNAUTHENTICATED", Msg: err.Error()})
			} else {
				h.writeErr(sw, err)
			}
			return
		}
		if ns := r.PathValue("ns"); ns != "" && !id.Allows(ns, need) {
			allowed, checkErr := h.scopedAccess(r, id, pattern)
			if checkErr != nil {
				h.writeErr(sw, checkErr)
				return
			}
			if !allowed {
				h.writeErr(sw, &engine.Error{Code: "PERMISSION_DENIED",
					Msg: fmt.Sprintf("key %q (%s in %s) cannot do this in namespace %q", id.Name, id.Role, id.Namespace, ns)})
				return
			}
		}
		if id.Policy != nil {
			r = r.WithContext(store.WithTaskScope(r.Context(), id.Policy))
		}
		ns := r.PathValue("ns")
		if ns == "" && id.Namespace != "*" {
			ns = id.Namespace
		}
		if ns != "" && pattern != "DELETE /api/v1/namespaces/{ns}" && pattern != "POST /api/v1/namespaces/{ns}/cancel-deletion" {
			if !h.namespaceOpen(sw, r.Context(), ns, id) {
				return
			}
			// Heartbeats and inline activity completions only touch live tasks.
			// The activity handlers separately lock for payloads sent to GCS.
			taskUpdate := strings.HasSuffix(pattern, "/heartbeat") || strings.HasSuffix(pattern, "/activity-tasks/{id}/complete")
			if r.Method != http.MethodGet && !strings.HasSuffix(pattern, "/poll") && !taskUpdate {
				release, ok := h.lockNamespaceWrite(sw, r.Context(), ns, id)
				if !ok {
					return
				}
				defer release()
			}
		}
		fn(sw, r.WithContext(auth.With(r.Context(), id)))
	})
}

func (h *Handler) namespaceOpen(w http.ResponseWriter, ctx context.Context, ns string, id *auth.Identity) bool {
	closed, err := h.Engine.DB.NamespaceClosed(ctx, ns)
	if err != nil {
		h.writeErr(w, err)
		return false
	}
	if closed {
		code := engine.CodeConflict
		if id.Namespace != "*" {
			code = "UNAUTHENTICATED"
		}
		h.writeErr(w, &engine.Error{Code: code, Msg: store.ErrNamespaceClosed.Error()})
	}
	return !closed
}

func (h *Handler) lockNamespaceWrite(w http.ResponseWriter, ctx context.Context, ns string, id *auth.Identity) (func(), bool) {
	release, err := h.Engine.DB.LockNamespace(ctx, ns, false)
	if err != nil {
		h.writeErr(w, err)
		return nil, false
	}
	if !h.namespaceOpen(w, ctx, ns, id) {
		release()
		return nil, false
	}
	return release, true
}

type codeWriter struct {
	http.ResponseWriter
	code int
}

func (c *codeWriter) WriteHeader(code int) { c.code = code; c.ResponseWriter.WriteHeader(code) }

// Flush lets long responses stream if ever needed.
func (c *codeWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// ---- client API ----

func (h *Handler) startWorkflow(w http.ResponseWriter, r *http.Request) {
	var req api.StartWorkflowRequest
	if !h.decode(w, r, &req) {
		return
	}
	p := auth.From(r.Context()).Policy
	if p != nil && (!p.Matches(req.Queue, req.WorkflowType) || req.ConcurrencyKey != "" || req.ReusePolicy != "" && req.ReusePolicy != api.ReuseAllowDuplicate) {
		h.writeErr(w, scopeDenied())
		return
	}
	startedAt := time.Now()
	resp, err := h.Engine.StartWorkflow(r.Context(), r.PathValue("ns"), req)
	if p != nil {
		var e *engine.Error
		if errors.As(err, &e) && e.Code == engine.CodeAlreadyStarted {
			err = &engine.Error{Code: e.Code, Msg: "workflow already started"}
		}
		if err == nil && !resp.Started {
			rid, parseErr := uuid.Parse(resp.RunID)
			if parseErr != nil {
				h.writeErr(w, scopeDenied())
				return
			}
			ok, checkErr := h.Engine.DB.RunAllowed(r.Context(), r.PathValue("ns"), req.WorkflowID, rid, p)
			if checkErr != nil {
				h.writeErr(w, checkErr)
				return
			}
			if !ok {
				h.writeErr(w, scopeDenied())
				return
			}
		}
	}
	metrics.WorkflowStartDuration.WithLabelValues(workflowStartResult(resp, err)).Observe(time.Since(startedAt).Seconds())
	h.reply(w, resp, err)
}

func workflowStartResult(resp api.StartWorkflowResponse, err error) string {
	if err == nil {
		if resp.Started {
			return "started"
		}
		return "replayed"
	}

	var engineErr *engine.Error
	if errors.As(err, &engineErr) && engineErr.Code == engine.CodeAlreadyStarted {
		return "already_started"
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "canceled"
	}
	return "error"
}

// listWorkflows is GET /workflows: search with filters and keyset paging (see search.go).
func (h *Handler) listWorkflows(w http.ResponseWriter, r *http.Request) { h.searchWorkflows(w, r) }

// getWorkflow returns the run. With ?wait=30s it waits for the run to close
// (up to that long), so clients can wait for a result without a tight loop.
func (h *Handler) getWorkflow(w http.ResponseWriter, r *http.Request) {
	ns, wid, runID := r.PathValue("ns"), r.PathValue("wid"), r.URL.Query().Get("run_id")
	var wait time.Duration
	if s := r.URL.Query().Get("wait"); s != "" {
		d, err := time.ParseDuration(s)
		if err != nil || d < 0 {
			h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "bad wait duration"})
			return
		}
		wait = min(d, h.PollTimeout)
	}
	deadline := time.Now().Add(wait)
	for {
		run, err := h.Engine.GetRun(r.Context(), ns, wid, runID)
		if err != nil {
			h.writeErr(w, err)
			return
		}
		if !run.Open() || time.Now().After(deadline) || r.Context().Err() != nil || closed(h.Draining) {
			out := run.API()
			switch r.URL.Query().Get("view") {
			case "summary":
				out.Input, out.Result, out.State = nil, nil, nil
			case "input":
				out.Result, out.State = nil, nil
			case "result":
				out.Input, out.State = nil, nil
			case "state":
				out.Input, out.Result = nil, nil
			}
			err := h.Engine.ResolveRun(r.Context(), &out)
			h.reply(w, out, err)
			return
		}
		runID = run.RunID.String() // keep waiting on the same run
		select {
		case <-r.Context().Done():
		case <-h.Draining:
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (h *Handler) getHistory(w http.ResponseWriter, r *http.Request) {
	run, err := h.Engine.GetRun(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.URL.Query().Get("run_id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	summary := r.URL.Query().Get("view") == "summary"
	readSteps := h.Engine.DB.Steps
	if summary {
		readSteps = h.Engine.DB.TimelineSteps
	}
	steps, err := readSteps(r.Context(), run.RunID)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	out := api.HistoryResponse{Run: run.API(), Steps: make([]api.Step, 0, len(steps))}
	if summary && run.Open() {
		list, err := h.Engine.DB.PendingActivitiesOf(r.Context(), run.RunID)
		if err != nil {
			h.writeErr(w, err)
			return
		}
		out.PendingActivities = make(map[int]api.PendingActivity, len(list))
		for _, p := range list {
			out.PendingActivities[p.Seq] = p
		}
	}
	if summary {
		out.Run.Input, out.Run.Result, out.Run.State = nil, nil, nil
	} else if err := h.Engine.ResolveRun(r.Context(), &out.Run); err != nil {
		h.writeErr(w, err)
		return
	}
	for i := range steps {
		st := steps[i].API()
		st.ActivityOptions = steps[i].Options
		if err := h.Engine.ResolveStep(r.Context(), &st); err != nil {
			h.writeErr(w, err)
			return
		}
		out.Steps = append(out.Steps, st)
	}
	h.reply(w, out, nil)
}

// exportHistory is GET /workflows/{wid}/history/export: the versioned replay history
// of one run (live or archived) for the SDK Replayer.
func (h *Handler) exportHistory(w http.ResponseWriter, r *http.Request) {
	doc, err := h.Engine.ExportHistory(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.URL.Query().Get("run_id"),
		r.URL.Query().Get("inputs") != "false")
	h.reply(w, doc, err)
}

func (h *Handler) getStep(w http.ResponseWriter, r *http.Request) {
	seq, err := strconv.Atoi(r.PathValue("seq"))
	if err != nil || seq < 1 {
		h.reply(w, nil, &engine.Error{Code: engine.CodeBadRequest, Msg: "invalid step number"})
		return
	}
	run, err := h.Engine.GetRun(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.URL.Query().Get("run_id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	row, err := h.Engine.DB.ReadStep(r.Context(), run.RunID, seq)
	if errors.Is(err, store.ErrNotFound) {
		h.writeErr(w, &engine.Error{Code: engine.CodeNotFound, Msg: "step not found"})
		return
	}
	if err != nil {
		h.writeErr(w, err)
		return
	}
	step := row.API()
	step.ActivityOptions = row.Options
	err = h.Engine.ResolveStep(r.Context(), &step)
	h.reply(w, step, err)
}

func (h *Handler) signal(w http.ResponseWriter, r *http.Request) {
	var req api.SignalRequest
	if !h.decode(w, r, &req) {
		return
	}
	err := h.Engine.Signal(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.PathValue("rid"), req)
	h.reply(w, struct{}{}, err)
}

func (h *Handler) terminate(w http.ResponseWriter, r *http.Request) {
	var req api.TerminateRequest
	if !h.decode(w, r, &req) {
		return
	}
	err := h.Engine.Terminate(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.PathValue("rid"), req.Reason)
	h.reply(w, struct{}{}, err)
}

func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	var req api.CancelRequest
	if !h.decode(w, r, &req) {
		return
	}
	h.reply(w, struct{}{}, h.Engine.Cancel(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.PathValue("rid"), req.Reason))
}

func (h *Handler) retryTask(w http.ResponseWriter, r *http.Request) {
	h.reply(w, struct{}{}, h.Engine.RetryTask(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.PathValue("rid")))
}

// ---- admin API ----

func (h *Handler) listGroups(w http.ResponseWriter, r *http.Request) {
	gs, err := h.Engine.DB.ListGroups(r.Context(), r.PathValue("ns"))
	h.reply(w, map[string]any{"groups": gs}, err)
}

func (h *Handler) putGroup(w http.ResponseWriter, r *http.Request) {
	var req api.ConcurrencyGroup
	if !h.decode(w, r, &req) {
		return
	}
	h.reply(w, struct{}{}, h.Engine.SetConcurrencyLimit(r.Context(), r.PathValue("ns"), r.PathValue("key"), req.MaxRunning))
}

func (h *Handler) getQueue(w http.ResponseWriter, r *http.Request) {
	q, err := h.Engine.DB.GetQueue(r.Context(), r.PathValue("ns"), r.PathValue("queue"))
	h.reply(w, q, err)
}

func (h *Handler) putQueue(w http.ResponseWriter, r *http.Request) {
	var req api.QueueSettings
	if !h.decode(w, r, &req) {
		return
	}
	req.Name = r.PathValue("queue")
	if err := engine.ValidateIndexedIdentifier("queue", req.Name); err != nil {
		h.writeErr(w, err)
		return
	}
	if err := engine.ValidateIndexedIdentifier("namespace", r.PathValue("ns")); err != nil {
		h.writeErr(w, err)
		return
	}
	if (req.MaxRunning != nil && *req.MaxRunning < 0) || (req.MaxRate != nil && *req.MaxRate <= 0) {
		h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "max_running must be >= 0 and max_rate > 0"})
		return
	}
	h.reply(w, struct{}{}, h.Engine.DB.PutQueue(r.Context(), r.PathValue("ns"), req))
}

// ---- worker API ----

func (h *Handler) pollWorkflowTask(w http.ResponseWriter, r *http.Request) {
	var req api.PollRequest
	if !h.decode(w, r, &req) {
		return
	}
	ns, queue := r.PathValue("ns"), r.PathValue("queue")
	if err := engine.ValidStickyID(req.StickyID); err != nil {
		h.writeErr(w, err)
		return
	}
	keys := []string{matcher.Key(ns, queue, "workflow")}
	if h.Engine.Sticky && req.StickyID != "" {
		keys = append(keys, store.StickyNotifyKey(ns, queue, req.StickyID)) // tasks routed to this worker's cache
	}
	prepared, err := matcher.PollKeys(r.Context(), h.Matcher, keys, h.PollTimeout, h.Draining,
		func(ctx context.Context) (*engine.PreparedWorkflowTask, error) {
			return h.Engine.TryClaimWorkflowTask(ctx, ns, queue, req)
		})
	h.replyWorkflowPoll(w, r, ns, prepared, err, req.OmitConsumedSignalPayloads)
}

// fullWorkflowTask returns the full journal of a task the worker holds (sticky
// worker whose cache lost the run).
func (h *Handler) fullWorkflowTask(w http.ResponseWriter, r *http.Request) {
	var req api.FullWorkflowTaskRequest
	id, ok := h.taskID(w, r)
	if !ok || !h.decode(w, r, &req) {
		return
	}
	prepared, err := h.Engine.FullWorkflowTask(r.Context(), r.PathValue("ns"), id, req)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	h.reply(w, &prepared.Task, nil)
}

// stagePayloads uploads big payloads of a workflow task before it completes (big fan-outs).
func (h *Handler) stagePayloads(w http.ResponseWriter, r *http.Request) {
	var req api.StagePayloadsRequest
	id, ok := h.taskID(w, r)
	if !ok || !h.decode(w, r, &req) {
		return
	}
	resp, err := h.Engine.StagePayloads(r.Context(), r.PathValue("ns"), id, req)
	h.reply(w, resp, err)
}

func (h *Handler) replyWorkflowPoll(w http.ResponseWriter, r *http.Request, ns string, prepared *engine.PreparedWorkflowTask, err error, compact bool) {
	var task *api.WorkflowTask
	if prepared != nil {
		task = &prepared.Task
	}
	if !readyToReplyTask(h, w, r, ns, task, err, func(t *api.WorkflowTask) (int64, string) { return t.TaskID, t.LeaseToken }) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	body := &taskBodyWriter{Writer: w}
	if err := json.NewEncoder(body).Encode(task); err != nil || r.Context().Err() != nil {
		return
	}
	format := "legacy"
	if compact {
		format = "compact"
	}
	if task.Partial {
		format = "partial"
	}
	metrics.WorkflowPollResponseBytes.WithLabelValues(format).Observe(float64(body.bytes))
	metrics.WorkflowPollPrepareDuration.WithLabelValues(format, "journal_load").Observe(prepared.JournalLoad.Seconds())
	metrics.WorkflowPollPrepareDuration.WithLabelValues(format, "payload_resolution").Observe(prepared.PayloadResolution.Seconds())
}

func (h *Handler) pollActivityTask(w http.ResponseWriter, r *http.Request) {
	var req api.PollRequest
	if !h.decode(w, r, &req) {
		return
	}
	ns, queue := r.PathValue("ns"), r.PathValue("queue")
	task, err := matcher.Poll(r.Context(), h.Matcher, matcher.Key(ns, queue, "activity"), h.PollTimeout, h.Draining,
		func(ctx context.Context) (*api.ActivityTask, error) {
			return h.Engine.TryClaimActivityTask(ctx, ns, queue, req.WorkerID)
		})
	if readyToReplyTask(h, w, r, ns, task, err, func(t *api.ActivityTask) (int64, string) { return t.TaskID, t.LeaseToken }) {
		h.reply(w, task, nil)
	}
}

// readyToReplyTask handles poll errors, empty polls, and canceled requests. If a
// worker hung up after a claim, return the task to the queue immediately.
func readyToReplyTask[T any](h *Handler, w http.ResponseWriter, r *http.Request, ns string, task *T, err error, ids func(*T) (int64, string)) bool {
	if err != nil {
		h.writeErr(w, err)
		return false
	}
	if task == nil {
		w.WriteHeader(http.StatusNoContent)
		return false
	}
	if r.Context().Err() != nil {
		id, token := ids(task)
		_ = h.Engine.ReleaseTask(context.WithoutCancel(r.Context()), ns, id, api.ReleaseTaskRequest{LeaseToken: token})
		return false
	}
	return true
}

type taskBodyWriter struct {
	io.Writer
	bytes int
}

func (w *taskBodyWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.bytes += n
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}

func (h *Handler) completeWorkflowTask(w http.ResponseWriter, r *http.Request) {
	var req api.CompleteWorkflowTaskRequest
	id, ok := h.taskID(w, r)
	if !ok || !h.decode(w, r, &req) {
		return
	}
	if !commandsAllowed(r, req.Commands) {
		h.writeErr(w, scopeDenied())
		return
	}
	h.reply(w, struct{}{}, h.Engine.CompleteWorkflowTask(r.Context(), r.PathValue("ns"), id, req))
}

func (h *Handler) completeStagedWorkflowTask(w http.ResponseWriter, r *http.Request) {
	var req api.CompleteWorkflowTaskRequest
	id, ok := h.taskID(w, r)
	if !ok || !h.decodeStrict(w, r, &req) {
		return
	}
	if !commandsAllowed(r, req.Commands) {
		h.writeErr(w, scopeDenied())
		return
	}
	h.reply(w, struct{}{}, h.Engine.CompleteStagedWorkflowTask(r.Context(), r.PathValue("ns"), id, req))
}

func (h *Handler) failWorkflowTask(w http.ResponseWriter, r *http.Request) {
	var req api.FailWorkflowTaskRequest
	id, ok := h.taskID(w, r)
	if !ok || !h.decode(w, r, &req) {
		return
	}
	h.reply(w, struct{}{}, h.Engine.FailWorkflowTask(r.Context(), r.PathValue("ns"), id, req))
}

func (h *Handler) heartbeatWorkflowTask(w http.ResponseWriter, r *http.Request) {
	var req api.WorkflowTaskHeartbeatRequest
	id, ok := h.taskID(w, r)
	if !ok || !h.decode(w, r, &req) {
		return
	}
	h.reply(w, struct{}{}, h.Engine.HeartbeatWorkflowTask(r.Context(), r.PathValue("ns"), id, req))
}

func (h *Handler) heartbeat(w http.ResponseWriter, r *http.Request) {
	var req api.HeartbeatRequest
	id, ok := h.taskID(w, r)
	if !ok || !h.decode(w, r, &req) {
		return
	}
	release, ok := h.lockActivityPayload(w, r, req.Details)
	if !ok {
		return
	}
	defer release()
	resp, err := h.Engine.Heartbeat(r.Context(), r.PathValue("ns"), id, req)
	h.reply(w, resp, err)
}

func (h *Handler) completeActivity(w http.ResponseWriter, r *http.Request) {
	var req api.CompleteActivityRequest
	id, ok := h.taskID(w, r)
	if !ok || !h.decode(w, r, &req) {
		return
	}
	release, ok := h.lockActivityPayload(w, r, req.Output)
	if !ok {
		return
	}
	defer release()
	h.reply(w, struct{}{}, h.Engine.CompleteActivity(r.Context(), r.PathValue("ns"), id, req))
}

// Inline activity updates can only change a live task and do not create GCS
// objects. Offloads still need the lock so namespace deletion cannot miss them.
func (h *Handler) lockActivityPayload(w http.ResponseWriter, r *http.Request, data []byte) (func(), bool) {
	if !h.Engine.Payloads.NeedsUpload(data) {
		return func() {}, true
	}
	return h.lockNamespaceWrite(w, r.Context(), r.PathValue("ns"), auth.From(r.Context()))
}

func (h *Handler) failActivity(w http.ResponseWriter, r *http.Request) {
	var req api.FailActivityRequest
	id, ok := h.taskID(w, r)
	if !ok || !h.decode(w, r, &req) {
		return
	}
	h.reply(w, struct{}{}, h.Engine.FailActivity(r.Context(), r.PathValue("ns"), id, req))
}

func (h *Handler) releaseTask(w http.ResponseWriter, r *http.Request) {
	var req api.ReleaseTaskRequest
	id, ok := h.taskID(w, r)
	if !ok || !h.decode(w, r, &req) {
		return
	}
	h.reply(w, struct{}{}, h.Engine.ReleaseTask(r.Context(), r.PathValue("ns"), id, req))
}

// ---- helpers ----

func (h *Handler) taskID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "bad task id"})
		return 0, false
	}
	return id, true
}

// decode reads a JSON body, enforcing the payload size limit.
func (h *Handler) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(h.PayloadMax)+64<<10))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			h.writeErr(w, &engine.Error{Code: "PAYLOAD_TOO_LARGE", Msg: "request body is larger than the payload limit"})
		} else {
			h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "could not read body"})
		}
		return false
	}
	if len(body) == 0 {
		return true
	}
	if err := json.Unmarshal(body, v); err != nil {
		h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "bad JSON: " + err.Error()})
		return false
	}
	return true
}

// decodeStrict is decode that refuses unknown fields: a payload-carrying field this
// server does not know must fail the request, never be dropped silently.
func (h *Handler) decodeStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(h.PayloadMax)+64<<10))
	if err != nil {
		h.writeErr(w, &engine.Error{Code: "PAYLOAD_TOO_LARGE", Msg: "request body is larger than the payload limit"})
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "bad JSON: " + err.Error()})
		return false
	}
	return true
}

func (h *Handler) reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		h.writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Handler) writeErr(w http.ResponseWriter, err error) {
	status, code, msg := http.StatusInternalServerError, "INTERNAL", "internal error"
	var retryMS int64
	var ee *engine.Error
	if errors.As(err, &ee) {
		code, msg = ee.Code, ee.Msg
		switch ee.Code {
		case engine.CodeNotFound:
			status = http.StatusNotFound
		case engine.CodeAlreadyStarted, engine.CodeConflict, engine.CodeLeaseLost:
			status = http.StatusConflict
		case engine.CodeBadRequest:
			status = http.StatusBadRequest
		case "UNAUTHENTICATED":
			status = http.StatusUnauthorized
		case "PERMISSION_DENIED":
			status = http.StatusForbidden
		case engine.CodePayloadTooLarge:
			status = http.StatusRequestEntityTooLarge
		case api.CodeNamespaceStartRateLimited, api.CodeNamespaceOpenRunsLimit, api.CodeNamespaceStorageLimit:
			status = http.StatusTooManyRequests
		}
		if ee.RetryAfter > 0 {
			retryMS = max(ee.RetryAfter.Milliseconds(), 1)
			w.Header().Set("Retry-After", strconv.FormatInt((retryMS+999)/1000, 10))
		}
	} else if errors.Is(err, context.Canceled) {
		status, code, msg = 499, "CANCELED", "request canceled"
	} else {
		h.Log.Error("request failed", "error", err)
		status, code, msg = http.StatusServiceUnavailable, "UNAVAILABLE", "temporary server error; retry"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(api.APIError{Code: code, Message: msg, RetryAfterMS: retryMS})
}

// closed reports whether ch is closed (a nil channel never is).
func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (h *Handler) signalWithStart(w http.ResponseWriter, r *http.Request) {
	var req api.SignalWithStartRequest
	if !h.decode(w, r, &req) {
		return
	}
	resp, err := h.Engine.SignalWithStart(r.Context(), r.PathValue("ns"), r.PathValue("wid"), req)
	h.reply(w, resp, err)
}
