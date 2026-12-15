package engine

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// ---- when a schedule fires ----

// compiledSpec answers "when is the next fire after t?" for a ScheduleSpec.
type compiledSpec struct {
	cron     cron.Schedule
	interval time.Duration
	anchor   time.Time
	loc      *time.Location
	jitter   time.Duration
	start    *time.Time
	end      *time.Time
}

const maxScheduleInputBytes = 64 << 10

func compileSpec(s api.ScheduleSpec, created time.Time) (*compiledSpec, error) {
	c := &compiledSpec{loc: time.UTC, jitter: s.Jitter.D(), start: s.StartAt, end: s.EndAt}
	if s.Timezone != "" {
		loc, err := time.LoadLocation(s.Timezone)
		if err != nil {
			return nil, fmt.Errorf("unknown timezone %q", s.Timezone)
		}
		c.loc = loc
	}
	switch {
	case s.Cron != "" && s.Interval.D() > 0:
		return nil, errors.New("set either cron or interval, not both")
	case s.Cron != "":
		sched, err := cron.ParseStandard(s.Cron)
		if err != nil {
			return nil, fmt.Errorf("bad cron %q: %v", s.Cron, err)
		}
		c.cron = sched
	case s.Interval.D() >= time.Second:
		c.interval = s.Interval.D()
		c.anchor = created.Truncate(time.Second)
		if s.StartAt != nil {
			c.anchor = s.StartAt.Truncate(time.Second)
		}
	default:
		return nil, errors.New("set cron (e.g. \"*/5 * * * *\") or an interval of at least 1s")
	}
	if c.jitter < 0 {
		return nil, errors.New("jitter must not be negative")
	}
	return c, nil
}

// next returns the first nominal fire time strictly after t, or false if there is none (past end_at).
func (c *compiledSpec) next(t time.Time) (time.Time, bool) {
	if c.start != nil && t.Before(*c.start) {
		t = c.start.Add(-time.Nanosecond)
	}
	var n time.Time
	if c.cron != nil {
		n = c.cron.Next(t.In(c.loc)).UTC()
	} else {
		if t.Before(c.anchor) {
			n = c.anchor
		} else {
			k := t.Sub(c.anchor)/c.interval + 1
			n = c.anchor.Add(k * c.interval)
		}
	}
	if n.IsZero() || (c.end != nil && n.After(*c.end)) {
		return time.Time{}, false
	}
	return n, true
}

// jitterFor gives each fire a stable random delay (the same on every replica).
func (c *compiledSpec) jitterFor(id string, nominal time.Time) time.Duration {
	if c.jitter <= 0 {
		return 0
	}
	limit := c.jitter
	if next, ok := c.next(nominal); ok {
		limit = min(limit, next.Sub(nominal))
	}
	h := fnv.New64a()
	fmt.Fprintf(h, "%s|%d", id, nominal.UnixNano())
	return time.Duration(h.Sum64() % uint64(limit))
}

// setNext fills NextNominalAt/NextFireAt with the first fire after t.
func (c *compiledSpec) setNext(s *store.ScheduleRow, t time.Time) {
	if n, ok := c.next(t); ok {
		f := n.Add(c.jitterFor(s.ID, n))
		s.NextNominalAt, s.NextFireAt = &n, &f
	} else {
		s.NextNominalAt, s.NextFireAt = nil, nil
	}
}

// Upcoming returns the next n fire times (for display).
func upcoming(c *compiledSpec, from time.Time, n int) []time.Time {
	out := []time.Time{}
	t := from
	for range n {
		next, ok := c.next(t)
		if !ok {
			break
		}
		out = append(out, next)
		t = next
	}
	return out
}

// ---- API operations ----

func validateSchedule(s *api.Schedule) error {
	if s.ID == "" || len(s.ID) > 200 {
		return errf(CodeBadRequest, "schedule id is required (max 200 bytes)")
	}
	if err := ValidateIndexedIdentifier("schedule_id", s.ID); err != nil {
		return err
	}
	if s.Action.WorkflowType == "" || s.Action.Queue == "" {
		return errf(CodeBadRequest, "action.workflow_type and action.queue are required")
	}
	if err := validateWorkflowIdentifiers("", s.Action.WorkflowType, s.Action.Queue, "", s.Action.ConcurrencyKey); err != nil {
		return err
	}
	if len(s.Action.Input) > maxScheduleInputBytes {
		return errf(CodeBadRequest, "action.input is larger than 64 KB; pass an ID and load the data in the workflow")
	}
	switch s.Overlap {
	case "":
		s.Overlap = api.OverlapSkip
	case api.OverlapSkip, api.OverlapBufferOne, api.OverlapAllowAll, api.OverlapCancelOther, api.OverlapTerminateOther:
	default:
		return errf(CodeBadRequest, "unknown overlap %q", s.Overlap)
	}
	if s.CatchupWindow.D() <= 0 {
		s.CatchupWindow = api.Duration(time.Hour)
	}
	return nil
}

// PutSchedule creates (create=true) or replaces a schedule. The next fire is computed from now.
func (e *Engine) PutSchedule(ctx context.Context, ns string, in api.Schedule, create bool) (*api.Schedule, error) {
	if err := validateSchedule(&in); err != nil {
		return nil, err
	}
	if err := e.EnsureNamespace(ctx, ns); err != nil {
		return nil, err
	}
	var out api.Schedule
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		now, err := tx.Now(ctx)
		if err != nil {
			return err
		}
		existing, err := tx.LockSchedule(ctx, ns, in.ID)
		switch {
		case err == nil && create:
			return errf(CodeAlreadyStarted, "schedule %q already exists", in.ID)
		case errors.Is(err, store.ErrNotFound) && !create:
			return errf(CodeNotFound, "schedule %q not found", in.ID)
		case err != nil && !errors.Is(err, store.ErrNotFound):
			return err
		}
		created := now
		if existing != nil {
			created = existing.CreatedAt
		}
		c, err := compileSpec(in.Spec, created)
		if err != nil {
			return errf(CodeBadRequest, "%v", err)
		}
		row := &store.ScheduleRow{NS: ns, ID: in.ID, Spec: in.Spec, Overlap: in.Overlap, CatchupMS: in.CatchupWindow.D().Milliseconds(),
			Paused: in.Paused, Note: in.Note, Action: in.Action}
		c.setNext(row, now)
		if err := tx.UpsertSchedule(ctx, row); err != nil {
			return err
		}
		saved, err := tx.LockSchedule(ctx, ns, in.ID)
		if err != nil {
			return err
		}
		out = saved.API()
		return nil
	})
	return &out, err
}

func (e *Engine) GetSchedule(ctx context.Context, ns, id string) (*api.ScheduleDetail, error) {
	s, err := e.DB.GetSchedule(ctx, ns, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errf(CodeNotFound, "schedule %q not found", id)
	} else if err != nil {
		return nil, err
	}
	out := &api.ScheduleDetail{Schedule: s.API(), UpcomingFires: []time.Time{}, RecentRuns: []api.Run{}}
	if c, err := compileSpec(s.Spec, s.CreatedAt); err == nil && !s.Paused {
		from := time.Now().UTC()
		if s.NextNominalAt != nil {
			out.UpcomingFires = append(out.UpcomingFires, *s.NextNominalAt)
			from = *s.NextNominalAt
		}
		out.UpcomingFires = append(out.UpcomingFires, upcoming(c, from, 4)...)
	}
	runs, err := e.DB.ScheduleRuns(ctx, ns, id, 10)
	if err != nil {
		return out, err
	}
	for i := range runs {
		r := runs[i].API()
		r.Input, r.Result = nil, nil
		// State as in search lists: decoded if inline, left out if it is in GCS
		// (it used to be returned in stored form, a GCS reference included).
		if r.State, err = e.ListState(ctx, r.State); err != nil {
			return out, err
		}
		out.RecentRuns = append(out.RecentRuns, r)
	}
	return out, nil
}

// PauseSchedule pauses or resumes. Resuming does not catch up on fires missed while paused.
func (e *Engine) PauseSchedule(ctx context.Context, ns, id string, req api.PauseScheduleRequest) error {
	return e.DB.InTx(ctx, func(tx *store.Tx) error {
		s, err := tx.LockSchedule(ctx, ns, id)
		if errors.Is(err, store.ErrNotFound) {
			return errf(CodeNotFound, "schedule %q not found", id)
		} else if err != nil {
			return err
		}
		now, err := tx.Now(ctx)
		if err != nil {
			return err
		}
		if !req.Paused {
			c, err := compileSpec(s.Spec, s.CreatedAt)
			if err != nil {
				return errf(CodeBadRequest, "%v", err)
			}
			c.setNext(s, now)
		}
		return tx.SetSchedulePaused(ctx, ns, id, req.Paused, req.Note, s.NextNominalAt, s.NextFireAt)
	})
}

func (e *Engine) DeleteSchedule(ctx context.Context, ns, id string) error {
	err := e.DB.DeleteSchedule(ctx, ns, id)
	if errors.Is(err, store.ErrNotFound) {
		return errf(CodeNotFound, "schedule %q not found", id)
	}
	return err
}

// TriggerSchedule starts the schedule's workflow now, ignoring its overlap policy.
func (e *Engine) TriggerSchedule(ctx context.Context, ns, id string) (string, string, error) {
	var wid, runID string
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		s, err := tx.LockSchedule(ctx, ns, id)
		if errors.Is(err, store.ErrNotFound) {
			return errf(CodeNotFound, "schedule %q not found", id)
		} else if err != nil {
			return err
		}
		wid = s.ID + "-manual-" + uuid.NewString()[:8]
		now, err := tx.Now(ctx)
		if err != nil {
			return err
		}
		r, err := e.startFromSchedule(ctx, tx, s, wid, wid, now, nil)
		if err != nil {
			return err
		}
		runID = r.String()
		s.FiresTotal++
		s.LastFireAt, s.LastWID = &now, &wid
		return tx.SaveScheduleProgress(ctx, s)
	})
	return wid, runID, err
}

// ---- the scheduler loop's work ----

// FireDueSchedules fires every schedule that is due. Safe on every replica at once
// (schedules are locked with SKIP LOCKED), and each fire starts at most one run
// (the workflow ID is "<schedule id>-<fire time>").
func (e *Engine) FireDueSchedules(ctx context.Context, limit int) (int, error) {
	fired := 0
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		fired = 0
		due, err := tx.DueSchedules(ctx, limit)
		if err != nil || len(due) == 0 {
			return err
		}
		now, err := tx.Now(ctx)
		if err != nil {
			return err
		}
		for i := range due {
			n, err := e.fireSchedule(ctx, tx, &due[i], now)
			if err != nil {
				return err
			}
			fired += n
		}
		return nil
	})
	if err == nil {
		metrics.ScheduleFires.Add(float64(fired))
	}
	return fired, err
}

func (e *Engine) fireSchedule(ctx context.Context, tx *store.Tx, s *store.ScheduleRow, now time.Time) (int, error) {
	c, err := compileSpec(s.Spec, s.CreatedAt)
	if err != nil {
		e.Log.Warn("schedule has a bad spec; pausing it", "ns", s.NS, "id", s.ID, "error", err)
		return 0, tx.SetSchedulePaused(ctx, s.NS, s.ID, true, "paused by Sutra: "+err.Error(), nil, nil)
	}
	started := 0
	open, err := tx.OpenScheduleRuns(ctx, s.NS, s.ID)
	if err != nil {
		return 0, err
	}
	// A buffered fire starts as soon as the previous run is done.
	if s.Buffered > 0 && len(open) == 0 {
		if _, err := e.startScheduled(ctx, tx, s, now, now); err != nil {
			return 0, err
		}
		s.Buffered, started = 0, started+1
		open, err = tx.OpenScheduleRuns(ctx, s.NS, s.ID)
		if err != nil {
			return 0, err
		}
	}
	catchup := time.Duration(s.CatchupMS) * time.Millisecond
	for guard := 0; s.NextFireAt != nil && !s.NextFireAt.After(now) && guard < 100; guard++ {
		nominal := *s.NextNominalAt
		if now.Sub(nominal) > catchup {
			// Missed while Sutra was down for longer than the catch-up window: skip ahead.
			s.SkippedTotal++
			c.setNext(s, now.Add(-catchup))
			continue
		}
		n, err := e.applyOverlap(ctx, tx, s, open, nominal, now)
		if err != nil {
			return started, err
		}
		started += n
		open, err = tx.OpenScheduleRuns(ctx, s.NS, s.ID)
		if err != nil {
			return started, err
		}
		c.setNext(s, nominal)
	}
	return started, tx.SaveScheduleProgress(ctx, s)
}

func (e *Engine) applyOverlap(ctx context.Context, tx *store.Tx, s *store.ScheduleRow, open []store.RunRow, nominal, now time.Time) (int, error) {
	if len(open) > 0 {
		switch s.Overlap {
		case api.OverlapSkip, "":
			s.SkippedTotal++
			return 0, nil
		case api.OverlapBufferOne:
			s.Buffered = 1
			return 0, nil
		case api.OverlapCancelOther:
			for i := range open {
				if err := e.requestCancel(ctx, tx, &open[i], "schedule "+s.ID+" fired again (CANCEL_OTHER)"); err != nil {
					return 0, err
				}
			}
		case api.OverlapTerminateOther:
			for i := range open {
				if err := e.closeRun(ctx, tx, &open[i], api.StatusTerminated, nil,
					&api.Error{Type: "Terminated", Message: "schedule " + s.ID + " fired again (TERMINATE_OTHER)"}, closeOpts{}); err != nil {
					return 0, err
				}
			}
		}
	}
	ok, err := e.startScheduled(ctx, tx, s, nominal, now)
	if err != nil || !ok {
		return 0, err
	}
	return 1, nil
}

// startScheduled starts the run for one fire. Returns false if that fire already started a run.
func (e *Engine) startScheduled(ctx context.Context, tx *store.Tx, s *store.ScheduleRow, nominal, now time.Time) (bool, error) {
	wid := scheduleWorkflowID(s.ID, nominal)
	if _, err := tx.FindRunByRequestID(ctx, s.NS, wid, wid); err == nil {
		return false, nil // this fire already ran (e.g. retried after a crash)
	} else if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if _, err := tx.LockOpenRun(ctx, s.NS, wid); err == nil {
		s.SkippedTotal++
		return false, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if _, err := e.startFromSchedule(ctx, tx, s, wid, wid, nominal, nil); err != nil {
		return false, err
	}
	s.FiresTotal++
	s.LastFireAt, s.LastWID = &now, &wid
	return true, nil
}

// startFromSchedule starts one run of the schedule's action for the fire time "nominal".
// reqID makes the start idempotent (the workflow ID for normal fires).
func (e *Engine) startFromSchedule(ctx context.Context, tx *store.Tx, s *store.ScheduleRow, wid, reqID string, nominal time.Time, backfill *uuid.UUID) (uuid.UUID, error) {
	a := s.Action
	run := &store.RunRow{RunID: store.NewID(), NS: s.NS, WorkflowID: wid, WorkflowType: a.WorkflowType, Queue: a.Queue,
		Input: a.Input, Tags: a.Tags, Priority: a.Priority, RequestID: &reqID, ScheduleID: &s.ID,
		ScheduledFor: &nominal, BackfillID: backfill}
	if a.ConcurrencyKey != "" {
		run.ConcurrencyKey = &a.ConcurrencyKey
	}
	if backfill != nil {
		tags := make(map[string]any, len(a.Tags)+1)
		for k, v := range a.Tags {
			tags[k] = v
		}
		tags["sutra.backfill"] = backfill.String() // lets search and bulk actions find these runs
		run.Tags = tags
	}
	if err := setTimeouts(ctx, tx, run, a.ExecutionTimeout, a.RunTimeout, nil); err != nil {
		return uuid.Nil, err
	}
	return run.RunID, e.createRun(ctx, tx, run, len(a.Input))
}

// scheduleWorkflowID is the workflow ID of the run for one fire time.
func scheduleWorkflowID(scheduleID string, nominal time.Time) string {
	return scheduleID + "-" + nominal.UTC().Format("2006-01-02T15:04:05Z")
}
