package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/debrajrout/sutra/sdk/api"
)

// RunRow is one row of the runs table.
type RunRow struct {
	RunID             uuid.UUID
	NS                string
	WorkflowID        string
	WorkflowType      string
	Queue             string
	Status            string
	RequestID         *string
	Input             []byte
	Result            []byte
	Error             *api.Error
	TaskError         *api.Error
	TaskCount         int
	ParentRunID       *uuid.UUID
	ParentSeq         *int
	ParentClosePolicy *string
	Tags              map[string]any
	State             []byte
	ReplayAttempts    map[int]int
	Versions          map[string]int
	ConcurrencyKey    *string
	Priority          int
	ContinuedFrom     *uuid.UUID
	ScheduleID        *string
	ScheduledFor      *time.Time
	BackfillID        *uuid.UUID
	Deadline          *time.Time // earliest of ExecutionDeadline and created_at + RunTimeoutMS
	ExecutionDeadline *time.Time
	RunTimeoutMS      *int64
	CreatedAt         time.Time
	ClosedAt          *time.Time
	StickyWorker      *string // worker cache that holds the run after its last task (sticky workers)
	TraceCtx          *string // W3C traceparent of the span that started the run (tracing on)
}

// Open reports whether the run can still change.
func (r *RunRow) Open() bool { return r.Status == api.StatusRunning || r.Status == api.StatusQueued }

func (r *RunRow) API() api.Run {
	out := api.Run{
		RunID:          r.RunID.String(),
		WorkflowID:     r.WorkflowID,
		WorkflowType:   r.WorkflowType,
		Queue:          r.Queue,
		Status:         r.Status,
		Input:          r.Input,
		Result:         r.Result,
		Error:          r.Error,
		TaskError:      r.TaskError,
		Blocked:        r.TaskError != nil && r.TaskError.Type == "NonDeterminism" && r.Open(),
		Tags:           r.Tags,
		State:          r.State,
		Priority:       r.Priority,
		TaskCount:      r.TaskCount,
		ReplayAttempts: r.ReplayAttempts,
		Versions:       r.Versions,
		CreatedAt:      r.CreatedAt,
		ClosedAt:       r.ClosedAt,
	}
	if r.ConcurrencyKey != nil {
		out.ConcurrencyKey = *r.ConcurrencyKey
	}
	if r.ParentRunID != nil {
		out.ParentRunID = r.ParentRunID.String()
	}
	if r.ContinuedFrom != nil {
		out.ContinuedFrom = r.ContinuedFrom.String()
	}
	if r.ScheduleID != nil {
		out.ScheduleID = *r.ScheduleID
	}
	out.ScheduledFor, out.Deadline, out.ExecutionDeadline = r.ScheduledFor, r.Deadline, r.ExecutionDeadline
	if r.BackfillID != nil {
		out.BackfillID = r.BackfillID.String()
	}
	if r.RunTimeoutMS != nil {
		out.RunTimeout = api.Duration(time.Duration(*r.RunTimeoutMS) * time.Millisecond)
	}
	return out
}

const runCols = `run_id, ns, workflow_id, workflow_type, queue, status, request_id,
	input, result, error, task_error, task_count, parent_run_id, parent_seq, parent_close_policy,
	tags, state, versions, concurrency_key, priority, continued_from, schedule_id, created_at, closed_at,
	scheduled_for, backfill_id, deadline, execution_deadline, run_timeout_ms, sticky_worker, trace_ctx, replay_attempts`

// Search responses omit input and result. Avoid reading those potentially large
// values from Postgres when listing runs; scanRun still sees the same columns.
const searchRunCols = `run_id, ns, workflow_id, workflow_type, queue, status, request_id,
	NULL::bytea AS input, NULL::bytea AS result, error, task_error, task_count, parent_run_id, parent_seq, parent_close_policy,
	tags, state, versions, concurrency_key, priority, continued_from, schedule_id, created_at, closed_at,
	scheduled_for, backfill_id, deadline, execution_deadline, run_timeout_ms, sticky_worker, trace_ctx, replay_attempts`

func scanRun(row pgx.Row) (*RunRow, error) {
	var r RunRow
	var errJSON, taskErrJSON, tagsJSON, versionsJSON []byte
	if err := row.Scan(&r.RunID, &r.NS, &r.WorkflowID, &r.WorkflowType, &r.Queue, &r.Status, &r.RequestID,
		&r.Input, &r.Result, &errJSON, &taskErrJSON, &r.TaskCount, &r.ParentRunID, &r.ParentSeq, &r.ParentClosePolicy,
		&tagsJSON, &r.State, &versionsJSON, &r.ConcurrencyKey, &r.Priority, &r.ContinuedFrom, &r.ScheduleID, &r.CreatedAt, &r.ClosedAt,
		&r.ScheduledFor, &r.BackfillID, &r.Deadline, &r.ExecutionDeadline, &r.RunTimeoutMS, &r.StickyWorker, &r.TraceCtx, &r.ReplayAttempts); err != nil {
		return nil, notFound(err)
	}
	r.Error = decodeErr(errJSON)
	r.TaskError = decodeErr(taskErrJSON)
	_ = json.Unmarshal(tagsJSON, &r.Tags)
	_ = json.Unmarshal(versionsJSON, &r.Versions)
	if len(r.Tags) == 0 {
		r.Tags = nil
	}
	if len(r.Versions) == 0 {
		r.Versions = nil
	}
	return &r, nil
}

func decodeErr(b []byte) *api.Error {
	if len(b) == 0 {
		return nil
	}
	var e api.Error
	if json.Unmarshal(b, &e) != nil {
		return &api.Error{Type: "Unknown", Message: string(b)}
	}
	return &e
}

func encodeErr(e *api.Error) []byte {
	if e == nil {
		return nil
	}
	b, _ := json.Marshal(e)
	return b
}

func scanRuns(rows pgx.Rows, err error) ([]RunRow, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunRow
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ---- reads (no transaction needed) ----

func (db *DB) GetRun(ctx context.Context, runID uuid.UUID) (*RunRow, error) {
	return scanRun(db.Pool.QueryRow(ctx, `SELECT `+runCols+` FROM runs WHERE run_id = $1`, runID))
}

// LatestRun returns the newest run for a workflow ID (open or closed).
func (db *DB) LatestRun(ctx context.Context, ns, workflowID string) (*RunRow, error) {
	return scanRun(db.Pool.QueryRow(ctx, `SELECT `+runCols+` FROM runs
		WHERE ns = $1 AND workflow_id = $2 ORDER BY created_at DESC LIMIT 1`, ns, workflowID))
}

// ---- writes ----

func (t *Tx) LockWorkflowStart(ctx context.Context, ns, workflowID string) error {
	_, err := t.tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(jsonb_build_array($1::text, $2::text)::text, 72330013))`, ns, workflowID)
	return err
}

// FindRunByRequestID finds a run created by an earlier start call with the same request ID.
func (t *Tx) FindRunByRequestID(ctx context.Context, ns, workflowID, requestID string) (uuid.UUID, error) {
	var id *uuid.UUID
	err := t.tx.QueryRow(ctx, `SELECT coalesce(
		(SELECT run_id FROM workflow_request_receipts WHERE request_key = sutra_workflow_request_key('start', $1, $2, $3)),
		(SELECT run_id FROM runs WHERE request_id IS NOT NULL
			AND sutra_workflow_request_key('start', ns, workflow_id, request_id) = sutra_workflow_request_key('start', $1, $2, $3)
			ORDER BY created_at DESC LIMIT 1)
	)`, ns, workflowID, requestID).Scan(&id)
	if err != nil {
		return uuid.Nil, err
	}
	if id == nil {
		return uuid.Nil, ErrNotFound
	}
	return *id, nil
}

// OpenRunID returns the RUNNING or QUEUED run of a workflow ID without locking it.
func (t *Tx) OpenRunID(ctx context.Context, ns, workflowID string) (uuid.UUID, error) {
	var id uuid.UUID
	err := t.tx.QueryRow(ctx, `SELECT run_id FROM runs WHERE ns = $1 AND workflow_id = $2 AND status IN ('RUNNING', 'QUEUED')`, ns, workflowID).Scan(&id)
	return id, notFound(err)
}

// LockOpenRun locks the RUNNING or QUEUED run for a workflow ID.
func (t *Tx) LockOpenRun(ctx context.Context, ns, workflowID string) (*RunRow, error) {
	return scanRun(t.tx.QueryRow(ctx, `SELECT `+runCols+` FROM runs
		WHERE ns = $1 AND workflow_id = $2 AND status IN ('RUNNING', 'QUEUED') FOR UPDATE`, ns, workflowID))
}

// LockRun locks one run by ID (any status).
func (t *Tx) LockRun(ctx context.Context, runID uuid.UUID) (*RunRow, error) {
	return scanRun(t.tx.QueryRow(ctx, `SELECT `+runCols+` FROM runs WHERE run_id = $1 FOR UPDATE`, runID))
}

// TryLockRuns locks the given runs that no one else holds.
// Used by background loops so they never wait on API calls.
func (t *Tx) TryLockRuns(ctx context.Context, runIDs []uuid.UUID) (map[uuid.UUID]*RunRow, error) {
	rows, err := scanRuns(t.tx.Query(ctx, `SELECT `+runCols+` FROM runs WHERE run_id = ANY($1)
		ORDER BY run_id FOR UPDATE SKIP LOCKED`, runIDs))
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]*RunRow, len(rows))
	for i := range rows {
		out[rows[i].RunID] = &rows[i]
	}
	return out, nil
}

// LatestClosedRunStatus returns the status of the newest closed run for a workflow ID, or "".
func (t *Tx) LatestClosedRunStatus(ctx context.Context, ns, workflowID string) (string, error) {
	var s string
	err := t.tx.QueryRow(ctx, `SELECT status FROM (
		(SELECT status, created_at, run_id FROM runs WHERE ns = $1 AND workflow_id = $2
			AND closed_at IS NOT NULL ORDER BY created_at DESC, run_id DESC LIMIT 1)
		UNION ALL
		(SELECT status, created_at, run_id FROM archived_runs WHERE ns = $1 AND workflow_id = $2
			ORDER BY created_at DESC, run_id DESC LIMIT 1)
	) latest ORDER BY created_at DESC, run_id DESC LIMIT 1`, ns, workflowID).Scan(&s)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	return s, err
}

// InsertRun creates a run with r.Status (RUNNING or QUEUED).
func (t *Tx) InsertRun(ctx context.Context, r *RunRow) error {
	tags := []byte("{}")
	if len(r.Tags) > 0 {
		tags, _ = json.Marshal(r.Tags)
	}
	// The run deadline counts from the database clock (the one clock all replicas share).
	err := t.tx.QueryRow(ctx, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, request_id, input,
			parent_run_id, parent_seq, parent_close_policy, tags, concurrency_key, priority, continued_from, schedule_id,
			scheduled_for, backfill_id, execution_deadline, run_timeout_ms, deadline, trace_ctx)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20,
			LEAST($19::timestamptz, now() + ($20::bigint * interval '1 millisecond')), $21)
		RETURNING deadline, created_at`,
		r.RunID, r.NS, r.WorkflowID, r.WorkflowType, r.Queue, r.Status, r.RequestID, r.Input,
		r.ParentRunID, r.ParentSeq, r.ParentClosePolicy, tags, r.ConcurrencyKey, r.Priority, r.ContinuedFrom, r.ScheduleID,
		r.ScheduledFor, r.BackfillID, r.ExecutionDeadline, r.RunTimeoutMS, r.TraceCtx).Scan(&r.Deadline, &r.CreatedAt)
	return err
}

// SetRunClosed sets a final status and removes all of the run's remaining tasks.
// It returns how many unfinished activities and timers were dropped (abandoned).
// (Children, parents and concurrency groups are handled by the engine.)
func (t *Tx) SetRunClosed(ctx context.Context, runID uuid.UUID, status string, result []byte, e *api.Error) (activities, timers int, err error) {
	if _, err := t.tx.Exec(ctx, `UPDATE runs SET status = $2, result = $3, error = $4, task_error = NULL,
		closed_at = now(), updated_at = now() WHERE run_id = $1`, runID, status, result, encodeErr(e)); err != nil {
		return 0, 0, err
	}
	err = t.tx.QueryRow(ctx, `WITH d AS (DELETE FROM tasks WHERE run_id = $1 RETURNING kind)
		SELECT count(*) FILTER (WHERE kind = 'activity'), count(*) FILTER (WHERE kind = 'timer') FROM d`, runID).Scan(&activities, &timers)
	return activities, timers, err
}

func (t *Tx) SetRunStatus(ctx context.Context, runID uuid.UUID, status string) error {
	_, err := t.tx.Exec(ctx, `UPDATE runs SET status = $2, updated_at = now() WHERE run_id = $1`, runID, status)
	return err
}

func (t *Tx) SetRunTaskError(ctx context.Context, runID uuid.UUID, e *api.Error) error {
	_, err := t.tx.Exec(ctx, `UPDATE runs SET task_error = $2, sticky_worker = NULL, updated_at = now() WHERE run_id = $1`, runID, encodeErr(e))
	return err
}

// FinishTaskBookkeeping records that workflow task n completed: the task counter,
// which steps and signals it saw first, and the latest tags, state and versions.
// stickyWorker is the worker cache that now holds the run ("" = none).
func (t *Tx) FinishTaskBookkeeping(ctx context.Context, runID uuid.UUID, n int, seenSteps []int, seenSignals []int64, stickyWorker string, attempt int) error {
	if _, err := t.tx.Exec(ctx, `UPDATE runs SET task_count = $2, task_error = NULL, updated_at = now(), sticky_worker = nullif($3, ''),
		replay_attempts = CASE WHEN $4::int > 1 THEN coalesce(replay_attempts, '{}'::jsonb) ||
			jsonb_build_object(($2::int)::text, $4::int) ELSE replay_attempts END
		WHERE run_id = $1`, runID, n, stickyWorker, attempt); err != nil {
		return err
	}
	if len(seenSteps) > 0 {
		if _, err := t.tx.Exec(ctx, `UPDATE steps SET seen_task = $3 WHERE run_id = $1 AND seq = ANY($2) AND seen_task IS NULL`,
			runID, seenSteps, n); err != nil {
			return err
		}
	}
	if len(seenSignals) > 0 {
		if _, err := t.tx.Exec(ctx, `UPDATE signals SET seen_task = $3 WHERE run_id = $1 AND id = ANY($2) AND seen_task IS NULL`,
			runID, seenSignals, n); err != nil {
			return err
		}
	}
	return nil
}

func (t *Tx) SetRunTags(ctx context.Context, runID uuid.UUID, tags map[string]any) error {
	b, _ := json.Marshal(tags)
	_, err := t.tx.Exec(ctx, `UPDATE runs SET tags = $2 WHERE run_id = $1`, runID, b)
	return err
}

func (t *Tx) SetRunState(ctx context.Context, runID uuid.UUID, state []byte) error {
	_, err := t.tx.Exec(ctx, `UPDATE runs SET state = $2 WHERE run_id = $1`, runID, state)
	return err
}

func (t *Tx) SetRunVersion(ctx context.Context, runID uuid.UUID, changeID string, version int) error {
	_, err := t.tx.Exec(ctx, `UPDATE runs SET versions = versions || jsonb_build_object($2::text, $3::bigint) WHERE run_id = $1`,
		runID, changeID, version)
	return err
}

// OpenChildren returns the open child runs of a parent, locked.
func (t *Tx) OpenChildren(ctx context.Context, parent uuid.UUID) ([]RunRow, error) {
	return scanRuns(t.tx.Query(ctx, `SELECT `+runCols+` FROM runs WHERE parent_run_id = $1
		AND status IN ('RUNNING', 'QUEUED') ORDER BY run_id FOR UPDATE`, parent))
}

// ---- concurrency groups ----

// LockGroup locks a concurrency group and returns its limit (-1 = no group row = no limit) and RUNNING count.
func (t *Tx) LockGroup(ctx context.Context, ns, key string) (limit, running int, err error) {
	err = t.tx.QueryRow(ctx, `SELECT max_running FROM concurrency_groups WHERE ns = $1 AND key = $2 FOR UPDATE`, ns, key).Scan(&limit)
	if err == pgx.ErrNoRows {
		limit, err = -1, nil
	}
	if err != nil {
		return 0, 0, err
	}
	err = t.tx.QueryRow(ctx, `SELECT count(*) FROM runs WHERE ns = $1 AND concurrency_key = $2 AND status = 'RUNNING'`, ns, key).Scan(&running)
	return limit, running, err
}

// NextQueued locks and returns up to n QUEUED runs of a group, highest priority then oldest first.
func (t *Tx) NextQueued(ctx context.Context, ns, key string, n int) ([]RunRow, error) {
	return scanRuns(t.tx.Query(ctx, `SELECT `+runCols+` FROM runs WHERE ns = $1 AND concurrency_key = $2 AND status = 'QUEUED'
		ORDER BY priority DESC, created_at LIMIT $3 FOR UPDATE SKIP LOCKED`, ns, key, n))
}

func (t *Tx) UpsertGroup(ctx context.Context, ns, key string, maxRunning int) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO concurrency_groups (ns, key, max_running) VALUES ($1, $2, $3)
		ON CONFLICT (ns, key) DO UPDATE SET max_running = $3, updated_at = now()`, ns, key, maxRunning)
	return err
}

func (db *DB) ListGroups(ctx context.Context, ns string) ([]api.ConcurrencyGroup, error) {
	rows, err := db.Pool.Query(ctx, `SELECT g.key, g.max_running,
			(SELECT count(*) FROM runs r WHERE r.ns = g.ns AND r.concurrency_key = g.key AND r.status = 'RUNNING'),
			(SELECT count(*) FROM runs r WHERE r.ns = g.ns AND r.concurrency_key = g.key AND r.status = 'QUEUED')
		FROM concurrency_groups g WHERE g.ns = $1 ORDER BY g.key`, ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.ConcurrencyGroup{}
	for rows.Next() {
		var g api.ConcurrencyGroup
		if err := rows.Scan(&g.Key, &g.MaxRunning, &g.Running, &g.Queued); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// DueDeadlineRuns returns open runs whose deadline has passed, most overdue first.
func (db *DB) DueDeadlineRuns(ctx context.Context, limit int) ([]uuid.UUID, error) {
	return collectUUIDs(db.Pool.Query(ctx, `SELECT run_id FROM runs WHERE deadline <= now() AND status IN ('RUNNING', 'QUEUED')
		ORDER BY deadline LIMIT $1`, limit))
}

// FindSignalByRequestID finds the run of a workflow ID that already holds a signal with
// this request ID (a retried call), and whether that run was started by the same request.
func (t *Tx) FindSignalByRequestID(ctx context.Context, ns, workflowID, requestID string) (uuid.UUID, bool, error) {
	var id uuid.UUID
	var started bool
	err := t.tx.QueryRow(ctx, `SELECT run_id, started FROM workflow_request_receipts
		WHERE request_key = sutra_workflow_request_key('signal_with_start', $1, $2, $3)`, ns, workflowID, requestID).Scan(&id, &started)
	if err != pgx.ErrNoRows {
		return id, started, err
	}
	err = t.tx.QueryRow(ctx, `SELECT r.run_id, coalesce(r.request_id = $3, false) FROM runs r
		JOIN signals s ON s.run_id = r.run_id AND s.request_id = $3
		WHERE r.ns = $1 AND r.workflow_id = $2 ORDER BY r.created_at DESC LIMIT 1`, ns, workflowID, requestID).Scan(&id, &started)
	return id, started, notFound(err)
}

func (t *Tx) RecordSignalWithStartRequest(ctx context.Context, ns, workflowID, requestID string, runID uuid.UUID, started bool) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO workflow_request_receipts (request_key, ns, run_id, started)
		VALUES (sutra_workflow_request_key('signal_with_start', $1, $2, $3), $1, $4, $5)
		ON CONFLICT (request_key) DO NOTHING`, ns, workflowID, requestID, runID, started)
	return err
}

// RunExists reports whether a run row exists (without locking it).
func (t *Tx) RunExists(ctx context.Context, runID uuid.UUID) (bool, error) {
	var ok bool
	err := t.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM runs WHERE run_id = $1)`, runID).Scan(&ok)
	return ok, err
}

// SetRunsStatus sets the status of many runs in one statement.
func (t *Tx) SetRunsStatus(ctx context.Context, runIDs []uuid.UUID, status string) error {
	_, err := t.tx.Exec(ctx, `UPDATE runs SET status = $2, updated_at = now() WHERE run_id = ANY($1)`, runIDs, status)
	return err
}
