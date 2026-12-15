package store

import (
	"context"
	"encoding/json"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/debrajrout/sutra/internal/payload/codec"
	"github.com/debrajrout/sutra/sdk/api"
)

// HistoryOptions controls the event history.
type HistoryOptions struct {
	// Off stops writing events (state and the journal are not affected).
	Off bool
	// MaxAttemptEvents caps per-attempt events (ActivityAttemptFailed, WorkflowTaskFailed)
	// for one step: attempts 1..Max are recorded, then every 100th. 0 = record all.
	// This keeps a retry-forever activity from growing its history without limit.
	MaxAttemptEvents int
}

func DefaultHistoryOptions() HistoryOptions { return HistoryOptions{MaxAttemptEvents: 50} }

// RecordAttempt reports whether an event for this attempt number should be written.
func (o HistoryOptions) RecordAttempt(attempt int) bool {
	return o.MaxAttemptEvents <= 0 || attempt <= o.MaxAttemptEvents || attempt%100 == 0
}

// Event is one event waiting to be written by the current transaction.
type Event struct {
	NS      string
	RunID   uuid.UUID
	Type    string
	Seq     *int
	Attempt *int
	Worker  *string
	Details map[string]any
}

// AddEvent queues an event; it is inserted just before the transaction commits,
// so it exists only if the state change it describes exists.
func (t *Tx) AddEvent(e Event) {
	if t.db == nil || t.db.History.Off {
		return
	}
	t.events = append(t.events, e)
}

// RecordAttempt reports whether per-attempt events should be written for this attempt.
func (t *Tx) RecordAttempt(attempt int) bool {
	return t.db == nil || t.db.History.RecordAttempt(attempt)
}

// Count adds n to a usage metric of a namespace, once the transaction commits.
func (t *Tx) Count(ns, metric string, n int64) {
	if n == 0 {
		return
	}
	if t.usage == nil {
		t.usage = usageDelta{}
	}
	t.usage[[2]string{ns, metric}] += n
}

func (t *Tx) flushEvents(ctx context.Context) error {
	if len(t.events) == 0 {
		return nil
	}
	// A single event needs no arrays, unnest or ordering. Keep the same
	// transaction and usage accounting for both paths.
	var err error
	if len(t.events) == 1 {
		e := t.events[0]
		_, err = t.tx.Exec(ctx, `INSERT INTO run_events (run_id, type, seq, attempt, worker, details)
			VALUES ($1,$2,$3,$4,$5,$6::jsonb)`, e.RunID, e.Type, e.Seq, e.Attempt, e.Worker, eventDetails(e))
	} else {
		err = t.insertEvents(ctx)
	}
	if err == nil {
		for _, e := range t.events {
			t.Count(e.NS, api.UsageEvents, 1)
		}
	}
	t.events = nil
	return err
}

func eventDetails(e Event) *string {
	if len(e.Details) > 0 {
		if b, err := json.Marshal(e.Details); err == nil {
			s := string(b)
			return &s
		}
	}
	return nil
}

func (t *Tx) insertEvents(ctx context.Context) error {
	n := len(t.events)
	runs := make([]uuid.UUID, n)
	types := make([]string, n)
	seqs := make([]*int32, n)
	attempts := make([]*int32, n)
	workers := make([]*string, n)
	details := make([]*string, n)
	for i, e := range t.events {
		runs[i], types[i], workers[i] = e.RunID, e.Type, e.Worker
		if e.Seq != nil {
			v := int32(*e.Seq)
			seqs[i] = &v
		}
		if e.Attempt != nil {
			v := int32(*e.Attempt)
			attempts[i] = &v
		}
		details[i] = eventDetails(e)
	}
	// ORDER BY ord keeps id order equal to the order the engine added the events.
	_, err := t.tx.Exec(ctx, `INSERT INTO run_events (run_id, type, seq, attempt, worker, details)
		SELECT r, ty, s, a, w, d::jsonb FROM unnest($1::uuid[], $2::text[], $3::int[], $4::int[], $5::text[], $6::text[])
			WITH ORDINALITY AS x(r, ty, s, a, w, d, ord) ORDER BY ord`,
		runs, types, seqs, attempts, workers, details)
	return err
}

// ---- small helpers for event details ----

// Ptr returns a pointer to v (for optional event fields).
func Ptr[T any](v T) *T { return &v }

// StrPtr returns nil for "" so empty workers are stored as null.
func StrPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ErrDetail is an error trimmed for an event (messages over 2 KB are cut).
func ErrDetail(e *api.Error) map[string]any {
	if e == nil {
		return nil
	}
	m := map[string]any{"type": e.Type, "message": trimString(e.Message, 2048)}
	if e.NonRetryable {
		m["non_retryable"] = true
	}
	return m
}

func trimString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "… (" + strconv.Itoa(len(s)-cut) + " more bytes)"
}

// ---- reads ----

// EventFilter selects a page of a run's events.
type EventFilter struct {
	Cursor int64 // 0 = from the start (asc) or the end (desc)
	Limit  int
	Desc   bool
	Types  []string
	Seq    *int // only events about this journal step
}

// Events returns a page of a run's events, numbered 1..N in the order they happened,
// plus the run's total event count.
func (db *DB) Events(ctx context.Context, runID uuid.UUID, f EventFilter) ([]api.Event, int, error) {
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 100
	}
	order, cmp := "ASC", ">"
	if f.Desc {
		order, cmp = "DESC", "<"
	}
	cursor := f.Cursor
	if cursor == 0 && f.Desc {
		cursor = 1<<63 - 1
	}
	var types []string
	if len(f.Types) > 0 {
		types = f.Types
	}
	// Choose the page before fetching ordinals. Count only narrow IDs for the
	// total and offset, then rank the range spanned by the selected page. This
	// keeps unfiltered pages bounded and gives filtered pages their original
	// run-wide numbering without sorting all event payloads.
	rows, err := db.Pool.Query(ctx, `WITH page AS MATERIALIZED (
			SELECT id, at, type, seq, attempt, worker, details FROM run_events
			WHERE run_id = $1 AND id `+cmp+` $2 AND ($3::text[] IS NULL OR type = ANY($3))
			AND ($5::int IS NULL OR seq = $5) ORDER BY id `+order+` LIMIT $4
		), bounds AS MATERIALIZED (SELECT min(id) AS lo, max(id) AS hi FROM page),
		counts AS (
			SELECT count(*) AS total, count(*) FILTER (WHERE e.id < b.lo) AS preceding
			FROM bounds b JOIN run_events e ON e.run_id = $1 WHERE b.lo IS NOT NULL
		), ordinals AS (
			SELECT e.id, row_number() OVER (ORDER BY e.id) AS n
			FROM bounds b JOIN run_events e ON e.run_id = $1 AND e.id BETWEEN b.lo AND b.hi
		)
		SELECT o.n + c.preceding, c.total, p.id, p.at, p.type, p.seq, p.attempt, coalesce(p.worker, ''), p.details
		FROM page p JOIN ordinals o USING (id) CROSS JOIN counts c ORDER BY p.id `+order, runID, cursor, types, f.Limit, f.Seq)
	if err != nil {
		return nil, 0, err
	}
	out, total, err := scanEvents(rows)
	if err == nil && len(out) == 0 {
		err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM run_events WHERE run_id = $1`, runID).Scan(&total)
	}
	return out, total, err
}

func scanEvents(rows pgx.Rows) ([]api.Event, int, error) {
	defer rows.Close()
	out := []api.Event{}
	total := 0
	for rows.Next() {
		var ev api.Event
		var seq, attempt *int32
		var details []byte
		if err := rows.Scan(&ev.Number, &total, &ev.ID, &ev.At, &ev.Type, &seq, &attempt, &ev.Worker, &details); err != nil {
			return nil, 0, err
		}
		if seq != nil {
			v := int(*seq)
			ev.Seq = &v
		}
		if attempt != nil {
			v := int(*attempt)
			ev.Attempt = &v
		}
		if len(details) > 0 {
			_ = json.Unmarshal(details, &ev.Details)
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// AllEvents returns every event of a run in order (used by the archiver).
func (db *DB) AllEvents(ctx context.Context, runID uuid.UUID) ([]api.Event, error) {
	rows, err := db.Pool.Query(ctx, `SELECT row_number() OVER (ORDER BY id), 0, id, at, type, seq, attempt,
		coalesce(worker, ''), details FROM run_events WHERE run_id = $1 ORDER BY id`, runID)
	if err != nil {
		return nil, err
	}
	out, _, err := scanEvents(rows)
	return out, err
}

// ---- pending activities ----

const pendingCols = `r.workflow_id, r.run_id, r.workflow_type, s.seq, s.name, t.queue, t.attempt,
	t.ready_at, t.lease_token IS NOT NULL, t.lease_owner, t.lease_expires_at, t.attempt_deadline, t.schedule_deadline,
	t.claimed_at, coalesce(t.last_worker, ''), t.last_attempt_at, s.scheduled_at, s.error, s.options,
	s.last_heartbeat_at, s.cancel_requested, coalesce(octet_length(s.heartbeat), 0),
	CASE WHEN octet_length(s.heartbeat) BETWEEN 1 AND 4096 AND substring(s.heartbeat FOR 11) <> '\x0073757472612d7265663a'::bytea THEN s.heartbeat END,
	coalesce(q.paused, false), now()`

const pendingFrom = ` FROM tasks t JOIN steps s ON s.run_id = t.run_id AND s.seq = t.seq JOIN runs r ON r.run_id = t.run_id
	LEFT JOIN queues q ON q.ns = t.ns AND q.name = t.queue`

func scanPending(rows pgx.Rows) ([]api.PendingActivity, error) {
	defer rows.Close()
	out := []api.PendingActivity{}
	for rows.Next() {
		var p api.PendingActivity
		var runID uuid.UUID
		var leased bool
		var errJSON, optsJSON []byte
		var hb []byte
		var now time.Time
		if err := rows.Scan(&p.WorkflowID, &runID, &p.WorkflowType, &p.Seq, &p.Name, &p.Queue, &p.Attempt,
			&p.ReadyAt, &leased, &p.Worker, &p.LeaseExpiresAt, &p.AttemptDeadline, &p.ScheduleDeadline,
			&p.LastStartedAt, &p.LastWorker, &p.LastAttemptFailedAt, &p.ScheduledAt, &errJSON, &optsJSON,
			&p.LastHeartbeatAt, &p.CancelRequested, &p.HeartbeatBytes, &hb, &p.QueuePaused, &now); err != nil {
			return nil, err
		}
		p.RunID = runID.String()
		p.LastFailure = decodeErr(errJSON)
		// hb is raw JSON or the zstd form (GCS references are left out by the SQL).
		// Previews stay small: a compressed value is decoded up to 64 KB.
		if raw, err := codec.Decompress(hb, 64<<10); err == nil && len(raw) > 0 && json.Valid(raw) {
			p.HeartbeatDetails = raw
			p.HeartbeatBytes = len(raw)
		} else if codec.IsCompressed(hb) {
			p.HeartbeatBytes = codec.RawSize(hb)
		}
		if len(optsJSON) > 0 {
			var o api.ActivityOptions
			if json.Unmarshal(optsJSON, &o) == nil {
				if o.RetryPolicy != nil {
					p.MaxAttempts = o.RetryPolicy.MaxAttempts
				}
				if d := o.HeartbeatTimeout.D(); d > 0 {
					p.HeartbeatTimeoutMS = Ptr(d.Milliseconds())
				}
			}
		}
		switch {
		case leased && p.CancelRequested:
			p.State = api.PendingCancelRequested
		case leased:
			p.State = api.PendingStarted
		case p.Attempt > 1 && p.ReadyAt.After(now):
			p.State = api.PendingRetryWait
			p.NextAttemptAt = Ptr(p.ReadyAt)
		default:
			p.State = api.PendingScheduled
		}
		if p.LastAttemptFailedAt != nil && p.Attempt > 1 {
			p.CurrentRetryIntervalMS = Ptr(p.ReadyAt.Sub(*p.LastAttemptFailedAt).Milliseconds())
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PendingActivitiesOf returns the run's activities that have not finished, by step.
func (db *DB) PendingActivitiesOf(ctx context.Context, runID uuid.UUID) ([]api.PendingActivity, error) {
	rows, err := db.Pool.Query(ctx, `SELECT `+pendingCols+pendingFrom+`
		WHERE t.run_id = $1 AND t.kind = 'activity' ORDER BY s.seq`, runID)
	if err != nil {
		return nil, err
	}
	return scanPending(rows)
}

// PendingFilter selects pending activities across a namespace.
type PendingFilter struct {
	State      string // "" = any
	Queue      string
	Name       string
	MinAttempt int
	Limit      int
}

// NamespacePendingActivities lists pending activities across a namespace, most retried first.
func (db *DB) NamespacePendingActivities(ctx context.Context, ns string, f PendingFilter) ([]api.PendingActivity, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	stateCond := map[string]string{
		api.PendingStarted:         `t.lease_token IS NOT NULL AND NOT s.cancel_requested`,
		api.PendingCancelRequested: `t.lease_token IS NOT NULL AND s.cancel_requested`,
		api.PendingRetryWait:       `t.lease_token IS NULL AND t.attempt > 1 AND t.ready_at > now()`,
		api.PendingScheduled:       `t.lease_token IS NULL AND (t.attempt = 1 OR t.ready_at <= now())`,
	}[f.State]
	if stateCond == "" {
		stateCond = "true"
	}
	rows, err := db.Pool.Query(ctx, `SELECT `+pendingCols+pendingFrom+`
		WHERE t.ns = $1 AND t.kind = 'activity' AND (`+stateCond+`)
		AND ($2 = '' OR t.queue = $2) AND ($3 = '' OR s.name = $3) AND t.attempt >= $4
		ORDER BY t.attempt DESC, t.id LIMIT $5`, ns, f.Queue, f.Name, f.MinAttempt, f.Limit)
	if err != nil {
		return nil, err
	}
	return scanPending(rows)
}

// ---- run summary ----

// RunFacts are the numbers behind a run summary.
type RunFacts struct {
	ParentWorkflowID string
	EventCount       int
	HistoryBytes     int64
	StepCounts       map[string]int
	OpenChildren     int
	Actions          api.RunActions
	WorkflowTask     *api.WorkflowTaskInfo
	OpenTimers       []StepRow // seq, name, fire_at
	OpenChildSteps   []StepRow
}

func (db *DB) RunFacts(ctx context.Context, run *RunRow) (*RunFacts, error) {
	f := &RunFacts{StepCounts: map[string]int{}}
	id := run.RunID
	var runBytes, stepBytes, signalBytes, eventBytes int64
	err := db.Pool.QueryRow(ctx, `SELECT
		coalesce((SELECT workflow_id FROM runs p WHERE p.run_id = r.parent_run_id), ''),
		(SELECT count(*) FROM run_events WHERE run_id = $1),
		(SELECT coalesce(sum(pg_column_size(details)), 0) FROM run_events WHERE run_id = $1),
		coalesce(octet_length(r.input), 0) + coalesce(octet_length(r.result), 0) + coalesce(octet_length(r.state), 0)
			+ coalesce(pg_column_size(r.error), 0) + coalesce(pg_column_size(r.task_error), 0),
		(SELECT coalesce(sum(coalesce(octet_length(input), 0) + coalesce(octet_length(output), 0) + coalesce(octet_length(heartbeat), 0)
			+ coalesce(pg_column_size(error), 0) + coalesce(pg_column_size(options), 0)), 0) FROM steps WHERE run_id = $1),
		(SELECT coalesce(sum(coalesce(octet_length(payload), 0)), 0) FROM signals WHERE run_id = $1),
		(SELECT count(*) FROM signals WHERE run_id = $1 AND name <> $2),
		(SELECT count(*) FROM runs c WHERE c.parent_run_id = $1 AND c.status IN ('RUNNING', 'QUEUED'))
		FROM runs r WHERE r.run_id = $1`, id, api.CancelSignal).
		Scan(&f.ParentWorkflowID, &f.EventCount, &eventBytes, &runBytes, &stepBytes, &signalBytes, &f.Actions.Signals, &f.OpenChildren)
	if err != nil {
		return nil, notFound(err)
	}
	f.HistoryBytes = runBytes + stepBytes + signalBytes + eventBytes

	rows, err := db.Pool.Query(ctx, `SELECT kind, status, count(*), coalesce(sum(attempt), 0) FROM steps WHERE run_id = $1 GROUP BY kind, status`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var kind, status string
		var n, attempts int
		if err := rows.Scan(&kind, &status, &n, &attempts); err != nil {
			rows.Close()
			return nil, err
		}
		f.StepCounts[status] += n
		switch kind {
		case api.KindActivity:
			f.Actions.ActivityAttempts += attempts
		case api.KindTimer:
			f.Actions.Timers += n
		case api.KindChild:
			f.Actions.ChildWorkflows += n
		case api.KindLocal:
			f.Actions.LocalSteps += n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	f.Actions.Workflow = 1
	f.Actions.Total = f.Actions.Workflow + f.Actions.ActivityAttempts + f.Actions.Timers + f.Actions.Signals +
		f.Actions.ChildWorkflows*int(api.ActionWeight(api.UsageChildWorkflowsStarted)) + f.Actions.LocalSteps

	var wt api.WorkflowTaskInfo
	var leased bool
	var now time.Time
	err = db.Pool.QueryRow(ctx, `SELECT attempt, ready_at, lease_token IS NOT NULL, lease_owner, coalesce(last_worker, ''),
		claimed_at, lease_expires_at, now() FROM tasks WHERE run_id = $1 AND kind = 'workflow'`, id).
		Scan(&wt.Attempt, &wt.ReadyAt, &leased, &wt.Worker, &wt.LastWorker, &wt.StartedAt, &wt.LeaseExpiresAt, &now)
	switch {
	case err == nil:
		switch {
		case leased:
			wt.State = "RUNNING"
		case wt.ReadyAt.After(now):
			wt.State = "RETRY_WAIT"
		default:
			wt.State = "READY"
		}
		if !leased {
			wt.StartedAt, wt.LeaseExpiresAt = nil, nil
		}
		f.WorkflowTask = &wt
	case err != pgx.ErrNoRows:
		return nil, err
	}

	if run.Open() {
		rows, err := db.Pool.Query(ctx, `SELECT `+stepCols+` FROM steps WHERE run_id = $1 AND kind IN ('timer', 'child')
			AND status NOT IN ('COMPLETED', 'FAILED', 'CANCELED') ORDER BY seq LIMIT 200`, id)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			s, err := scanStep(rows)
			if err != nil {
				return nil, err
			}
			if s.Kind == api.KindTimer {
				f.OpenTimers = append(f.OpenTimers, *s)
			} else {
				f.OpenChildSteps = append(f.OpenChildSteps, *s)
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return f, nil
}
