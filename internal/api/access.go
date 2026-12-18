package api

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/debrajrout/sutra/internal/auth"
	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
	"github.com/google/uuid"
)

var customName = regexp.MustCompile("^custom:[a-z][a-z0-9_-]{0,47}$")
var permissions = []string{"metadata", "start", "signal", "cancel", "terminate", "workflow.work", "activity.work"}

func scopeDenied() error {
	return &engine.Error{Code: "PERMISSION_DENIED", Msg: "Action outside this key's scope."}
}

// New routes are denied until explicitly mapped. Only immutable run IDs may
// authorize mutations. The engine checks the same ID again under the run lock.
func (h *Handler) scopedAccess(r *http.Request, id *auth.Identity, pattern string) (bool, error) {
	p, ns := id.Policy, r.PathValue("ns")
	if p == nil || id.Namespace != ns || ns == "*" {
		return false, nil
	}
	const base = "POST /api/v1/namespaces/{ns}/"
	const run = base + "workflows/{wid}/runs/{rid}/"
	switch pattern {
	case base + "workflows":
		return p.Grants("start"), nil
	case run + "signals", run + "cancel", run + "terminate":
		action := strings.TrimPrefix(pattern, run)
		if action == "signals" {
			action = "signal"
		}
		rid, err := uuid.Parse(r.PathValue("rid"))
		if err != nil || !p.Grants(action) {
			return false, nil
		}
		return h.Engine.DB.RunAllowed(r.Context(), ns, r.PathValue("wid"), rid, p)
	case base + "queues/{queue}/workflow-tasks/poll", base + "queues/{queue}/activity-tasks/poll":
		kind := "workflow.work"
		if strings.HasSuffix(pattern, "/activity-tasks/poll") {
			kind = "activity.work"
		}
		return p.Grants(kind) && slices.Contains(p.Queues, r.PathValue("queue")), nil
	case base + "workflow-tasks/{id}/full", base + "workflow-tasks/{id}/payloads", base + "workflow-tasks/{id}/heartbeat", base + "workflow-tasks/{id}/complete", base + "workflow-tasks/{id}/complete-staged", base + "workflow-tasks/{id}/fail",
		base + "activity-tasks/{id}/complete", base + "activity-tasks/{id}/heartbeat", base + "activity-tasks/{id}/fail", base + "tasks/{id}/release":
		task, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || (!p.Grants("activity.work") && !p.Grants("workflow.work")) {
			return false, nil
		}
		return h.Engine.DB.TaskAllowed(r.Context(), ns, task, p)
	}
	return false, nil
}

func commandsAllowed(r *http.Request, commands []api.Command) bool {
	id := auth.From(r.Context())
	if id == nil || id.Policy == nil {
		return true
	}
	p := id.Policy
	for _, c := range commands {
		switch c.Kind {
		case api.CmdScheduleActivity:
			if c.Activity == nil || !slices.Contains(p.Queues, c.Activity.Queue) {
				return false
			}
		case api.CmdStartChild:
			if c.Child == nil || !slices.Contains(p.WorkflowTypes, c.Name) || c.Child.Queue != "" && !slices.Contains(p.Queues, c.Child.Queue) {
				return false
			}
		case api.CmdStartTimer, api.CmdRecordLocal, api.CmdConsumeSignal, api.CmdCompleteWorkflow, api.CmdFailWorkflow, api.CmdCancelActivity, api.CmdCancelTimer, api.CmdCancelChild, api.CmdCancelWorkflow, api.CmdContinueAsNew, api.CmdSetVersion, api.CmdSetTags, api.CmdSetState:
		default:
			return false
		}
	}
	return true
}

func validList(items []string) bool {
	if len(items) == 0 || len(items) > 64 {
		return false
	}
	for i, s := range items {
		if s == "" || s == "*" || len(s) > 255 || strings.TrimSpace(s) != s || strings.ContainsRune(s, 0) || slices.Contains(items[:i], s) {
			return false
		}
	}
	return true
}

func (h *Handler) createRole(w http.ResponseWriter, r *http.Request) {
	var p api.AccessRole
	if !h.decodeStrict(w, r, &p) {
		return
	}
	ns := r.PathValue("ns")
	if ns == "*" || !customName.MatchString(p.Name) || !validList(p.Queues) || !validList(p.WorkflowTypes) || !validList(p.Permissions) {
		h.writeErr(w, badRequest("provide a custom role name and nonempty exact lists of permissions, queues and workflow types"))
		return
	}
	for _, a := range p.Permissions {
		if !slices.Contains(permissions, a) {
			h.writeErr(w, badRequest("unknown permission"))
			return
		}
	}
	if err := h.Engine.EnsureNamespace(r.Context(), ns); err != nil {
		h.writeErr(w, err)
		return
	}
	err := h.Engine.DB.CreateRole(r.Context(), ns, auth.From(r.Context()).KeyID, p)
	if errors.Is(err, store.ErrRoleUnavailable) {
		err = &engine.Error{Code: engine.CodeConflict, Msg: "Role name already used."}
	}
	h.reply(w, p, err)
}

func (h *Handler) retireRole(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !customName.MatchString(name) {
		h.writeErr(w, badRequest("custom role required"))
		return
	}
	err := h.Engine.DB.RetireRole(r.Context(), r.PathValue("ns"), auth.From(r.Context()).KeyID, name)
	if errors.Is(err, store.ErrRoleUnavailable) {
		err = &engine.Error{Code: engine.CodeNotFound, Msg: err.Error()}
	}
	h.reply(w, struct{}{}, err)
}

func (h *Handler) roles(w http.ResponseWriter, r *http.Request) {
	roles, err := h.Engine.DB.Roles(r.Context(), r.PathValue("ns"))
	h.reply(w, map[string]any{"roles": roles}, err)
}

func (h *Handler) metadata(w http.ResponseWriter, r *http.Request) {
	rows, err := h.Engine.DB.RunCounts(r.Context(), r.PathValue("ns"), auth.From(r.Context()).Policy)
	h.reply(w, map[string]any{"counts": rows}, err)
}

func (h *Handler) securityEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var before int64
	if q.Has("before") {
		n, err := strconv.ParseInt(q.Get("before"), 10, 64)
		if err != nil || n < 1 {
			h.writeErr(w, badRequest("invalid cursor"))
			return
		}
		before = n
	}
	rows, err := h.Engine.DB.SecurityEvents(r.Context(), r.PathValue("ns"), before, q.Get("action"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	out := map[string]any{"events": rows}
	if len(rows) > 50 {
		out["events"] = rows[:50]
		out["next"] = rows[49].ID
	}
	w.Header().Set("Cache-Control", "no-store")
	h.reply(w, out, nil)
}
