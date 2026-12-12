package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/debrajrout/sutra/sdk/api"
)

// StepRow is one row of the steps table (the journal).
type StepRow struct {
	RunID           uuid.UUID
	Seq             int
	Kind            string
	Name            string
	Status          string
	Input           []byte
	Output          []byte
	Error           *api.Error
	Options         *api.ActivityOptions
	Attempt         int
	Heartbeat       []byte
	LastHeartbeatAt *time.Time
	FireAt          *time.Time
	SignalID        *int64
	CancelTask      int
	ScheduledTask   int
	SeenTask        *int
	CancelRequested bool
	ChildRunID      *uuid.UUID
	ScheduledAt     time.Time
	StartedAt       *time.Time
	ClosedAt        *time.Time
}

// historyCols is replayCols plus step inputs (history export: the replay checker compares inputs).
const historyCols = stepStart + `input, output, error, NULL::jsonb, attempt, NULL::bytea, ` + stepEnd

func (s *StepRow) API() api.Step {
	out := api.Step{
		CancelTask: s.CancelTask, ScheduledTask: s.ScheduledTask, Seq: s.Seq, Kind: s.Kind, Name: s.Name, Status: s.Status,
		Input: s.Input, Output: s.Output, Error: s.Error, Attempt: s.Attempt,
		Heartbeat: s.Heartbeat, LastHeartbeatAt: s.LastHeartbeatAt, FireAt: s.FireAt,
		ScheduledAt: s.ScheduledAt, StartedAt: s.StartedAt, ClosedAt: s.ClosedAt,
	}
	if s.SignalID != nil {
		out.SignalID = *s.SignalID
	}
	if s.SeenTask != nil {
		out.SeenTask = *s.SeenTask
	}
	out.CancelRequested = s.CancelRequested
	if s.ChildRunID != nil {
		out.ChildRunID = s.ChildRunID.String()
	}
	return out
}

const stepStart = `run_id, seq, kind, name, status, `
const stepCols = stepStart + `input, output, error, options, attempt, heartbeat, ` + stepEnd
const replayCols = stepStart + `NULL::bytea, output, error, NULL::jsonb, attempt, NULL::bytea, ` + stepEnd
const stepEnd = `last_heartbeat_at, fire_at, signal_id, seen_task, scheduled_task, coalesce(cancel_task, 0), cancel_requested, child_run_id,
	scheduled_at, started_at, closed_at`

func scanStep(row pgx.Row) (*StepRow, error) {
	var s StepRow
	var errJSON, optsJSON []byte
	if err := row.Scan(&s.RunID, &s.Seq, &s.Kind, &s.Name, &s.Status, &s.Input, &s.Output, &errJSON, &optsJSON,
		&s.Attempt, &s.Heartbeat, &s.LastHeartbeatAt, &s.FireAt, &s.SignalID, &s.SeenTask, &s.ScheduledTask, &s.CancelTask, &s.CancelRequested, &s.ChildRunID,
		&s.ScheduledAt, &s.StartedAt, &s.ClosedAt); err != nil {
		return nil, notFound(err)
	}
	s.Error = decodeErr(errJSON)
	if len(optsJSON) > 0 {
		var o api.ActivityOptions
		if json.Unmarshal(optsJSON, &o) == nil {
			s.Options = &o
		}
	}
	return &s, nil
}

// Steps returns a run's journal in order.
func (db *DB) Steps(ctx context.Context, runID uuid.UUID) ([]StepRow, error) {
	return db.steps(ctx, runID, stepCols)
}

// TimelineSteps omits payloads and retry options. An expanded row loads those separately.
func (db *DB) TimelineSteps(ctx context.Context, runID uuid.UUID) ([]StepRow, error) {
	return db.steps(ctx, runID, stepStart+`NULL::bytea, NULL::bytea, error, NULL::jsonb, attempt, NULL::bytea, `+stepEnd)
}

func (db *DB) ReadStep(ctx context.Context, runID uuid.UUID, seq int) (*StepRow, error) {
	return scanStep(db.Pool.QueryRow(ctx, `SELECT `+stepCols+` FROM steps WHERE run_id=$1 AND seq=$2`, runID, seq))
}

// ReplaySteps omits inputs, options and heartbeat details from the database transfer.
func (db *DB) ReplaySteps(ctx context.Context, runID uuid.UUID) ([]StepRow, error) {
	return db.steps(ctx, runID, replayCols)
}

// UnseenReplaySteps is ReplaySteps for a sticky worker's partial task: only the steps
// no workflow task has seen yet (open steps, and closed ones whose result is new).
// The filter reads every step row of the run but transfers only these.
func (db *DB) UnseenReplaySteps(ctx context.Context, runID uuid.UUID) ([]StepRow, error) {
	rows, err := db.Pool.Query(ctx, `SELECT `+replayCols+` FROM steps WHERE run_id = $1 AND seen_task IS NULL ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StepRow
	for rows.Next() {
		s, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

func (db *DB) steps(ctx context.Context, runID uuid.UUID, columns string) ([]StepRow, error) {
	rows, err := db.Pool.Query(ctx, `SELECT `+columns+` FROM steps WHERE run_id = $1 ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StepRow
	for rows.Next() {
		s, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

func (t *Tx) GetStep(ctx context.Context, runID uuid.UUID, seq int) (*StepRow, error) {
	return scanStep(t.tx.QueryRow(ctx, `SELECT `+stepCols+` FROM steps WHERE run_id = $1 AND seq = $2 FOR UPDATE`, runID, seq))
}

// InsertActivityStep journals a new activity and queues its first attempt.
func (t *Tx) InsertActivityStep(ctx context.Context, ns string, runID uuid.UUID, seq int, name string, input []byte, opts api.ActivityOptions, traceCtx string, n int) error {
	optsJSON, _ := json.Marshal(opts)
	if _, err := t.tx.Exec(ctx, `INSERT INTO steps (run_id, seq, kind, name, status, input, options, trace_ctx, scheduled_task)
		VALUES ($1, $2, 'activity', $3, 'SCHEDULED', $4, $5, nullif($6, ''), $7)`, runID, seq, name, input, optsJSON, traceCtx, n); err != nil {
		return err
	}
	if _, err := t.tx.Exec(ctx, `INSERT INTO tasks (ns, queue, kind, run_id, seq) VALUES ($1, $2, 'activity', $3, $4)`,
		ns, opts.Queue, runID, seq); err != nil {
		return err
	}
	return t.notify(ctx, ns, opts.Queue, "activity")
}

// NewActivity is one activity to journal with InsertActivitySteps.
type NewActivity struct {
	Seq   int
	Name  string
	Input []byte
	Opts  api.ActivityOptions
}

// InsertActivitySteps journals many activities of one run and queues their first
// attempts: one INSERT for the steps, one for the tasks and one NOTIFY per queue,
// instead of three statements per activity (a workflow that fans out to 1,000
// activities commits in one round of statements).
// traceCtx (W3C traceparent, "" = none) is stored with every step (tracing on).
func (t *Tx) InsertActivitySteps(ctx context.Context, ns string, runID uuid.UUID, acts []NewActivity, traceCtx string, n int) error {
	if len(acts) == 0 {
		return nil
	}
	seqs := make([]int32, len(acts))
	names := make([]string, len(acts))
	inputs := make([][]byte, len(acts))
	opts := make([]string, len(acts))
	queues := make([]string, len(acts))
	keys := map[string]bool{}
	for i, a := range acts {
		b, _ := json.Marshal(a.Opts)
		seqs[i], names[i], inputs[i], opts[i], queues[i] = int32(a.Seq), a.Name, a.Input, string(b), a.Opts.Queue
		keys[notifyKey(ns, a.Opts.Queue, "activity")] = true
	}
	if _, err := t.tx.Exec(ctx, `INSERT INTO steps (run_id, seq, kind, name, status, input, options, trace_ctx, scheduled_task)
		SELECT $1, x.seq, 'activity', x.name, 'SCHEDULED', x.input, x.opts::jsonb, nullif($6, ''), $7
		FROM unnest($2::int[], $3::text[], $4::bytea[], $5::text[]) AS x(seq, name, input, opts)`,
		runID, seqs, names, inputs, opts, traceCtx, n); err != nil {
		return err
	}
	// The per-row trigger fills schedule_deadline from the step inserted above.
	if _, err := t.tx.Exec(ctx, `INSERT INTO tasks (ns, queue, kind, run_id, seq)
		SELECT $1, x.queue, 'activity', $2, x.seq FROM unnest($3::text[], $4::int[]) AS x(queue, seq) ORDER BY x.seq`,
		ns, runID, queues, seqs); err != nil {
		return err
	}
	list := make([]string, 0, len(keys))
	for k := range keys {
		list = append(list, k)
	}
	_, err := t.tx.Exec(ctx, `SELECT pg_notify($1, k) FROM unnest($2::text[]) AS k`, NotifyChannel, list)
	return err
}

// InsertTimerStep journals a timer and schedules it to fire after d.
func (t *Tx) InsertTimerStep(ctx context.Context, ns string, runID uuid.UUID, seq int, name string, d time.Duration, n int) error {
	if _, err := t.tx.Exec(ctx, `INSERT INTO steps (run_id, seq, kind, name, status, fire_at, scheduled_task)
		VALUES ($1, $2, 'timer', $3, 'SCHEDULED', now() + ($4 * interval '1 millisecond'), $5)`, runID, seq, name, d.Milliseconds(), n); err != nil {
		return err
	}
	_, err := t.tx.Exec(ctx, `INSERT INTO tasks (ns, queue, kind, run_id, seq, ready_at)
		VALUES ($1, '', 'timer', $2, $3, now() + ($4 * interval '1 millisecond'))`, ns, runID, seq, d.Milliseconds())
	return err
}

// InsertClosedStep journals a step that finished inside workflow task n (a local
// step or a consumed signal); task n already saw its result.
func (t *Tx) InsertClosedStep(ctx context.Context, runID uuid.UUID, seq int, kind, name string, output []byte, e *api.Error, signalID *int64, n int) error {
	status := api.StepCompleted
	if e != nil {
		status = api.StepFailed
	}
	_, err := t.tx.Exec(ctx, `INSERT INTO steps (run_id, seq, kind, name, status, output, error, signal_id, seen_task, scheduled_task, started_at, closed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9, now(), now())`, runID, seq, kind, name, status, output, encodeErr(e), signalID, n)
	return err
}

// InsertChildStep journals a child workflow start.
func (t *Tx) InsertChildStep(ctx context.Context, runID uuid.UUID, seq int, workflowType string, input []byte, childRunID *uuid.UUID, n int) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO steps (run_id, seq, kind, name, status, input, child_run_id, started_at, scheduled_task)
		VALUES ($1, $2, 'child', $3, 'STARTED', $4, $5, now(), $6)`, runID, seq, workflowType, input, childRunID, n)
	return err
}

// CloseStepIfOpen closes a step only if it is still open. Returns whether it changed.
func (t *Tx) CloseStepIfOpen(ctx context.Context, runID uuid.UUID, seq int, status string, output []byte, e *api.Error) (bool, error) {
	tag, err := t.tx.Exec(ctx, `UPDATE steps SET status = $3, output = $4, error = $5, closed_at = now()
		WHERE run_id = $1 AND seq = $2 AND status NOT IN ('COMPLETED', 'FAILED', 'CANCELED')`, runID, seq, status, output, encodeErr(e))
	return tag.RowsAffected() == 1, err
}

// RecordCancellations preserves command timing even if a step finished between
// polling and commit. One update per batch, none on tasks without cancellation.
func (t *Tx) RecordCancellations(ctx context.Context, runID uuid.UUID, n int, seqs []int) error {
	// An older worker can re-send an unflagged, already delivered child
	// cancellation after upgrade. Do not stamp that retry as its original task.
	_, err := t.tx.Exec(ctx, `UPDATE steps SET cancel_task = $2
        WHERE run_id = $1 AND seq = ANY($3) AND cancel_task IS NULL
        AND (kind <> 'child' OR scheduled_task > 0)`, runID, n, seqs)
	return err
}

func (t *Tx) RequestStepCancel(ctx context.Context, runID uuid.UUID, seq int) error {
	_, err := t.tx.Exec(ctx, `UPDATE steps SET cancel_requested = true WHERE run_id = $1 AND seq = $2`, runID, seq)
	return err
}

// TaskForStep locks the task of an activity or timer step, if it still exists.
func (t *Tx) TaskForStep(ctx context.Context, runID uuid.UUID, seq int) (*TaskRow, error) {
	return scanTask(t.tx.QueryRow(ctx, `SELECT `+taskCols+` FROM tasks WHERE run_id = $1 AND seq = $2 AND kind <> 'workflow' FOR UPDATE`, runID, seq))
}

// MoveUnconsumedSignals moves signals nobody received yet to another run (continue-as-new).
func (t *Tx) MoveUnconsumedSignals(ctx context.Context, from, to uuid.UUID) error {
	_, err := t.tx.Exec(ctx, `UPDATE signals SET run_id = $2, seen_task = NULL WHERE run_id = $1 AND consumed_seq IS NULL`, from, to)
	return err
}

// CloseStep marks a step COMPLETED or FAILED.
func (t *Tx) CloseStep(ctx context.Context, runID uuid.UUID, seq int, output []byte, e *api.Error) error {
	status := api.StepCompleted
	if e != nil {
		status = api.StepFailed
	}
	_, err := t.tx.Exec(ctx, `UPDATE steps SET status = $3, output = $4, error = $5, closed_at = now()
		WHERE run_id = $1 AND seq = $2`, runID, seq, status, output, encodeErr(e))
	return err
}

// MarkStepRetrying puts a failed activity attempt back to SCHEDULED and keeps the last error for visibility.
func (t *Tx) MarkStepRetrying(ctx context.Context, runID uuid.UUID, seq int, e *api.Error) error {
	_, err := t.tx.Exec(ctx, `UPDATE steps SET status = 'SCHEDULED', error = $3 WHERE run_id = $1 AND seq = $2`,
		runID, seq, encodeErr(e))
	return err
}

// Now returns the database clock (the one clock all replicas agree on).
func (t *Tx) Now(ctx context.Context) (time.Time, error) {
	var now time.Time
	err := t.tx.QueryRow(ctx, `SELECT now()`).Scan(&now)
	return now, err
}

// ---- signals ----

// InsertSignal adds a signal to the run's mailbox. Returns false if a signal
// with the same request ID was already stored (a retried call).
func (t *Tx) InsertSignal(ctx context.Context, runID uuid.UUID, name string, payload []byte, requestID *string) (bool, error) {
	tag, err := t.tx.Exec(ctx, `INSERT INTO signals (run_id, name, payload, request_id) VALUES ($1, $2, $3, $4)
		ON CONFLICT (run_id, request_id) WHERE request_id IS NOT NULL DO NOTHING`, runID, name, payload, requestID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ConsumeSignal marks a signal as read at a journal seq and returns its payload.
func (t *Tx) ConsumeSignal(ctx context.Context, runID uuid.UUID, signalID int64, seq int) (name string, payload []byte, err error) {
	err = t.tx.QueryRow(ctx, `UPDATE signals SET consumed_seq = $3 WHERE id = $1 AND run_id = $2 AND consumed_seq IS NULL
		RETURNING name, payload`, signalID, runID, seq).Scan(&name, &payload)
	return name, payload, notFound(err)
}

// AllSignals returns every signal and payload for diagnostics and archival.
func (db *DB) AllSignals(ctx context.Context, runID uuid.UUID) ([]api.Signal, error) {
	return db.ReplaySignals(ctx, runID, false)
}

// ReplaySignals keeps the visibility and order of every signal. Workers that
// support compact polls read consumed payloads from their corresponding steps.
func (db *DB) ReplaySignals(ctx context.Context, runID uuid.UUID, omitConsumedPayloads bool) ([]api.Signal, error) {
	return db.replaySignals(ctx, runID, omitConsumedPayloads, false)
}

// UnseenReplaySignals returns only the signals no workflow task has seen yet (sticky
// workers' partial tasks).
func (db *DB) UnseenReplaySignals(ctx context.Context, runID uuid.UUID) ([]api.Signal, error) {
	return db.replaySignals(ctx, runID, true, true)
}

func (db *DB) replaySignals(ctx context.Context, runID uuid.UUID, omitConsumedPayloads, unseenOnly bool) ([]api.Signal, error) {
	rows, err := db.Pool.Query(ctx, `SELECT id, name, CASE WHEN $2 AND consumed_seq IS NOT NULL THEN NULL ELSE payload END,
		coalesce(seen_task, 0), coalesce(consumed_seq, 0) FROM signals WHERE run_id = $1 AND (NOT $3 OR seen_task IS NULL) ORDER BY id`,
		runID, omitConsumedPayloads, unseenOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Signal{}
	for rows.Next() {
		var s api.Signal
		if err := rows.Scan(&s.ID, &s.Name, &s.Payload, &s.SeenTask, &s.ConsumedSeq); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SetChildRun points a parent's child step at a new run (after the child continued as new).
func (t *Tx) SetChildRun(ctx context.Context, parent uuid.UUID, seq int, child uuid.UUID) error {
	_, err := t.tx.Exec(ctx, `UPDATE steps SET child_run_id = $3 WHERE run_id = $1 AND seq = $2`, parent, seq, child)
	return err
}
