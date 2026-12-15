package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/debrajrout/sutra/sdk/api"
)

// BulkOp is one row of bulk_operations.
type BulkOp struct {
	ID            uuid.UUID
	NS            string
	Action        string
	Filter        *api.RunFilter
	RunIDs        []uuid.UUID
	Reason        string
	SignalName    *string
	SignalPayload []byte
	SignalBytes   *int
	Status        string
	Total         int
	Succeeded     int
	Skipped       int
	Failed        int
	Rate          float64
	MaxRuns       int
	CreatedBy     string
	CanceledBy    *string
	RequestID     string
	CreatedAt     time.Time
	StartedAt     *time.Time
	FinishedAt    *time.Time
}

// Done reports whether the operation has ended.
func (o *BulkOp) Done() bool {
	return o.Status != api.BulkPending && o.Status != api.BulkRunning
}

// API converts the row; counts are the stored final counts (live counts are added by the caller).
func (o *BulkOp) API() api.BulkOperation {
	out := api.BulkOperation{ID: o.ID.String(), Namespace: o.NS, Action: o.Action, Filter: o.Filter, Reason: o.Reason,
		Status: o.Status, Total: o.Total, Succeeded: o.Succeeded, Skipped: o.Skipped, Failed: o.Failed,
		Rate: o.Rate, MaxRuns: o.MaxRuns, CreatedBy: o.CreatedBy, RequestID: o.RequestID,
		CreatedAt: o.CreatedAt, StartedAt: o.StartedAt, FinishedAt: o.FinishedAt}
	for _, id := range o.RunIDs {
		out.RunIDs = append(out.RunIDs, id.String())
	}
	if o.SignalName != nil {
		out.SignalName = *o.SignalName
	}
	if o.CanceledBy != nil {
		out.CanceledBy = *o.CanceledBy
	}
	return out
}

const bulkCols = `id, ns, action, filter, run_ids, reason, signal_name, signal_payload, signal_bytes, status, total,
	succeeded, skipped, failed, rate, max_runs, created_by, canceled_by, request_id, created_at, started_at, finished_at`

func scanBulkOp(row pgx.Row) (*BulkOp, error) {
	var o BulkOp
	var filter []byte
	if err := row.Scan(&o.ID, &o.NS, &o.Action, &filter, &o.RunIDs, &o.Reason, &o.SignalName, &o.SignalPayload, &o.SignalBytes, &o.Status, &o.Total,
		&o.Succeeded, &o.Skipped, &o.Failed, &o.Rate, &o.MaxRuns, &o.CreatedBy, &o.CanceledBy, &o.RequestID,
		&o.CreatedAt, &o.StartedAt, &o.FinishedAt); err != nil {
		return nil, notFound(err)
	}
	if len(filter) > 0 {
		o.Filter = &api.RunFilter{}
		if err := json.Unmarshal(filter, o.Filter); err != nil {
			return nil, err
		}
	}
	return &o, nil
}

func scanBulkOps(rows pgx.Rows, err error) ([]BulkOp, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BulkOp
	for rows.Next() {
		o, err := scanBulkOp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// ---- reads ----

func (db *DB) GetBulkOp(ctx context.Context, ns string, id uuid.UUID) (*BulkOp, error) {
	return scanBulkOp(db.Pool.QueryRow(ctx, `SELECT `+bulkCols+` FROM bulk_operations WHERE ns = $1 AND id = $2`, ns, id))
}

// ListBulkOps returns a page of a namespace's operations, newest first, after cursor (created_at, id).
func (db *DB) ListBulkOps(ctx context.Context, ns string, after *Cursor, limit int) ([]BulkOp, *Cursor, error) {
	q := &query{}
	q.add("ns = %s", ns)
	if after != nil {
		q.add("(created_at, id) < (%s, %s)", after.time(), after.ID)
	}
	ops, err := scanBulkOps(db.Pool.Query(ctx, `SELECT `+bulkCols+` FROM bulk_operations WHERE `+q.sql()+
		` ORDER BY created_at DESC, id DESC LIMIT `+q.arg(limit+1), q.args...))
	if err != nil || len(ops) <= limit {
		return ops, nil, err
	}
	ops = ops[:limit]
	last := ops[limit-1]
	return ops, &Cursor{Order: "ops", At: last.CreatedAt.UnixMicro(), ID: last.ID}, nil
}

// BulkCounts returns live item counts by status for an operation.
func (db *DB) BulkCounts(ctx context.Context, opID uuid.UUID) (map[string]int, error) {
	return bulkCounts(ctx, db.Pool.Query, opID)
}

func bulkCounts(ctx context.Context, query func(context.Context, string, ...any) (pgx.Rows, error), opID uuid.UUID) (map[string]int, error) {
	rows, err := query(ctx, `SELECT status, count(*) FROM bulk_operation_items WHERE op_id = $1 GROUP BY status`, opID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
	}
	return out, rows.Err()
}

// ListBulkItems returns a page of items in snapshot order after seq (0 = from the start).
func (db *DB) ListBulkItems(ctx context.Context, opID uuid.UUID, status string, afterSeq, limit int) ([]api.BulkItem, int, error) {
	rows, err := db.Pool.Query(ctx, `SELECT seq, run_id, workflow_id, status, error, done_at FROM bulk_operation_items
		WHERE op_id = $1 AND seq > $2 AND ($3 = '' OR status = $3) ORDER BY seq LIMIT $4`, opID, afterSeq, status, limit+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []api.BulkItem{}
	for rows.Next() {
		var it api.BulkItem
		var runID uuid.UUID
		if err := rows.Scan(&it.Seq, &runID, &it.WorkflowID, &it.Status, &it.Error, &it.DoneAt); err != nil {
			return nil, 0, err
		}
		it.RunID = runID.String()
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	next := 0
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].Seq
	}
	return out, next, nil
}

// ActiveBulkOps returns operations that still have work (any namespace that is not being deleted).
func (db *DB) ActiveBulkOps(ctx context.Context, limit int) ([]BulkOp, error) {
	return scanBulkOps(db.Pool.Query(ctx, `SELECT `+bulkCols+` FROM bulk_operations o
		WHERE status IN ('PENDING', 'RUNNING')
			AND NOT EXISTS (SELECT 1 FROM namespaces n WHERE n.name = o.ns AND n.deleting_at IS NOT NULL)
		ORDER BY created_at LIMIT $1`, limit))
}

// ---- writes ----

// FindBulkOpByRequestID finds an operation created by an earlier call with the same request ID.
func (t *Tx) FindBulkOpByRequestID(ctx context.Context, ns, requestID string) (*BulkOp, error) {
	return scanBulkOp(t.tx.QueryRow(ctx, `SELECT `+bulkCols+` FROM bulk_operations WHERE ns = $1 AND request_id = $2`, ns, requestID))
}

// InsertBulkOp inserts the operation row (status PENDING, total 0; see SnapshotBulkItems).
func (t *Tx) InsertBulkOp(ctx context.Context, o *BulkOp) error {
	var filter []byte
	if o.Filter != nil {
		filter, _ = json.Marshal(o.Filter)
	}
	var runIDs []uuid.UUID
	if o.RunIDs != nil {
		runIDs = o.RunIDs
	}
	return t.tx.QueryRow(ctx, `INSERT INTO bulk_operations (id, ns, action, filter, run_ids, reason, signal_name, signal_payload, signal_bytes,
			status, total, rate, max_runs, created_by, request_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'PENDING', 0, $10, $11, $12, $13) RETURNING created_at`,
		o.ID, o.NS, o.Action, filter, runIDs, o.Reason, o.SignalName, o.SignalPayload, o.SignalBytes, o.Rate, o.MaxRuns, o.CreatedBy, o.RequestID).
		Scan(&o.CreatedAt)
}

// SnapshotBulkItems copies the runs the operation acts on into its items, in one
// statement (one consistent snapshot), oldest run first, at most limit rows.
// With a filter: open runs matching it. With run IDs: every listed ID; IDs not found
// in the namespace get an empty workflow ID (they are SKIPPED when processed).
func (t *Tx) SnapshotBulkItems(ctx context.Context, o *BulkOp, limit int) (int, error) {
	var tag pgconn.CommandTag
	var err error
	if o.RunIDs != nil {
		tag, err = t.tx.Exec(ctx, `INSERT INTO bulk_operation_items (op_id, seq, run_id, workflow_id, status)
			SELECT $1, row_number() OVER (ORDER BY r.created_at NULLS LAST, ids.id), ids.id, coalesce(r.workflow_id, ''), 'PENDING'
			FROM unnest($2::uuid[]) AS ids(id) LEFT JOIN runs r ON r.run_id = ids.id AND r.ns = $3`, o.ID, o.RunIDs, o.NS)
	} else {
		f := o.Filter
		if f == nil {
			f = &api.RunFilter{}
		}
		q, ferr := filterQuery(o.NS, f)
		if ferr != nil {
			return 0, ferr
		}
		q.add("status = ANY(%s)", openStatuses)
		opArg := q.arg(o.ID)
		tag, err = t.tx.Exec(ctx, `INSERT INTO bulk_operation_items (op_id, seq, run_id, workflow_id, status)
			SELECT `+opArg+`, row_number() OVER (ORDER BY created_at, run_id), run_id, workflow_id, 'PENDING'
			FROM (SELECT run_id, workflow_id, created_at FROM runs WHERE `+q.sql()+` LIMIT `+q.arg(limit)+`) s`, q.args...)
	}
	if err != nil {
		return 0, err
	}
	n := int(tag.RowsAffected())
	_, err = t.tx.Exec(ctx, `UPDATE bulk_operations SET total = $2 WHERE id = $1`, o.ID, n)
	o.Total = n
	return n, err
}

// ReserveBulkBatch takes the right to process n more items now under the operation's
// rate limit (shared by all replicas). It also moves a PENDING operation to RUNNING.
// It returns false when the operation is not active or the next batch is not due yet
// (wait is then how long until it is).
func (db *DB) ReserveBulkBatch(ctx context.Context, opID uuid.UUID, n int) (ok bool, wait time.Duration, err error) {
	var nextAt, now time.Time
	err = db.Pool.QueryRow(ctx, `UPDATE bulk_operations SET status = 'RUNNING', started_at = coalesce(started_at, now()),
			next_batch_at = greatest(next_batch_at, now()) + make_interval(secs => $2::double precision / rate)
		WHERE id = $1 AND status IN ('PENDING', 'RUNNING') AND next_batch_at <= now()
		RETURNING next_batch_at, now()`, opID, n).Scan(&nextAt, &now)
	if err == nil {
		return true, 0, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, 0, err
	}
	var active bool
	err = db.Pool.QueryRow(ctx, `SELECT status IN ('PENDING', 'RUNNING'), greatest(next_batch_at - now(), '0'::interval)
		FROM bulk_operations WHERE id = $1`, opID).Scan(&active, &wait)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
		return false, -1, nil
	}
	return false, wait, err
}

// BulkItemRow is a claimed item.
type BulkItemRow struct {
	OpID       uuid.UUID
	Seq        int
	RunID      uuid.UUID
	WorkflowID string
	Attempts   int
}

// ClaimBulkItem locks the next PENDING item of a RUNNING operation that no one else
// holds. The lock lasts until the transaction ends, so the caller finishes the item
// in the same transaction. ErrNotFound = nothing left to claim right now.
func (t *Tx) ClaimBulkItem(ctx context.Context, opID uuid.UUID) (*BulkItemRow, error) {
	var it BulkItemRow
	err := t.tx.QueryRow(ctx, `SELECT i.op_id, i.seq, i.run_id, i.workflow_id, i.attempts FROM bulk_operation_items i
		WHERE i.op_id = $1 AND i.status = 'PENDING' AND (i.retry_at IS NULL OR i.retry_at <= now())
			AND EXISTS (SELECT 1 FROM bulk_operations o WHERE o.id = i.op_id AND o.status = 'RUNNING')
		ORDER BY i.seq LIMIT 1 FOR UPDATE OF i SKIP LOCKED`, opID).Scan(&it.OpID, &it.Seq, &it.RunID, &it.WorkflowID, &it.Attempts)
	if err != nil {
		return nil, notFound(err)
	}
	return &it, nil
}

// FinishBulkItem records an item's result.
func (t *Tx) FinishBulkItem(ctx context.Context, opID uuid.UUID, seq int, status, msg string) error {
	_, err := t.tx.Exec(ctx, `UPDATE bulk_operation_items SET status = $3, error = $4, done_at = now()
		WHERE op_id = $1 AND seq = $2`, opID, seq, status, msg)
	return err
}

// RecordBulkItemFailure counts a failed try of a still-PENDING item; after maxAttempts
// it becomes FAILED. Returns true when it became FAILED.
func (db *DB) RecordBulkItemFailure(ctx context.Context, opID uuid.UUID, seq int, msg string, maxAttempts int) (bool, error) {
	var status string
	// Wait 1s, 2s, ... before the next try so a short outage does not use up every try at once.
	err := db.Pool.QueryRow(ctx, `UPDATE bulk_operation_items SET attempts = attempts + 1, error = $3,
			retry_at = now() + make_interval(secs => attempts + 1),
			status = CASE WHEN attempts + 1 >= $4 THEN 'FAILED' ELSE status END,
			done_at = CASE WHEN attempts + 1 >= $4 THEN now() END
		WHERE op_id = $1 AND seq = $2 AND status = 'PENDING' RETURNING status`, opID, seq, msg, maxAttempts).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return status == api.BulkItemFailed, err
}

// FinishBulkOpIfDone marks a RUNNING operation COMPLETED (with its final counts) when
// it has no PENDING items left. Returns true if this call finished it.
func (db *DB) FinishBulkOpIfDone(ctx context.Context, opID uuid.UUID) (bool, error) {
	tag, err := db.Pool.Exec(ctx, `UPDATE bulk_operations o SET status = 'COMPLETED', finished_at = now(),
			succeeded = c.succeeded, skipped = c.skipped, failed = c.failed
		FROM (SELECT count(*) FILTER (WHERE status = 'SUCCEEDED') AS succeeded,
				count(*) FILTER (WHERE status = 'SKIPPED') AS skipped,
				count(*) FILTER (WHERE status = 'FAILED') AS failed
			FROM bulk_operation_items WHERE op_id = $1) c
		WHERE o.id = $1 AND o.status IN ('PENDING', 'RUNNING')
			AND NOT EXISTS (SELECT 1 FROM bulk_operation_items WHERE op_id = $1 AND status = 'PENDING')`, opID)
	return tag.RowsAffected() > 0, err
}

// CancelBulkOp stops an active operation: it becomes CANCELED and every PENDING item
// becomes SKIPPED ("operation canceled"). Items being processed right now finish first
// (their row lock makes this wait), so each item has exactly one result.
// Returns false if the operation had already ended.
func (t *Tx) CancelBulkOp(ctx context.Context, opID uuid.UUID, by string) (bool, error) {
	tag, err := t.tx.Exec(ctx, `UPDATE bulk_operations SET status = 'CANCELED', canceled_by = $2, finished_at = now(),
			started_at = coalesce(started_at, now())
		WHERE id = $1 AND status IN ('PENDING', 'RUNNING')`, opID, by)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if _, err := t.tx.Exec(ctx, `UPDATE bulk_operation_items SET status = 'SKIPPED', error = 'operation canceled', done_at = now()
		WHERE op_id = $1 AND status = 'PENDING'`, opID); err != nil {
		return false, err
	}
	_, err = t.tx.Exec(ctx, `UPDATE bulk_operations o SET succeeded = c.succeeded, skipped = c.skipped, failed = c.failed
		FROM (SELECT count(*) FILTER (WHERE status = 'SUCCEEDED') AS succeeded,
				count(*) FILTER (WHERE status = 'SKIPPED') AS skipped,
				count(*) FILTER (WHERE status = 'FAILED') AS failed
			FROM bulk_operation_items WHERE op_id = $1) c
		WHERE o.id = $1`, opID)
	return true, err
}

// LockBulkOp locks an operation row (for cancel).
func (t *Tx) LockBulkOp(ctx context.Context, ns string, id uuid.UUID) (*BulkOp, error) {
	return scanBulkOp(t.tx.QueryRow(ctx, `SELECT `+bulkCols+` FROM bulk_operations WHERE ns = $1 AND id = $2 FOR UPDATE`, ns, id))
}

// GetBulkOp reads an operation inside a transaction.
func (t *Tx) GetBulkOp(ctx context.Context, id uuid.UUID) (*BulkOp, error) {
	return scanBulkOp(t.tx.QueryRow(ctx, `SELECT `+bulkCols+` FROM bulk_operations WHERE id = $1`, id))
}

// RunsByIDs returns the runs of a namespace with these IDs (any status), oldest first, at most limit.
func (db *DB) RunsByIDs(ctx context.Context, ns string, ids []uuid.UUID, limit int) ([]RunRow, error) {
	return scanRuns(db.Pool.Query(ctx, `SELECT `+runCols+` FROM runs WHERE ns = $1 AND run_id = ANY($2)
		ORDER BY created_at, run_id LIMIT $3`, ns, ids, limit))
}

// CountOpenRuns counts open runs matching f, stopping at limit+1.
func (db *DB) CountOpenRuns(ctx context.Context, ns string, f *api.RunFilter, limit int) (int, bool, error) {
	g := openFilter(f)
	return db.CountRuns(ctx, ns, g, "", limit)
}

// OpenRuns returns the first open runs matching f, oldest first (snapshot order).
func (db *DB) OpenRuns(ctx context.Context, ns string, f *api.RunFilter, limit int) ([]RunRow, error) {
	rows, _, err := db.SearchRuns(ctx, ns, openFilter(f), api.OrderCreatedAsc, nil, limit)
	return rows, err
}

// openFilter narrows f to open runs (keeping BLOCKED, which is always open).
func openFilter(f *api.RunFilter) *api.RunFilter {
	g := api.RunFilter{}
	if f != nil {
		g = *f
	}
	if len(g.Statuses) == 0 {
		g.Statuses = openStatuses
		return &g
	}
	var keep []string
	for _, s := range g.Statuses {
		if s == api.StatusRunning || s == api.StatusQueued || s == api.StatusBlocked {
			keep = append(keep, s)
		}
	}
	if len(keep) == 0 {
		keep = []string{"-none-"} // asked only for closed statuses: nothing is open
	}
	g.Statuses = keep
	return &g
}

// PostponeBulkItem makes a PENDING item wait a moment before it is claimed again,
// without counting a failed try (its run was busy).
func (t *Tx) PostponeBulkItem(ctx context.Context, opID uuid.UUID, seq int, d time.Duration) error {
	_, err := t.tx.Exec(ctx, `UPDATE bulk_operation_items SET retry_at = now() + ($3 * interval '1 millisecond')
		WHERE op_id = $1 AND seq = $2 AND status = 'PENDING'`, opID, seq, d.Milliseconds())
	return err
}

// FindBulkOpByRequestID finds an operation outside a transaction (before uploading payloads).
func (db *DB) FindBulkOpByRequestID(ctx context.Context, ns, requestID string) (*BulkOp, error) {
	return scanBulkOp(db.Pool.QueryRow(ctx, `SELECT `+bulkCols+` FROM bulk_operations WHERE ns = $1 AND request_id = $2`, ns, requestID))
}
