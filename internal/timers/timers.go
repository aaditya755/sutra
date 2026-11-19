// Package timers runs the loop that fires due timers (durable sleeps).
// Every server replica runs it; runs are locked with SKIP LOCKED so replicas
// never fire the same timer twice.
package timers

import (
	"context"
	"log/slog"
	"time"

	"github.com/debrajrout/sutra/internal/engine"
)

const batchSize = 500

func Run(ctx context.Context, e *engine.Engine, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		// Keep firing while full batches come back (a burst of timers), then wait.
		for ctx.Err() == nil {
			n, err := e.FireDueTimers(ctx, batchSize)
			if err != nil {
				if ctx.Err() == nil {
					log.Warn("fire timers failed", "error", err)
				}
				break
			}
			if n < batchSize/2 {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
