package store

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/debrajrout/sutra/sdk/api"
)

// ---- per-namespace limits (docs/concepts/namespace-limits.md) ----

// LimitsSnapshot is what a replica caches per namespace to check a start.
type LimitsSnapshot struct {
	Limits            api.NamespaceLimits
	StorageBytes      *int64 // latest measurement (active + retained), nil if none yet
	StorageMeasuredAt *time.Time
}

// Limited reports whether any limit is set.
func (s *LimitsSnapshot) Limited() bool {
	l := s.Limits
	return l.MaxStartRate != nil || l.MaxOpenRuns != nil || l.MaxStorageBytes != nil
}

// NamespaceLimits reads a namespace's limits and its latest storage measurement.
// A namespace that does not exist yet has no limits.
func (db *DB) NamespaceLimits(ctx context.Context, ns string) (*LimitsSnapshot, error) {
	var s LimitsSnapshot
	var storage *int64
	err := db.Pool.QueryRow(ctx, `SELECT n.max_start_rate, n.start_burst, n.max_open_runs, n.max_storage_bytes,
		s.active_bytes + s.retained_bytes, s.measured_at
		FROM namespaces n LEFT JOIN namespace_storage s ON s.namespace_id = n.id WHERE n.name = $1`, ns).Scan(
		&s.Limits.MaxStartRate, &s.Limits.StartBurst, &s.Limits.MaxOpenRuns, &s.Limits.MaxStorageBytes, &storage, &s.StorageMeasuredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return &s, nil
	}
	s.StorageBytes = storage
	return &s, err
}

// SetNamespaceLimits replaces a namespace's limits (nil fields = no limit), creating
// the namespace if needed. A rate change resets nothing: the bucket keeps its tokens,
// capped at the new burst.
func (db *DB) SetNamespaceLimits(ctx context.Context, ns string, l api.NamespaceLimits) error {
	_, err := db.Pool.Exec(ctx, `INSERT INTO namespaces (name, max_start_rate, start_burst, max_open_runs, max_storage_bytes)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (name) DO UPDATE SET max_start_rate = $2, start_burst = $3, max_open_runs = $4, max_storage_bytes = $5, updated_at = now()`,
		ns, l.MaxStartRate, l.StartBurst, l.MaxOpenRuns, l.MaxStorageBytes)
	return err
}

// OpenRunCount is the exact number of QUEUED + RUNNING runs of a namespace, from the
// trigger-kept counter (migration 0015): 16 small rows, never a scan of runs.
func (db *DB) OpenRunCount(ctx context.Context, ns string) (int64, error) {
	var n int64
	err := db.Pool.QueryRow(ctx, `SELECT coalesce(sum(n), 0)::bigint FROM namespace_open_runs WHERE ns = $1`, ns).Scan(&n)
	return n, err
}

// CountOpenRunsSlow counts open runs from the runs table (for checks and repairs).
func (db *DB) CountOpenRunsSlow(ctx context.Context, ns string) (int64, error) {
	var n int64
	err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM runs WHERE ns = $1 AND status IN ('RUNNING', 'QUEUED')`, ns).Scan(&n)
	return n, err
}

// RecountOpenRuns sets a namespace's open-run counter from the runs table and returns
// the count before and after. Safe while runs start and close: it first locks every
// shard row, so a transaction that changes the count waits until the recount is
// written, and the count it reads (a new snapshot after the locks) includes every
// change that committed before.
func (db *DB) RecountOpenRuns(ctx context.Context, ns string) (before, after int64, err error) {
	err = db.InTx(ctx, func(t *Tx) error {
		if _, err := t.tx.Exec(ctx, `INSERT INTO namespace_open_runs (ns, shard, n)
			SELECT $1, s, 0 FROM generate_series(0, 15) AS s ON CONFLICT DO NOTHING`, ns); err != nil {
			return err
		}
		if err := t.tx.QueryRow(ctx, `SELECT coalesce(sum(n), 0)::bigint FROM (
			SELECT n FROM namespace_open_runs WHERE ns = $1 ORDER BY shard FOR UPDATE) s`, ns).Scan(&before); err != nil {
			return err
		}
		if err := t.tx.QueryRow(ctx, `SELECT count(*) FROM runs WHERE ns = $1 AND status IN ('RUNNING', 'QUEUED')`, ns).Scan(&after); err != nil {
			return err
		}
		_, err := t.tx.Exec(ctx, `UPDATE namespace_open_runs SET n = CASE WHEN shard = 0 THEN $2::bigint ELSE 0 END WHERE ns = $1`, ns, after)
		return err
	})
	return before, after, err
}

// OpenRunCounts returns every namespace's counted open runs (for metrics and drift checks).
func (db *DB) OpenRunCounts(ctx context.Context) (map[string]int64, error) {
	rows, err := db.Pool.Query(ctx, `SELECT ns, sum(n)::bigint FROM namespace_open_runs GROUP BY ns`)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for rows.Next() {
		var ns string
		var n int64
		if err := rows.Scan(&ns, &n); err != nil {
			rows.Close()
			return nil, err
		}
		out[ns] = n
	}
	rows.Close()
	return out, rows.Err()
}

// TakeStartTokens takes up to want tokens from the namespace's shared start bucket
// (rate and burst read from the namespace row, time from the database clock).
// It returns how many it got and, when it got none, how long until one is there.
// limited is false when the namespace has no start rate limit (take as many as you like).
func (db *DB) TakeStartTokens(ctx context.Context, ns string, want int) (granted int, wait time.Duration, limited bool, err error) {
	return db.takeStartTokens(ctx, ns, want, true)
}

func (db *DB) takeStartTokens(ctx context.Context, ns string, want int, again bool) (granted int, wait time.Duration, limited bool, err error) {
	var rate, avail *float64
	var got *int
	err = db.Pool.QueryRow(ctx, `WITH lim AS (
		SELECT max_start_rate AS rate, coalesce(start_burst, greatest(1, ceil(max_start_rate)))::float8 AS burst
		FROM namespaces WHERE name = $1 AND max_start_rate IS NOT NULL
	), ensure AS (
		INSERT INTO namespace_start_buckets (ns, tokens, updated_at)
		SELECT $1, burst, clock_timestamp() FROM lim ON CONFLICT (ns) DO NOTHING
	), cur AS (
		-- now is read before this statement may wait for the row lock. If another
		-- replica updated the row meanwhile, updated_at is newer than now: no refill
		-- (greatest 0), and updated_at never moves back, so no time is counted twice.
		SELECT b.ns, t.now, lim.rate,
			least(lim.burst, b.tokens + lim.rate * greatest(0, extract(epoch FROM t.now - b.updated_at))) AS avail
		FROM namespace_start_buckets b CROSS JOIN lim CROSS JOIN LATERAL (SELECT clock_timestamp() AS now) t
		WHERE b.ns = $1 FOR UPDATE OF b
	), upd AS (
		UPDATE namespace_start_buckets b SET tokens = cur.avail - least(floor(cur.avail), $2), updated_at = greatest(b.updated_at, cur.now)
		FROM cur WHERE b.ns = cur.ns
		RETURNING least(floor(cur.avail), $2)::int AS granted, cur.avail, cur.rate
	)
	SELECT (SELECT rate FROM lim), upd.granted, upd.avail FROM (SELECT 1) one LEFT JOIN upd ON true`, ns, want).Scan(&rate, &got, &avail)
	if err != nil || rate == nil {
		return 0, 0, false, err
	}
	if got == nil {
		// First use: the row was just inserted by this statement and is not visible to
		// its own UPDATE. Take again; the bucket starts full.
		if !again {
			return 0, 0, true, errors.New("start bucket row missing")
		}
		return db.takeStartTokens(ctx, ns, want, false)
	}
	if *got > 0 {
		return *got, 0, true, nil
	}
	missing := 1 - *avail
	if missing < 0 {
		missing = 0
	}
	return 0, time.Duration(math.Ceil(missing / *rate * float64(time.Second))), true, nil
}

// StartsRejectedToday reads today's 429 counts by code (usage metrics).
func (db *DB) StartsRejectedToday(ctx context.Context, ns string) (map[string]int64, error) {
	rows, err := db.Pool.Query(ctx, `SELECT metric, value FROM usage_daily
		WHERE namespace_id = (SELECT id FROM namespaces WHERE name = $1) AND day = (now() AT TIME ZONE 'UTC')::date AND metric LIKE $2`, ns, api.UsageStartsRejectedPrefix+"%")
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for rows.Next() {
		var m string
		var v int64
		if err := rows.Scan(&m, &v); err != nil {
			rows.Close()
			return nil, err
		}
		out[m[len(api.UsageStartsRejectedPrefix):]] = v
	}
	rows.Close()
	return out, rows.Err()
}

// OpenRunDrift compares the open-run counter with the runs table for every namespace,
// in one statement (one snapshot, so in-flight changes cannot show up as drift).
// It returns counter minus real count, per namespace; 0 everywhere = no drift.
func (db *DB) OpenRunDrift(ctx context.Context) (map[string]int64, error) {
	rows, err := db.Pool.Query(ctx, `SELECT coalesce(c.ns, r.ns), coalesce(c.n, 0) - coalesce(r.n, 0)
		FROM (SELECT ns, sum(n)::bigint AS n FROM namespace_open_runs GROUP BY ns) c
		FULL JOIN (SELECT ns, count(*) AS n FROM runs WHERE status IN ('RUNNING', 'QUEUED') GROUP BY ns) r ON r.ns = c.ns`)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for rows.Next() {
		var ns string
		var d int64
		if err := rows.Scan(&ns, &d); err != nil {
			rows.Close()
			return nil, err
		}
		out[ns] = d
	}
	rows.Close()
	return out, rows.Err()
}

// LimitGauge is one namespace's limits and use, for the metrics endpoint.
type LimitGauge struct {
	NS           string
	Limits       api.NamespaceLimits
	OpenRuns     int64
	StorageBytes *int64
}

// LimitGauges reads limits and use of every namespace that has a limit or open runs.
func (db *DB) LimitGauges(ctx context.Context) ([]LimitGauge, error) {
	rows, err := db.Pool.Query(ctx, `SELECT n.name, n.max_start_rate, n.start_burst, n.max_open_runs, n.max_storage_bytes,
		coalesce((SELECT sum(c.n) FROM namespace_open_runs c WHERE c.ns = n.name), 0)::bigint,
		(SELECT s.active_bytes + s.retained_bytes FROM namespace_storage s WHERE s.namespace_id = n.id)
		FROM namespaces n WHERE n.deleted_at IS NULL
		AND (n.max_start_rate IS NOT NULL OR n.max_open_runs IS NOT NULL OR n.max_storage_bytes IS NOT NULL
			OR EXISTS (SELECT 1 FROM namespace_open_runs c WHERE c.ns = n.name AND c.n <> 0))`)
	if err != nil {
		return nil, err
	}
	var out []LimitGauge
	for rows.Next() {
		var g LimitGauge
		if err := rows.Scan(&g.NS, &g.Limits.MaxStartRate, &g.Limits.StartBurst, &g.Limits.MaxOpenRuns, &g.Limits.MaxStorageBytes,
			&g.OpenRuns, &g.StorageBytes); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, g)
	}
	rows.Close()
	return out, rows.Err()
}
