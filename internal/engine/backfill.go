package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// Schedule backfill (see docs/concepts/schedules.md, "Backfill"):
// start a schedule's workflow for its fire times in a past range, as if the
// schedule had fired then. Each run gets the same workflow ID a normal fire would
// get ("<schedule>-<fire time>") and knows its fire time (run.scheduled_for), so a
// daily report for Monday processes Monday. Runs start in time order, at most
// max_concurrent open at once. By default fire times that already have a run
// (open, closed or archived) are skipped, so a backfill never repeats a day that ran.
// Backfill runs never cancel or terminate other runs (the overlap policy is not used).

const backfillTickFires = 100 // fire times handled per backfill per scheduler tick

// backfillTimes lists the schedule's fire times in [from, to], up to limit+1 of them.
// The schedule's own start_at/end_at do not apply: the range is the bound.
func backfillTimes(spec api.ScheduleSpec, created, from, to time.Time, limit int) ([]time.Time, error) {
	spec.StartAt, spec.EndAt = nil, nil
	c, err := compileSpec(spec, created)
	if err != nil {
		return nil, err
	}
	var out []time.Time
	t := from.Add(-time.Nanosecond)
	for len(out) <= limit {
		n, ok := c.next(t)
		if !ok || n.After(to) {
			break
		}
		out = append(out, n)
		t = n
	}
	return out, nil
}

func validateBackfill(req *api.BackfillRequest, now time.Time) error {
	switch {
	case req.StartAt.IsZero() || req.EndAt.IsZero():
		return errf(CodeBadRequest, "start_at and end_at are required")
	case req.EndAt.Before(req.StartAt):
		return errf(CodeBadRequest, "end_at must be on or after start_at")
	case req.EndAt.After(now):
		return errf(CodeBadRequest, "end_at must not be in the future (the schedule itself handles future fire times)")
	}
	if req.MaxConcurrent == 0 {
		req.MaxConcurrent = 1
	}
	if req.MaxConcurrent < 1 || req.MaxConcurrent > 100 {
		return errf(CodeBadRequest, "max_concurrent must be 1..100")
	}
	if req.SkipExisting == nil {
		t := true
		req.SkipExisting = &t
	}
	return nil
}

// previewBackfill works out what a backfill would do, inside tx.
func (e *Engine) previewBackfill(ctx context.Context, tx *store.Tx, s *store.ScheduleRow, req *api.BackfillRequest) (*api.BackfillPreview, error) {
	now, err := tx.Now(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateBackfill(req, now); err != nil {
		return nil, err
	}
	times, err := backfillTimes(s.Spec, s.CreatedAt, req.StartAt, req.EndAt, api.MaxBackfillFires)
	if err != nil {
		return nil, errf(CodeBadRequest, "schedule spec: %v", err)
	}
	if len(times) > api.MaxBackfillFires {
		return nil, errf(CodeBadRequest, "the range has more than %d fire times; split it into smaller backfills", api.MaxBackfillFires)
	}
	wids := make([]string, len(times))
	for i, t := range times {
		wids[i] = scheduleWorkflowID(s.ID, t)
	}
	existing, err := tx.ExistingRuns(ctx, s.NS, wids)
	if err != nil {
		return nil, err
	}
	out := &api.BackfillPreview{Fires: make([]api.BackfillFire, 0, len(times)), Total: len(times)}
	if other, err := tx.OverlappingBackfill(ctx, s.NS, s.ID, req.StartAt, req.EndAt); err != nil {
		return nil, err
	} else if other != nil {
		out.OverlappingBackfill = other.String()
	}
	for i, t := range times {
		f := api.BackfillFire{ScheduledFor: t, WorkflowID: wids[i], Action: "START"}
		if ex, ok := existing[wids[i]]; ok {
			f.ExistingRunID, f.ExistingStatus = ex.RunID.String(), ex.Status
			// An open run blocks a new one with the same workflow ID even when not skipping.
			if *req.SkipExisting || ex.Status == api.StatusRunning || ex.Status == api.StatusQueued {
				f.Action = "SKIP"
			}
		}
		if f.Action == "START" {
			out.WillStart++
		} else {
			out.WillSkip++
		}
		out.Fires = append(out.Fires, f)
	}
	return out, nil
}

func (e *Engine) scheduleForBackfill(ctx context.Context, tx *store.Tx, ns, scheduleID string, lock bool) (*store.ScheduleRow, error) {
	var s *store.ScheduleRow
	var err error
	if lock {
		s, err = tx.LockSchedule(ctx, ns, scheduleID)
	} else {
		s, err = tx.ReadSchedule(ctx, ns, scheduleID)
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, errf(CodeNotFound, "schedule %q not found", scheduleID)
	}
	return s, err
}

// PreviewBackfill lists the fire times a backfill would cover and which would start or be skipped. No writes.
func (e *Engine) PreviewBackfill(ctx context.Context, ns, scheduleID string, req api.BackfillRequest) (*api.BackfillPreview, error) {
	var out *api.BackfillPreview
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		s, err := e.scheduleForBackfill(ctx, tx, ns, scheduleID, false)
		if err != nil {
			return err
		}
		out, err = e.previewBackfill(ctx, tx, s, &req)
		return err
	})
	return out, err
}

// CreateBackfill records a backfill; the scheduler loop starts its runs. The same
// request ID returns the same backfill. With expected_count set, the call fails with
// CONFLICT if the number of runs it would start changed since the operator's preview.
func (e *Engine) CreateBackfill(ctx context.Context, ns, scheduleID, createdBy string, req api.BackfillRequest) (*api.Backfill, error) {
	if err := ValidateIndexedIdentifier("request_id", req.RequestID); err != nil {
		return nil, err
	}
	if req.RequestID == "" {
		req.RequestID = uuid.NewString()
	}
	if len(req.Note) > 500 {
		return nil, errf(CodeBadRequest, "note is limited to 500 characters")
	}
	var out api.Backfill
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		s, err := e.scheduleForBackfill(ctx, tx, ns, scheduleID, true)
		if err != nil {
			return err
		}
		p, err := e.previewBackfill(ctx, tx, s, &req)
		if err != nil {
			return err
		}
		row := &store.BackfillRow{ID: store.NewID(), NS: ns, ScheduleID: scheduleID, StartAt: req.StartAt, EndAt: req.EndAt,
			MaxConcurrent: req.MaxConcurrent, SkipExisting: *req.SkipExisting, Status: api.BackfillRunning,
			Total: p.Total, RequestID: req.RequestID, Note: req.Note, CreatedBy: createdBy}
		b, created, err := tx.InsertBackfill(ctx, row)
		if err != nil {
			return err
		}
		// Two running backfills over the same fire times would race for them and make
		// both previews wrong. (A retried call returns its own backfill above.)
		if created && p.OverlappingBackfill != "" {
			return errf(CodeConflict, "backfill %s of this schedule is still running over part of this range; wait for it or cancel it", p.OverlappingBackfill)
		}
		if created && req.ExpectedCount != nil && *req.ExpectedCount != p.WillStart {
			return errf(CodeConflict, "the backfill would now start %d runs, not %d; preview again", p.WillStart, *req.ExpectedCount)
		}
		if created && p.Total == 0 {
			now, _ := tx.Now(ctx)
			b.Status, b.FinishedAt, b.Note = api.BackfillCompleted, &now, nameOr(b.Note, "no fire times in the range")
			if err := tx.SaveBackfill(ctx, b); err != nil {
				return err
			}
		}
		out = b.API()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// CancelBackfill stops a backfill from starting more runs. Runs it already started keep
// running (find them by tag sutra.backfill=<id> to cancel them too).
func (e *Engine) CancelBackfill(ctx context.Context, ns, scheduleID string, id uuid.UUID) (*api.Backfill, error) {
	var out api.Backfill
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		b, err := tx.LockBackfill(ctx, ns, scheduleID, id)
		if errors.Is(err, store.ErrNotFound) {
			return errf(CodeNotFound, "backfill %s not found", id)
		} else if err != nil {
			return err
		}
		if b.Status == api.BackfillRunning {
			now, err := tx.Now(ctx)
			if err != nil {
				return err
			}
			b.Status, b.FinishedAt = api.BackfillCanceled, &now
			if err := tx.SaveBackfill(ctx, b); err != nil {
				return err
			}
		}
		out = b.API()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ProcessBackfills advances running backfills: it starts runs while there is room
// under max_concurrent, in fire-time order, and finishes a backfill once every fire
// time is handled and its runs have closed. Safe on every replica (SKIP LOCKED); every
// start is idempotent (request ID "backfill:<id>:<fire time>").
func (e *Engine) ProcessBackfills(ctx context.Context, limit int) (int, error) {
	started := 0
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		started = 0
		active, err := tx.ActiveBackfills(ctx, limit)
		if err != nil || len(active) == 0 {
			return err
		}
		for i := range active {
			n, err := e.advanceBackfill(ctx, tx, &active[i])
			if err != nil {
				return err
			}
			started += n
		}
		return nil
	})
	if err == nil && started > 0 {
		metrics.BackfillRunsStarted.Add(float64(started))
	}
	return started, err
}

func (e *Engine) advanceBackfill(ctx context.Context, tx *store.Tx, b *store.BackfillRow) (int, error) {
	now, err := tx.Now(ctx)
	if err != nil {
		return 0, err
	}
	s, err := tx.ReadSchedule(ctx, b.NS, b.ScheduleID)
	if errors.Is(err, store.ErrNotFound) {
		b.Status, b.FinishedAt, b.Note = api.BackfillCanceled, &now, "schedule was deleted"
		return 0, tx.SaveBackfill(ctx, b)
	} else if err != nil {
		return 0, err
	}
	open, err := tx.OpenBackfillRuns(ctx, b.ID)
	if err != nil {
		return 0, err
	}
	from := b.StartAt
	if b.CursorAt != nil {
		from = b.CursorAt.Add(time.Nanosecond)
	}
	times, err := backfillTimes(s.Spec, s.CreatedAt, from, b.EndAt, backfillTickFires-1)
	if err != nil {
		b.Status, b.FinishedAt, b.Note = api.BackfillCanceled, &now, "schedule spec is invalid: "+err.Error()
		return 0, tx.SaveBackfill(ctx, b)
	}
	started := 0
	i := 0
	for ; i < len(times) && open < b.MaxConcurrent; i++ {
		t := times[i]
		wid := scheduleWorkflowID(s.ID, t)
		existing, err := tx.ExistingRuns(ctx, s.NS, []string{wid})
		if err != nil {
			return started, err
		}
		reqID := fmt.Sprintf("backfill:%s:%s", b.ID, t.UTC().Format(time.RFC3339))
		if ex, ok := existing[wid]; ok {
			if _, err := tx.FindRunByRequestID(ctx, s.NS, wid, reqID); err == nil {
				b.CursorAt = &times[i] // started by this backfill already
				continue
			}
			if b.SkipExisting || ex.Status == api.StatusRunning || ex.Status == api.StatusQueued {
				b.Skipped++
				b.CursorAt = &times[i]
				continue
			}
		}
		id := b.ID
		if _, err := e.startFromSchedule(ctx, tx, s, wid, reqID, t, &id); err != nil {
			return started, err
		}
		b.Started++
		started++
		open++
		b.CursorAt = &times[i]
	}
	allHandled := len(times) == 0 || (i == len(times) && len(times) < backfillTickFires)
	if allHandled && open == 0 {
		b.Status, b.FinishedAt = api.BackfillCompleted, &now
	}
	return started, tx.SaveBackfill(ctx, b)
}

// ListBackfills and GetBackfill read backfills of a schedule.
func (e *Engine) ListBackfills(ctx context.Context, ns, scheduleID string) ([]api.Backfill, error) {
	rows, err := e.DB.ListBackfills(ctx, ns, scheduleID, 100)
	if err != nil {
		return nil, err
	}
	out := make([]api.Backfill, len(rows))
	for i := range rows {
		out[i] = rows[i].API()
	}
	return out, nil
}

func (e *Engine) GetBackfill(ctx context.Context, ns, scheduleID string, id uuid.UUID) (*api.Backfill, error) {
	b, err := e.DB.GetBackfill(ctx, ns, scheduleID, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errf(CodeNotFound, "backfill %s not found", id)
	} else if err != nil {
		return nil, err
	}
	out := b.API()
	return &out, nil
}
