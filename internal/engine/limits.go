package engine

import (
	"context"

	"github.com/debrajrout/sutra/sdk/api"
)

// SetNamespaceLimits saves a namespace's limits. This replica applies them at once;
// other replicas within SUTRA_LIMITS_CACHE_TTL.
func (e *Engine) SetNamespaceLimits(ctx context.Context, ns string, l api.NamespaceLimits) error {
	if err := e.DB.SetNamespaceLimits(ctx, ns, l); err != nil {
		return err
	}
	e.knownNS.Store(ns, true)
	if e.Limits != nil {
		e.Limits.Invalidate(ns)
	}
	return nil
}

// NamespaceLimitsStatus returns a namespace's limits with its current use.
func (e *Engine) NamespaceLimitsStatus(ctx context.Context, ns string) (*api.NamespaceLimitsStatus, error) {
	snap, err := e.DB.NamespaceLimits(ctx, ns)
	if err != nil {
		return nil, err
	}
	open, err := e.DB.OpenRunCount(ctx, ns)
	if err != nil {
		return nil, err
	}
	rejected, err := e.DB.StartsRejectedToday(ctx, ns)
	if err != nil {
		return nil, err
	}
	return &api.NamespaceLimitsStatus{Namespace: ns, Limits: snap.Limits, OpenRuns: open,
		StorageBytes: snap.StorageBytes, StorageMeasuredAt: snap.StorageMeasuredAt, StartsRejectedToday: rejected}, nil
}
