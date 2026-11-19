package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// ArchivedDoc is what one archived run looks like in GCS (gzip JSON). Payloads are
// stored resolved, so the archive does not depend on payload objects that expire.
type ArchivedDoc struct {
	Run     api.Run      `json:"run"`
	Steps   []api.Step   `json:"steps"`
	Signals []api.Signal `json:"signals"`
}

// ArchiveExpired moves up to limit closed runs past retention out of Postgres:
// it writes each to GCS (if a bucket is set), records where it went, and deletes it.
// Returns how many runs were archived.
func (e *Engine) ArchiveExpired(ctx context.Context, limit int) (int, error) {
	runs, err := e.DB.ExpiredRuns(ctx, limit)
	if err != nil {
		return 0, err
	}
	done := 0
	for i := range runs {
		r := &runs[i]
		object, err := e.archiveOne(ctx, r)
		if err != nil {
			metrics.Archived.WithLabelValues("error").Inc()
			return done, fmt.Errorf("archive run %s: %w", r.RunID, err)
		}
		if err := e.DB.InTx(ctx, func(tx *store.Tx) error { return tx.DeleteArchivedRun(ctx, r, object) }); err != nil {
			metrics.Archived.WithLabelValues("error").Inc()
			return done, err
		}
		metrics.Archived.WithLabelValues("ok").Inc()
		done++
	}
	return done, nil
}

func (e *Engine) archiveOne(ctx context.Context, r *store.RunRow) (string, error) {
	if !e.Payloads.HasBucket() {
		return "", nil // no bucket (dev): delete without an archive copy
	}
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
