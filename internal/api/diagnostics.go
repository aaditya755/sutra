package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// GET /workflows/{wid}/events?run_id=&cursor=&limit=&order=asc|desc&type=A,B
func (h *Handler) listEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	run, err := h.Engine.GetRun(r.Context(), r.PathValue("ns"), r.PathValue("wid"), q.Get("run_id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	f := store.EventFilter{Desc: q.Get("order") == "desc"}
	if v := q.Get("limit"); v != "" {
		if f.Limit, err = strconv.Atoi(v); err != nil || f.Limit < 1 || f.Limit > 1000 {
			h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "limit must be 1..1000"})
			return
		}
	}
	if v := q.Get("cursor"); v != "" {
		if f.Cursor, err = strconv.ParseInt(v, 10, 64); err != nil || f.Cursor < 0 {
			h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "bad cursor"})
			return
		}
	}
	if v := q.Get("type"); v != "" {
		f.Types = strings.Split(v, ",")
	}
	if v := q.Get("seq"); v != "" {
		seq, err := strconv.Atoi(v)
		if err != nil || seq < 1 {
			h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "bad seq"})
			return
		}
		f.Seq = &seq
	}
	events, total, err := h.Engine.DB.Events(r.Context(), run.RunID, f)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	out := api.EventsResponse{Events: events, Total: total, AttemptEventCap: h.Engine.DB.History.MaxAttemptEvents}
	limit := f.Limit
	if limit == 0 {
		limit = 100
	}
	if len(events) == limit {
		out.Next = strconv.FormatInt(events[len(events)-1].ID, 10)
	}
	h.reply(w, out, nil)
}

// GET /workflows/{wid}/pending-activities?run_id=
func (h *Handler) runPendingActivities(w http.ResponseWriter, r *http.Request) {
	run, err := h.Engine.GetRun(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.URL.Query().Get("run_id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	out := api.PendingActivitiesResponse{PendingActivities: []api.PendingActivity{}}
	if run.Open() {
		out.PendingActivities, err = h.Engine.DB.PendingActivitiesOf(r.Context(), run.RunID)
	}
	h.reply(w, out, err)
}

// GET /workflows/{wid}/summary?run_id=
func (h *Handler) runSummary(w http.ResponseWriter, r *http.Request) {
	run, err := h.Engine.GetRun(r.Context(), r.PathValue("ns"), r.PathValue("wid"), r.URL.Query().Get("run_id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	out, err := h.Engine.RunSummary(r.Context(), run)
	h.reply(w, out, err)
}

// GET /pending-activities?state=&queue=&name=&min_attempt=&limit=
func (h *Handler) namespacePendingActivities(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.PendingFilter{State: q.Get("state"), Queue: q.Get("queue"), Name: q.Get("name")}
	switch f.State {
	case "", api.PendingScheduled, api.PendingStarted, api.PendingRetryWait, api.PendingCancelRequested:
	default:
		h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "state must be SCHEDULED, STARTED, RETRY_WAIT or CANCEL_REQUESTED"})
		return
	}
	var err error
	if v := q.Get("min_attempt"); v != "" {
		if f.MinAttempt, err = strconv.Atoi(v); err != nil {
			h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "bad min_attempt"})
			return
		}
	}
	if v := q.Get("limit"); v != "" {
		if f.Limit, err = strconv.Atoi(v); err != nil || f.Limit < 1 || f.Limit > 500 {
			h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "limit must be 1..500"})
			return
		}
	}
	list, err := h.Engine.DB.NamespacePendingActivities(r.Context(), r.PathValue("ns"), f)
	h.reply(w, api.PendingActivitiesResponse{PendingActivities: list}, err)
}

// GET /usage?from=YYYY-MM-DD&to=YYYY-MM-DD (UTC, inclusive; default: this month so far, max 366 days)
func (h *Handler) usage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	from := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	to := today
	var err error
	if v := q.Get("from"); v != "" {
		if from, err = time.Parse(time.DateOnly, v); err != nil {
			h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "from must be YYYY-MM-DD"})
			return
		}
	}
	if v := q.Get("to"); v != "" {
		if to, err = time.Parse(time.DateOnly, v); err != nil {
			h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "to must be YYYY-MM-DD"})
			return
		}
	}
	if to.Before(from) || to.Sub(from) > 366*24*time.Hour {
		h.writeErr(w, &engine.Error{Code: engine.CodeBadRequest, Msg: "to must be on or after from, at most 366 days apart"})
		return
	}
	ns := r.PathValue("ns")
	days, storage, err := h.Engine.DB.ReadUsage(r.Context(), ns, from, to)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	span := int(to.Sub(from).Hours()/24) + 1
	prevTo := from.AddDate(0, 0, -1)
	prevFrom := prevTo.AddDate(0, 0, -(span - 1))
	prevDays, _, err := h.Engine.DB.ReadUsage(r.Context(), ns, prevFrom, prevTo)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	out := api.UsageResponse{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), Days: days, Totals: map[string]int64{},
		PreviousFrom: prevFrom.Format(time.DateOnly), PreviousTo: prevTo.Format(time.DateOnly), Storage: storage,
		FlushIntervalMS: h.Engine.UsageFlushInterval.Milliseconds()}
	for _, d := range days {
		for k, v := range d.Metrics {
			out.Totals[k] += v
		}
		out.Actions += d.Actions
	}
	out.PreviousTotals = map[string]int64{}
	for _, d := range prevDays {
		out.PreviousActions += d.Actions
		for k, v := range d.Metrics {
			out.PreviousTotals[k] += v
		}
	}
	h.reply(w, out, nil)
}
