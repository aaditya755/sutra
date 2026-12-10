package engine

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// ExportHistory returns what a worker needs to replay one run, as a versioned
// api.HistoryDocument (docs/guides/replay-testing.md). It reads open and closed runs
// from Postgres (one consistent snapshot) and archived runs from their archive file
// in GCS. runID "" = the newest run of the workflow ID (live first, then archived).
// Payloads are resolved, so the document stands on its own.
//
// withInputs keeps step inputs (resolved) for the replay checker's input check.
func (e *Engine) ExportHistory(ctx context.Context, ns, workflowID, runID string, withInputs bool) (*api.HistoryDocument, error) {
	var id *uuid.UUID
	if runID != "" {
		parsed, err := uuid.Parse(runID)
		if err != nil {
			return nil, errf(CodeBadRequest, "bad run_id")
		}
		id = &parsed
	}
	doc := &api.HistoryDocument{Format: api.HistoryFormat, Version: api.HistoryFormatVersion,
		ExportedAt: time.Now().UTC(), Namespace: ns, Steps: []api.Step{}, Signals: []api.Signal{}}
	run, steps, signals, err := e.DB.HistorySnapshot(ctx, ns, workflowID, id)
	switch {
	case err == nil:
		doc.Source, doc.Run, doc.Inputs = api.HistorySourceLive, run.API(), withInputs
		for i := range steps {
			st := steps[i].API()
			if !withInputs {
				st.Input = nil
			}
			doc.Steps = append(doc.Steps, st)
		}
		doc.Signals = append(doc.Signals, signals...)
		items := []*[]byte{(*[]byte)(&doc.Run.Input), (*[]byte)(&doc.Run.Result), (*[]byte)(&doc.Run.State)}
		for i := range doc.Steps {
			items = append(items, (*[]byte)(&doc.Steps[i].Input), (*[]byte)(&doc.Steps[i].Output))
		}
		for i := range doc.Signals {
			items = append(items, (*[]byte)(&doc.Signals[i].Payload))
		}
		if err := e.getAll(ctx, items); err != nil {
			return nil, err
		}
		return doc, nil
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	object, err := e.DB.ArchivedRunObject(ctx, ns, workflowID, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errf(CodeNotFound, "workflow %q run %q not found (live or archived)", workflowID, runID)
	} else if err != nil {
		return nil, err
	}
	archived, err := e.readArchive(ctx, object)
	if err != nil {
		return nil, fmt.Errorf("read archive %s: %w", object, err)
	}
	if archived.Run.WorkflowID != workflowID || (id != nil && archived.Run.RunID != id.String()) {
		return nil, fmt.Errorf("archive %s does not hold run %s of %q", object, runID, workflowID)
	}
	doc.Source, doc.Run, doc.Inputs = api.HistorySourceArchive, archived.Run, withInputs
	for _, st := range archived.Steps {
		st.Heartbeat, st.ActivityOptions = nil, nil // replay never reads them
		if !withInputs {
			st.Input = nil
		}
		doc.Steps = append(doc.Steps, st)
	}
	doc.Signals = append(doc.Signals, archived.Signals...)
	return doc, nil
}

// readArchive reads one archive file (gzip JSON, written by archiveOne).
func (e *Engine) readArchive(ctx context.Context, object string) (*ArchivedDoc, error) {
	if !e.Payloads.HasBucket() {
		return nil, errors.New("the run is archived in GCS but no bucket is configured")
	}
	r, err := e.Payloads.OpenObject(ctx, object)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	zr, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var doc ArchivedDoc
	if err := json.NewDecoder(zr).Decode(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}
