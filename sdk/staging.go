package sutra

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

// Big fan-outs (docs/concepts/payloads-and-gcs.md#big-fan-outs).
//
// A workflow task's completion is one HTTP request, limited by the server to
// SUTRA_PAYLOAD_MAX + 64 KiB (10 MiB by default). A task that schedules thousands of
// activities with big inputs would not fit. So, when the completion would be bigger
// than WorkerOptions.StagePayloadsOver, the worker first uploads the big payloads
// (POST .../workflow-tasks/{id}/payloads, several requests in parallel), then sends
// the completion with references only.
//
// Crash safety: staging writes no database rows. If the worker dies or the lease is
// lost before the completion commits, the uploaded objects are simply unreferenced,
// and the payload cleanup job deletes them after its grace period. The completion is
// still one transaction, checked against the lease (fencing), so it applies fully or
// not at all; a retried task stages again with new objects.

// stagePayloads replaces big Input/Output payloads of req with staged references when
// the request would be too big to send as is.
//
// It returns undo (nil when nothing was staged): undo puts the payloads back inline,
// for a server that has no /complete-staged route (see completeTask).
func (w *Worker) stagePayloads(ctx context.Context, t *api.WorkflowTask, req *api.CompleteWorkflowTaskRequest) (undo func(), err error) {
	if w.opts.StagePayloadsOver < 0 {
		return nil, nil
	}
	total := 0
	for i := range req.Commands {
		total += len(req.Commands[i].Input) + len(req.Commands[i].Output) + 256
	}
	if total <= w.opts.StagePayloadsOver {
		return nil, nil
	}
	// Which payloads to upload: everything at least StageMinPayload bytes.
	type slot struct {
		data *json.RawMessage
		ref  *string
		size *int
	}
	var slots []slot
	for i := range req.Commands {
		c := &req.Commands[i]
		if len(c.Input) >= w.opts.StageMinPayload {
			slots = append(slots, slot{&c.Input, &c.InputRef, &c.InputSize})
		}
		if len(c.Output) >= w.opts.StageMinPayload {
			slots = append(slots, slot{&c.Output, &c.OutputRef, &c.OutputSize})
		}
	}
	if len(slots) == 0 {
		return nil, nil
	}
	// Keep the lease alive while uploading.
	sctx, cancel := context.WithTimeout(ctx, w.opts.StageTimeout)
	defer cancel()
	go func() {
		defer w.recoverTask("renewing a workflow task lease while staging", nil)
		w.workflowTaskHeartbeats(sctx, t)
	}()
	// Batches of up to StageBatchBytes, StageConcurrency requests at once; the first
	// error stops the rest and nothing of the request is changed.
	var batches [][]int
	var cur []int
	size := 0
	for i, sl := range slots {
		n := len(*sl.data)
		if len(cur) > 0 && size+n > w.opts.StageBatchBytes {
			batches = append(batches, cur)
			cur, size = nil, 0
		}
		cur = append(cur, i)
		size += n
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}
	results := make([]api.StagedPayload, len(slots))
	sem := make(chan struct{}, w.opts.StageConcurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	started := time.Now()
	for _, b := range batches {
		mu.Lock()
		stop := firstErr != nil
		mu.Unlock()
		if stop || sctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(b []int) {
			defer func() { <-sem; wg.Done() }()
			body := api.StagePayloadsRequest{LeaseToken: t.LeaseToken, Payloads: make([]json.RawMessage, len(b))}
			for k, i := range b {
				body.Payloads[k] = *slots[i].data
			}
			var resp api.StagePayloadsResponse
			_, err := w.c.t.do(sctx, http.MethodPost, w.c.path("/workflow-tasks/%d/payloads", t.TaskID), body, &resp)
			if err == nil && len(resp.Payloads) != len(b) {
				err = &APIError{Code: "BAD_RESPONSE", Message: "staging returned a different number of payloads"}
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
					cancel()
				}
				return
			}
			for k, i := range b {
				results[i] = resp.Payloads[k]
			}
		}(b)
	}
	wg.Wait()
	if isRouteMissing(firstErr) {
		// A server without the staging endpoint: send the completion as before.
		w.log.Warn("the server cannot stage payloads (older version); sending the completion as is", "workflow_id", t.Run.WorkflowID)
		return nil, nil
	}
	if firstErr != nil {
		return nil, firstErr
	}
	if err := sctx.Err(); err != nil {
		return nil, err
	}
	staged := 0
	var restore []func()
	for i, sl := range slots {
		if r := results[i]; r.Ref != "" {
			sl, data := sl, *sl.data
			*sl.size = len(data)
			*sl.ref, *sl.data = r.Ref, nil
			restore = append(restore, func() { *sl.data, *sl.ref, *sl.size = data, "", 0 })
			staged++
		}
	}
	w.log.Debug("staged payloads", "workflow_id", t.Run.WorkflowID, "payloads", staged, "batches", len(batches), "took", time.Since(started))
	if staged == 0 {
		return nil, nil
	}
	return func() {
		for _, f := range restore {
			f()
		}
	}, nil
}

// completeTask sends a completion. One with staged references goes to
// /complete-staged; a server without that route (older version, or a rollback) answers
// 404, and the completion is sent again to /complete with the payloads inline. An old
// server would silently ignore the *_ref fields on /complete and commit empty
// payloads, so references are never sent there.
func (w *Worker) completeTask(ctx context.Context, t *api.WorkflowTask, req *api.CompleteWorkflowTaskRequest, undo func()) error {
	if undo != nil {
		_, err := w.c.t.do(ctx, http.MethodPost, w.c.path("/workflow-tasks/%d/complete-staged", t.TaskID), req, nil)
		if !isRouteMissing(err) {
			return err
		}
		w.log.Warn("the server cannot take staged payloads (older version); sending them inline", "workflow_id", t.Run.WorkflowID)
		undo()
	}
	_, err := w.c.t.do(ctx, http.MethodPost, w.c.path("/workflow-tasks/%d/complete", t.TaskID), req, nil)
	return err
}

// isRouteMissing: a 404 from the router (no such route), not a Sutra NOT_FOUND error.
func isRouteMissing(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound && apiErr.Code == "HTTP_ERROR"
}
