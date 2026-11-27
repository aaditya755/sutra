// Package scheduler runs the loop that fires due schedules (cron / interval).
// Every server replica runs it; schedules are locked with SKIP LOCKED, and each
// fire's workflow ID is "<schedule id>-<fire time>", so a fire never starts twice.
package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/debrajrout/sutra/internal/engine"
)

const batchSize = 100

func Run(ctx context.Context, e *engine.Engine, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		for ctx.Err() == nil {
			n, err := e.FireDueSchedules(ctx, batchSize)
			if err != nil {
				if ctx.Err() == nil {
					log.Warn("fire schedules failed", "error", err)
				}
				break
			}
			if n < batchSize/2 {
				break
			}
		}
		// Backfills start their next runs when there is room under max_concurrent.
		if _, err := e.ProcessBackfills(ctx, 10); err != nil && ctx.Err() == nil {
			log.Warn("process backfills failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
