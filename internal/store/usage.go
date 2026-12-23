package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debrajrout/sutra/internal/supervisor"
	"github.com/debrajrout/sutra/sdk/api"
)

// usageDelta is what one transaction adds: (namespace, metric) -> amount.
type usageDelta map[[2]string]int64

type usageKey struct{ ns, day, metric string }

// UsageCounter collects committed usage in memory. A background loop writes it to
// usage_daily every SUTRA_USAGE_FLUSH_INTERVAL (one upsert per replica), so busy rows in Postgres
// are never updated on the hot path. A crash can lose at most one flush interval.
type UsageCounter struct {
	mu  sync.Mutex
	m   map[usageKey]int64
	now func() time.Time
}

func NewUsageCounter() *UsageCounter {
	return &UsageCounter{m: map[usageKey]int64{}, now: time.Now}
}

func (u *UsageCounter) merge(d usageDelta) {
	if len(d) == 0 || u == nil {
		return
	}
	day := u.now().UTC().Format(time.DateOnly)
	u.mu.Lock()
	for k, v := range d {
		if k[0] != "" && k[1] != "" {
			u.m[usageKey{k[0], day, k[1]}] += v
		}
	}
	u.mu.Unlock()
}

// Add counts usage that is not part of a transaction (e.g. bytes written to GCS).
func (u *UsageCounter) Add(ns, metric string, n int64) {
	u.merge(usageDelta{{ns, metric}: n})
}

func (u *UsageCounter) take() map[usageKey]int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := u.m
	u.m = map[usageKey]int64{}
	return out
}

func (u *UsageCounter) restore(m map[usageKey]int64) {
	u.mu.Lock()
	for k, v := range m {
		u.m[k] += v
	}
	u.mu.Unlock()
}

// Pending reports how many counts wait for the next flush (for tests and metrics).
func (u *UsageCounter) Pending() int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	var n int64
	for _, v := range u.m {
		n += v
	}
	return n
}

// Keep the same ON CONFLICT targets as legacy writers. Mixing name and ID
// arbiters during rollout can race on the other unique index.
// FlushUsage adds the collected counts to usage_daily in one statement. On failure
// the counts are kept for the next try. Counts for deleted namespaces are dropped.
func (db *DB) FlushUsage(ctx context.Context) (int, error) {
	m := db.Usage.take()
	if len(m) == 0 {
		return 0, nil
	}
	nss := make([]string, 0, len(m))
	days := make([]string, 0, len(m))
	metrics := make([]string, 0, len(m))
	values := make([]int64, 0, len(m))
	for k, v := range m {
		nss, days, metrics, values = append(nss, k.ns), append(days, k.day), append(metrics, k.metric), append(values, v)
	}
	_, err := db.Pool.Exec(ctx, `INSERT INTO usage_daily (ns, day, metric, value, namespace_id)
		SELECT x.ns, x.day::date, x.metric, x.value, n.id FROM unnest($1::text[], $2::text[], $3::text[], $4::bigint[]) AS x(ns, day, metric, value)
		JOIN namespaces n ON n.name = x.ns
		WHERE n.deleted_at IS NULL AND n.deleting_at IS NULL
		ORDER BY 1, 2, 3
		ON CONFLICT (ns, day, metric) DO UPDATE SET value = usage_daily.value + EXCLUDED.value`, nss, days, metrics, values)
	if err != nil {
		db.Usage.restore(m)
		return 0, err
	}
	return len(m), nil
}

// storageChunk is how many runs one measuring statement reads.
const storageChunk = 1000

// Limit the share of time spent reading history on busy disks. A slow
// chunk gets an equal break, capped so measurements can still finish.
func storagePause(minimum, elapsed time.Duration) time.Duration {
	return max(minimum, min(elapsed, 500*time.Millisecond))
}

// storageSettle is how old a close must be before the run joins the saved total.
// closed_at is the start time of the closing transaction, so a close can commit after
// a later one. storageBound also waits for every older transaction to finish.
var storageSettle = time.Minute

const storageLock = 7233008

// sizeTotals adds up run sizes.
type sizeTotals struct{ runs, bytes, events int64 }

func (a *sizeTotals) add(b sizeTotals) {
	a.runs, a.bytes, a.events = a.runs+b.runs, a.bytes+b.bytes, a.events+b.events
}

// MeasureStorage refreshes namespace_storage for every namespace and adds storage
// byte-hours to usage_daily. Open runs are read every time. Each closed run is read once
// and then kept in a running total (closed_run_storage, migration 0033), so the work
// follows new runs, not the whole history. The total is saved after every chunk: a pass
// that is interrupted continues where it stopped.
//
// It reads chunks of storageChunk runs and sleeps at least `pause` between them, so it
// never holds the database with one big query. Only one replica measures at a time
// (advisory lock). Sizes are approximate: a run that changes during the pass is counted
// as it was when its chunk was read.
func (db *DB) MeasureStorage(ctx context.Context, pause time.Duration) error {
	_, err := db.MeasureStorageIfDue(ctx, pause, 0)
	return err
}

// MeasureStorageIfDue measures when the last measurement, by any replica, is at least
// interval old. It returns how long to wait before asking again.
func (db *DB) MeasureStorageIfDue(ctx context.Context, pause, interval time.Duration) (time.Duration, error) {
	retry := min(interval, 5*time.Minute)
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		return retry, err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, storageLock).Scan(&got); err != nil || !got {
		return retry, err // another replica is measuring
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, storageLock) //nolint:errcheck

	if interval > 0 {
		var age *float64
		if err := conn.QueryRow(ctx, `SELECT extract(epoch FROM now() - max(s.measured_at))::float8 FROM namespace_storage s
			JOIN namespaces n ON n.id = s.namespace_id WHERE n.deleting_at IS NULL AND n.deleted_at IS NULL`).Scan(&age); err != nil {
			return retry, err
		}
		if age != nil {
			// An age below zero means the database clock moved back: never wait longer than one interval.
			if left := interval - time.Duration(max(*age, 0)*float64(time.Second)); left > 0 {
				return left, nil
			}
		}
	}
	if err := db.measureStorage(ctx, conn, pause, interval); err != nil {
		return retry, err
	}
	return interval, nil
}

func (db *DB) measureStorage(ctx context.Context, conn *pgxpool.Conn, pause, interval time.Duration) error {
	rows, err := conn.Query(ctx, `SELECT name FROM namespaces WHERE deleting_at IS NULL AND deleted_at IS NULL ORDER BY name`)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	// Runs started or closed after this point wait for the next pass, so new work
	// cannot keep the pass going.
	var through uuid.UUID
	var bound, end time.Time
	if err := conn.QueryRow(ctx, `SELECT coalesce((SELECT run_id FROM runs ORDER BY run_id DESC LIMIT 1), $1::uuid),
		least(clock_timestamp() - $2::bigint * interval '1 microsecond', (SELECT min(xact_start) FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid() AND backend_type = 'client backend')),
		clock_timestamp()`, uuid.Nil, storageSettle.Microseconds()).Scan(&through, &bound, &end); err != nil {
		return err
	}
	type total struct{ open, closed sizeTotals }
	totals := make(map[string]total, len(names))
	for _, ns := range names {
		var t total
		if t.open, err = measureOpenRuns(ctx, conn, ns, through, pause); err != nil {
			return err
		}
		if t.closed, err = measureClosedRuns(ctx, conn, ns, bound, end, pause); err != nil {
			return err
		}
		totals[ns] = t
	}

	// Keep the advisory lock through commit without waiting for a second pool slot.
	return db.inTx(ctx, conn, func(t *Tx) error {
		names, err := t.tx.Query(ctx, `SELECT n.name, n.id, s.measured_at, coalesce(s.active_bytes, 0), coalesce(s.retained_bytes, 0), now()
			FROM namespaces n LEFT JOIN namespace_storage s ON s.namespace_id = n.id
			WHERE n.deleting_at IS NULL AND n.deleted_at IS NULL`)
		if err != nil {
			return err
		}
		type prev struct {
			id               int64
			at               *time.Time
			active, retained int64
			now              time.Time
		}
		prevs := map[string]prev{}
		for names.Next() {
			var ns string
			var p prev
			if err := names.Scan(&ns, &p.id, &p.at, &p.active, &p.retained, &p.now); err != nil {
				names.Close()
				return err
			}
			prevs[ns] = p
		}
		names.Close()
		if err := names.Err(); err != nil {
			return err
		}
		for ns, p := range prevs {
			a, ok := totals[ns]
			if !ok {
				continue // created during this pass
			}
			if _, err := t.tx.Exec(ctx, `INSERT INTO namespace_storage (ns, measured_at, open_runs, closed_runs, active_bytes, retained_bytes, events, namespace_id)
				VALUES ($1, now(), $2, $3, $4, $5, $6, $7)
				ON CONFLICT (ns) DO UPDATE SET measured_at = EXCLUDED.measured_at, open_runs = EXCLUDED.open_runs,
					closed_runs = EXCLUDED.closed_runs, active_bytes = EXCLUDED.active_bytes,
					retained_bytes = EXCLUDED.retained_bytes, events = EXCLUDED.events`,
				ns, a.open.runs, a.closed.runs, a.open.bytes, a.closed.bytes, a.open.events+a.closed.events, p.id); err != nil {
				return err
			}
			// Storage over time: the average of the last and this measurement, times the
			// hours between them. A longer gap (servers down) counts as two intervals.
			if p.at != nil {
				hours := min(p.now.Sub(*p.at).Hours(), max(2, 2*interval.Hours()))
				if hours > 0 {
					t.Count(ns, api.UsageStorageActiveByteHours, int64(float64(p.active+a.open.bytes)/2*hours))
					t.Count(ns, api.UsageStorageRetainedByteHours, int64(float64(p.retained+a.closed.bytes)/2*hours))
				}
			}
		}
		return nil
	})
}

// storageRest pauses between chunks and reports progress to the supervisor.
func storageRest(ctx context.Context, pause time.Duration, started time.Time) error {
	supervisor.Beat(ctx)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(storagePause(pause, time.Since(started))):
		return nil
	}
}

// measureOpenRuns reads the open runs of a namespace through the partial index
// runs_open_workflow_id, where a workflow ID appears at most once.
func measureOpenRuns(ctx context.Context, conn *pgxpool.Conn, ns string, through uuid.UUID, pause time.Duration) (sizeTotals, error) {
	var sum sizeTotals
	after := ""
	for {
		started := time.Now()
		var part sizeTotals
		var last *string
		var scanned int64
		if err := conn.QueryRow(ctx, `WITH c AS MATERIALIZED (
				SELECT run_id, workflow_id FROM runs WHERE ns = $1 AND status IN ('RUNNING', 'QUEUED') AND workflow_id > $2
				ORDER BY workflow_id LIMIT $4)
			SELECT count(*), (SELECT workflow_id FROM c ORDER BY workflow_id DESC LIMIT 1),
				count(*) FILTER (WHERE c.run_id <= $3), coalesce(sum(z.bytes), 0)::bigint, coalesce(sum(z.events), 0)::bigint
			FROM c LEFT JOIN LATERAL sutra_run_size(c.run_id) z ON c.run_id <= $3`, ns, after, through, storageChunk).
			Scan(&scanned, &last, &part.runs, &part.bytes, &part.events); err != nil {
			return sum, err
		}
		sum.add(part)
		if scanned < storageChunk {
			return sum, nil
		}
		after = *last
		if err := storageRest(ctx, pause, started); err != nil {
			return sum, err
		}
	}
}

// measureClosedRuns brings the namespace's saved total up to bound and returns it plus
// the runs closed between bound and end, which are too recent to save.
func measureClosedRuns(ctx context.Context, conn *pgxpool.Conn, ns string, bound, end time.Time, pause time.Duration) (sizeTotals, error) {
	var sum sizeTotals
	var at pgtype.Timestamptz // starts at -infinity
	var id uuid.UUID
	if _, err := conn.Exec(ctx, `INSERT INTO closed_run_storage (ns) VALUES ($1) ON CONFLICT DO NOTHING`, ns); err != nil {
		return sum, err
	}
	if err := conn.QueryRow(ctx, `SELECT closed_through, run_through FROM closed_run_storage WHERE ns = $1`, ns).Scan(&at, &id); err != nil {
		return sum, err
	}
	for {
		started := time.Now()
		var n int64
		// One statement, so one snapshot: a deleted run is either still visible here (it is
		// counted, and subtracted next time) or its deletion record is (then it is subtracted
		// only if an earlier chunk counted it).
		err := conn.QueryRow(ctx, `WITH c AS MATERIALIZED (
				SELECT closed_at, run_id FROM runs WHERE ns = $1 AND closed_at IS NOT NULL
					AND (closed_at, run_id) > ($2, $3) AND closed_at < $4 ORDER BY closed_at, run_id LIMIT $5
			), added AS (
				SELECT count(*) AS n, coalesce(sum(z.bytes), 0) AS bytes, coalesce(sum(z.events), 0) AS events
				FROM c CROSS JOIN LATERAL sutra_run_size(c.run_id) z
			), gone AS (
				DELETE FROM closed_run_deletions WHERE ns = $1 RETURNING closed_at, run_id, bytes, events
			), removed AS (
				SELECT count(*) AS n, coalesce(sum(bytes), 0) AS bytes, coalesce(sum(events), 0) AS events
				FROM gone WHERE (closed_at, run_id) <= ($2, $3)
			), last AS (SELECT closed_at, run_id FROM c ORDER BY closed_at DESC, run_id DESC LIMIT 1)
			UPDATE closed_run_storage s SET
				closed_through = coalesce((SELECT closed_at FROM last), s.closed_through),
				run_through = coalesce((SELECT run_id FROM last), s.run_through),
				runs = greatest(s.runs + added.n - removed.n, 0),
				bytes = greatest(s.bytes + added.bytes - removed.bytes, 0),
				events = greatest(s.events + added.events - removed.events, 0),
				updated_at = now()
			FROM added, removed WHERE s.ns = $1 AND s.closed_through = $2 AND s.run_through = $3
			RETURNING added.n, s.closed_through, s.run_through, s.runs, s.bytes, s.events`, ns, at, id, bound, storageChunk).
			Scan(&n, &at, &id, &sum.runs, &sum.bytes, &sum.events)
		if errors.Is(err, pgx.ErrNoRows) {
			return sum, fmt.Errorf("storage total of namespace %q changed during measurement", ns)
		}
		if err != nil {
			return sum, err
		}
		if n < storageChunk {
			break
		}
		if err := storageRest(ctx, pause, started); err != nil {
			return sum, err
		}
	}
	// The recent runs, read again next time. Usually about one minute of closes.
	for {
		started := time.Now()
		var part sizeTotals
		var lastAt *time.Time
		var lastID *uuid.UUID
		if err := conn.QueryRow(ctx, `WITH c AS MATERIALIZED (
				SELECT closed_at, run_id FROM runs WHERE ns = $1 AND closed_at IS NOT NULL
					AND (closed_at, run_id) > ($2, $3) AND closed_at <= $4 ORDER BY closed_at, run_id LIMIT $5)
			SELECT count(*), coalesce(sum(z.bytes), 0)::bigint, coalesce(sum(z.events), 0)::bigint,
				(SELECT closed_at FROM c ORDER BY closed_at DESC, run_id DESC LIMIT 1),
				(SELECT run_id FROM c ORDER BY closed_at DESC, run_id DESC LIMIT 1)
			FROM c CROSS JOIN LATERAL sutra_run_size(c.run_id) z`, ns, at, id, end, storageChunk).
			Scan(&part.runs, &part.bytes, &part.events, &lastAt, &lastID); err != nil {
			return sum, err
		}
		sum.add(part)
		if part.runs < storageChunk {
			return sum, nil
		}
		at, id = pgtype.Timestamptz{Time: *lastAt, Valid: true}, *lastID
		if err := storageRest(ctx, pause, started); err != nil {
			return sum, err
		}
	}
}

// ForgetStorageTotals clears the saved totals and deletion records once no server has
// measured for a week. Without it the records would grow forever when measurement is
// switched off. The next measurement then starts from the beginning.
func (db *DB) ForgetStorageTotals(ctx context.Context) error {
	return db.InTx(ctx, func(t *Tx) error {
		var ok bool
		if err := t.tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)
			AND NOT EXISTS (SELECT 1 FROM closed_run_storage WHERE updated_at > now() - interval '7 days')`, storageLock).Scan(&ok); err != nil || !ok {
			return err
		}
		if _, err := t.tx.Exec(ctx, `DELETE FROM closed_run_storage`); err != nil {
			return err
		}
		_, err := t.tx.Exec(ctx, `DELETE FROM closed_run_deletions`)
		return err
	})
}

// ReadUsage reads daily usage for [from, to] (inclusive, UTC dates) and the latest storage numbers.
func (db *DB) ReadUsage(ctx context.Context, ns string, from, to time.Time) ([]api.UsageDay, *api.StorageUsage, error) {
	rows, err := db.Pool.Query(ctx, `SELECT to_char(day, 'YYYY-MM-DD'), metric, value FROM usage_daily
		WHERE namespace_id = (SELECT id FROM namespaces WHERE name = $1) AND day BETWEEN $2::date AND $3::date ORDER BY day, metric`, ns, from.Format(time.DateOnly), to.Format(time.DateOnly))
	if err != nil {
		return nil, nil, err
	}
	byDay := map[string]map[string]int64{}
	for rows.Next() {
		var day, metric string
		var v int64
		if err := rows.Scan(&day, &metric, &v); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if byDay[day] == nil {
			byDay[day] = map[string]int64{}
		}
		byDay[day][metric] = v
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	days := []api.UsageDay{}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		key := d.Format(time.DateOnly)
		m := byDay[key]
		if m == nil {
			m = map[string]int64{}
		}
		day := api.UsageDay{Day: key, Metrics: m}
		for _, a := range api.ActionMetrics {
			day.Actions += m[a] * api.ActionWeight(a)
		}
		days = append(days, day)
	}
	var st api.StorageUsage
	err = db.Pool.QueryRow(ctx, `SELECT measured_at, open_runs, closed_runs, active_bytes, retained_bytes, events
		FROM namespace_storage WHERE namespace_id = (SELECT id FROM namespaces WHERE name = $1)`, ns).Scan(&st.MeasuredAt, &st.OpenRuns, &st.ClosedRuns, &st.ActiveBytes, &st.RetainedBytes, &st.Events)
	if err == pgx.ErrNoRows {
		return days, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return days, &st, nil
}
