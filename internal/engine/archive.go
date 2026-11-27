package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/supervisor"
	"github.com/debrajrout/sutra/sdk/api"
)

// ArchivedDoc is what one archived run looks like in GCS (gzip JSON). Payloads are
// stored resolved, so the archive does not depend on payload objects that expire.
type ArchivedDoc struct {
	Run     api.Run      `json:"run"`
	Steps   []api.Step   `json:"steps"`
	Signals []api.Signal `json:"signals"`
	Events  []api.Event  `json:"events,omitempty"`
}

// ArchiveExpired scans eligible runs in bounded pages. Failed runs remain in
// Postgres and are retried from the beginning on the next pass.
func (e *Engine) ArchiveExpired(ctx context.Context, batchSize int) (int, error) {
	if batchSize <= 0 {
		return 0, fmt.Errorf("archive batch size must be positive")
	}
	if !e.Payloads.HasBucket() {
		return 0, fmt.Errorf("archive requires a GCS bucket")
	}
	var after time.Time
	var afterID uuid.UUID
	var firstFailure error
	done := 0
	for {
		runs, err := e.DB.ExpiredRuns(ctx, batchSize, after, afterID)
		if err != nil {
			return done, err
		}
		for i := range runs {
			r := &runs[i]
			if err := ctx.Err(); err != nil {
				return done, err
			}
			supervisor.Beat(ctx)
			after, afterID = *r.ClosedAt, r.RunID
			skipped, err := e.withArchiveNamespace(ctx, r.NS, func() error {
				object, err := e.archiveOne(ctx, r)
				if err != nil {
					return err
				}
				return e.DB.InTx(ctx, func(tx *store.Tx) error { return tx.DeleteArchivedRun(ctx, r, object) })
			})
			if skipped {
				continue
			}
			if err != nil {
				metrics.Archived.WithLabelValues("error").Inc()
				e.Log.Warn("archive run failed", "run_id", r.RunID, "error", err)
				if firstFailure == nil {
					firstFailure = fmt.Errorf("archive run %s: %w", r.RunID, err)
				}
			} else {
				metrics.Archived.WithLabelValues("ok").Inc()
				done++
			}
		}
		if len(runs) < batchSize {
			return done, firstFailure
		}
	}
}

func (e *Engine) archiveOne(ctx context.Context, r *store.RunRow) (string, error) {
	doc := ArchivedDoc{Run: r.API(), Steps: []api.Step{}}
	if err := e.ResolveRun(ctx, &doc.Run); err != nil {
		return "", err
	}
	steps, err := e.DB.Steps(ctx, r.RunID)
	if err != nil {
		return "", err
	}
	for i := range steps {
		st := steps[i].API()
		if err := e.ResolveStep(ctx, &st); err != nil {
			return "", err
		}
		doc.Steps = append(doc.Steps, st)
	}
	if doc.Signals, err = e.DB.AllSignals(ctx, r.RunID); err != nil {
		return "", err
	}
	if doc.Events, err = e.DB.AllEvents(ctx, r.RunID); err != nil {
		return "", err
	}
	for i := range doc.Signals {
		if doc.Signals[i].Payload, err = e.get(ctx, doc.Signals[i].Payload); err != nil {
			return "", err
		}
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(doc); err != nil {
		return "", err
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	name := fmt.Sprintf("archive/%s/%s/%s/%s.json.gz", r.NS, r.ClosedAt.UTC().Format("2006-01-02"), r.WorkflowID, r.RunID)
	return name, e.Payloads.PutObject(ctx, name, "application/gzip", buf.Bytes())
}

// PublishArchives uses the committed archive index as a durable publishing queue.
func (e *Engine) PublishArchives(ctx context.Context, batchSize int) error {
	var after uuid.UUID
	var firstFailure error
	for {
		rows, err := e.DB.PendingArchives(ctx, after, batchSize)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			supervisor.Beat(ctx)
			after = row.RunID
			if _, err := e.withArchiveNamespace(ctx, row.Namespace, func() error { return e.publishArchive(ctx, row) }); err != nil {
				e.Log.Warn("publish archive failed", "run_id", row.RunID, "error", err)
				if firstFailure == nil {
					firstFailure = fmt.Errorf("publish archive %s: %w", row.RunID, err)
				}
			}
		}
		if len(rows) < batchSize {
			return firstFailure
		}
	}
}

func (e *Engine) publishArchive(ctx context.Context, row store.PendingArchive) error {
	source, err := e.Payloads.OpenObject(ctx, row.Object)
	if err != nil {
		return err
	}
	defer source.Close()
	reader, err := gzip.NewReader(source)
	if err != nil {
		return err
	}
	defer reader.Close()
	var doc ArchivedDoc
	if err := json.NewDecoder(reader).Decode(&doc); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		return err
	}
	if doc.Run.RunID != row.RunID.String() || doc.Run.ClosedAt == nil {
		return fmt.Errorf("archive source does not match run")
	}
	var buf bytes.Buffer
	if err := writeArchiveParquet(&buf, row.Namespace, &doc); err != nil {
		return err
	}
	name := fmt.Sprintf("analytics/v1/closed_date=%s/%s.parquet", doc.Run.ClosedAt.UTC().Format("2006-01-02"), row.RunID)
	if err := e.Payloads.PutObject(ctx, name, "application/vnd.apache.parquet", buf.Bytes()); err != nil {
		return err
	}
	return e.DB.MarkArchivePublished(ctx, row.RunID, name)
}

func (e *Engine) withArchiveNamespace(ctx context.Context, ns string, fn func() error) (bool, error) {
	closed, err := e.DB.NamespaceClosed(ctx, ns)
	if err != nil || closed {
		return closed, err
	}
	release, err := e.DB.LockNamespace(ctx, ns, false)
	if err != nil {
		return false, err
	}
	defer release()
	closed, err = e.DB.NamespaceClosed(ctx, ns)
	if err != nil || closed {
		return closed, err
	}
	return false, fn()
}
