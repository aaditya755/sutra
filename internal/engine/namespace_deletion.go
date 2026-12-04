package engine

import (
	"context"
	"errors"
	"github.com/debrajrout/sutra/internal/supervisor"
	"time"
)

func (e *Engine) RunNamespaceDeletions(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		supervisor.Beat(ctx)
		if err := e.deleteNamespaces(ctx); err != nil && ctx.Err() == nil {
			e.Log.Error("namespace deletion pass failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (e *Engine) deleteNamespaces(ctx context.Context) error {
	lctx, cancel := context.WithTimeout(ctx, time.Minute) // a hung call becomes an error, not a stall
	names, err := e.DB.PendingNamespaceDeletions(lctx)
	cancel()
	if err != nil {
		return err
	}
	var failures error
	for _, ns := range names {
		supervisor.Beat(ctx)
		failures = errors.Join(failures, e.deleteNamespace(ctx, ns))
	}
	return failures
}

func (e *Engine) deleteNamespace(ctx context.Context, ns string) error {
	release, err := e.DB.LockNamespace(ctx, ns, true)
	if err != nil {
		return err
	}
	defer release()
	pending, err := e.DB.NamespaceDeletionPending(ctx, ns)
	if err != nil || !pending {
		return err
	}
	if err := e.cleanNamespaceObjects(ctx, ns); err != nil {
		if ctx.Err() != nil {
			return ctx.Err() // restart resumes the job
		}
		e.Log.Error("namespace storage cleanup stopped", "namespace", ns, "error", err)
		return e.DB.FailNamespaceDeletion(ctx, ns, "Storage cleanup stopped. Check bucket access and retention, then retry.")
	}
	if err := e.DB.FinishNamespaceDeletion(ctx, ns); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		e.Log.Error("namespace database cleanup stopped", "namespace", ns, "error", err)
		return e.DB.FailNamespaceDeletion(ctx, ns, "Database cleanup stopped. Retry deletion.")
	}
	return nil
}

func (e *Engine) cleanNamespaceObjects(ctx context.Context, ns string) error {
	if !e.Payloads.HasBucket() {
		external, err := e.DB.NamespaceHasExternalData(ctx, ns)
		if err != nil {
			return err
		}
		if external {
			return errors.New("namespace has external data but no bucket is configured")
		}
		return nil
	}
	objects, err := e.DB.NamespaceArchiveObjects(ctx, ns)
	if err != nil {
		return err
	}
	return e.Payloads.DeleteNamespace(ctx, ns, objects)
}
