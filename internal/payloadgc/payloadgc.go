// Package payloadgc deletes payload objects in GCS that no row refers to any more
// (docs/concepts/payload-cleanup.md, decision docs/decisions/0007-payload-cleanup.md).
//
// Safe by default: it is off unless SUTRA_PAYLOAD_GC is dry-run or on, and in dry-run
// it only reports. One replica runs it at a time (a Postgres advisory lock). Each
// pass is bounded by a time slice and pages, and continues where the last one stopped.
//
// An object is deleted only when all of these hold:
//   - its name has exactly the form payload.Put writes (anything else is kept),
//   - every reference written before migration 0016 has been registered (backfill done),
//   - the object is older than the grace period (default 9 days),
//   - no row has referred to it for the whole grace period (payload_orphans.unreferenced_since,
//     confirmed after a transaction barrier and reset by the reference trigger), so a
//     database restored to any point inside the restore window still finds it,
//   - a recheck under the orphan row's lock, right before the delete, still finds no
//     reference; the object is then fenced (a new reference to it fails) until deleted,
//   - its GCS generation is still the one that was seen (conditional delete).
//
// Archive files (archive/..., analytics/...) are never listed or deleted here.
package payloadgc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/supervisor"
)

// Modes (SUTRA_PAYLOAD_GC).
const (
	ModeOff    = "off"
	ModeDryRun = "dry-run"
	ModeOn     = "on"
)

// lockID is the advisory lock that makes one replica the cleaner.
const lockID = 7233_0016

// MinGraceMargin is how much longer than the restore window the grace period must be
// for "on" to delete: clock skew, a restore that takes a while, and the time between
// a reference being dropped and the job noticing all eat into the window.
const MinGraceMargin = 24 * time.Hour

// MinGraceForStaging: a staged reference may name an object written yesterday (UTC),
// so up to 48 hours old when a completion commits it (payload.StagedRefOK). With a
// grace below 72 hours the cleanup could delete such an object first, so "on" needs at
// least this grace whatever the restore window is.
const MinGraceForStaging = 72 * time.Hour

// DefaultBarrierTimeout bounds the wait for older transactions before confirming
// orphans. A longer-running transaction only delays confirmation to the next pass.
const DefaultBarrierTimeout = 30 * time.Second

// Objects is the bucket side (payload.Store in production).
type Objects interface {
	ListPayloads(ctx context.Context, after string, max int) ([]store.PayloadObject, bool, error)
	DeleteIfGeneration(ctx context.Context, name string, gen int64) (payload.DeleteResult, error)
}

// Config is the job's settings.
type Config struct {
	Mode       string        // off | dry-run | on
	Grace      time.Duration // SUTRA_PAYLOAD_GC_GRACE
	Interval   time.Duration // SUTRA_PAYLOAD_GC_INTERVAL: time between passes
	Slice      time.Duration // SUTRA_PAYLOAD_GC_SLICE: most time one pass may take
	Page       int           // SUTRA_PAYLOAD_GC_PAGE: rows / objects per step
	PITRWindow time.Duration // SUTRA_PITR_WINDOW: the database's point-in-time-recovery window
}

// EffectiveMode is the mode the job really uses: "on" with a grace period shorter
// than the restore window plus MinGraceMargin could delete objects a restore can still
// need, so it runs as dry-run instead (and says so).
func (c Config) EffectiveMode() (string, string) {
	switch c.Mode {
	case ModeOff, "":
		return ModeOff, ""
	case ModeDryRun:
		return ModeDryRun, ""
	case ModeOn:
		if c.Grace < c.PITRWindow+MinGraceMargin {
			return ModeDryRun, fmt.Sprintf("SUTRA_PAYLOAD_GC_GRACE (%s) must be at least SUTRA_PITR_WINDOW (%s) + %s: a restore could need objects the cleanup deletes, so it only reports (dry-run)", c.Grace, c.PITRWindow, MinGraceMargin)
		}
		if c.Grace < MinGraceForStaging {
			return ModeDryRun, fmt.Sprintf("SUTRA_PAYLOAD_GC_GRACE (%s) must be at least %s: a staged payload reference may name an object up to 48h old, so it only reports (dry-run)", c.Grace, MinGraceForStaging)
		}
		return ModeOn, ""
	}
	return ModeOff, fmt.Sprintf("unknown SUTRA_PAYLOAD_GC %q: cleanup is off", c.Mode)
}

// Job is the cleanup loop of one replica.
type Job struct {
	DB      *store.DB
	Objects Objects
	Config  Config
	Log     *slog.Logger
	Now     func() time.Time
	// BarrierTimeout: 0 = DefaultBarrierTimeout.
	BarrierTimeout time.Duration
}

// PassResult counts what one pass did.
type PassResult struct {
	Mode                                    string
	BackfillRows, BackfillAdded             int64
	BackfillDone                            bool
	Listed, Young, Referenced, Unknown      int64
	Marked, Confirmed, CandidatesReferenced int64
	BarrierTimeout                          bool
	Deleted, DeletedBytes                   int64
	WouldDelete, WouldDeleteBytes           int64
	KeptReferenced, GenerationChanged, Gone int64
	DeleteFailed                            int64
	ListingDone, SliceUsed, NotLeader       bool
	WouldDeleteSample                       []string
}

func (j *Job) now() time.Time {
	if j.Now != nil {
		return j.Now()
	}
	return time.Now()
}

// Run is the supervised loop.
func (j *Job) Run(ctx context.Context) {
	mode, why := j.Config.EffectiveMode()
	for _, m := range []string{ModeOff, ModeDryRun, ModeOn} {
		v := 0.0
		if m == mode {
			v = 1
		}
		metrics.PayloadGCMode.WithLabelValues(m).Set(v)
	}
	if why != "" {
		j.Log.Warn("payload cleanup: "+why, "configured", j.Config.Mode, "effective", mode)
	}
	if mode == ModeOff {
		supervisor.Idle(ctx)
		<-ctx.Done()
		return
	}
	j.Log.Info("payload cleanup enabled", "mode", mode, "grace", j.Config.Grace, "pitr_window", j.Config.PITRWindow,
		"interval", j.Config.Interval, "slice", j.Config.Slice, "page", j.Config.Page)
	t := time.NewTicker(j.Config.Interval)
	defer t.Stop()
	for {
		supervisor.Beat(ctx)
		res, err := j.Pass(ctx, mode)
		switch {
		case err != nil && ctx.Err() == nil:
			j.Log.Warn("payload cleanup pass failed", "error", err)
		case err == nil && !res.NotLeader:
			metrics.PayloadGCLastPass.SetToCurrentTime()
			j.logPass(res)
		}
		supervisor.Idle(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (j *Job) logPass(r *PassResult) {
	attrs := []any{"mode", r.Mode, "backfill_done", r.BackfillDone, "backfill_rows", r.BackfillRows, "listed", r.Listed,
		"young", r.Young, "referenced", r.Referenced, "unknown_names_kept", r.Unknown, "orphans_marked", r.Marked, "orphans_confirmed", r.Confirmed,
		"candidates_referenced", r.CandidatesReferenced, "barrier_timeout", r.BarrierTimeout,
		"kept_referenced_at_recheck", r.KeptReferenced, "generation_changed", r.GenerationChanged, "gone", r.Gone,
		"delete_failed", r.DeleteFailed, "listing_done", r.ListingDone, "slice_used", r.SliceUsed}
	if r.Mode == ModeOn {
		attrs = append(attrs, "deleted", r.Deleted, "deleted_bytes", r.DeletedBytes)
	} else {
		attrs = append(attrs, "would_delete", r.WouldDelete, "would_delete_bytes", r.WouldDeleteBytes, "would_delete_sample", r.WouldDeleteSample)
	}
	j.Log.Info("payload cleanup pass", attrs...)
}

// Pass does one bounded pass if this replica gets the leader lock: backfill (until
// done), then list a part of the bucket and record orphans, then delete (or, in
// dry-run, count) orphans past the grace period.
func (j *Job) Pass(ctx context.Context, mode string) (*PassResult, error) {
	res := &PassResult{Mode: mode}
	conn, err := j.DB.Pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	var leader bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockID).Scan(&leader); err != nil {
		return nil, err
	}
	if !leader {
		res.NotLeader = true
		return res, nil
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, lockID) //nolint:errcheck

	deadline := j.now().Add(j.Config.Slice)
	page := max(j.Config.Page, 1)
	// 1. Backfill references written before migration 0016. Nothing is marked or
	// deleted until it is done: an unregistered reference would look like an orphan.
	for {
		supervisor.Beat(ctx)
		rows, added, done, err := j.DB.BackfillPayloadRefs(ctx, page)
		if err != nil {
			return res, err
		}
		res.BackfillRows += rows
		res.BackfillAdded += added
		if done {
			res.BackfillDone = true
			break
		}
		if !j.now().Before(deadline) {
			res.SliceUsed = true
			metrics.PayloadGCBackfillDone.Set(0)
			return res, nil
		}
	}
	metrics.PayloadGCBackfillDone.Set(1)
	if err := j.scan(ctx, res, page, deadline); err != nil {
		return res, err
	}
	if err := j.confirm(ctx, res); err != nil {
		return res, err
	}
	if err := j.sweep(ctx, res, mode, page, deadline); err != nil {
		return res, err
	}
	j.updateGauges(ctx)
	return res, nil
}

// scan lists the bucket from the saved cursor and records objects older than the
// grace period that have no reference.
func (j *Job) scan(ctx context.Context, res *PassResult, page int, deadline time.Time) error {
	st, err := j.DB.PayloadGCState(ctx)
	if err != nil {
		return err
	}
	cursor := st.ScanCursor
	for j.now().Before(deadline) {
		supervisor.Beat(ctx)
		objs, done, err := j.Objects.ListPayloads(ctx, cursor, page)
		if err != nil {
			return fmt.Errorf("list payloads: %w", err)
		}
		res.Listed += int64(len(objs))
		metrics.PayloadGCObjects.WithLabelValues("listed").Add(float64(len(objs)))
		cutoff := j.now().Add(-j.Config.Grace)
		var old []store.PayloadObject
		var names []string
		for _, o := range objs {
			switch {
			case !payload.IsPayloadName(o.Name):
				res.Unknown++ // not written by Put: never ours to delete
				metrics.PayloadGCObjects.WithLabelValues("unknown_name").Inc()
			case !o.Created.Before(cutoff):
				res.Young++
				metrics.PayloadGCObjects.WithLabelValues("young").Inc()
			default:
				old = append(old, o)
				names = append(names, o.Name)
			}
		}
		if len(names) > 0 {
			refd, err := j.DB.ReferencedPayloads(ctx, names)
			if err != nil {
				return err
			}
			var stale []string
			for _, o := range old {
				if refd[o.Name] {
					res.Referenced++
					metrics.PayloadGCObjects.WithLabelValues("referenced").Inc()
					stale = append(stale, o.Name)
					continue
				}
				made, err := j.DB.MarkPayloadOrphan(ctx, o)
				if err != nil {
					return err
				}
				if made {
					res.Marked++
					metrics.PayloadGCObjects.WithLabelValues("orphan_marked").Inc()
				}
			}
			if err := j.DB.ForgetPayloadOrphans(ctx, stale); err != nil {
				return err
			}
		}
		if len(objs) > 0 {
			cursor = objs[len(objs)-1].Name
		}
		if done {
			res.ListingDone = true
			return j.DB.SetPayloadScanCursor(ctx, "", true)
		}
		if err := j.DB.SetPayloadScanCursor(ctx, cursor, false); err != nil {
			return err
		}
	}
	res.SliceUsed = true
	return nil
}

// confirm waits for every transaction older than the candidates just marked to end,
// then confirms the candidates that still have no reference. On a barrier timeout the
// candidates wait for the next pass (they are never deleted unconfirmed).
func (j *Job) confirm(ctx context.Context, res *PassResult) error {
	supervisor.Beat(ctx)
	timeout := j.BarrierTimeout
	if timeout <= 0 {
		timeout = DefaultBarrierTimeout
	}
	before, err := j.DB.PayloadBarrier(ctx, timeout)
	if errors.Is(err, store.ErrBarrierTimeout) {
		res.BarrierTimeout = true
		metrics.PayloadGCObjects.WithLabelValues("barrier_timeout").Inc()
		j.Log.Warn("payload cleanup: a long transaction is still open; orphans are confirmed next pass")
		return nil
	}
	if err != nil {
		return err
	}
	confirmed, dropped, err := j.DB.ConfirmPayloadOrphans(ctx, before)
	res.Confirmed, res.CandidatesReferenced = confirmed, dropped
	metrics.PayloadGCObjects.WithLabelValues("orphan_confirmed").Add(float64(confirmed))
	metrics.PayloadGCObjects.WithLabelValues("candidate_referenced").Add(float64(dropped))
	return err
}

// staleFence: a fence older than this was left by a job that stopped mid-delete.
func (j *Job) staleFence() time.Duration { return j.Config.Slice + 10*time.Minute }

// sweep deletes (or in dry-run counts) orphans past the grace period.
func (j *Job) sweep(ctx context.Context, res *PassResult, mode string, page int, deadline time.Time) error {
	if mode != ModeOn {
		// Dry-run: report every due orphan (counted in SQL) and a sample of names.
		s, err := j.DB.PayloadOrphanStats(ctx, j.Config.Grace)
		if err != nil {
			return err
		}
		res.WouldDelete, res.WouldDeleteBytes = s.Due, s.DueBytes
		metrics.PayloadGCObjects.WithLabelValues("would_delete").Add(float64(s.Due))
		due, err := j.DB.DuePayloadOrphans(ctx, j.Config.Grace, j.staleFence(), 10)
		if err != nil {
			return err
		}
		for _, o := range due {
			res.WouldDeleteSample = append(res.WouldDeleteSample, o.Object)
		}
		return nil
	}
	seen := map[string]bool{}
	for j.now().Before(deadline) {
		supervisor.Beat(ctx)
		due, err := j.DB.DuePayloadOrphans(ctx, j.Config.Grace, j.staleFence(), page)
		if err != nil {
			return err
		}
		fresh := 0
		for _, o := range due {
			if seen[o.Object] {
				continue // a failed delete leaves the row: do not retry it in this pass
			}
			seen[o.Object] = true
			fresh++
			if !j.now().Before(deadline) {
				res.SliceUsed = true
				return nil
			}
			if err := j.deleteOne(ctx, res, o.Object); err != nil {
				return err
			}
		}
		if fresh == 0 || len(due) < page {
			return nil
		}
	}
	res.SliceUsed = true
	return nil
}

// deleteOne claims an orphan (recheck + fence) and deletes its object if the
// generation is unchanged.
func (j *Job) deleteOne(ctx context.Context, res *PassResult, object string) error {
	o, err := j.DB.ClaimPayloadOrphan(ctx, object, j.Config.Grace, j.staleFence())
	switch {
	case errors.Is(err, store.ErrPayloadReferenced):
		res.KeptReferenced++
		metrics.PayloadGCObjects.WithLabelValues("kept_referenced").Inc()
		return nil
	case errors.Is(err, store.ErrNotFound):
		return nil
	case err != nil:
		return err
	}
	result, err := j.Objects.DeleteIfGeneration(ctx, o.Object, o.Generation)
	if err != nil {
		res.DeleteFailed++
		metrics.PayloadGCObjects.WithLabelValues("delete_failed").Inc()
		j.Log.Warn("payload cleanup: delete failed; will retry", "object", o.Object, "error", err)
		// Lift the fence so the object can be referenced again; the next pass retries.
		return j.DB.ReleasePayloadOrphan(context.WithoutCancel(ctx), o.Object)
	}
	switch result {
	case payload.Deleted:
		res.Deleted++
		res.DeletedBytes += o.Size
		metrics.PayloadGCObjects.WithLabelValues("deleted").Inc()
		metrics.PayloadGCDeletedBytes.Add(float64(o.Size))
		j.Log.Debug("payload cleanup: deleted", "object", o.Object, "bytes", o.Size, "unreferenced_since", o.UnreferencedSince)
	case payload.Gone:
		res.Gone++
		metrics.PayloadGCObjects.WithLabelValues("gone").Inc()
	case payload.Changed:
		res.GenerationChanged++
		metrics.PayloadGCObjects.WithLabelValues("generation_changed").Inc()
		j.Log.Warn("payload cleanup: object was rewritten since it was seen; kept", "object", o.Object)
	}
	// Either way the row is done: a rewritten object is listed again with its new
	// generation and starts a new grace period.
	return j.DB.DropPayloadOrphan(context.WithoutCancel(ctx), o.Object)
}

func (j *Job) updateGauges(ctx context.Context) {
	s, err := j.DB.PayloadOrphanStats(ctx, j.Config.Grace)
	if err != nil {
		return
	}
	metrics.PayloadGCOrphans.WithLabelValues("all", "objects").Set(float64(s.Orphans))
	metrics.PayloadGCOrphans.WithLabelValues("all", "bytes").Set(float64(s.OrphanBytes))
	metrics.PayloadGCOrphans.WithLabelValues("due", "objects").Set(float64(s.Due))
	metrics.PayloadGCOrphans.WithLabelValues("due", "bytes").Set(float64(s.DueBytes))
}
