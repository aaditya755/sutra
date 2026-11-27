// Package usage runs the loops behind namespace usage: writing the in-memory
// usage counts to Postgres, and measuring each namespace's storage.
// See docs/concepts/usage.md.
package usage

import (
	"context"
	"log/slog"
	"time"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/store"
)

// RunFlusher writes collected usage counts every interval. The server does one
// last flush after shutdown, once all requests have finished.
func RunFlusher(ctx context.Context, db *store.DB, interval time.Duration, log *slog.Logger) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if _, err := db.FlushUsage(ctx); err != nil && ctx.Err() == nil {
			metrics.UsageFlushErrors.Inc()
			log.Warn("usage flush failed; will retry", "error", err)
		}
	}
}

// RunStorage measures per-namespace storage every interval (0 = never).
// Only one replica measures at a time (advisory lock).
func RunStorage(ctx context.Context, db *store.DB, interval time.Duration, log *slog.Logger) {
	if interval <= 0 {
		return
	}
	// First measurement shortly after start, so a fresh install shows numbers.
	first := time.NewTimer(min(30*time.Second, interval))
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
	}
	for {
		start := time.Now()
		if err := db.MeasureStorage(ctx, 20*time.Millisecond); err != nil && ctx.Err() == nil {
			log.Warn("storage measurement failed", "error", err)
		} else if ctx.Err() == nil {
			log.Debug("storage measured", "took", time.Since(start))
		}
		// The next pass starts a full interval after this one ended, so a slow pass on a
		// big database never runs back to back.
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}
