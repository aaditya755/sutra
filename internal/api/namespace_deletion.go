package api

import (
	"errors"
	"net/http"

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
	if !h.decode(w, r, &req) {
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
	done, err := db.BeginNamespaceDeletion(ctx, ns)
	switch {
	case errors.Is(err, store.ErrNotFound):
		err = &engine.Error{Code: engine.CodeNotFound, Msg: "Namespace not found."}
	case errors.Is(err, store.ErrNamespaceBusy):
		err = &engine.Error{Code: engine.CodeConflict, Msg: err.Error()}
	}
	if err != nil || done {
		h.reply(w, struct{}{}, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
