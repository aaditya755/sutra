package api

import (
	"math"
	"net/http"

	"github.com/debrajrout/sutra/internal/auth"
	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/sdk/api"
)

// Namespace limits (docs/concepts/namespace-limits.md). Anyone who can read the
// namespace can see its limits and use; only a global admin key (namespace "*") can
// change them, because limits protect the other namespaces from this one.

func (h *Handler) getLimits(w http.ResponseWriter, r *http.Request) {
	st, err := h.Engine.NamespaceLimitsStatus(r.Context(), r.PathValue("ns"))
	h.reply(w, st, err)
}

func (h *Handler) putLimits(w http.ResponseWriter, r *http.Request) {
	if !auth.From(r.Context()).SuperAdmin() {
		h.writeErr(w, &engine.Error{Code: "PERMISSION_DENIED", Msg: "Changing namespace limits requires a global admin key."})
		return
	}
	var req api.NamespaceLimits
	if !h.decode(w, r, &req) {
		return
	}
	if msg := validateLimits(req); msg != "" {
		h.writeErr(w, badRequest(msg))
		return
	}
	ns := r.PathValue("ns")
	if err := engine.ValidateIndexedIdentifier("namespace", ns); err != nil {
		h.writeErr(w, err)
		return
	}
	if err := h.Engine.SetNamespaceLimits(r.Context(), ns, req); err != nil {
		h.writeErr(w, err)
		return
	}
	h.Log.Info("namespace limits changed", "ns", ns, "by", auth.From(r.Context()).Name, "limits", req)
	st, err := h.Engine.NamespaceLimitsStatus(r.Context(), ns)
	h.reply(w, st, err)
}

func validateLimits(l api.NamespaceLimits) string {
	if l.MaxStartRate != nil && (math.IsNaN(*l.MaxStartRate) || *l.MaxStartRate <= 0 || *l.MaxStartRate > 1e6) {
		return "max_start_rate must be more than 0 and at most 1,000,000 per second (null = no limit)"
	}
	if l.StartBurst != nil && (*l.StartBurst < 1 || *l.StartBurst > 1_000_000) {
		return "start_burst must be between 1 and 1,000,000 (null = one second of max_start_rate)"
	}
	if l.StartBurst != nil && l.MaxStartRate == nil {
		return "start_burst needs max_start_rate"
	}
	if l.MaxOpenRuns != nil && *l.MaxOpenRuns < 0 {
		return "max_open_runs must be 0 or more (null = no limit)"
	}
	if l.MaxStorageBytes != nil && *l.MaxStorageBytes < 0 {
		return "max_storage_bytes must be 0 or more (null = no limit)"
	}
	return ""
}

func (h *Handler) recountOpenRuns(w http.ResponseWriter, r *http.Request) {
	if !auth.From(r.Context()).SuperAdmin() {
		h.writeErr(w, &engine.Error{Code: "PERMISSION_DENIED", Msg: "Recounting open runs requires a global admin key."})
		return
	}
	before, after, err := h.Engine.DB.RecountOpenRuns(r.Context(), r.PathValue("ns"))
	if err == nil && before != after {
		h.Log.Warn("open-run counter was off; recounted", "ns", r.PathValue("ns"), "before", before, "after", after)
	}
	h.reply(w, api.RecountOpenRunsResponse{Before: before, After: after}, err)
}
