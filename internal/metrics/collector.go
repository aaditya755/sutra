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
	lg, err := db.LimitGauges(qctx)
	if err != nil {
		return err
	}
	NamespaceLimit.Reset()
	NamespaceUsage.Reset()
	for _, n := range lg {
		set := func(kind string, v *float64) {
			if v != nil {
				NamespaceLimit.WithLabelValues(n.NS, kind).Set(*v)
			}
		}
		set("start_rate", n.Limits.MaxStartRate)
		set("start_burst", floatPtr(n.Limits.StartBurst))
		set("open_runs", floatPtr(n.Limits.MaxOpenRuns))
		set("storage_bytes", floatPtr(n.Limits.MaxStorageBytes))
		NamespaceUsage.WithLabelValues(n.NS, "open_runs").Set(float64(n.OpenRuns))
		if n.StorageBytes != nil {
			NamespaceUsage.WithLabelValues(n.NS, "storage_bytes").Set(float64(*n.StorageBytes))
		}
	}
	if ts, err := db.HotTableStats(qctx); err == nil {
		for _, s := range ts {
			TableTuples.WithLabelValues(s.Table, "live").Set(float64(s.Live))
			TableTuples.WithLabelValues(s.Table, "dead").Set(float64(s.Dead))
			TableSinceVacuum.WithLabelValues(s.Table).Set(s.SinceAutovacuumSec)
		}
	}
	TimerLag.Set(g.TimerLag)
	ScheduleLag.Set(g.ScheduleLag)
	DeadlineLag.Set(g.DeadlineLag)
	ArchiveLag.Set(g.ArchiveLag)
	return nil
}

func floatPtr[T int | int64](v *T) *float64 {
	if v == nil {
		return nil
	}
	f := float64(*v)
	return &f
}
