// Package timers runs the loop that fires due timers (durable sleeps) and closes
// runs that passed their workflow deadline (execution / run timeout).
// Every server replica runs it; runs are locked with SKIP LOCKED so replicas
// never fire the same timer twice.
package timers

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
		// Keep firing while full batches come back (a burst of timers), then wait.
		supervisor.Beat(ctx)
		for ctx.Err() == nil {
			ictx, cancel := context.WithTimeout(ctx, time.Minute) // a hung call becomes an error, not a stall
			n, err := e.FireDueTimers(ictx, batchSize)
			cancel()
			supervisor.Beat(ctx)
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
		// Runs past their execution or run timeout close as TIMED_OUT.
		for ctx.Err() == nil {
			ictx, cancel := context.WithTimeout(ctx, time.Minute)
			n, err := e.FireDeadlines(ictx, batchSize)
			cancel()
			supervisor.Beat(ctx)
			if err != nil {
				if ctx.Err() == nil {
					log.Warn("fire workflow deadlines failed", "error", err)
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
