package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/debrajrout/sutra/sdk/api"
)

// ---- namespaces ----

// EnsureNamespace creates a namespace on first use (default retention).
func (db *DB) EnsureNamespace(ctx context.Context, ns string) error {
	_, err := db.Pool.Exec(ctx, `INSERT INTO namespaces (name) VALUES ($1) ON CONFLICT DO NOTHING`, ns)
	return err
}

func (db *DB) ListNamespaces(ctx context.Context) ([]api.Namespace, error) {
	rows, err := db.Pool.Query(ctx, `SELECT name, retention_days, created_at, deleting_at IS NOT NULL, deletion_error,deletion_protected,recovery_days,deletion_id::text,purge_after FROM namespaces WHERE deleted_at IS NULL ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Namespace{}
	for rows.Next() {
		var n api.Namespace
		if err := rows.Scan(&n.Name, &n.RetentionDays, &n.CreatedAt, &n.Deleting, &n.DeletionError, &n.DeletionProtected, &n.RecoveryDays, &n.DeletionID, &n.PurgeAfter); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

var ErrNamespaceExists = errors.New("namespace already exists")

func (db *DB) CreateNamespace(ctx context.Context, n api.Namespace) (api.Namespace, error) {
	err := db.Pool.QueryRow(ctx, `INSERT INTO namespaces (name, retention_days) VALUES ($1, $2)
		ON CONFLICT (name) DO NOTHING RETURNING created_at,deletion_protected,recovery_days`, n.Name, n.RetentionDays).Scan(&n.CreatedAt, &n.DeletionProtected, &n.RecoveryDays)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.Namespace{}, ErrNamespaceExists
	}
	return n, err
}

func (db *DB) PutNamespace(ctx context.Context, n api.Namespace) error {
	_, err := db.Pool.Exec(ctx, `INSERT INTO namespaces (name, retention_days) VALUES ($1, $2)
		ON CONFLICT (name) DO UPDATE SET retention_days = $2, updated_at = now()`, n.Name, n.RetentionDays)
	return err
}

// ---- API keys ----

var ErrInvalidExpiry = errors.New("expires_at must be in the future")

type KeyRow struct {
	Policy    *api.AccessRole
	ID        uuid.UUID
	NS        string
	Name      string
	Role      string
	RevokedAt *time.Time
}

func (db *DB) InsertAPIKey(ctx context.Context, id uuid.UUID, ns, name, role, prefix string, hash []byte, expires *time.Time, actor uuid.UUID) error {
	return db.InTx(ctx, func(t *Tx) error {
		if err := t.lockRole(ctx, ns, role); err != nil {
			return err
		}
		tag, err := t.tx.Exec(ctx, `INSERT INTO api_keys (id, ns, name, role, prefix, hash,expires_at)
 SELECT $1,$2,$3,$4,$5,$6,$7 WHERE $7::timestamptz IS NULL OR $7 > clock_timestamp()`, id, ns, name, role, prefix, hash, expires)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrInvalidExpiry
		}
		return t.recordSecurity(ctx, actor, ns, "key.create", &id, map[string]any{"role": role, "expires_at": expires})
	})
}

// EnsureAPIKey creates a key with this hash if none exists (used for the bootstrap key).
func (db *DB) EnsureAPIKey(ctx context.Context, ns, name, role, prefix string, hash []byte) error {
	_, err := db.Pool.Exec(ctx, `INSERT INTO api_keys (id, ns, name, role, prefix, hash) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (hash) DO NOTHING`, uuid.New(), ns, name, role, prefix, hash)
	return err
}

func (db *DB) KeyByHash(ctx context.Context, hash []byte) (*KeyRow, error) {
	var k KeyRow
	err := db.Pool.QueryRow(ctx, `SELECT k.id,k.ns,k.name,k.role,k.revoked_at,r.policy FROM api_keys k
 LEFT JOIN access_roles r ON k.role=r.name AND k.ns=r.ns AND r.retired_at IS NULL WHERE hash = $1 AND (expires_at IS NULL OR expires_at > clock_timestamp())`, hash).
		Scan(&k.ID, &k.NS, &k.Name, &k.Role, &k.RevokedAt, &k.Policy)
	return &k, notFound(err)
}

func (db *DB) TouchAPIKey(ctx context.Context, id uuid.UUID) error {
	_, err := db.Pool.Exec(ctx, `UPDATE api_keys SET last_used_at = now() WHERE id = $1`, id)
	return err
}

func (db *DB) ListAPIKeys(ctx context.Context, ns string) ([]api.APIKey, error) {
	rows, err := db.Pool.Query(ctx, `SELECT id, ns, name, role, prefix, created_at, last_used_at, revoked_at,expires_at,replaces_id::text
		FROM api_keys WHERE ns = $1 ORDER BY created_at DESC`, ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.APIKey{}
	for rows.Next() {
		var k api.APIKey
		var id uuid.UUID
		if err := rows.Scan(&id, &k.Namespace, &k.Name, &k.Role, &k.Prefix, &k.CreatedAt, &k.LastUsedAt, &k.RevokedAt, &k.ExpiresAt, &k.ReplacesID); err != nil {
			return nil, err
		}
		k.ID = id.String()
		out = append(out, k)
	}
	return out, rows.Err()
}

func (db *DB) RevokeAPIKey(ctx context.Context, ns string, id, actor uuid.UUID) error {
	return db.InTx(ctx, func(t *Tx) error {
		tag, err := t.tx.Exec(ctx, `UPDATE api_keys SET revoked_at = now() WHERE id = $1 AND ns = $2 AND revoked_at IS NULL`, id, ns)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return t.recordSecurity(ctx, actor, ns, "key.revoke", &id, nil)
	})
}

// ---- schedules ----

type ScheduleRow struct {
	NS            string
	ID            string
	Spec          api.ScheduleSpec
	Overlap       string
	CatchupMS     int64
	Paused        bool
	Note          string
	Action        api.ScheduleAction
	NextNominalAt *time.Time
	NextFireAt    *time.Time
	LastFireAt    *time.Time
	LastWID       *string
	Buffered      int
	FiresTotal    int64
	SkippedTotal  int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func (s *ScheduleRow) API() api.Schedule {
	out := api.Schedule{ID: s.ID, Spec: s.Spec, Overlap: s.Overlap, CatchupWindow: api.Duration(time.Duration(s.CatchupMS) * time.Millisecond),
		Paused: s.Paused, Note: s.Note, Action: s.Action, NextFireAt: s.NextFireAt, LastFireAt: s.LastFireAt,
		Buffered: s.Buffered, FiresTotal: s.FiresTotal, SkippedTotal: s.SkippedTotal, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt}
	if s.LastWID != nil {
		out.LastWorkflowID = *s.LastWID
	}
	return out
}

const scheduleCols = `ns, id, spec, overlap, catchup_ms, paused, note, action, next_nominal_at, next_fire_at,
	last_fire_at, last_workflow_id, buffered, fires_total, skipped_total, created_at, updated_at`

func scanSchedule(row pgx.Row) (*ScheduleRow, error) {
	var s ScheduleRow
	var spec, action []byte
	if err := row.Scan(&s.NS, &s.ID, &spec, &s.Overlap, &s.CatchupMS, &s.Paused, &s.Note, &action, &s.NextNominalAt,
		&s.NextFireAt, &s.LastFireAt, &s.LastWID, &s.Buffered, &s.FiresTotal, &s.SkippedTotal, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, notFound(err)
	}
	_ = json.Unmarshal(spec, &s.Spec)
	_ = json.Unmarshal(action, &s.Action)
	return &s, nil
}

func scanSchedules(rows pgx.Rows, err error) ([]ScheduleRow, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScheduleRow
	for rows.Next() {
		s, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

func (db *DB) GetSchedule(ctx context.Context, ns, id string) (*ScheduleRow, error) {
	return scanSchedule(db.Pool.QueryRow(ctx, `SELECT `+scheduleCols+` FROM schedules WHERE ns = $1 AND id = $2`, ns, id))
}

func (db *DB) ListSchedules(ctx context.Context, ns string) ([]ScheduleRow, error) {
	return scanSchedules(db.Pool.Query(ctx, `SELECT `+scheduleCols+` FROM schedules WHERE ns = $1 ORDER BY id`, ns))
}

func (t *Tx) LockSchedule(ctx context.Context, ns, id string) (*ScheduleRow, error) {
	return scanSchedule(t.tx.QueryRow(ctx, `SELECT `+scheduleCols+` FROM schedules WHERE ns = $1 AND id = $2 FOR UPDATE`, ns, id))
}

// DueSchedules locks schedules that should fire now, or have a buffered fire waiting.
func (t *Tx) DueSchedules(ctx context.Context, limit int) ([]ScheduleRow, error) {
	return scanSchedules(t.tx.Query(ctx, `SELECT `+scheduleCols+` FROM schedules
		WHERE NOT paused AND ((next_fire_at IS NOT NULL AND next_fire_at <= now()) OR (buffered > 0 AND NOT EXISTS (
			SELECT 1 FROM runs r WHERE r.ns = schedules.ns AND r.schedule_id = schedules.id
			AND r.status IN ('RUNNING', 'QUEUED'))))
		ORDER BY next_fire_at NULLS LAST LIMIT $1 FOR UPDATE SKIP LOCKED`, limit))
}

// UpsertSchedule inserts or replaces a schedule (counters and history are kept on update).
func (t *Tx) UpsertSchedule(ctx context.Context, s *ScheduleRow) error {
	spec, _ := json.Marshal(s.Spec)
	action, _ := json.Marshal(s.Action)
	_, err := t.tx.Exec(ctx, `INSERT INTO schedules (ns, id, spec, overlap, catchup_ms, paused, note, action, next_nominal_at, next_fire_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (ns, id) DO UPDATE SET spec = $3, overlap = $4, catchup_ms = $5, paused = $6, note = $7, action = $8,
			next_nominal_at = $9, next_fire_at = $10, updated_at = now()`,
		s.NS, s.ID, spec, s.Overlap, s.CatchupMS, s.Paused, s.Note, action, s.NextNominalAt, s.NextFireAt)
	return err
}

// SaveScheduleProgress stores the outcome of a scheduler pass.
func (t *Tx) SaveScheduleProgress(ctx context.Context, s *ScheduleRow) error {
	_, err := t.tx.Exec(ctx, `UPDATE schedules SET next_nominal_at = $3, next_fire_at = $4, last_fire_at = $5, last_workflow_id = $6,
		buffered = $7, fires_total = $8, skipped_total = $9, updated_at = now() WHERE ns = $1 AND id = $2`,
		s.NS, s.ID, s.NextNominalAt, s.NextFireAt, s.LastFireAt, s.LastWID, s.Buffered, s.FiresTotal, s.SkippedTotal)
	return err
}

func (t *Tx) SetSchedulePaused(ctx context.Context, ns, id string, paused bool, note string, next, fire *time.Time) error {
	tag, err := t.tx.Exec(ctx, `UPDATE schedules SET paused = $3, note = $4, next_nominal_at = $5, next_fire_at = $6, buffered = 0,
		updated_at = now() WHERE ns = $1 AND id = $2`, ns, id, paused, note, next, fire)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (db *DB) DeleteSchedule(ctx context.Context, ns, id string) error {
	tag, err := db.Pool.Exec(ctx, `DELETE FROM schedules WHERE ns = $1 AND id = $2`, ns, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// OpenScheduleRuns returns the schedule's open runs, locked.
func (t *Tx) OpenScheduleRuns(ctx context.Context, ns, scheduleID string) ([]RunRow, error) {
	return scanRuns(t.tx.Query(ctx, `SELECT `+runCols+` FROM runs WHERE ns = $1 AND schedule_id = $2
		AND status IN ('RUNNING', 'QUEUED') ORDER BY created_at FOR UPDATE`, ns, scheduleID))
}

func (db *DB) ScheduleRuns(ctx context.Context, ns, scheduleID string, limit int) ([]RunRow, error) {
	return scanRuns(db.Pool.Query(ctx, `SELECT `+runCols+` FROM runs WHERE ns = $1 AND schedule_id = $2
		ORDER BY created_at DESC LIMIT $3`, ns, scheduleID, limit))
}

func (t *Tx) SetRunSchedule(ctx context.Context, runID uuid.UUID, scheduleID string) error {
	_, err := t.tx.Exec(ctx, `UPDATE runs SET schedule_id = $2 WHERE run_id = $1`, runID, scheduleID)
	return err
}

// ---- overview ----

func (db *DB) Stats(ctx context.Context, ns string) (*api.Stats, error) {
	st := &api.Stats{Open: map[string]int{}, Closed24h: map[string]int{}, Queues: []api.QueueInfo{}}
	rows, err := db.Pool.Query(ctx, `SELECT status, count(*) FROM runs WHERE ns = $1 AND status IN ('RUNNING', 'QUEUED') GROUP BY status`, ns)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			rows.Close()
			return nil, err
		}
		st.Open[s] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = db.Pool.Query(ctx, `SELECT status, count(*) FROM runs WHERE ns = $1 AND closed_at > now() - interval '24 hours' GROUP BY status`, ns)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			rows.Close()
			return nil, err
		}
		st.Closed24h[s] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM runs WHERE ns = $1 AND status IN ('RUNNING', 'QUEUED')
		AND task_error->>'type' = 'NonDeterminism'`, ns).Scan(&st.Blocked); err != nil {
		return nil, err
	}
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM schedules WHERE ns = $1`, ns).Scan(&st.Schedules); err != nil {
		return nil, err
	}
	if st.Queues, err = db.QueueInfos(ctx, ns); err != nil {
		return nil, err
	}
	st.Groups, err = db.ListGroups(ctx, ns)
	return st, err
}

func (db *DB) ActiveWorkers(ctx context.Context, ns string) ([]api.WorkerLoad, error) {
	rows, err := db.Pool.Query(ctx, `SELECT COALESCE(lease_owner,''), queue,
 count(*) FILTER (WHERE kind='workflow'), count(*) FILTER (WHERE kind='activity')
 FROM tasks WHERE ns=$1 AND lease_token IS NOT NULL AND lease_expires_at > now()
 AND (schedule_deadline IS NULL OR schedule_deadline > now())
 GROUP BY lease_owner, queue ORDER BY queue, lease_owner`, ns)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.WorkerLoad])
}

// QueueInfos returns every queue that has work or settings, with its backlog.
func (db *DB) QueueInfos(ctx context.Context, ns string) ([]api.QueueInfo, error) {
	rows, err := db.Pool.Query(ctx, `WITH t AS (
			SELECT queue,
				count(*) FILTER (WHERE kind = 'workflow' AND lease_token IS NULL AND ready_at <= now()) AS wf_ready,
				count(*) FILTER (WHERE kind = 'activity' AND lease_token IS NULL AND ready_at <= now()) AS act_ready,
				count(*) FILTER (WHERE kind = 'activity' AND lease_token IS NOT NULL) AS act_running,
				coalesce(extract(epoch FROM now() - min(ready_at) FILTER (WHERE lease_token IS NULL AND ready_at <= now())), 0) AS oldest
			FROM tasks WHERE ns = $1 AND kind <> 'timer' GROUP BY queue)
		SELECT coalesce(t.queue, q.name), q.max_running, q.max_rate, coalesce(q.burst, 1), coalesce(q.paused, false),
			coalesce(t.wf_ready, 0), coalesce(t.act_ready, 0), coalesce(t.act_running, 0), coalesce(t.oldest, 0)
		FROM t FULL JOIN (SELECT * FROM queues WHERE ns = $1) q ON q.name = t.queue ORDER BY 1`, ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.QueueInfo{}
	for rows.Next() {
		var q api.QueueInfo
		if err := rows.Scan(&q.Name, &q.MaxRunning, &q.MaxRate, &q.Burst, &q.Paused,
			&q.WorkflowReady, &q.ActivityReady, &q.ActivityRunning, &q.OldestReadySeconds); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// RunsByWorkflowID lists every run of a workflow ID (e.g. a continue-as-new chain), newest first.
func (db *DB) RunsByWorkflowID(ctx context.Context, ns, workflowID string, limit int) ([]RunRow, error) {
	return scanRuns(db.Pool.Query(ctx, `SELECT `+runCols+` FROM runs WHERE ns = $1 AND workflow_id = $2
		ORDER BY created_at DESC LIMIT $3`, ns, workflowID, limit))
}

// ChildRuns lists the child runs of a run.
func (db *DB) ChildRuns(ctx context.Context, parent uuid.UUID) ([]RunRow, error) {
	return scanRuns(db.Pool.Query(ctx, `SELECT `+runCols+` FROM runs WHERE parent_run_id = $1 ORDER BY created_at`, parent))
}

// ---- retention ----

// ExpiredRuns returns closed runs past their namespace's retention.
func (db *DB) ExpiredRuns(ctx context.Context, limit int, after time.Time, afterID uuid.UUID) ([]RunRow, error) {
	// Walk distinct run namespaces through the leading column of the runs indexes.
	// This includes legacy runs that have no namespace settings row.
	return scanRuns(db.Pool.Query(ctx, `WITH RECURSIVE run_namespaces(ns) AS (
		(SELECT ns FROM runs ORDER BY ns LIMIT 1)
		UNION ALL
		SELECT (SELECT r.ns FROM runs r WHERE r.ns > n.ns ORDER BY r.ns LIMIT 1)
		FROM run_namespaces n WHERE n.ns IS NOT NULL
	), batch AS (
		SELECT candidate.run_id, candidate.closed_at FROM run_namespaces n
		LEFT JOIN namespaces settings ON settings.name = n.ns
		CROSS JOIN LATERAL (
			SELECT r.run_id, r.closed_at FROM runs r WHERE r.ns = n.ns
			AND r.closed_at < now() - make_interval(days => coalesce(settings.retention_days, 30))
			AND (r.closed_at, r.run_id) > ($2, $3) ORDER BY r.closed_at, r.run_id LIMIT $1
		) candidate WHERE n.ns IS NOT NULL
		ORDER BY candidate.closed_at, candidate.run_id LIMIT $1
	)
	SELECT `+runCols+` FROM runs WHERE run_id IN (SELECT run_id FROM batch) ORDER BY closed_at, run_id`, limit, after, afterID))
}

// DeleteArchivedRun records where a run was archived and deletes it (steps and signals go with it).
// Children still open keep running; their parent link just points to a deleted run.
func (t *Tx) DeleteArchivedRun(ctx context.Context, r *RunRow, object string) error {
	if _, err := t.tx.Exec(ctx, `INSERT INTO archived_runs (ns, workflow_id, run_id, workflow_type, status, created_at, closed_at, object, parquet_pending)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, true) ON CONFLICT (run_id) DO NOTHING`,
		r.NS, r.WorkflowID, r.RunID, r.WorkflowType, r.Status, r.CreatedAt, r.ClosedAt, object); err != nil {
		return err
	}
	_, err := t.tx.Exec(ctx, `DELETE FROM runs WHERE run_id = $1 AND closed_at IS NOT NULL`, r.RunID)
	return err
}

type PendingArchive struct {
	RunID     uuid.UUID
	Namespace string
	Object    string
}

func (db *DB) PendingArchives(ctx context.Context, after uuid.UUID, limit int) ([]PendingArchive, error) {
	rows, err := db.Pool.Query(ctx, `SELECT run_id, ns, object FROM archived_runs
		WHERE parquet_pending AND run_id > $1 ORDER BY run_id LIMIT $2`, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[PendingArchive])
}

func (db *DB) MarkArchivePublished(ctx context.Context, id uuid.UUID, name string) error {
	_, err := db.Pool.Exec(ctx, `UPDATE archived_runs SET parquet_object = $2, parquet_pending = false
		WHERE run_id = $1 AND parquet_pending`, id, name)
	return err
}

func (db *DB) ArchivedRuns(ctx context.Context, ns, workflowID string) ([]api.ArchivedRun, error) {
	rows, err := db.Pool.Query(ctx, `SELECT workflow_id, run_id, workflow_type, status, created_at, closed_at, coalesce(object, ''), coalesce(parquet_object, '')
		FROM archived_runs WHERE ns = $1 AND workflow_id = $2 ORDER BY closed_at DESC LIMIT 100`, ns, workflowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.ArchivedRun{}
	for rows.Next() {
		var a api.ArchivedRun
		var id uuid.UUID
		if err := rows.Scan(&a.WorkflowID, &id, &a.WorkflowType, &a.Status, &a.CreatedAt, &a.ClosedAt, &a.Object, &a.ParquetObject); err != nil {
			return nil, err
		}
		a.RunID = id.String()
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---- metrics ----

type QueueGauge struct {
	NS, Queue, Kind string
	Ready, Running  int
	OldestReady     float64
}

type GaugeSnapshot struct {
	Queues      []QueueGauge
	Open        map[[2]string]int // (ns, status) -> count
	Blocked     map[string]int
	TimerLag    float64
	ScheduleLag float64
	DeadlineLag float64
	ArchiveLag  float64
}

// Gauges reads the numbers the metrics endpoint exports.
func (db *DB) Gauges(ctx context.Context) (*GaugeSnapshot, error) {
	g := &GaugeSnapshot{Open: map[[2]string]int{}, Blocked: map[string]int{}}
	rows, err := db.Pool.Query(ctx, `SELECT ns, queue, kind,
			count(*) FILTER (WHERE lease_token IS NULL AND ready_at <= now()),
			count(*) FILTER (WHERE lease_token IS NOT NULL),
			coalesce(extract(epoch FROM now() - min(ready_at) FILTER (WHERE lease_token IS NULL AND ready_at <= now())), 0)
		FROM tasks WHERE kind <> 'timer' GROUP BY ns, queue, kind`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var q QueueGauge
		if err := rows.Scan(&q.NS, &q.Queue, &q.Kind, &q.Ready, &q.Running, &q.OldestReady); err != nil {
			rows.Close()
			return nil, err
		}
		g.Queues = append(g.Queues, q)
	}
	rows.Close()
	// Read the transactional open counters and the two partial indexes in one
	// snapshot. Scanning retained history every scrape competes with workers.
	rows, err = db.Pool.Query(ctx, `WITH totals AS (
			SELECT ns, sum(n)::bigint AS n FROM namespace_open_runs GROUP BY ns HAVING sum(n) > 0
		), queued AS (
			SELECT ns, count(*) AS n FROM runs WHERE status = 'QUEUED' GROUP BY ns
		), blocked AS (
			SELECT ns, count(*) AS n FROM runs WHERE status IN ('RUNNING', 'QUEUED')
				AND task_error IS NOT NULL AND task_error->>'type' = 'NonDeterminism' GROUP BY ns
		)
		SELECT t.ns, t.n - coalesce(q.n, 0), coalesce(q.n, 0), coalesce(b.n, 0)
		FROM totals t LEFT JOIN queued q USING (ns) LEFT JOIN blocked b USING (ns)`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var ns string
		var running, queued, blocked int
		if err := rows.Scan(&ns, &running, &queued, &blocked); err != nil {
			rows.Close()
			return nil, err
		}
		if running > 0 {
			g.Open[[2]string{ns, api.StatusRunning}] = running
		}
		if queued > 0 {
			g.Open[[2]string{ns, api.StatusQueued}] = queued
		}
		g.Blocked[ns] = blocked
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := db.Pool.QueryRow(ctx, `SELECT coalesce(extract(epoch FROM now() - min(ready_at)), 0) FROM tasks
		WHERE kind = 'timer' AND ready_at <= now()`).Scan(&g.TimerLag); err != nil {
		return nil, err
	}
	err = db.Pool.QueryRow(ctx, `SELECT coalesce(extract(epoch FROM now() - min(next_fire_at)), 0) FROM schedules
		WHERE NOT paused AND next_fire_at <= now()`).Scan(&g.ScheduleLag)
	if err != nil {
		return nil, err
	}
	if err := db.Pool.QueryRow(ctx, `SELECT coalesce(extract(epoch FROM now() - min(deadline)), 0) FROM runs
		WHERE deadline <= now() AND status IN ('RUNNING', 'QUEUED')`).Scan(&g.DeadlineLag); err != nil {
		return nil, err
	}
	// The (ns, closed_at) index supplies one oldest closed run per namespace.
	err = db.Pool.QueryRow(ctx, `SELECT greatest(0, extract(epoch FROM now() - min(oldest.closed_at + make_interval(days => n.retention_days))))
        FROM namespaces n CROSS JOIN LATERAL (
            SELECT closed_at FROM runs WHERE ns=n.name AND closed_at IS NOT NULL ORDER BY closed_at LIMIT 1
        ) oldest`).Scan(&g.ArchiveLag)
	return g, err
}
