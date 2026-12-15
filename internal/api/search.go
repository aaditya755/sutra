package api

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/auth"
	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// searchBulkRoutes registers the bulk-operation routes. (Search itself is
// GET /workflows, served by searchWorkflows.)
func (h *Handler) searchBulkRoutes(r func(pattern, need string, fn http.HandlerFunc), p string) {
	r("POST "+p+"/bulk-operations/preview", api.RoleAdmin, h.previewBulk)
	r("POST "+p+"/bulk-operations", api.RoleAdmin, h.createBulk)
	r("GET "+p+"/bulk-operations", "read", h.listBulk)
	r("GET "+p+"/bulk-operations/{id}", "read", h.getBulk)
	r("GET "+p+"/bulk-operations/{id}/items", "read", h.listBulkItems)
	r("POST "+p+"/bulk-operations/{id}/cancel", api.RoleAdmin, h.cancelBulk)
}

// searchQuery is a parsed GET /workflows request.
type searchQuery struct {
	Filter api.RunFilter
	Order  string
	Limit  int
	Cursor *store.Cursor
	Count  bool
}

// parseSearch reads the search parameters of GET /workflows. Unknown parameters are ignored.
func parseSearch(q url.Values) (*searchQuery, error) {
	s := &searchQuery{Order: api.OrderCreatedDesc, Limit: 100}
	list := func(name string, upper bool) []string {
		var out []string
		for _, v := range q[name] {
			for _, part := range strings.Split(v, ",") {
				if part = strings.TrimSpace(part); part != "" {
					if upper {
						part = strings.ToUpper(part)
					}
					out = append(out, part)
				}
			}
		}
		return out
	}
	f := &s.Filter
	f.Statuses = list("status", true)
	f.Types = list("type", false)
	f.Queue, f.IDPrefix, f.RunID = q.Get("queue"), q.Get("id_prefix"), q.Get("run_id")
	f.ScheduleID, f.ParentRunID, f.ConcurrencyKey = q.Get("schedule_id"), q.Get("parent_run_id"), q.Get("concurrency_key")
	// Tag filters: ?tag.org=acme&tag.sutra.backfill=<id> (string values; the key is everything after "tag.").
	for k, v := range q {
		if key, ok := strings.CutPrefix(k, "tag."); ok && key != "" && len(v) > 0 {
			if f.Tags == nil {
				f.Tags = map[string]string{}
			}
			f.Tags[key] = v[0]
		}
	}
	for name, dst := range map[string]**time.Time{"created_after": &f.CreatedAfter, "created_before": &f.CreatedBefore,
		"closed_after": &f.ClosedAfter, "closed_before": &f.ClosedBefore} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				return nil, badRequest(name + " must be an RFC3339 time, e.g. 2026-11-27T10:00:00Z")
			}
			*dst = &t
		}
	}
	if v := q.Get("has_task_error"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, badRequest("has_task_error must be true or false")
		}
		f.HasTaskError = &b
	}
	if err := engine.ValidateFilter(f); err != nil {
		return nil, err
	}
	if v := q.Get("order"); v != "" {
		switch v {
		case api.OrderCreatedDesc, api.OrderCreatedAsc, api.OrderClosedDesc:
			s.Order = v
		default:
			return nil, badRequest("order must be created_desc, created_asc or closed_desc")
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			return nil, badRequest("limit must be 1 to 1000")
		}
		s.Limit = n
	}
	c, err := store.DecodeCursor(q.Get("cursor"), s.Order)
	if err != nil {
		return nil, badRequest("bad cursor (it must come from the same order)")
	}
	s.Cursor = c
	if v := q.Get("count"); v != "" {
		if s.Count, err = strconv.ParseBool(v); err != nil {
			return nil, badRequest("count must be true or false")
		}
	}
	return s, nil
}

// searchWorkflows serves GET /workflows: filters, keyset paging and an optional count.
func (h *Handler) searchWorkflows(w http.ResponseWriter, r *http.Request) {
	s, err := parseSearch(r.URL.Query())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	ns := r.PathValue("ns")
	rows, next, err := h.Engine.DB.SearchRuns(r.Context(), ns, &s.Filter, s.Order, s.Cursor, s.Limit)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	out := api.SearchRunsResponse{Runs: make([]api.Run, 0, len(rows))}
	for i := range rows {
		run := rows[i].API()
		run.Input, run.Result = nil, nil // keep lists small; use GET /workflows/{wid} for details
		if run.State, err = h.Engine.ListState(r.Context(), run.State); err != nil {
			h.writeErr(w, err)
			return
		}
		out.Runs = append(out.Runs, run)
	}
	if next != nil {
		out.Next = store.EncodeCursor(*next)
	}
	if s.Count {
		n, capped, err := h.Engine.DB.CountRuns(r.Context(), ns, &s.Filter, s.Order, api.SearchCountCap)
		if err != nil {
			h.writeErr(w, err)
			return
		}
		out.Count, out.CountCapped = &n, capped
	}
	h.reply(w, out, nil)
}

// ---- bulk operations ----

func operator(r *http.Request) string {
	if id := auth.From(r.Context()); id != nil {
		return id.Name
	}
	return ""
}

func (h *Handler) previewBulk(w http.ResponseWriter, r *http.Request) {
	var req api.BulkPreviewRequest
	if !h.decode(w, r, &req) {
		return
	}
	out, err := h.Engine.PreviewBulk(r.Context(), r.PathValue("ns"), req)
	h.reply(w, out, err)
}

func (h *Handler) createBulk(w http.ResponseWriter, r *http.Request) {
	var req api.CreateBulkOperationRequest
	if !h.decode(w, r, &req) {
		return
	}
	op, created, err := h.Engine.CreateBulk(r.Context(), r.PathValue("ns"), operator(r), req)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	view, err := h.Engine.BulkView(r.Context(), op)
	h.reply(w, api.CreateBulkOperationResponse{Operation: view, Created: created}, err)
}

func (h *Handler) bulkID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		h.writeErr(w, &engine.Error{Code: engine.CodeNotFound, Msg: "bulk operation not found"})
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) getBulk(w http.ResponseWriter, r *http.Request) {
	id, ok := h.bulkID(w, r)
	if !ok {
		return
	}
	op, err := h.Engine.DB.GetBulkOp(r.Context(), r.PathValue("ns"), id)
	if errors.Is(err, store.ErrNotFound) {
		err = &engine.Error{Code: engine.CodeNotFound, Msg: "bulk operation not found"}
	}
	if err != nil {
		h.writeErr(w, err)
		return
	}
	view, err := h.Engine.BulkView(r.Context(), op)
	h.reply(w, view, err)
}

func (h *Handler) cancelBulk(w http.ResponseWriter, r *http.Request) {
	id, ok := h.bulkID(w, r)
	if !ok {
		return
	}
	op, err := h.Engine.CancelBulk(r.Context(), r.PathValue("ns"), id, operator(r))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	view, err := h.Engine.BulkView(r.Context(), op)
	h.reply(w, view, err)
}

func pageLimit(q url.Values, def int) (int, error) {
	v := q.Get("limit")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 1000 {
		return 0, badRequest("limit must be 1 to 1000")
	}
	return n, nil
}

func (h *Handler) listBulk(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, err := pageLimit(q, 50)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	after, err := store.DecodeCursor(q.Get("cursor"), "ops")
	if err != nil {
		h.writeErr(w, badRequest("bad cursor"))
		return
	}
	ops, next, err := h.Engine.DB.ListBulkOps(r.Context(), r.PathValue("ns"), after, limit)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	out := api.BulkOperationsResponse{Operations: make([]api.BulkOperation, 0, len(ops))}
	for i := range ops {
		view, err := h.Engine.BulkView(r.Context(), &ops[i])
		if err != nil {
			h.writeErr(w, err)
			return
		}
		out.Operations = append(out.Operations, view)
	}
	if next != nil {
		out.Next = store.EncodeCursor(*next)
	}
	h.reply(w, out, nil)
}

func (h *Handler) listBulkItems(w http.ResponseWriter, r *http.Request) {
	id, ok := h.bulkID(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, err := pageLimit(q, 100)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	status := strings.ToUpper(q.Get("status"))
	switch status {
	case "", api.BulkItemPending, api.BulkItemSucceeded, api.BulkItemSkipped, api.BulkItemFailed:
	default:
		h.writeErr(w, badRequest("status must be PENDING, SUCCEEDED, SKIPPED or FAILED"))
		return
	}
	after := 0
	if v := q.Get("cursor"); v != "" {
		if after, err = strconv.Atoi(v); err != nil || after < 0 {
			h.writeErr(w, badRequest("bad cursor"))
			return
		}
	}
	if _, err := h.Engine.DB.GetBulkOp(r.Context(), r.PathValue("ns"), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			err = &engine.Error{Code: engine.CodeNotFound, Msg: "bulk operation not found"}
		}
		h.writeErr(w, err)
		return
	}
	items, next, err := h.Engine.DB.ListBulkItems(r.Context(), id, status, after, limit)
	out := api.BulkItemsResponse{Items: items}
	if next > 0 {
		out.Next = strconv.Itoa(next)
	}
	h.reply(w, out, err)
}
