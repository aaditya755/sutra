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
	"github.com/debrajrout/sutra/internal/supervisor"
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
		supervisor.Beat(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		fctx, cancel := context.WithTimeout(ctx, time.Minute) // a hung call becomes an error, not a stall
		_, err := db.FlushUsage(fctx)
		cancel()
		if err != nil && ctx.Err() == nil {
			metrics.UsageFlushErrors.Inc()
			log.Warn("usage flush failed; will retry", "error", err)
		}
	}
}

// RunStorage measures per-namespace storage every interval (0 = never). The replicas
// share one schedule: whichever asks first after the interval has passed does the work.
func RunStorage(ctx context.Context, db *store.DB, interval time.Duration, log *slog.Logger) {
	if interval <= 0 {
		// Switched off by SUTRA_STORAGE_INTERVAL=0. Only old bookkeeping is cleaned up.
		for {
			fctx, cancel := context.WithTimeout(ctx, time.Minute)
			if err := db.ForgetStorageTotals(fctx); err != nil && ctx.Err() == nil {
				log.Warn("storage bookkeeping cleanup failed", "error", err)
			}
			cancel()
			supervisor.Idle(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
			}
		}
	}
	supervisor.Idle(ctx) // waiting for the first measurement is not a stall
	// First measurement shortly after start, so a fresh install shows numbers.
	first := time.NewTimer(min(30*time.Second, interval))
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
	}
	for {
		supervisor.Beat(ctx)
		start := time.Now()
		wait, err := db.MeasureStorageIfDue(ctx, 20*time.Millisecond, interval)
		if err != nil && ctx.Err() == nil {
			log.Warn("storage measurement failed", "error", err)
		} else if ctx.Err() == nil {
			log.Debug("storage measurement checked", "took", time.Since(start), "next_check", wait)
		}
		checkOpenRunDrift(ctx, db, log)
		// The next pass starts a full interval after the last one ended, so a slow pass on
		// a big database never runs back to back. Waiting (up to an hour) is not a stall.
		supervisor.Idle(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(max(wait, time.Second)):
		}
	}
}

// checkOpenRunDrift compares the open-run counter (used by the open-runs limit) with
// the runs table. The counter changes in the same transaction as each run, so any
// difference is a bug: it is logged and exported (alert SutraOpenRunsCounterDrift);
// POST /namespaces/{ns}/limits/recount repairs it.
func checkOpenRunDrift(ctx context.Context, db *store.DB, log *slog.Logger) {
	qctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	drift, err := db.OpenRunDrift(qctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Warn("open-run counter check failed", "error", err)
		}
		return
	}
	metrics.NamespaceOpenRunsDrift.Reset()
	for ns, d := range drift {
		metrics.NamespaceOpenRunsDrift.WithLabelValues(ns).Set(float64(d))
		if d != 0 {
			log.Error("open-run counter differs from the runs table; recount with POST /api/v1/namespaces/{ns}/limits/recount", "ns", ns, "counter_minus_real", d)
		}
	}
}
