package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/debrajrout/sutra/sdk/api"
)

// BackfillRow is one row of schedule_backfills.
type BackfillRow struct {
	ID            uuid.UUID
	NS            string
	ScheduleID    string
	StartAt       time.Time
	EndAt         time.Time
	MaxConcurrent int
	SkipExisting  bool
	Status        string
	CursorAt      *time.Time
	Total         int
	Started       int
	Skipped       int
	RequestID     string
	Note          string
	CreatedBy     string
	CreatedAt     time.Time
	FinishedAt    *time.Time
	Open          int // open runs of this backfill (reads only)
}

func (b *BackfillRow) API() api.Backfill {
	return api.Backfill{ID: b.ID.String(), ScheduleID: b.ScheduleID, StartAt: b.StartAt, EndAt: b.EndAt,
		MaxConcurrent: b.MaxConcurrent, SkipExisting: b.SkipExisting, Status: b.Status, CursorAt: b.CursorAt,
		Total: b.Total, Started: b.Started, Skipped: b.Skipped, Open: b.Open, Note: b.Note,
		CreatedBy: b.CreatedBy, CreatedAt: b.CreatedAt, FinishedAt: b.FinishedAt}
}

const backfillCols = `id, ns, schedule_id, start_at, end_at, max_concurrent, skip_existing, status, cursor_at,
	total, started, skipped, request_id, note, created_by, created_at, finished_at`

const backfillOpen = `(SELECT count(*) FROM runs r WHERE r.backfill_id = b.id AND r.status IN ('RUNNING', 'QUEUED'))`

func scanBackfill(row pgx.Row, withOpen bool) (*BackfillRow, error) {
	var b BackfillRow
	dest := []any{&b.ID, &b.NS, &b.ScheduleID, &b.StartAt, &b.EndAt, &b.MaxConcurrent, &b.SkipExisting, &b.Status, &b.CursorAt,
		&b.Total, &b.Started, &b.Skipped, &b.RequestID, &b.Note, &b.CreatedBy, &b.CreatedAt, &b.FinishedAt}
	if withOpen {
		dest = append(dest, &b.Open)
	}
	if err := row.Scan(dest...); err != nil {
		return nil, notFound(err)
	}
	return &b, nil
}

// InsertBackfill creates a backfill. If one with the same request ID exists for the
// schedule (a retried call), that one is returned and created is false.
func (t *Tx) InsertBackfill(ctx context.Context, b *BackfillRow) (out *BackfillRow, created bool, err error) {
	out, err = scanBackfill(t.tx.QueryRow(ctx, `INSERT INTO schedule_backfills (id, ns, schedule_id, start_at, end_at,
			max_concurrent, skip_existing, status, total, request_id, note, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (ns, schedule_id, request_id) DO NOTHING RETURNING `+backfillCols,
		b.ID, b.NS, b.ScheduleID, b.StartAt, b.EndAt, b.MaxConcurrent, b.SkipExisting, b.Status, b.Total, b.RequestID, b.Note, b.CreatedBy), false)
	if err == nil {
		return out, true, nil
	}
	if err != ErrNotFound {
		return nil, false, err
	}
	out, err = scanBackfill(t.tx.QueryRow(ctx, `SELECT `+backfillCols+` FROM schedule_backfills
		WHERE ns = $1 AND schedule_id = $2 AND request_id = $3`, b.NS, b.ScheduleID, b.RequestID), false)
	return out, false, err
}

func (db *DB) GetBackfill(ctx context.Context, ns, scheduleID string, id uuid.UUID) (*BackfillRow, error) {
	return scanBackfill(db.Pool.QueryRow(ctx, `SELECT `+backfillCols+`, `+backfillOpen+` FROM schedule_backfills b
		WHERE ns = $1 AND schedule_id = $2 AND id = $3`, ns, scheduleID, id), true)
}

func (db *DB) ListBackfills(ctx context.Context, ns, scheduleID string, limit int) ([]BackfillRow, error) {
	rows, err := db.Pool.Query(ctx, `SELECT `+backfillCols+`, `+backfillOpen+` FROM schedule_backfills b
		WHERE ns = $1 AND schedule_id = $2 ORDER BY created_at DESC LIMIT $3`, ns, scheduleID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BackfillRow{}
	for rows.Next() {
		b, err := scanBackfill(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// LockBackfill locks one backfill for an operator action (cancel).
func (t *Tx) LockBackfill(ctx context.Context, ns, scheduleID string, id uuid.UUID) (*BackfillRow, error) {
	return scanBackfill(t.tx.QueryRow(ctx, `SELECT `+backfillCols+` FROM schedule_backfills
		WHERE ns = $1 AND schedule_id = $2 AND id = $3 FOR UPDATE`, ns, scheduleID, id), false)
}

// ActiveBackfills locks running backfills that no other replica is working on.
func (t *Tx) ActiveBackfills(ctx context.Context, limit int) ([]BackfillRow, error) {
	rows, err := t.tx.Query(ctx, `SELECT `+backfillCols+` FROM schedule_backfills
		WHERE status = 'RUNNING' ORDER BY created_at LIMIT $1 FOR UPDATE SKIP LOCKED`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BackfillRow
	for rows.Next() {
		b, err := scanBackfill(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (t *Tx) OpenBackfillRuns(ctx context.Context, id uuid.UUID) (int, error) {
	var n int
	err := t.tx.QueryRow(ctx, `SELECT count(*) FROM runs WHERE backfill_id = $1 AND status IN ('RUNNING', 'QUEUED')`, id).Scan(&n)
	return n, err
}

func (t *Tx) SaveBackfill(ctx context.Context, b *BackfillRow) error {
	_, err := t.tx.Exec(ctx, `UPDATE schedule_backfills SET status = $2, cursor_at = $3, started = $4, skipped = $5,
		note = $6, finished_at = $7 WHERE id = $1`, b.ID, b.Status, b.CursorAt, b.Started, b.Skipped, b.Note, b.FinishedAt)
	return err
}

// ReadSchedule reads a schedule inside a transaction without locking it.
func (t *Tx) ReadSchedule(ctx context.Context, ns, id string) (*ScheduleRow, error) {
	return scanSchedule(t.tx.QueryRow(ctx, `SELECT `+scheduleCols+` FROM schedules WHERE ns = $1 AND id = $2`, ns, id))
}

// ExistingRun is the newest run (live or archived) that used a workflow ID.
type ExistingRun struct {
	RunID  uuid.UUID
	Status string // run status, or ARCHIVED
}

// ExistingRuns returns, for each workflow ID that was ever used, its newest run.
func (t *Tx) ExistingRuns(ctx context.Context, ns string, workflowIDs []string) (map[string]ExistingRun, error) {
	rows, err := t.tx.Query(ctx, `SELECT DISTINCT ON (workflow_id) workflow_id, run_id, status FROM (
			SELECT workflow_id, run_id, status, created_at FROM runs WHERE ns = $1 AND workflow_id = ANY($2)
			UNION ALL
			SELECT workflow_id, run_id, 'ARCHIVED', created_at FROM archived_runs WHERE ns = $1 AND workflow_id = ANY($2)
		) x ORDER BY workflow_id, created_at DESC`, ns, workflowIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ExistingRun{}
	for rows.Next() {
		var wid string
		var e ExistingRun
		if err := rows.Scan(&wid, &e.RunID, &e.Status); err != nil {
			return nil, err
		}
		out[wid] = e
	}
	return out, rows.Err()
}

// OverlappingBackfill returns a RUNNING backfill of the schedule whose range overlaps [from, to].
func (t *Tx) OverlappingBackfill(ctx context.Context, ns, scheduleID string, from, to time.Time) (*uuid.UUID, error) {
	var id uuid.UUID
	err := t.tx.QueryRow(ctx, `SELECT id FROM schedule_backfills WHERE ns = $1 AND schedule_id = $2 AND status = 'RUNNING'
		AND start_at <= $4 AND end_at >= $3 ORDER BY created_at LIMIT 1`, ns, scheduleID, from, to).Scan(&id)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return &id, err
}
