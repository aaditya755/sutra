package store

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/debrajrout/sutra/sdk/api"
)

// NotifyChannel is the Postgres LISTEN/NOTIFY channel that wakes long polls.
// The payload is "<ns>|<queue>|<kind>".
const NotifyChannel = "sutra_tasks"

func notifyKey(ns, queue, kind string) string { return ns + "|" + queue + "|" + kind }

func (t *Tx) notify(ctx context.Context, ns, queue, kind string) error {
	_, err := t.tx.Exec(ctx, `SELECT pg_notify($1, $2)`, NotifyChannel, notifyKey(ns, queue, kind))
	return err
}

// TaskRow is one row of the tasks table.
type TaskRow struct {
	ID               int64
	NS               string
	Queue            string
	Kind             string
	RunID            uuid.UUID
	Seq              int
	Attempt          int
	Rerun            bool
	LeaseToken       *uuid.UUID
	LeaseExpiresAt   *time.Time
	AttemptDeadline  *time.Time
	HeartbeatMS      *int64
	ScheduleDeadline *time.Time
	ReadyAt          time.Time
	LeaseOwner       string
	ClaimedAt        *time.Time
	LastWorker       string
}

const taskCols = `id, ns, queue, kind, run_id, seq, attempt, rerun, lease_token, lease_expires_at, attempt_deadline, heartbeat_ms, schedule_deadline,
	ready_at, coalesce(lease_owner, ''), claimed_at, coalesce(last_worker, '')`

func scanTask(row pgx.Row) (*TaskRow, error) {
	var t TaskRow
	if err := row.Scan(&t.ID, &t.NS, &t.Queue, &t.Kind, &t.RunID, &t.Seq, &t.Attempt, &t.Rerun,
		&t.LeaseToken, &t.LeaseExpiresAt, &t.AttemptDeadline, &t.HeartbeatMS, &t.ScheduleDeadline,
		&t.ReadyAt, &t.LeaseOwner, &t.ClaimedAt, &t.LastWorker); err != nil {
		return nil, notFound(err)
	}
	return &t, nil
}

// TaskRunID looks up which run a task belongs to, without locking.
func (t *Tx) TaskRunID(ctx context.Context, ns string, taskID int64) (uuid.UUID, error) {
	var id uuid.UUID
	err := t.tx.QueryRow(ctx, `SELECT run_id FROM tasks WHERE id = $1 AND ns = $2`, taskID, ns).Scan(&id)
	return id, notFound(err)
}

// Lock before testing wall time: waiting for a row lock can cross the lease deadline.
// Activity claims already cap lease_expires_at at the attempt deadline.
const liveLease = `WITH locked AS MATERIALIZED (
    SELECT * FROM tasks WHERE id = $1 AND ns = $2 AND lease_token = $3 FOR UPDATE
), live AS (
    SELECT * FROM locked WHERE lease_expires_at > clock_timestamp() AND (schedule_deadline IS NULL OR schedule_deadline > clock_timestamp())
)`

// LockLeasedTask locks a task only if the caller still holds its lease (fencing).
func (t *Tx) LockLeasedTask(ctx context.Context, ns string, taskID int64, token uuid.UUID) (*TaskRow, error) {
	return scanTask(t.tx.QueryRow(ctx, liveLease+` SELECT `+taskCols+` FROM live`, taskID, ns, token))
}

// EnqueueWorkflowTask makes sure the run has a workflow task. If one is already
// leased by a worker, it is flagged to run again once that worker finishes.
func (t *Tx) EnqueueWorkflowTask(ctx context.Context, ns, queue string, runID uuid.UUID) error {
	if _, err := t.tx.Exec(ctx, `INSERT INTO tasks (ns, queue, kind, run_id) VALUES ($1, $2, 'workflow', $3)
		ON CONFLICT (run_id) WHERE kind = 'workflow'
		DO UPDATE SET rerun = tasks.rerun OR tasks.lease_token IS NOT NULL`, ns, queue, runID); err != nil {
		return err
	}
	return t.notify(ctx, ns, queue, "workflow")
}

// EnqueueWorkflowTasks is EnqueueWorkflowTask for many runs at once (e.g. a burst of
// timers firing): one INSERT for all runs and one NOTIFY per queue, instead of two
// statements per run. Runs are inserted in run_id order so concurrent callers lock
// task rows in the same order.
func (t *Tx) EnqueueWorkflowTasks(ctx context.Context, runs []*RunRow) error {
	if len(runs) == 0 {
		return nil
	}
	seen := make(map[uuid.UUID]bool, len(runs))
	nss, queues := make([]string, 0, len(runs)), make([]string, 0, len(runs))
	ids := make([]uuid.UUID, 0, len(runs))
	keys := map[string]bool{}
	for _, r := range runs {
		if seen[r.RunID] {
			continue
		}
		seen[r.RunID] = true
		nss, queues, ids = append(nss, r.NS), append(queues, r.Queue), append(ids, r.RunID)
		keys[notifyKey(r.NS, r.Queue, "workflow")] = true
	}
	if _, err := t.tx.Exec(ctx, `INSERT INTO tasks (ns, queue, kind, run_id)
		SELECT x.ns, x.queue, 'workflow', x.run_id FROM unnest($1::text[], $2::text[], $3::uuid[]) AS x(ns, queue, run_id)
		ORDER BY x.run_id
		ON CONFLICT (run_id) WHERE kind = 'workflow'
		DO UPDATE SET rerun = tasks.rerun OR tasks.lease_token IS NOT NULL`, nss, queues, ids); err != nil {
		return err
	}
	list := make([]string, 0, len(keys))
	for k := range keys {
		list = append(list, k)
	}
	_, err := t.tx.Exec(ctx, `SELECT pg_notify($1, k) FROM unnest($2::text[]) AS k`, NotifyChannel, list)
	return err
}

// FinishWorkflowTask is called when a worker completes a workflow task.
// If something new happened meanwhile (rerun), the task is queued again; otherwise it is removed.
// The rerun flag is read from the row (not task), because commands applied in this
// same transaction may have set it (e.g. a child that failed to start wakes its parent).
func (t *Tx) FinishWorkflowTask(ctx context.Context, task *TaskRow) error {
	tag, err := t.tx.Exec(ctx, `UPDATE tasks SET lease_token = NULL, lease_owner = NULL, lease_expires_at = NULL,
		rerun = false, attempt = 1, ready_at = now() WHERE id = $1 AND rerun`, task.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return t.notify(ctx, task.NS, task.Queue, "workflow")
	}
	_, err = t.tx.Exec(ctx, `DELETE FROM tasks WHERE id = $1`, task.ID)
	return err
}

// RequeueTask clears the lease and makes the task ready after delay.
// bumpAttempt counts it as a failed attempt.
func (t *Tx) RequeueTask(ctx context.Context, task *TaskRow, delay time.Duration, bumpAttempt bool) error {
	inc := 0
	if bumpAttempt {
		inc = 1
	}
	var readyMS int64
	if err := t.tx.QueryRow(ctx, `UPDATE tasks SET lease_token = NULL, lease_owner = NULL, lease_expires_at = NULL,
		attempt_deadline = NULL, attempt = attempt + $2, ready_at = now() + ($3 * interval '1 millisecond'),
		last_attempt_at = CASE WHEN $2 > 0 THEN now() ELSE last_attempt_at END
		WHERE id = $1 RETURNING ceil(extract(epoch FROM ready_at) * 1000)::bigint`, task.ID, inc, delay.Milliseconds()).Scan(&readyMS); err != nil {
		return notFound(err)
	}
	if delay <= 0 {
		return t.notify(ctx, task.NS, task.Queue, task.Kind)
	}
	// A delayed task (retry backoff): the notify carries the ready time, so every
	// replica wakes one poller exactly then instead of at its next 1s recheck.
	_, err := t.tx.Exec(ctx, `SELECT pg_notify($1, $2)`, NotifyChannel,
		notifyKey(task.NS, task.Queue, task.Kind)+"|"+strconv.FormatInt(readyMS, 10))
	return err
}

func (t *Tx) DeleteTask(ctx context.Context, taskID int64) error {
	_, err := t.tx.Exec(ctx, `DELETE FROM tasks WHERE id = $1`, taskID)
	return err
}

// ---- claiming (used by long polls) ----

// ClaimWorkflowTask leases the oldest ready workflow task on a queue, or returns ErrNotFound.
func (db *DB) ClaimWorkflowTask(ctx context.Context, ns, queue, worker string, lease time.Duration) (*TaskRow, error) {
	return scanTask(db.Pool.QueryRow(ctx, `UPDATE tasks SET lease_token = gen_random_uuid(), lease_owner = $3,
			lease_expires_at = now() + ($4 * interval '1 millisecond'), claimed_at = now(), last_worker = $3
		WHERE id = (SELECT id FROM tasks WHERE ns = $1 AND queue = $2 AND kind = 'workflow'
			AND lease_token IS NULL AND ready_at <= now() ORDER BY ready_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+taskCols, ns, queue, worker, lease.Milliseconds()))
}

// ClaimedActivity is an activity task plus what the worker needs to run it.
type ClaimedActivity struct {
	Task         TaskRow
	WorkflowID   string
	WorkflowType string
	Name         string
	Input        []byte
	Heartbeat    []byte
	Options      api.ActivityOptions
}

// DefaultStartToClose is used when an activity sets neither start-to-close nor a heartbeat timeout.
const DefaultStartToClose = 10 * time.Minute

// ClaimActivityTask leases the oldest ready activity task on a queue, or returns ErrNotFound.
// The lease lasts until the first heartbeat is due (or the end of the attempt if there is no heartbeat timeout).
func (db *DB) ClaimActivityTask(ctx context.Context, ns, queue, worker string) (*ClaimedActivity, error) {
	var out *ClaimedActivity
	err := db.InTx(ctx, func(t *Tx) error {
		limited, err := t.takeQueueSlot(ctx, ns, queue)
		if err != nil {
			return err
		}
		var id int64
		var runID uuid.UUID
		var seq int
		err = t.tx.QueryRow(ctx, `SELECT id, run_id, seq FROM tasks WHERE ns = $1 AND queue = $2 AND kind = 'activity'
			AND lease_token IS NULL AND ready_at <= now() AND (schedule_deadline IS NULL OR schedule_deadline > now()) ORDER BY ready_at LIMIT 1 FOR UPDATE SKIP LOCKED`,
			ns, queue).Scan(&id, &runID, &seq)
		if err != nil {
			return notFound(err)
		}
		if limited != nil {
			if err := limited(); err != nil {
				return err
			}
		}
		c := ClaimedActivity{}
		var optsJSON []byte
		if err := t.tx.QueryRow(ctx, `SELECT s.name, s.input, s.heartbeat, s.options, r.workflow_id, r.workflow_type
			FROM steps s JOIN runs r USING (run_id) WHERE s.run_id = $1 AND s.seq = $2`, runID, seq).
			Scan(&c.Name, &c.Input, &c.Heartbeat, &optsJSON, &c.WorkflowID, &c.WorkflowType); err != nil {
			return err
		}
		_ = json.Unmarshal(optsJSON, &c.Options)
		stc := c.Options.StartToClose.D()
		if stc <= 0 && c.Options.HeartbeatTimeout.D() <= 0 {
			stc = DefaultStartToClose
		}
		var stcMS, hbMS *int64
		if stc > 0 {
			v := stc.Milliseconds()
			stcMS = &v
		}
		if hb := c.Options.HeartbeatTimeout.D(); hb > 0 {
			v := hb.Milliseconds()
			hbMS = &v
		}
		task, err := scanTask(t.tx.QueryRow(ctx, `UPDATE tasks SET lease_token = gen_random_uuid(), lease_owner = $2,
				claimed_at = now(), last_worker = $2,
				attempt_deadline = LEAST(schedule_deadline, now() + ($3::bigint * interval '1 millisecond')),
				heartbeat_ms = $4::bigint,
				lease_expires_at = LEAST(schedule_deadline, now() + ($3::bigint * interval '1 millisecond'), now() + ($4::bigint * interval '1 millisecond'))
			WHERE id = $1 AND (schedule_deadline IS NULL OR schedule_deadline > clock_timestamp()) RETURNING `+taskCols, id, worker, stcMS, hbMS))
		if err != nil {
			return err
		}
		if _, err := t.tx.Exec(ctx, `UPDATE steps SET status = 'STARTED', attempt = $3, started_at = now()
			WHERE run_id = $1 AND seq = $2`, runID, seq, task.Attempt); err != nil {
			return err
		}
		c.Task = *task
		t.Count(ns, api.UsageActivityAttempts, 1)
		out = &c
		return nil
	})
	return out, err
}

// takeQueueSlot applies the queue's limits (if it has a queues row). It returns
// ErrNotFound when the queue is paused, full or over its rate, and otherwise a
// function to call once a task was found (it spends one rate token).
func (t *Tx) takeQueueSlot(ctx context.Context, ns, queue string) (func() error, error) {
	var paused bool
	var maxRunning *int
	var maxRate *float64
	var burst int
	var tokens float64
	err := t.tx.QueryRow(ctx, `SELECT paused, max_running, max_rate, burst,
			LEAST(burst::float8, tokens + COALESCE(max_rate, 0) * extract(epoch FROM now() - tokens_at))
		FROM queues WHERE ns = $1 AND name = $2 FOR UPDATE`, ns, queue).Scan(&paused, &maxRunning, &maxRate, &burst, &tokens)
	if err == pgx.ErrNoRows {
		return nil, nil // no limits on this queue
	}
	if err != nil {
		return nil, err
	}
	if paused {
		return nil, ErrNotFound
	}
	if maxRunning != nil {
		var running int
		if err := t.tx.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE ns = $1 AND queue = $2 AND kind = 'activity'
			AND lease_token IS NOT NULL`, ns, queue).Scan(&running); err != nil {
			return nil, err
		}
		if running >= *maxRunning {
			return nil, ErrNotFound
		}
	}
	if maxRate == nil {
		return nil, nil
	}
	if tokens < 1 {
		return nil, ErrNotFound
	}
	return func() error {
		_, err := t.tx.Exec(ctx, `UPDATE queues SET tokens = $3 - 1, tokens_at = now() WHERE ns = $1 AND name = $2`, ns, queue, tokens)
		return err
	}, nil
}

func (db *DB) GetQueue(ctx context.Context, ns, name string) (*api.QueueSettings, error) {
	q := api.QueueSettings{Name: name}
	err := db.Pool.QueryRow(ctx, `SELECT max_running, max_rate, burst, paused FROM queues WHERE ns = $1 AND name = $2`, ns, name).
		Scan(&q.MaxRunning, &q.MaxRate, &q.Burst, &q.Paused)
	if err == pgx.ErrNoRows {
		return &q, nil
	}
	return &q, err
}

func (db *DB) PutQueue(ctx context.Context, ns string, q api.QueueSettings) error {
	if q.Burst < 1 {
		q.Burst = 1
	}
	_, err := db.Pool.Exec(ctx, `INSERT INTO queues (ns, name, max_running, max_rate, burst, tokens, paused) VALUES ($1, $2, $3, $4, $5::int, $5::float8, $6)
		ON CONFLICT (ns, name) DO UPDATE SET max_running = $3, max_rate = $4, burst = $5::int, paused = $6, updated_at = now()`,
		ns, q.Name, q.MaxRunning, q.MaxRate, q.Burst, q.Paused)
	if err == nil {
		_, err = db.Pool.Exec(ctx, `SELECT pg_notify($1, $2)`, NotifyChannel, notifyKey(ns, q.Name, "activity"))
	}
	return err
}

// HeartbeatWorkflowTask extends a workflow task's lease while slow workflow code runs.
func (db *DB) HeartbeatWorkflowTask(ctx context.Context, ns string, taskID int64, token uuid.UUID, lease time.Duration) error {
	tag, err := db.Pool.Exec(ctx, liveLease+` UPDATE tasks SET lease_expires_at = clock_timestamp() + ($4::bigint * interval '1 millisecond')
		WHERE id IN (SELECT id FROM live) AND kind = 'workflow'`, taskID, ns, token, lease.Milliseconds())
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNotFound
	}
	return err
}

// RetryWorkflowTaskNow makes a run's waiting workflow task ready at once (e.g. after a fix was deployed).
func (t *Tx) RetryWorkflowTaskNow(ctx context.Context, ns, queue string, runID uuid.UUID) error {
	if _, err := t.tx.Exec(ctx, `UPDATE tasks SET ready_at = now(), attempt = 1 WHERE run_id = $1 AND kind = 'workflow' AND lease_token IS NULL`, runID); err != nil {
		return err
	}
	return t.notify(ctx, ns, queue, "workflow")
}

// Heartbeat extends an activity's lease and saves its progress details. It returns
// whether the workflow asked to cancel the activity, or ErrNotFound if the caller
// no longer holds the lease.
func (db *DB) Heartbeat(ctx context.Context, ns string, taskID int64, token uuid.UUID, details []byte) (bool, error) {
	var cancel bool
	err := db.InTx(ctx, func(t *Tx) error {
		var runID uuid.UUID
		var seq int
		err := t.tx.QueryRow(ctx, liveLease+` UPDATE tasks SET lease_expires_at =
				LEAST(schedule_deadline, COALESCE(attempt_deadline, 'infinity'),
				      COALESCE(clock_timestamp() + (heartbeat_ms * interval '1 millisecond'), attempt_deadline))
			WHERE id IN (SELECT id FROM live) AND kind = 'activity' RETURNING run_id, seq`,
			taskID, ns, token).Scan(&runID, &seq)
		if err != nil {
			return notFound(err)
		}
		t.Count(ns, api.UsageActivityHeartbeats, 1)
		return t.tx.QueryRow(ctx, `UPDATE steps SET heartbeat = COALESCE($3, heartbeat), last_heartbeat_at = now()
			WHERE run_id = $1 AND seq = $2 RETURNING cancel_requested`, runID, seq, details).Scan(&cancel)
	})
	return cancel, err
}

// ReleaseTask gives a leased task back without counting a failed attempt (worker shutting down).
func (db *DB) ReleaseTask(ctx context.Context, ns string, taskID int64, token uuid.UUID) error {
	return db.InTx(ctx, func(t *Tx) error {
		task, err := scanTask(t.tx.QueryRow(ctx, liveLease+` UPDATE tasks SET lease_token = NULL, lease_owner = NULL,
				lease_expires_at = NULL, attempt_deadline = NULL, ready_at = now()
			WHERE id IN (SELECT id FROM live) RETURNING `+taskCols, taskID, ns, token))
		if err != nil {
			return err
		}
		ev := Event{NS: task.NS, RunID: task.RunID, Type: api.EventWorkflowTaskReleased, Attempt: Ptr(task.Attempt), Worker: StrPtr(task.LastWorker)}
		if task.Kind == "activity" {
			ev.Type, ev.Seq = api.EventActivityReleased, Ptr(task.Seq)
		}
		t.AddEvent(ev)
		if task.Kind == "activity" {
			if _, err := t.tx.Exec(ctx, `UPDATE steps SET status = 'SCHEDULED' WHERE run_id = $1 AND seq = $2`, task.RunID, task.Seq); err != nil {
				return err
			}
		}
		return t.notify(ctx, task.NS, task.Queue, task.Kind)
	})
}

// ---- background loops ----

// DueTimerRuns returns runs that have at least one timer due now.
func (db *DB) DueTimerRuns(ctx context.Context, limit int) ([]uuid.UUID, error) {
	return collectUUIDs(db.Pool.Query(ctx, `SELECT DISTINCT run_id FROM (
		SELECT run_id FROM tasks WHERE kind = 'timer' AND ready_at <= now() ORDER BY ready_at LIMIT $1) t`, limit))
}

// FireDueTimers completes due timer steps for the given (already locked) runs and
// returns how many fired. The caller enqueues workflow tasks.
func (t *Tx) FireDueTimers(ctx context.Context, runIDs []uuid.UUID, nsOf map[uuid.UUID]string) ([]uuid.UUID, error) {
	rows, err := t.tx.Query(ctx, `WITH fired AS (
			DELETE FROM tasks WHERE kind = 'timer' AND run_id = ANY($1) AND ready_at <= now() RETURNING run_id, seq)
		UPDATE steps s SET status = 'COMPLETED', closed_at = now()
		FROM fired f WHERE s.run_id = f.run_id AND s.seq = f.seq RETURNING s.run_id, s.seq, s.name, s.fire_at`, runIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		var seq int
		var name string
		var fireAt *time.Time
		if err := rows.Scan(&id, &seq, &name, &fireAt); err != nil {
			return nil, err
		}
		d := map[string]any{"name": name}
		if fireAt != nil {
			d["due_at"] = *fireAt
		}
		t.AddEvent(Event{NS: nsOf[id], RunID: id, Type: api.EventTimerFired, Seq: Ptr(seq), Details: d})
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// ExpiredTask identifies a lease expiry or an overall activity deadline.
type ExpiredTask struct {
	ID    int64
	RunID uuid.UUID
}

func (db *DB) ExpiredLeases(ctx context.Context, limit int) ([]ExpiredTask, error) {
	rows, err := db.Pool.Query(ctx, `SELECT id, run_id FROM tasks WHERE LEAST(lease_expires_at, schedule_deadline) <= now()
		ORDER BY LEAST(lease_expires_at, schedule_deadline) LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExpiredTask
	for rows.Next() {
		var e ExpiredTask
		if err := rows.Scan(&e.ID, &e.RunID); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// LockExpiredTask rechecks the effective deadline while holding the task lock.
func (t *Tx) LockExpiredTask(ctx context.Context, taskID int64) (*TaskRow, error) {
	return scanTask(t.tx.QueryRow(ctx, `SELECT `+taskCols+` FROM tasks
		WHERE id = $1 AND LEAST(lease_expires_at, schedule_deadline) <= now() FOR UPDATE`, taskID))
}

func collectUUIDs(rows pgx.Rows, err error) ([]uuid.UUID, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, rows.Err()
}
