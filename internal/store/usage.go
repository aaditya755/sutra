package store

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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

// MeasureStorage refreshes namespace_storage for every namespace and adds storage
// byte-hours to usage_daily. It walks all runs in chunks of storageChunk (by run_id),
// reading each run's steps, signals and events through their run_id indexes, and
// sleeps at least `pause` between chunks, so it never holds the database with one big query.
// Only one replica measures at a time (advisory lock). Sizes are approximate: a run
// that changes during the walk is counted as it was when its chunk was read.
func (db *DB) MeasureStorage(ctx context.Context, pause time.Duration) error {
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(7233008)`).Scan(&got); err != nil || !got {
		return err // another replica is measuring
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(7233008)`) //nolint:errcheck

	type acc struct{ openRuns, closedRuns, active, retained, events int64 }
	totals := map[string]*acc{}
	// Bound the walk even if new UUIDs arrive faster than we read.
	var after, through uuid.UUID
	if err := conn.QueryRow(ctx, `SELECT coalesce((SELECT run_id FROM runs ORDER BY run_id DESC LIMIT 1), $1::uuid)`, uuid.Nil).Scan(&through); err != nil {
		return err
	}
	for after != through {
		started := time.Now()
		rows, err := conn.Query(ctx, `SELECT r.run_id, r.ns, r.closed_at IS NULL,
				coalesce(octet_length(r.input), 0) + coalesce(octet_length(r.result), 0) + coalesce(octet_length(r.state), 0)
					+ coalesce(pg_column_size(r.error), 0) + coalesce(pg_column_size(r.task_error), 0) + 200
				+ coalesce((SELECT sum(coalesce(octet_length(s.input), 0) + coalesce(octet_length(s.output), 0)
					+ coalesce(octet_length(s.heartbeat), 0) + coalesce(pg_column_size(s.error), 0)
					+ coalesce(pg_column_size(s.options), 0) + 100) FROM steps s WHERE s.run_id = r.run_id), 0)
				+ coalesce((SELECT sum(coalesce(octet_length(g.payload), 0) + 60) FROM signals g WHERE g.run_id = r.run_id), 0)
				+ coalesce(e.bytes, 0),
				coalesce(e.n, 0)
			FROM (SELECT * FROM runs WHERE run_id > $1 AND run_id <= $3 ORDER BY run_id LIMIT $2) r
			LEFT JOIN LATERAL (SELECT count(*) AS n, sum(coalesce(pg_column_size(details), 0) + 60) AS bytes
				FROM run_events ev WHERE ev.run_id = r.run_id) e ON true
			ORDER BY r.run_id`, after, storageChunk, through)
		if err != nil {
			return err
		}
		n := 0
		for rows.Next() {
			var ns string
			var open bool
			var bytes, events int64
			if err := rows.Scan(&after, &ns, &open, &bytes, &events); err != nil {
				rows.Close()
				return err
			}
			a := totals[ns]
			if a == nil {
				a = &acc{}
				totals[ns] = a
			}
			if open {
				a.openRuns++
				a.active += bytes
			} else {
				a.closedRuns++
				a.retained += bytes
			}
			a.events += events
			n++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		supervisor.Beat(ctx) // the storage loop is making progress through a long pass
		if n < storageChunk || after == through {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(storagePause(pause, time.Since(started))):
		}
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
			a := totals[ns]
			if a == nil {
				a = &acc{}
			}
			if _, err := t.tx.Exec(ctx, `INSERT INTO namespace_storage (ns, measured_at, open_runs, closed_runs, active_bytes, retained_bytes, events, namespace_id)
				VALUES ($1, now(), $2, $3, $4, $5, $6, $7)
				ON CONFLICT (ns) DO UPDATE SET measured_at = EXCLUDED.measured_at, open_runs = EXCLUDED.open_runs,
					closed_runs = EXCLUDED.closed_runs, active_bytes = EXCLUDED.active_bytes,
					retained_bytes = EXCLUDED.retained_bytes, events = EXCLUDED.events`,
				ns, a.openRuns, a.closedRuns, a.active, a.retained, a.events, p.id); err != nil {
				return err
			}
			// Storage over time: the average of the last and this measurement, times the
			// hours between them. A gap over 2 hours (server down) counts as 2 hours.
			if p.at != nil {
				hours := min(p.now.Sub(*p.at).Hours(), 2)
				if hours > 0 {
					t.Count(ns, api.UsageStorageActiveByteHours, int64(float64(p.active+a.active)/2*hours))
					t.Count(ns, api.UsageStorageRetainedByteHours, int64(float64(p.retained+a.retained)/2*hours))
				}
			}
		}
		return nil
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
