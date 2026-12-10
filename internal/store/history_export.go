package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/debrajrout/sutra/sdk/api"
)

// HistorySnapshot reads a run with its journal and signals from one consistent
// snapshot (a read-only REPEATABLE READ transaction), so an open run's task count,
// steps and signals always belong together even while a task completes meanwhile.
// runID nil = the newest run of the workflow ID. ErrNotFound if it is not in Postgres.
func (db *DB) HistorySnapshot(ctx context.Context, ns, workflowID string, runID *uuid.UUID) (*RunRow, []StepRow, []api.Signal, error) {
	tx, err := db.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, nil, nil, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // read-only
	var run *RunRow
	if runID != nil {
		run, err = scanRun(tx.QueryRow(ctx, `SELECT `+runCols+` FROM runs WHERE run_id = $1 AND ns = $2 AND workflow_id = $3`, *runID, ns, workflowID))
	} else {
		run, err = scanRun(tx.QueryRow(ctx, `SELECT `+runCols+` FROM runs WHERE ns = $1 AND workflow_id = $2 ORDER BY created_at DESC LIMIT 1`, ns, workflowID))
	}
	if err != nil {
		return nil, nil, nil, err
	}
	rows, err := tx.Query(ctx, `SELECT `+historyCols+` FROM steps WHERE run_id = $1 ORDER BY seq`, run.RunID)
	if err != nil {
		return nil, nil, nil, err
	}
	var steps []StepRow
	for rows.Next() {
		s, err := scanStep(rows)
		if err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		steps = append(steps, *s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	sigRows, err := tx.Query(ctx, `SELECT id, name, payload, coalesce(seen_task, 0), coalesce(consumed_seq, 0)
		FROM signals WHERE run_id = $1 ORDER BY id`, run.RunID)
	if err != nil {
		return nil, nil, nil, err
	}
	signals, err := pgx.CollectRows(sigRows, func(r pgx.CollectableRow) (api.Signal, error) {
		var s api.Signal
		err := r.Scan(&s.ID, &s.Name, &s.Payload, &s.SeenTask, &s.ConsumedSeq)
		return s, err
	})
	if err != nil {
		return nil, nil, nil, err
	}
	return run, steps, signals, nil
}

// ArchivedRunObject returns the archive file of an archived run (runID nil = the
// newest archived run of the workflow ID). ErrNotFound if there is none.
func (db *DB) ArchivedRunObject(ctx context.Context, ns, workflowID string, runID *uuid.UUID) (string, error) {
	var object *string
	err := db.Pool.QueryRow(ctx, `SELECT object FROM archived_runs WHERE ns = $1 AND workflow_id = $2
		AND ($3::uuid IS NULL OR run_id = $3) ORDER BY closed_at DESC, run_id DESC LIMIT 1`, ns, workflowID, runID).Scan(&object)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (object == nil || *object == "")) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return *object, nil
}
