package engine

import (
	"context"
	"errors"

	"github.com/debrajrout/sutra/internal/limits"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// SignalWithStart delivers a signal to the open run of a workflow ID. If no run is
// open it starts one (following the reuse policy) and delivers the signal to it,
// all in one transaction, so the signal is never lost between "start" and "signal".
//
// Safe to retry with the same request ID: a retry returns the run the first call
// signaled (even if that run has closed since) and never signals twice.
// Concurrent callers for one workflow ID start at most one run; the others signal it.
func (e *Engine) SignalWithStart(ctx context.Context, ns, workflowID string, req api.SignalWithStartRequest) (api.SignalWithStartResponse, error) {
	var resp api.SignalWithStartResponse
	if workflowID == "" || req.WorkflowType == "" || req.Queue == "" {
		return resp, errf(CodeBadRequest, "workflow_id, workflow_type and queue are required")
	}
	if err := validateWorkflowIdentifiers(workflowID, req.WorkflowType, req.Queue, req.RequestID, req.ConcurrencyKey); err != nil {
		return resp, err
	}
	if err := validateReusePolicy(req.ReusePolicy); err != nil {
		return resp, err
	}
	if req.SignalName == "" || req.SignalName == api.CancelSignal {
		return resp, errf(CodeBadRequest, "a signal_name is required (and %q is reserved)", api.CancelSignal)
	}
	if err := e.EnsureNamespace(ctx, ns); err != nil {
		return resp, err
	}
	// Namespace limits apply only when this call would start a run. A retry of a call
	// that already succeeded gets its earlier answer, never a 429.
	permit, err := e.signalWithStartLimits(ctx, ns, workflowID, req.RequestID, &resp)
	if err != nil || resp.RunID != "" {
		return resp, err
	}
	inputBytes, signalBytes := len(req.Input), len(req.SignalPayload)
	if req.Input, err = e.put(ctx, ns, req.Input); err != nil {
		return resp, err
	}
	if req.SignalPayload, err = e.put(ctx, ns, req.SignalPayload); err != nil {
		return resp, err
	}
	attempt := func() error {
		return e.DB.InTx(ctx, func(tx *store.Tx) error {
			if err := tx.LockWorkflowStart(ctx, ns, workflowID); err != nil {
				return err
			}
			if req.RequestID != "" {
				// A retried call: its signal is already stored on some run of this workflow ID.
				runID, started, err := tx.FindSignalByRequestID(ctx, ns, workflowID, req.RequestID)
				if err == nil {
					resp = api.SignalWithStartResponse{RunID: runID.String(), Started: started}
					return tx.RecordSignalWithStartRequest(ctx, ns, workflowID, req.RequestID, runID, started)
				} else if !errors.Is(err, store.ErrNotFound) {
					return err
				}
			}
			run, err := tx.LockOpenRun(ctx, ns, workflowID)
			switch {
			case err == nil:
				resp = api.SignalWithStartResponse{RunID: run.RunID.String()}
			case errors.Is(err, store.ErrNotFound):
				if err := checkReusePolicy(ctx, tx, ns, api.StartWorkflowRequest{WorkflowID: workflowID, ReusePolicy: req.ReusePolicy}); err != nil {
					return err
				}
				run = &store.RunRow{RunID: store.NewID(), NS: ns, WorkflowID: workflowID, WorkflowType: req.WorkflowType,
					Queue: req.Queue, Input: req.Input, Tags: req.Tags, Priority: req.Priority}
				if req.RequestID != "" {
					// Keep the live-run marker used by older replicas when it won't
					// replace an earlier start receipt for the same request ID.
					if _, err := tx.FindRunByRequestID(ctx, ns, workflowID, req.RequestID); errors.Is(err, store.ErrNotFound) {
						run.RequestID = &req.RequestID
					} else if err != nil {
						return err
					}
				}
				if req.ConcurrencyKey != "" {
					run.ConcurrencyKey = &req.ConcurrencyKey
				}
				if err := setTimeouts(ctx, tx, run, req.ExecutionTimeout, req.RunTimeout, nil); err != nil {
					return err
				}
				if err := e.createRun(ctx, tx, run, inputBytes); err != nil {
					return err
				}
				resp = api.SignalWithStartResponse{RunID: run.RunID.String(), Started: true}
			default:
				return err
			}
			if err := e.addSignal(ctx, tx, run, req.SignalName, req.SignalPayload, signalBytes, req.RequestID); err != nil {
				return err
			}
			if req.RequestID != "" {
				return tx.RecordSignalWithStartRequest(ctx, ns, workflowID, req.RequestID, run.RunID, resp.Started)
			}
			return nil
		})
	}
	err = attempt()
	if store.IsUniqueViolation(err) {
		// Another caller started the run at the same moment. Run again: now we signal it.
		err = attempt()
	}
	if err != nil || !resp.Started {
		e.refundStart(permit) // no-op when no token was taken
	}
	return resp, err
}

// signalWithStartLimits checks the namespace limits when no run of workflowID is open
// (the call would start one). A refused call whose request ID already succeeded gets
// that answer in resp instead of the error. The permit holds the start token spent, if any.
// Checked before the transaction (a check inside it would hold its connection while
// waiting for the shared bucket); a run that closes in between may start unchecked.
func (e *Engine) signalWithStartLimits(ctx context.Context, ns, workflowID, requestID string, resp *api.SignalWithStartResponse) (limits.Permit, error) {
	if e.Limits == nil {
		return limits.Permit{}, nil
	}
	open := false
	err := e.DB.InTx(ctx, func(tx *store.Tx) error {
		_, err := tx.OpenRunID(ctx, ns, workflowID)
		open = err == nil
		if errors.Is(err, store.ErrNotFound) {
			err = nil
		}
		return err
	})
	if err != nil || open {
		return limits.Permit{}, err
	}
	permit, _, err := e.checkStartLimits(ctx, ns, func() (*api.StartWorkflowResponse, error) {
		if requestID == "" {
			return nil, nil
		}
		var found *api.StartWorkflowResponse
		err := e.DB.InTx(ctx, func(tx *store.Tx) error {
			id, started, err := tx.FindSignalByRequestID(ctx, ns, workflowID, requestID)
			if err == nil {
				found = &api.StartWorkflowResponse{RunID: id.String(), Started: started}
				*resp = api.SignalWithStartResponse{RunID: id.String(), Started: started}
			} else if errors.Is(err, store.ErrNotFound) {
				err = nil
			}
			return err
		})
		return found, err
	})
	if err != nil || resp.RunID != "" {
		return limits.Permit{}, err
	}
	return permit, nil
}
