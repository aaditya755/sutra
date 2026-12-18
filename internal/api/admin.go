package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/auth"
	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// ---- identity and namespaces ----

func (h *Handler) whoami(w http.ResponseWriter, r *http.Request) {
	id := auth.From(r.Context())
	h.reply(w, api.WhoAmI{Policy: id.Policy, Name: id.Name, Namespace: id.Namespace, Role: id.Role, AuthOff: h.Auth.Off}, nil)
}

// listNamespaces returns every namespace for a "*" key, or just the key's own namespace.
func (h *Handler) listNamespaces(w http.ResponseWriter, r *http.Request) {
	id := auth.From(r.Context())
	all, err := h.Engine.DB.ListNamespaces(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	out := []api.Namespace{}
	for _, n := range all {
		if id.Namespace == "*" || id.Namespace == n.Name {
			out = append(out, n)
		}
	}
	h.reply(w, map[string]any{"namespaces": out}, nil)
}

var namespaceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

func (h *Handler) createNamespace(w http.ResponseWriter, r *http.Request) {
	id := auth.From(r.Context())
	if !id.SuperAdmin() {
		h.writeErr(w, &engine.Error{Code: "PERMISSION_DENIED", Msg: "Creating a namespace requires a global admin key."})
		return
	}
	var req api.Namespace
	if !h.decode(w, r, &req) {
		return
	}
	if !namespaceName.MatchString(req.Name) {
		h.writeErr(w, badRequest("Use letters, numbers, hyphens or underscores, starting with a letter or number."))
		return
	}
	if err := engine.ValidateIndexedIdentifier("namespace", req.Name); err != nil {
		h.writeErr(w, err)
		return
	}
	if req.RetentionDays < 1 || req.RetentionDays > 3650 {
		h.writeErr(w, badRequest("retention_days must be between 1 and 3650"))
		return
	}
	created, err := h.Engine.DB.CreateNamespace(r.Context(), req)
	if errors.Is(err, store.ErrNamespaceExists) {
		err = &engine.Error{Code: engine.CodeConflict, Msg: "A namespace with that name already exists."}
	}
	h.reply(w, created, err)
}

func (h *Handler) putNamespace(w http.ResponseWriter, r *http.Request) {
	var req api.Namespace
	if !h.decode(w, r, &req) {
		return
	}
	if req.RetentionDays < 1 || req.RetentionDays > 3650 {
		h.writeErr(w, badRequest("retention_days must be between 1 and 3650"))
		return
	}
	req.Name = r.PathValue("ns")
	if err := engine.ValidateIndexedIdentifier("namespace", req.Name); err != nil {
		h.writeErr(w, err)
		return
	}
	h.reply(w, struct{}{}, h.Engine.DB.PutNamespace(r.Context(), req))
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	st, err := h.Engine.DB.Stats(r.Context(), r.PathValue("ns"))
	h.reply(w, st, err)
}

// ---- more workflow reads ----

func (h *Handler) runsReply(w http.ResponseWriter, rows []store.RunRow, err error) {
	out := api.ListRunsResponse{Runs: make([]api.Run, 0, len(rows))}
	for i := range rows {
		run := rows[i].API()
		run.Input, run.Result, run.State = nil, nil, nil
		out.Runs = append(out.Runs, run)
	}
	h.reply(w, out, err)
}

func (h *Handler) listRunsOfWorkflow(w http.ResponseWriter, r *http.Request) {
	rows, err := h.Engine.DB.RunsByWorkflowID(r.Context(), r.PathValue("ns"), r.PathValue("wid"), 200)
	h.runsReply(w, rows, err)
}

func (h *Handler) listChildren(w http.ResponseWriter, r *http.Request) {
	run, err := h.Engine.GetRun(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.URL.Query().Get("run_id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	rows, err := h.Engine.DB.ChildRuns(r.Context(), run.RunID)
	h.runsReply(w, rows, err)
}

func (h *Handler) listSignals(w http.ResponseWriter, r *http.Request) {
	run, err := h.Engine.GetRun(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.URL.Query().Get("run_id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	sigs, err := h.Engine.DB.AllSignals(r.Context(), run.RunID)
	if err == nil {
		for i := range sigs {
			if sigs[i].Payload, err = h.Engine.Resolve(r.Context(), sigs[i].Payload); err != nil {
				break
			}
		}
	}
	h.reply(w, map[string]any{"signals": sigs}, err)
}

func (h *Handler) listArchived(w http.ResponseWriter, r *http.Request) {
	runs, err := h.Engine.DB.ArchivedRuns(r.Context(), r.PathValue("ns"), r.PathValue("wid"))
	h.reply(w, map[string]any{"runs": runs}, err)
}

// ---- schedules ----

func (h *Handler) listSchedules(w http.ResponseWriter, r *http.Request) {
	rows, err := h.Engine.DB.ListSchedules(r.Context(), r.PathValue("ns"))
	out := make([]api.Schedule, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].API())
	}
	h.reply(w, map[string]any{"schedules": out}, err)
}

func (h *Handler) createSchedule(w http.ResponseWriter, r *http.Request) {
	var req api.Schedule
	if !h.decode(w, r, &req) {
		return
	}
	s, err := h.Engine.PutSchedule(r.Context(), r.PathValue("ns"), req, true)
	h.reply(w, s, err)
}

func (h *Handler) updateSchedule(w http.ResponseWriter, r *http.Request) {
	var req api.Schedule
	if !h.decode(w, r, &req) {
		return
	}
	req.ID = r.PathValue("id")
	s, err := h.Engine.PutSchedule(r.Context(), r.PathValue("ns"), req, false)
	h.reply(w, s, err)
}

func (h *Handler) getSchedule(w http.ResponseWriter, r *http.Request) {
	s, err := h.Engine.GetSchedule(r.Context(), r.PathValue("ns"), r.PathValue("id"))
	h.reply(w, s, err)
}

func (h *Handler) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	h.reply(w, struct{}{}, h.Engine.DeleteSchedule(r.Context(), r.PathValue("ns"), r.PathValue("id")))
}

func (h *Handler) pauseSchedule(w http.ResponseWriter, r *http.Request) {
	var req api.PauseScheduleRequest
	if !h.decode(w, r, &req) {
		return
	}
	h.reply(w, struct{}{}, h.Engine.PauseSchedule(r.Context(), r.PathValue("ns"), r.PathValue("id"), req))
}

func (h *Handler) triggerSchedule(w http.ResponseWriter, r *http.Request) {
	wid, runID, err := h.Engine.TriggerSchedule(r.Context(), r.PathValue("ns"), r.PathValue("id"))
	h.reply(w, map[string]string{"workflow_id": wid, "run_id": runID}, err)
}

// ---- queues ----

func (h *Handler) listWorkers(w http.ResponseWriter, r *http.Request) {
	workers, err := h.Engine.DB.ActiveWorkers(r.Context(), r.PathValue("ns"))
	h.reply(w, map[string]any{"workers": workers}, err)
}

func (h *Handler) listQueues(w http.ResponseWriter, r *http.Request) {
	qs, err := h.Engine.DB.QueueInfos(r.Context(), r.PathValue("ns"))
	h.reply(w, map[string]any{"queues": qs}, err)
}

// patchQueue changes only the fields sent. A field sent as null clears that limit.
func (h *Handler) patchQueue(w http.ResponseWriter, r *http.Request) {
	var patch map[string]json.RawMessage
	if !h.decode(w, r, &patch) {
		return
	}
	ns, name := r.PathValue("ns"), r.PathValue("queue")
	if err := engine.ValidateIndexedIdentifier("queue", name); err != nil {
		h.writeErr(w, err)
		return
	}
	if err := engine.ValidateIndexedIdentifier("namespace", ns); err != nil {
		h.writeErr(w, err)
		return
	}
	cur, err := h.Engine.DB.GetQueue(r.Context(), ns, name)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	for k, v := range patch {
		null := string(v) == "null"
		var perr error
		switch k {
		case "max_running":
			cur.MaxRunning = nil
			if !null {
				perr = json.Unmarshal(v, &cur.MaxRunning)
			}
		case "max_rate":
			cur.MaxRate = nil
			if !null {
				perr = json.Unmarshal(v, &cur.MaxRate)
			}
		case "burst":
			perr = json.Unmarshal(v, &cur.Burst)
		case "paused":
			perr = json.Unmarshal(v, &cur.Paused)
		default:
			perr = errors.New("unknown field " + k)
		}
		if perr != nil {
			h.writeErr(w, badRequest(k+": "+perr.Error()))
			return
		}
	}
	if (cur.MaxRunning != nil && *cur.MaxRunning < 0) || (cur.MaxRate != nil && *cur.MaxRate <= 0) {
		h.writeErr(w, badRequest("max_running must be >= 0 and max_rate > 0"))
		return
	}
	cur.Name = name
	h.reply(w, cur, h.Engine.DB.PutQueue(r.Context(), ns, *cur))
}

// ---- API keys ----

func (h *Handler) listKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := h.Engine.DB.ListAPIKeys(r.Context(), r.PathValue("ns"))
	h.reply(w, map[string]any{"keys": keys}, err)
}

func (h *Handler) createKey(w http.ResponseWriter, r *http.Request) {
	var req api.CreateAPIKeyRequest
	if !h.decodeStrict(w, r, &req) {
		return
	}
	if r.PathValue("ns") == "*" && req.Role != api.RoleAdmin {
		h.writeErr(w, badRequest("global keys must be admins"))
		return
	}
	if strings.HasSuffix(r.Pattern, "/expiring") && req.ExpiresAt == nil {
		h.writeErr(w, badRequest("expires_at required"))
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || (req.Role != api.RoleAdmin && req.Role != api.RoleClient && req.Role != api.RoleWorker && req.Role != api.RoleReader && req.Role != api.RoleViewer && !customName.MatchString(req.Role)) {
		h.writeErr(w, badRequest("name and a valid role are required"))
		return
	}
	ns := r.PathValue("ns")
	if err := h.Engine.EnsureNamespace(r.Context(), ns); err != nil {
		h.writeErr(w, err)
		return
	}
	key, prefix := auth.NewKey()
	id := uuid.New()
	err := h.Engine.DB.InsertAPIKey(r.Context(), id, ns, req.Name, req.Role, prefix, auth.Hash(key), req.ExpiresAt, auth.From(r.Context()).KeyID)
	if errors.Is(err, store.ErrRoleUnavailable) {
		err = badRequest(err.Error())
	}
	if errors.Is(err, store.ErrInvalidExpiry) {
		err = badRequest(err.Error())
	}
	w.Header().Set("Cache-Control", "no-store")
	h.reply(w, api.CreateAPIKeyResponse{ID: id.String(), Key: key}, err)
}

func (h *Handler) revokeKey(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		h.writeErr(w, badRequest("bad key id"))
		return
	}
	err = h.Engine.DB.RevokeAPIKey(r.Context(), r.PathValue("ns"), id, auth.From(r.Context()).KeyID)
	if errors.Is(err, store.ErrNotFound) {
		err = &engine.Error{Code: engine.CodeNotFound, Msg: "no active key with that id in this namespace"}
	}
	if err == nil {
		h.Auth.Forget() // this replica stops accepting it at once; other replicas recheck the primary
	}
	h.reply(w, struct{}{}, err)
}

func badRequest(msg string) error { return &engine.Error{Code: engine.CodeBadRequest, Msg: msg} }

// ---- schedule backfill ----

func (h *Handler) previewBackfill(w http.ResponseWriter, r *http.Request) {
	var req api.BackfillRequest
	if !h.decode(w, r, &req) {
		return
	}
	out, err := h.Engine.PreviewBackfill(r.Context(), r.PathValue("ns"), r.PathValue("id"), req)
	h.reply(w, out, err)
}

func (h *Handler) createBackfill(w http.ResponseWriter, r *http.Request) {
	var req api.BackfillRequest
	if !h.decode(w, r, &req) {
		return
	}
	by := ""
	if id := auth.From(r.Context()); id != nil {
		by = id.Name
	}
	out, err := h.Engine.CreateBackfill(r.Context(), r.PathValue("ns"), r.PathValue("id"), by, req)
	h.reply(w, out, err)
}

func (h *Handler) listBackfills(w http.ResponseWriter, r *http.Request) {
	out, err := h.Engine.ListBackfills(r.Context(), r.PathValue("ns"), r.PathValue("id"))
	h.reply(w, api.ListBackfillsResponse{Backfills: out}, err)
}

func (h *Handler) backfillID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("bid"))
	if err != nil {
		h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "bad backfill id"})
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) getBackfill(w http.ResponseWriter, r *http.Request) {
	id, ok := h.backfillID(w, r)
	if !ok {
		return
	}
	out, err := h.Engine.GetBackfill(r.Context(), r.PathValue("ns"), r.PathValue("id"), id)
	h.reply(w, out, err)
}

func (h *Handler) cancelBackfill(w http.ResponseWriter, r *http.Request) {
	id, ok := h.backfillID(w, r)
	if !ok {
		return
	}
	out, err := h.Engine.CancelBackfill(r.Context(), r.PathValue("ns"), r.PathValue("id"), id)
	h.reply(w, out, err)
}

func (h *Handler) prepareRotation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ExpiresAt time.Time `json:"expires_at"`
	}
	if !h.decodeStrict(w, r, &req) {
		return
	}
	oldID, err := uuid.Parse(r.PathValue("id"))
	if err != nil || req.ExpiresAt.IsZero() {
		h.writeErr(w, badRequest("key ID and expires_at required"))
		return
	}
	key, prefix := auth.NewKey()
	id := uuid.New()
	err = h.Engine.DB.PrepareRotation(r.Context(), r.PathValue("ns"), auth.From(r.Context()).KeyID, oldID, id, prefix, auth.Hash(key), req.ExpiresAt)
	switch {
	case errors.Is(err, store.ErrNotFound):
		err = &engine.Error{Code: engine.CodeNotFound, Msg: "no active key with that id in this namespace"}
	case errors.Is(err, store.ErrRoleUnavailable), errors.Is(err, store.ErrReplacementExists):
		err = &engine.Error{Code: engine.CodeConflict, Msg: err.Error()}
	case errors.Is(err, store.ErrInvalidExpiry):
		err = badRequest(err.Error())
	}
	w.Header().Set("Cache-Control", "no-store")
	h.reply(w, api.CreateAPIKeyResponse{ID: id.String(), Key: key}, err)
}
