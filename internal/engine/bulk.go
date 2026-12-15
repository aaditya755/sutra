package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/safego"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/supervisor"
	"github.com/debrajrout/sutra/sdk/api"
)

// Bulk operations act on many runs at once (cancel, terminate, signal), like
// Temporal batch operations. The runs are copied into items when the operation is
// created; a background loop on every replica then works through the items at the
// operation's rate. Each item is claimed (FOR UPDATE SKIP LOCKED), acted on and
// marked done in ONE transaction, so it is done exactly once even if a replica dies.

// searchStatuses are the statuses a filter may name.
var searchStatuses = map[string]bool{
	api.StatusRunning: true, api.StatusQueued: true, api.StatusCompleted: true, api.StatusFailed: true,
	api.StatusCanceled: true, api.StatusTerminated: true, api.StatusContinuedAsNew: true, api.StatusTimedOut: true,
	api.StatusBlocked: true,
}

// ValidateFilter checks a run filter (statuses, UUIDs, time ranges).
func ValidateFilter(f *api.RunFilter) error {
	if f == nil {
		return nil
	}
	for _, s := range f.Statuses {
		if !searchStatuses[s] {
			return errf(CodeBadRequest, "unknown status %q", s)
		}
	}
	for _, t := range f.Types {
		if t == "" {
			return errf(CodeBadRequest, "empty workflow type in type filter")
		}
	}
	if f.RunID != "" {
		if _, err := uuid.Parse(f.RunID); err != nil {
			return errf(CodeBadRequest, "bad run_id")
		}
	}
	if f.ParentRunID != "" {
		if _, err := uuid.Parse(f.ParentRunID); err != nil {
			return errf(CodeBadRequest, "bad parent_run_id")
		}
	}
	if f.CreatedAfter != nil && f.CreatedBefore != nil && !f.CreatedAfter.Before(*f.CreatedBefore) {
		return errf(CodeBadRequest, "created_after must be before created_before")
	}
	if f.ClosedAfter != nil && f.ClosedBefore != nil && !f.ClosedAfter.Before(*f.ClosedBefore) {
		return errf(CodeBadRequest, "closed_after must be before closed_before")
	}
	return nil
}

func validateBulkAction(action string) error {
	switch action {
	case api.BulkActionCancel, api.BulkActionTerminate, api.BulkActionSignal:
		return nil
	}
	return errf(CodeBadRequest, "action must be cancel, terminate or signal")
}

// bulkTarget checks filter / run_ids: exactly one of them, run_ids parsed and de-duplicated.
func bulkTarget(f *api.RunFilter, runIDs []string) ([]uuid.UUID, error) {
	if (f == nil) == (runIDs == nil) {
		return nil, errf(CodeBadRequest, "give either filter or run_ids")
	}
	if f != nil {
		return nil, ValidateFilter(f)
	}
	if len(runIDs) == 0 || len(runIDs) > api.BulkMaxRunIDs {
		return nil, errf(CodeBadRequest, "run_ids must have 1 to %d entries", api.BulkMaxRunIDs)
	}
	seen := make(map[uuid.UUID]bool, len(runIDs))
	ids := make([]uuid.UUID, 0, len(runIDs))
	for _, s := range runIDs {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, errf(CodeBadRequest, "bad run id %q", s)
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// PreviewBulk returns how many runs an operation would act on and the first 20. No writes.
func (e *Engine) PreviewBulk(ctx context.Context, ns string, req api.BulkPreviewRequest) (api.BulkPreviewResponse, error) {
	out := api.BulkPreviewResponse{Runs: []api.Run{}}
	if err := validateBulkAction(req.Action); err != nil {
		return out, err
	}
	ids, err := bulkTarget(req.Filter, req.RunIDs)
	if err != nil {
		return out, err
	}
	var rows []store.RunRow
	if ids != nil {
		out.Count = len(ids)
		rows, err = e.DB.RunsByIDs(ctx, ns, ids, 20)
	} else {
		if out.Count, out.CountCapped, err = e.DB.CountOpenRuns(ctx, ns, req.Filter, api.SearchCountCap); err != nil {
			return out, err
		}
		rows, err = e.DB.OpenRuns(ctx, ns, req.Filter, 20)
	}
	for i := range rows {
		out.Runs = append(out.Runs, listRun(&rows[i]))
	}
	return out, err
}

// listRun is a run as shown in lists: no input, result or state.
func listRun(r *store.RunRow) api.Run {
	run := r.API()
	run.Input, run.Result, run.State = nil, nil, nil
	return run
}

// CreateBulk snapshots the runs to act on and creates the operation, in one transaction.
// created is false when an earlier call with the same request ID already made it.
func (e *Engine) CreateBulk(ctx context.Context, ns, by string, req api.CreateBulkOperationRequest) (op *store.BulkOp, created bool, err error) {
	if err := ValidateIndexedIdentifier("request_id", req.RequestID); err != nil {
		return nil, false, err
	}
	if err := validateBulkAction(req.Action); err != nil {
		return nil, false, err
	}
	ids, err := bulkTarget(req.Filter, req.RunIDs)
	if err != nil {
		return nil, false, err
	}
	if req.Filter != nil && req.ExpectedCount == nil {
		return nil, false, errf(CodeBadRequest, "expected_count is required with a filter (use preview to get it)")
	}
	if req.MaxRuns == 0 {
		req.MaxRuns = api.BulkDefaultMaxRuns
	}
	if req.MaxRuns < 1 || req.MaxRuns > api.BulkHardMaxRuns {
		return nil, false, errf(CodeBadRequest, "max_runs must be 1 to %d", api.BulkHardMaxRuns)
	}
	if req.Rate == 0 {
		req.Rate = api.BulkDefaultRate
	}
	if req.Rate < api.BulkMinRate || req.Rate > api.BulkMaxRate {
		return nil, false, errf(CodeBadRequest, "rate must be %g to %d per second", api.BulkMinRate, api.BulkMaxRate)
	}
	if len(req.Reason) > 1000 {
		return nil, false, errf(CodeBadRequest, "reason is longer than 1000 characters")
	}
	if req.RequestID == "" {
		req.RequestID = uuid.NewString()
	}
	op = &store.BulkOp{ID: store.NewID(), NS: ns, Action: req.Action, Filter: req.Filter, RunIDs: ids,
		Reason: req.Reason, Rate: req.Rate, MaxRuns: req.MaxRuns, CreatedBy: by, RequestID: req.RequestID, Status: api.BulkPending}
	if req.Action == api.BulkActionSignal {
		if req.Signal == nil || req.Signal.Name == "" || req.Signal.Name == api.CancelSignal {
			return nil, false, errf(CodeBadRequest, "signal.name is required for a signal operation (and %q is reserved)", api.CancelSignal)
		}
		op.SignalName = &req.Signal.Name
		op.SignalBytes = store.Ptr(len(req.Signal.Payload))
		// A retried call returns the existing operation before its payload is uploaded
		// again (which would leave an unused object in GCS).
		if old, err := e.DB.FindBulkOpByRequestID(ctx, ns, req.RequestID); err == nil {
			return old, false, nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, false, err
		}
		if op.SignalPayload, err = e.put(ctx, ns, req.Signal.Payload); err != nil {
			return nil, false, err
		}
	} else if req.Signal != nil {
		return nil, false, errf(CodeBadRequest, "signal is only for action signal")
	}
	if err := e.EnsureNamespace(ctx, ns); err != nil {
		return nil, false, err
	}
	attempt := func() error {
		return e.DB.InTx(ctx, func(tx *store.Tx) error {
			created = false
			if old, err := tx.FindBulkOpByRequestID(ctx, ns, req.RequestID); err == nil {
				op = old
				return nil
			} else if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if err := tx.InsertBulkOp(ctx, op); err != nil {
				return err
			}
			n, err := tx.SnapshotBulkItems(ctx, op, req.MaxRuns+1)
			if err != nil {
				return err
			}
			if n > req.MaxRuns {
				return errf(CodeConflict, "more than max_runs (%d) runs match; narrow the filter or raise max_runs", req.MaxRuns)
			}
			if req.ExpectedCount != nil && n != *req.ExpectedCount {
				return errf(CodeConflict, "%d runs match now but expected_count is %d; preview again and confirm the new number", n, *req.ExpectedCount)
			}
			created = true
			return nil
		})
	}
	err = attempt()
	if store.IsUniqueViolation(err) {
		err = attempt() // two calls with the same request ID raced: now we see the winner
	}
	if err != nil {
		return nil, false, err
	}
	return op, created, nil
}

// BulkView returns an operation with live counts while it runs.
func (e *Engine) BulkView(ctx context.Context, op *store.BulkOp) (api.BulkOperation, error) {
	out := op.API()
	if op.Done() {
		return out, nil
	}
	c, err := e.DB.BulkCounts(ctx, op.ID)
	if err != nil {
		return out, err
	}
	out.Succeeded, out.Skipped, out.Failed, out.Pending =
		c[api.BulkItemSucceeded], c[api.BulkItemSkipped], c[api.BulkItemFailed], c[api.BulkItemPending]
	return out, nil
}

// CancelBulk stops an operation: items not yet done become SKIPPED. Canceling an
// operation that already ended changes nothing (safe to retry).
func (e *Engine) CancelBulk(ctx context.Context, ns string, id uuid.UUID, by string) (*store.BulkOp, error) {
	var op *store.BulkOp
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		var err error
		if op, err = tx.LockBulkOp(ctx, ns, id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return errf(CodeNotFound, "bulk operation %s not found", id)
			}
			return err
		}
		if _, err := tx.CancelBulkOp(ctx, id, by); err != nil {
			return err
		}
		op, err = tx.GetBulkOp(ctx, id)
		return err
	})
	return op, err
}

// ---- processing ----

const (
	bulkMaxAttempts = 3 // an item that errors this many times is FAILED
	bulkParallel    = 8 // items processed at once per operation per replica
	bulkMaxBatch    = 100
)

// RunBulkOperations is the background loop (one per replica) that works through
// active bulk operations until ctx ends.
func (e *Engine) RunBulkOperations(ctx context.Context, interval time.Duration) {
	for ctx.Err() == nil {
		supervisor.Beat(ctx)
		sleep := interval
		lctx, lcancel := context.WithTimeout(ctx, time.Minute) // a hung call becomes an error, not a stall
		ops, err := e.DB.ActiveBulkOps(lctx, 20)
		lcancel()
		if err != nil && ctx.Err() == nil {
			e.Log.Warn("bulk operations: list failed", "error", err)
		}
		for i := range ops {
			supervisor.Beat(ctx)
			bctx, bcancel := context.WithTimeout(ctx, time.Minute) // a hung call becomes an error, not a stall
			wait, err := e.bulkBatch(bctx, &ops[i])
			bcancel()
			if err != nil && ctx.Err() == nil {
				e.Log.Warn("bulk operation batch failed", "op", ops[i].ID, "error", err)
				continue
			}
			if wait >= 0 && wait < sleep {
				sleep = wait
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(max(sleep, 5*time.Millisecond)):
		}
	}
}

// bulkBatch processes one rate-limited batch of an operation. It returns how long to
// wait before the next batch (-1 = the operation is not active).
func (e *Engine) bulkBatch(ctx context.Context, op *store.BulkOp) (time.Duration, error) {
	n := min(max(int(op.Rate/4), 1), bulkMaxBatch) // about a quarter second of work
	ok, wait, err := e.DB.ReserveBulkBatch(ctx, op.ID, n)
	if err != nil || !ok {
		return wait, err
	}
	var (
		mu       sync.Mutex
		firstErr error
		claimed  = make(chan struct{}, n) // one token per item this batch may do
		empty    bool
	)
	for range n {
		claimed <- struct{}{}
	}
	close(claimed)
	var wg sync.WaitGroup
	for range min(n, bulkParallel) {
		wg.Add(1)
		safego.GoWith("bulk-worker", func() {
			defer wg.Done()
			for range claimed {
				got, err := e.processBulkItem(ctx, op)
				mu.Lock()
				if err != nil && firstErr == nil {
					firstErr = err
				}
				if !got && err == nil {
					empty = true
				}
				stop := empty || firstErr != nil
				mu.Unlock()
				if stop || ctx.Err() != nil {
					return
				}
			}
		}, func(pe *safego.PanicError) {
			mu.Lock()
			if firstErr == nil {
				firstErr = pe
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	if empty {
		if _, err := e.DB.FinishBulkOpIfDone(ctx, op.ID); err != nil {
			return 0, err
		}
		return -1, firstErr
	}
	return 0, firstErr
}

// bulkBusy means the item's run is locked by another transaction right now.
const bulkBusy = "BUSY"

const bulkBusyDelay = 200 * time.Millisecond

// errBulkAction wraps an error from acting on a run, so the item's try can be counted.
type errBulkAction struct {
	seq int
	err error
}

func (e *errBulkAction) Error() string { return e.err.Error() }

// Unwrap lets InTx see deadlocks inside and retry them (they are not counted as a try).
func (e *errBulkAction) Unwrap() error { return e.err }

// processBulkItem claims one item and acts on its run, all in one transaction.
// got is false when no item was left to claim.
func (e *Engine) processBulkItem(ctx context.Context, op *store.BulkOp) (got bool, err error) {
	var result string
	err = e.DB.InTx(ctx, func(tx *store.Tx) error {
		got, result = false, ""
		it, err := tx.ClaimBulkItem(ctx, op.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		got = true
		var status, msg string
		// A panic while acting on this run counts as a failed try of the item (after
		// bulkMaxAttempts it is FAILED), so one bad run never stalls the operation.
		if pe := safego.Run("bulk-item", func() { status, msg, err = e.bulkAct(ctx, tx, op, it) }); pe != nil {
			err = pe
		}
		if err != nil {
			return &errBulkAction{seq: it.Seq, err: err}
		}
		if status == bulkBusy {
			return tx.PostponeBulkItem(ctx, op.ID, it.Seq, bulkBusyDelay) // not a failed try
		}
		result = status
		return tx.FinishBulkItem(ctx, op.ID, it.Seq, status, msg)
	})
	var actErr *errBulkAction
	if errors.As(err, &actErr) && ctx.Err() == nil {
		failed, rerr := e.DB.RecordBulkItemFailure(ctx, op.ID, actErr.seq, actErr.err.Error(), bulkMaxAttempts)
		if rerr != nil {
			return true, rerr
		}
		if failed {
			metrics.BulkItems.WithLabelValues(op.Action, "failed").Inc()
		}
		e.Log.Warn("bulk item failed", "op", op.ID, "seq", actErr.seq, "error", actErr.err)
		return true, nil
	}
	if err == nil && result != "" {
		metrics.BulkItems.WithLabelValues(op.Action, strings.ToLower(result)).Inc()
	}
	return got, err
}

// bulkAct applies the operation to one run (already claimed). It touches only that
// exact run ID, so a newer run with the same workflow ID is never affected.
func (e *Engine) bulkAct(ctx context.Context, tx *store.Tx, op *store.BulkOp, it *store.BulkItemRow) (status, msg string, err error) {
	// Never wait for a run another transaction holds (e.g. a long API call): put the
	// item back for a moment instead, so this replica's bulk loop keeps moving.
	locked, err := tx.TryLockRuns(ctx, []uuid.UUID{it.RunID})
	if err != nil {
		return "", "", err
	}
	run := locked[it.RunID]
	if run == nil {
		exists, err := tx.RunExists(ctx, it.RunID)
		if err != nil {
			return "", "", err
		}
		if exists {
			return bulkBusy, "", nil
		}
	}
	if run == nil || run.NS != op.NS {
		return api.BulkItemSkipped, "run not found", nil
	}
	if !run.Open() {
		return api.BulkItemSkipped, "run already closed (" + run.Status + ")", nil
	}
	reason := fmt.Sprintf("bulk op %s by %s: %s", op.ID, op.CreatedBy, op.Reason)
	switch op.Action {
	case api.BulkActionTerminate:
		err = e.closeRun(ctx, tx, run, api.StatusTerminated, nil, &api.Error{Type: "Terminated", Message: reason},
			closeOpts{details: map[string]any{"bulk_operation_id": op.ID.String(), "operator": op.CreatedBy}})
	case api.BulkActionCancel:
		err = e.requestCancel(ctx, tx, run, reason)
	case api.BulkActionSignal:
		// The request ID makes the signal land once per run even if this is ever retried.
		size := -1
		if op.SignalBytes != nil {
			size = *op.SignalBytes
		} else if !payload.IsRef(op.SignalPayload) {
			size = payload.RawSize(op.SignalPayload)
		}
		err = e.addSignal(ctx, tx, run, *op.SignalName, op.SignalPayload, size, "bulk:"+op.ID.String())
	}
	if err != nil {
		return "", "", err
	}
	return api.BulkItemSucceeded, "", nil
}
