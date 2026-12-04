// Package reaper runs the loop that finds expired leases: tasks whose worker
// died, stalled or stopped heartbeating. Workflow tasks are handed out again;
// activity attempts count as timeouts and follow their retry policy.
package reaper

import (
	"context"
	"log/slog"
	"time"

	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/supervisor"
)

const batchSize = 500

func Run(ctx context.Context, e *engine.Engine, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		supervisor.Beat(ctx)
		ictx, cancel := context.WithTimeout(ctx, time.Minute) // a hung call becomes an error, not a stall
		n, err := e.ReapExpiredLeases(ictx, batchSize)
		cancel()
		if err == nil && n == batchSize && ctx.Err() == nil {
			continue
		}
		if err != nil && ctx.Err() == nil {
			log.Warn("reap expired leases failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
