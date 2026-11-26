package store

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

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
	_, err := db.Pool.Exec(ctx, `INSERT INTO usage_daily (ns, day, metric, value)
		SELECT x.ns, x.day::date, x.metric, x.value FROM unnest($1::text[], $2::text[], $3::text[], $4::bigint[]) AS x(ns, day, metric, value)
		WHERE NOT EXISTS (SELECT 1 FROM namespaces n WHERE n.name = x.ns AND (n.deleted_at IS NOT NULL OR n.deleting_at IS NOT NULL))
		ORDER BY 1, 2, 3
		ON CONFLICT (ns, day, metric) DO UPDATE SET value = usage_daily.value + EXCLUDED.value`, nss, days, metrics, values)
	if err != nil {
		db.Usage.restore(m)
		return 0, err
	}
	return len(m), nil
}

// MeasureStorage refreshes namespace_storage for every namespace. It reads every
// open and retained run, so it runs rarely (default hourly) on one replica at a time.
func (db *DB) MeasureStorage(ctx context.Context) error {
	return db.InTx(ctx, func(t *Tx) error {
		var got bool
		if err := t.tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(7233008)`).Scan(&got); err != nil || !got {
			return err // another replica is measuring
		}
		if _, err := t.tx.Exec(ctx, `SET LOCAL statement_timeout = '10min'`); err != nil {
			return err
		}
		_, err := t.tx.Exec(ctx, `WITH per_run AS (
				SELECT r.ns, r.closed_at IS NULL AS open,
					coalesce(octet_length(r.input), 0) + coalesce(octet_length(r.result), 0) + coalesce(octet_length(r.state), 0)
					+ coalesce(pg_column_size(r.error), 0) + coalesce(pg_column_size(r.task_error), 0) + 200 AS run_bytes,
					r.run_id
				FROM runs r),
			steps_b AS (SELECT run_id, sum(coalesce(octet_length(input), 0) + coalesce(octet_length(output), 0)
					+ coalesce(octet_length(heartbeat), 0) + coalesce(pg_column_size(error), 0) + coalesce(pg_column_size(options), 0) + 100) AS b
				FROM steps GROUP BY run_id),
			sig_b AS (SELECT run_id, sum(coalesce(octet_length(payload), 0) + 60) AS b FROM signals GROUP BY run_id),
			ev_b AS (SELECT run_id, count(*) AS n, sum(coalesce(pg_column_size(details), 0) + 60) AS b FROM run_events GROUP BY run_id),
			totals AS (
				SELECT p.ns,
					count(*) FILTER (WHERE p.open) AS open_runs, count(*) FILTER (WHERE NOT p.open) AS closed_runs,
					coalesce(sum(p.run_bytes + coalesce(s.b, 0) + coalesce(g.b, 0) + coalesce(e.b, 0)) FILTER (WHERE p.open), 0) AS active,
					coalesce(sum(p.run_bytes + coalesce(s.b, 0) + coalesce(g.b, 0) + coalesce(e.b, 0)) FILTER (WHERE NOT p.open), 0) AS retained,
					coalesce(sum(e.n), 0) AS events
				FROM per_run p LEFT JOIN steps_b s USING (run_id) LEFT JOIN sig_b g USING (run_id) LEFT JOIN ev_b e USING (run_id)
				GROUP BY p.ns)
			INSERT INTO namespace_storage (ns, measured_at, open_runs, closed_runs, active_bytes, retained_bytes, events)
			SELECT n.name, now(), coalesce(t.open_runs, 0), coalesce(t.closed_runs, 0), coalesce(t.active, 0), coalesce(t.retained, 0), coalesce(t.events, 0)
			FROM namespaces n LEFT JOIN totals t ON t.ns = n.name WHERE n.deleting_at IS NULL AND n.deleted_at IS NULL
			ON CONFLICT (ns) DO UPDATE SET measured_at = EXCLUDED.measured_at, open_runs = EXCLUDED.open_runs,
				closed_runs = EXCLUDED.closed_runs, active_bytes = EXCLUDED.active_bytes,
				retained_bytes = EXCLUDED.retained_bytes, events = EXCLUDED.events`)
		return err
	})
}

// ReadUsage reads daily usage for [from, to] (inclusive, UTC dates) and the latest storage numbers.
func (db *DB) ReadUsage(ctx context.Context, ns string, from, to time.Time) ([]api.UsageDay, *api.StorageUsage, error) {
	rows, err := db.Pool.Query(ctx, `SELECT to_char(day, 'YYYY-MM-DD'), metric, value FROM usage_daily
		WHERE ns = $1 AND day BETWEEN $2::date AND $3::date ORDER BY day, metric`, ns, from.Format(time.DateOnly), to.Format(time.DateOnly))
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
			day.Actions += m[a]
		}
		days = append(days, day)
	}
	var st api.StorageUsage
	err = db.Pool.QueryRow(ctx, `SELECT measured_at, open_runs, closed_runs, active_bytes, retained_bytes, events
		FROM namespace_storage WHERE ns = $1`, ns).Scan(&st.MeasuredAt, &st.OpenRuns, &st.ClosedRuns, &st.ActiveBytes, &st.RetainedBytes, &st.Events)
	if err == pgx.ErrNoRows {
		return days, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return days, &st, nil
}
