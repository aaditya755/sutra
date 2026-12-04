// Package archiver runs the retention loop: closed runs older than their
// namespace's retention_days are copied to GCS (archive/<ns>/<closed date>/<workflow id>/<run id>.json.gz),
// recorded in archived_runs, and deleted from Postgres. Only one replica runs it at a
// time (a Postgres advisory lock), so archives are never written twice.
package archiver

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/supervisor"
)

const (
	lockID    = 7233_0002
	batchSize = 200
)

func Run(ctx context.Context, e *engine.Engine, interval time.Duration, log *slog.Logger) {
	if !e.Payloads.HasBucket() {
		supervisor.Idle(ctx) // switched off: no bucket configured
		<-ctx.Done()
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		supervisor.Beat(ctx)
		if err := pass(ctx, e, log); err != nil && ctx.Err() == nil {
			log.Warn("archiver pass failed", "error", err)
		}
		// Waiting for the next pass (SUTRA_ARCHIVE_INTERVAL, possibly long) is not a stall;
		// stall detection covers the passes themselves (a heartbeat per archived run).
		supervisor.Idle(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func pass(ctx context.Context, e *engine.Engine, log *slog.Logger) error {
	conn, err := e.DB.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockID).Scan(&got); err != nil || !got {
		return err // another replica is archiving
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, lockID) //nolint:errcheck

	total, err := e.ArchiveExpired(ctx, batchSize)
	if err := errors.Join(err, e.PublishArchives(ctx, batchSize)); err != nil {
		return err
	}
	metrics.ArchiverLastSuccess.SetToCurrentTime()
	if total > 0 {
		log.Info("archived closed runs past retention", "count", total)
	}
	return nil
}
