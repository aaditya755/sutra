// Package scheduler runs the loop that fires due schedules (cron / interval).
// Every server replica runs it; schedules are locked with SKIP LOCKED, and each
// fire's workflow ID is "<schedule id>-<fire time>", so a fire never starts twice.
package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/supervisor"
)

const batchSize = 100

func Run(ctx context.Context, e *engine.Engine, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		supervisor.Beat(ctx)
		for ctx.Err() == nil {
			ictx, cancel := context.WithTimeout(ctx, time.Minute) // a hung call becomes an error, not a stall
			n, err := e.FireDueSchedules(ictx, batchSize)
			cancel()
			supervisor.Beat(ctx)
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
		bctx, bcancel := context.WithTimeout(ctx, time.Minute)
		_, err := e.ProcessBackfills(bctx, 10)
		bcancel()
		if err != nil && ctx.Err() == nil {
			log.Warn("process backfills failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
