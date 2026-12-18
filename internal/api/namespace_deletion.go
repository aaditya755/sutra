package api

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/auth"
	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/store"
)

func (h *Handler) deleteNamespace(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !auth.From(ctx).SuperAdmin() {
		h.writeErr(w, &engine.Error{Code: "PERMISSION_DENIED", Msg: "Deleting a namespace requires a global admin key."})
		return
	}
	ns := r.PathValue("ns")
	if ns == "default" || ns == "*" {
		h.writeErr(w, badRequest("This namespace is reserved."))
		return
	}
	var req struct {
		Confirm string `json:"confirm"`
	}
	if !h.decodeStrict(w, r, &req) {
		return
	}
	if req.Confirm != ns {
		h.writeErr(w, badRequest("Confirmation must match the namespace name."))
		return
	}
	db := h.Engine.DB
	release, err := db.LockNamespace(ctx, ns, true)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	defer release()
	done, err := db.BeginNamespaceDeletion(ctx, ns, auth.From(ctx).KeyID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		err = &engine.Error{Code: engine.CodeNotFound, Msg: "Namespace not found."}
	case errors.Is(err, store.ErrNamespaceBusy), errors.Is(err, store.ErrProtected):
		err = &engine.Error{Code: engine.CodeConflict, Msg: err.Error()}
	}
	if err != nil || done {
		h.reply(w, struct{}{}, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h *Handler) deletionPolicy(w http.ResponseWriter, r *http.Request) {
	id := auth.From(r.Context())
	if !id.SuperAdmin() {
		h.writeErr(w, &engine.Error{Code: "PERMISSION_DENIED", Msg: "Global admin required."})
		return
	}
	var req struct {
		Confirm   string `json:"confirm"`
		Protected *bool  `json:"protected"`
		Days      *int   `json:"recovery_days"`
	}
	if !h.decodeStrict(w, r, &req) {
		return
	}
	ns := r.PathValue("ns")
	if ns == "" || ns != req.Confirm || req.Protected == nil || req.Days == nil || *req.Days < 0 || *req.Days > 90 {
		h.writeErr(w, badRequest("confirm the namespace and provide protected and recovery_days (0 to 90)"))
		return
	}
	h.policyReply(w, h.Engine.DB.SetDeletionPolicy(r.Context(), ns, id.KeyID, *req.Protected, *req.Days))
}

func (h *Handler) cancelDeletion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := auth.From(ctx)
	if !id.SuperAdmin() {
		h.writeErr(w, &engine.Error{Code: "PERMISSION_DENIED", Msg: "Global admin required."})
		return
	}
	var req struct {
		Confirm string    `json:"confirm"`
		Request uuid.UUID `json:"deletion_id"`
	}
	if !h.decodeStrict(w, r, &req) {
		return
	}
	ns := r.PathValue("ns")
	if ns != req.Confirm || req.Request == uuid.Nil {
		h.writeErr(w, badRequest("confirm the namespace and provide deletion_id"))
		return
	}
	release, err := h.Engine.DB.LockNamespace(ctx, ns, true)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	defer release()
	h.policyReply(w, h.Engine.DB.CancelDeletion(ctx, ns, id.KeyID, req.Request))
}

func (h *Handler) policyReply(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrPolicyConflict) {
		err = &engine.Error{Code: engine.CodeConflict, Msg: err.Error()}
	}
	h.reply(w, struct{}{}, err)
}
