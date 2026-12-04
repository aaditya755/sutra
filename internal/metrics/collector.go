package metrics

import (
	"context"
	"log/slog"
	"time"

	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/supervisor"
)

// RunCollector refreshes the database gauges every interval until ctx ends.
func RunCollector(ctx context.Context, db *store.DB, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		supervisor.Beat(ctx)
		if err := collect(ctx, db); err != nil && ctx.Err() == nil {
			log.Warn("metrics collect failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func collect(ctx context.Context, db *store.DB) error {
	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	g, err := db.Gauges(qctx)
	if err != nil {
		return err
	}
	QueueReady.Reset()
	QueueOldest.Reset()
	QueueRunning.Reset()
	for _, q := range g.Queues {
		QueueReady.WithLabelValues(q.NS, q.Queue, q.Kind).Set(float64(q.Ready))
		QueueOldest.WithLabelValues(q.NS, q.Queue, q.Kind).Set(q.OldestReady)
		QueueRunning.WithLabelValues(q.NS, q.Queue, q.Kind).Set(float64(q.Running))
	}
	RunsOpen.Reset()
	for k, n := range g.Open {
		RunsOpen.WithLabelValues(k[0], k[1]).Set(float64(n))
	}
	RunsBlocked.Reset()
	for ns, n := range g.Blocked {
		RunsBlocked.WithLabelValues(ns).Set(float64(n))
	}
	TimerLag.Set(g.TimerLag)
	ScheduleLag.Set(g.ScheduleLag)
	DeadlineLag.Set(g.DeadlineLag)
	ArchiveLag.Set(g.ArchiveLag)
	return nil
}
