package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- payload cleanup (docs/concepts/payload-cleanup.md, migration 0016) ----

// How the cleanup stays safe without per-reference locks (migration 0016):
//
//   - A reference writer (trigger sutra_payload_ref_set) row-locks the object's orphan
//     row if there is one, and deletes it, or fails if it is fenced (deleting_at set).
//   - The job writes orphan rows as candidates, then waits until every transaction
//     older than that write has ended (PayloadBarrier), then confirms the candidates
//     that still have no reference (ConfirmPayloadOrphans). A writer that checked
//     before the candidate existed has ended by then and its reference is visible; a
//     writer that checks after sees the row and deletes it. So a confirmed row always
//     means "no reference since unreferenced_since".
//   - The delete claims a confirmed row (row lock + recheck + fence) in one transaction.
//     A writer either locked the row first (the claim then finds it gone) or sees the
//     fence and fails.
//
// Object names are read from the reference bytes as UTF-8 text (convert_from), the
// same string Go wrote; namespaces may hold any UTF-8.

// refPrefixHex is the payload reference prefix (NUL + "sutra-ref:") as SQL bytea.
const refPrefixHex = `'\x0073757472612d7265663a'::bytea`

// PayloadGCState is the cleanup job's saved progress.
type PayloadGCState struct {
	BackfillTable  string // next table to backfill; "" = done
	BackfillCursor string
	BackfillDoneAt *time.Time
	ScanCursor     string // last object name looked at in the current listing
	ScanStartedAt  *time.Time
	LastFullScanAt *time.Time
}

func (db *DB) PayloadGCState(ctx context.Context) (*PayloadGCState, error) {
	var s PayloadGCState
	err := db.Pool.QueryRow(ctx, `SELECT backfill_table, backfill_cursor, backfill_done_at, scan_cursor, scan_started_at, last_full_scan_at
		FROM payload_gc_state WHERE id = 1`).Scan(&s.BackfillTable, &s.BackfillCursor, &s.BackfillDoneAt, &s.ScanCursor, &s.ScanStartedAt, &s.LastFullScanAt)
	return &s, err
}

// SetPayloadScanCursor saves listing progress. done = a full listing finished.
func (db *DB) SetPayloadScanCursor(ctx context.Context, cursor string, done bool) error {
	_, err := db.Pool.Exec(ctx, `UPDATE payload_gc_state SET scan_cursor = $1,
		scan_started_at = CASE WHEN scan_cursor = '' AND $1 <> '' THEN now() WHEN $2 THEN NULL ELSE scan_started_at END,
		last_full_scan_at = CASE WHEN $2 THEN now() ELSE last_full_scan_at END, updated_at = now() WHERE id = 1`, cursor, done)
	return err
}

// payloadBackfillTables is the order the backfill walks the tables in.
var payloadBackfillTables = []string{"runs", "steps", "signals", "bulk_operations"}

// payloadBackfillPage registers the references of one page of a table (by primary key
// after cursor) and returns the next cursor and how many rows it read. ON CONFLICT DO
// NOTHING: a row the trigger registered meanwhile keeps the trigger's (newer) entry.
var payloadBackfillPage = map[string]string{
	"runs": `WITH page AS (SELECT run_id, input, result, state FROM runs WHERE run_id > $1::uuid ORDER BY run_id LIMIT $2),
		ins AS (INSERT INTO payload_refs (src, key, object)
			SELECT v.src, p.run_id::text, convert_from(substring(v.val FROM 12), 'UTF8')
			FROM page p CROSS JOIN LATERAL (VALUES (1::smallint, p.input), (2::smallint, p.result), (3::smallint, p.state)) v(src, val)
			WHERE substring(v.val FOR 11) = ` + refPrefixHex + ` ON CONFLICT DO NOTHING RETURNING 1)
		SELECT coalesce((SELECT run_id::text FROM page ORDER BY run_id DESC LIMIT 1), ''), (SELECT count(*) FROM page), (SELECT count(*) FROM ins)`,
	"steps": `WITH page AS (SELECT run_id, seq, input, output, heartbeat FROM steps
			WHERE (run_id, seq) > (split_part($1, '/', 1)::uuid, split_part($1, '/', 2)::int) ORDER BY run_id, seq LIMIT $2),
		ins AS (INSERT INTO payload_refs (src, key, object)
			SELECT v.src, p.run_id::text || '/' || p.seq, convert_from(substring(v.val FROM 12), 'UTF8')
			FROM page p CROSS JOIN LATERAL (VALUES (4::smallint, p.input), (5::smallint, p.output), (6::smallint, p.heartbeat)) v(src, val)
			WHERE substring(v.val FOR 11) = ` + refPrefixHex + ` ON CONFLICT DO NOTHING RETURNING 1)
		SELECT coalesce((SELECT run_id::text || '/' || seq FROM page ORDER BY run_id DESC, seq DESC LIMIT 1), ''), (SELECT count(*) FROM page), (SELECT count(*) FROM ins)`,
	"signals": `WITH page AS (SELECT id, payload FROM signals WHERE id > $1::bigint ORDER BY id LIMIT $2),
		ins AS (INSERT INTO payload_refs (src, key, object)
			SELECT 7::smallint, p.id::text, convert_from(substring(p.payload FROM 12), 'UTF8') FROM page p
			WHERE substring(p.payload FOR 11) = ` + refPrefixHex + ` ON CONFLICT DO NOTHING RETURNING 1)
		SELECT coalesce((SELECT id::text FROM page ORDER BY id DESC LIMIT 1), ''), (SELECT count(*) FROM page), (SELECT count(*) FROM ins)`,
	"bulk_operations": `WITH page AS (SELECT id, signal_payload FROM bulk_operations WHERE id > $1::uuid ORDER BY id LIMIT $2),
		ins AS (INSERT INTO payload_refs (src, key, object)
			SELECT 8::smallint, p.id::text, convert_from(substring(p.signal_payload FROM 12), 'UTF8') FROM page p
			WHERE substring(p.signal_payload FOR 11) = ` + refPrefixHex + ` ON CONFLICT DO NOTHING RETURNING 1)
		SELECT coalesce((SELECT id::text FROM page ORDER BY id DESC LIMIT 1), ''), (SELECT count(*) FROM page), (SELECT count(*) FROM ins)`,
}

// firstCursor is the cursor before the first row of each table.
var firstCursor = map[string]string{
	"runs": "00000000-0000-0000-0000-000000000000", "steps": "00000000-0000-0000-0000-000000000000/-2147483648",
	"signals": "-9223372036854775808", "bulk_operations": "00000000-0000-0000-0000-000000000000",
}

// BackfillPayloadRefs registers the references of one page of rows that existed
// before migration 0016 (rows written since are registered by the triggers) and saves
// the progress. done = every table has been walked.
func (db *DB) BackfillPayloadRefs(ctx context.Context, limit int) (rows, added int64, done bool, err error) {
	st, err := db.PayloadGCState(ctx)
	if err != nil {
		return 0, 0, false, err
	}
	table := st.BackfillTable
	if table == "" {
		return 0, 0, true, nil
	}
	q, ok := payloadBackfillPage[table]
	if !ok {
		return 0, 0, false, fmt.Errorf("payload backfill: unknown table %q", table)
	}
	cursor := st.BackfillCursor
	if cursor == "" {
		cursor = firstCursor[table]
	}
	var next string
	if err := db.Pool.QueryRow(ctx, q, cursor, limit).Scan(&next, &rows, &added); err != nil {
		return 0, 0, false, fmt.Errorf("payload backfill %s: %w", table, err)
	}
	if rows < int64(limit) { // this table is done: move to the next one
		next = ""
		for i, t := range payloadBackfillTables {
			if t == table {
				if i+1 < len(payloadBackfillTables) {
					table = payloadBackfillTables[i+1]
				} else {
					table = ""
				}
				break
			}
		}
	}
	_, err = db.Pool.Exec(ctx, `UPDATE payload_gc_state SET backfill_table = $1, backfill_cursor = $2,
		backfill_done_at = CASE WHEN $1 = '' THEN coalesce(backfill_done_at, now()) ELSE NULL END, updated_at = now() WHERE id = 1`, table, next)
	return rows, added, table == "", err
}

// PayloadObject is one object in the bucket, as listed.
type PayloadObject struct {
	Name       string
	Generation int64
	Size       int64
	Created    time.Time
}

// ReferencedPayloads returns which of the objects have at least one reference.
func (db *DB) ReferencedPayloads(ctx context.Context, objects []string) (map[string]bool, error) {
	rows, err := db.Pool.Query(ctx, `SELECT DISTINCT object FROM payload_refs WHERE object = ANY($1)`, objects)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			rows.Close()
			return nil, err
		}
		out[o] = true
	}
	rows.Close()
	return out, rows.Err()
}

// ForgetPayloadOrphans drops orphan rows of objects that have references again
// (normally the trigger already did; this covers rows from before a reference).
func (db *DB) ForgetPayloadOrphans(ctx context.Context, objects []string) error {
	if len(objects) == 0 {
		return nil
	}
	_, err := db.Pool.Exec(ctx, `DELETE FROM payload_orphans o WHERE o.object = ANY($1) AND o.deleting_at IS NULL
		AND EXISTS (SELECT 1 FROM payload_refs r WHERE r.object = o.object)`, objects)
	return err
}

// MarkPayloadOrphan records obj as a candidate orphan (no committed reference now).
// It is not due until ConfirmPayloadOrphans confirms it after a PayloadBarrier.
// Returns whether a new row was made.
func (db *DB) MarkPayloadOrphan(ctx context.Context, obj PayloadObject) (bool, error) {
	tag, err := db.Pool.Exec(ctx, `INSERT INTO payload_orphans (object, generation, size_bytes, created_at, marked_at)
		SELECT $1, $2, $3, $4, clock_timestamp() WHERE NOT EXISTS (SELECT 1 FROM payload_refs WHERE object = $1)
		ON CONFLICT (object) DO NOTHING`, obj.Name, obj.Generation, obj.Size, obj.Created)
	return err == nil && tag.RowsAffected() == 1, err
}

// ErrBarrierTimeout means older transactions were still open when the wait ended.
var ErrBarrierTimeout = errors.New("payload barrier: older transactions still running")

// PayloadBarrier waits until every transaction that was running when it was called
// has ended (committed or rolled back), and returns the database time it was called
// at: every candidate marked before that time can now be confirmed. It takes a
// transaction ID and waits until the oldest running transaction is newer.
func (db *DB) PayloadBarrier(ctx context.Context, timeout time.Duration) (time.Time, error) {
	var at time.Time
	var xid string
	if err := db.Pool.QueryRow(ctx, `SELECT clock_timestamp(), pg_current_xact_id()::text`).Scan(&at, &xid); err != nil {
		return at, err
	}
	deadline := time.Now().Add(timeout)
	wait := 5 * time.Millisecond
	for {
		var passed bool
		if err := db.Pool.QueryRow(ctx, `SELECT pg_snapshot_xmin(pg_current_snapshot()) > $1::xid8`, xid).Scan(&passed); err != nil {
			return at, err
		}
		if passed {
			return at, nil
		}
		if time.Now().After(deadline) {
			return at, ErrBarrierTimeout
		}
		select {
		case <-ctx.Done():
			return at, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(wait*2, 500*time.Millisecond)
	}
}

// ConfirmPayloadOrphans settles candidates marked before `before` (a PayloadBarrier
// time): those that got a reference are dropped, the rest start their grace period at
// marked_at. Returns how many were confirmed and dropped.
func (db *DB) ConfirmPayloadOrphans(ctx context.Context, before time.Time) (confirmed, dropped int64, err error) {
	err = db.InTx(ctx, func(t *Tx) error {
		tag, err := t.tx.Exec(ctx, `DELETE FROM payload_orphans o WHERE o.unreferenced_since IS NULL AND o.marked_at < $1
			AND EXISTS (SELECT 1 FROM payload_refs r WHERE r.object = o.object)`, before)
		if err != nil {
			return err
		}
		dropped = tag.RowsAffected()
		tag, err = t.tx.Exec(ctx, `UPDATE payload_orphans o SET unreferenced_since = o.marked_at
			WHERE o.unreferenced_since IS NULL AND o.marked_at < $1
			AND NOT EXISTS (SELECT 1 FROM payload_refs r WHERE r.object = o.object)`, before)
		confirmed = tag.RowsAffected()
		return err
	})
	return confirmed, dropped, err
}

// PayloadOrphan is an object without references, waiting for its grace period.
type PayloadOrphan struct {
	Object            string
	Generation        int64
	Size              int64
	Created           time.Time
	UnreferencedSince time.Time
	Deleting          bool
}

// DuePayloadOrphans returns confirmed orphans unreferenced for longer than grace whose
// object is also older than grace. A row fenced (deleting_at) longer than staleFence
// ago was left by a job that stopped mid-delete; it is included so the delete is
// finished. A live job never holds a fence that long (its pass is bounded by its slice).
func (db *DB) DuePayloadOrphans(ctx context.Context, grace, staleFence time.Duration, limit int) ([]PayloadOrphan, error) {
	rows, err := db.Pool.Query(ctx, `SELECT object, generation, size_bytes, created_at, unreferenced_since, deleting_at IS NOT NULL
		FROM payload_orphans
		WHERE unreferenced_since < now() - $1::interval AND created_at < now() - $1::interval
		  AND (deleting_at IS NULL OR deleting_at < now() - $3::interval)
		ORDER BY unreferenced_since LIMIT $2`, grace, limit, staleFence)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (PayloadOrphan, error) {
		var o PayloadOrphan
		err := r.Scan(&o.Object, &o.Generation, &o.Size, &o.Created, &o.UnreferencedSince, &o.Deleting)
		return o, err
	})
}

// ErrPayloadReferenced means an orphan got a reference before it could be claimed.
var ErrPayloadReferenced = errors.New("payload object is referenced")

// ClaimPayloadOrphan is the last check before a delete. It row-locks the confirmed
// orphan row (a reference writer locks the same row), checks it is still due and not
// fenced by a live delete, rechecks in a new snapshot that no row references the
// object, then fences it (deleting_at). From then until the row is dropped, writing a
// reference to the object fails. Returns ErrPayloadReferenced (and drops the row) if
// a reference appeared, ErrNotFound if the row is gone, not due or fenced.
func (db *DB) ClaimPayloadOrphan(ctx context.Context, object string, grace, staleFence time.Duration) (*PayloadOrphan, error) {
	var o PayloadOrphan
	err := db.InTx(ctx, func(t *Tx) error {
		err := t.tx.QueryRow(ctx, `SELECT object, generation, size_bytes, created_at, unreferenced_since FROM payload_orphans
			WHERE object = $1 AND unreferenced_since < now() - $2::interval AND created_at < now() - $2::interval
			  AND (deleting_at IS NULL OR deleting_at < now() - $3::interval) FOR UPDATE`, object, grace, staleFence).Scan(
			&o.Object, &o.Generation, &o.Size, &o.Created, &o.UnreferencedSince)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var referenced bool
		if err := t.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM payload_refs WHERE object = $1)`, object).Scan(&referenced); err != nil {
			return err
		}
		if referenced {
			if _, err := t.tx.Exec(ctx, `DELETE FROM payload_orphans WHERE object = $1`, object); err != nil {
				return err
			}
			return ErrPayloadReferenced
		}
		_, err = t.tx.Exec(ctx, `UPDATE payload_orphans SET deleting_at = now() WHERE object = $1`, object)
		return err
	})
	if err != nil {
		return nil, err
	}
	o.Deleting = true
	return &o, nil
}

// ReleasePayloadOrphan undoes a claim after a delete that failed (it is retried later).
func (db *DB) ReleasePayloadOrphan(ctx context.Context, object string) error {
	_, err := db.Pool.Exec(ctx, `UPDATE payload_orphans SET deleting_at = NULL WHERE object = $1`, object)
	return err
}

// DropPayloadOrphan removes an orphan row once its object is deleted (or gone).
func (db *DB) DropPayloadOrphan(ctx context.Context, object string) error {
	_, err := db.Pool.Exec(ctx, `DELETE FROM payload_orphans WHERE object = $1`, object)
	return err
}

// PayloadOrphanStats is the size of the orphan backlog, for metrics.
type PayloadOrphanStats struct {
	Orphans, OrphanBytes, Due, DueBytes, Refs int64
}

func (db *DB) PayloadOrphanStats(ctx context.Context, grace time.Duration) (PayloadOrphanStats, error) {
	var s PayloadOrphanStats
	err := db.Pool.QueryRow(ctx, `SELECT count(*), coalesce(sum(size_bytes), 0)::bigint,
		count(*) FILTER (WHERE unreferenced_since < now() - $1::interval AND created_at < now() - $1::interval),
		coalesce(sum(size_bytes) FILTER (WHERE unreferenced_since < now() - $1::interval AND created_at < now() - $1::interval), 0)::bigint,
		(SELECT count(*) FROM payload_refs)
		FROM payload_orphans`, grace).Scan(&s.Orphans, &s.OrphanBytes, &s.Due, &s.DueBytes, &s.Refs)
	return s, err
}

// ---- verify (after a restore) ----

// PayloadRefRow is one stored payload reference found in the tables.
type PayloadRefRow struct {
	NS         string
	WorkflowID string
	RunID      string // empty for bulk operations
	Where      string // e.g. "steps.output (seq 3)"
	Object     string
}

// ScanPayloadRefs walks every stored reference of ns ("" = all namespaces) straight
// from the tables (not from payload_refs, so it also works where cleanup never ran),
// one page per call, by run. Returns the next cursor ("" = done).
func (db *DB) ScanPayloadRefs(ctx context.Context, ns, after string, runs int) ([]PayloadRefRow, string, error) {
	if after == "" {
		after = "00000000-0000-0000-0000-000000000000"
	}
	rows, err := db.Pool.Query(ctx, `WITH page AS (
			SELECT run_id, ns, workflow_id, input, result, state FROM runs
			WHERE run_id > $1::uuid AND ($2 = '' OR ns = $2) ORDER BY run_id LIMIT $3)
		SELECT p.ns, p.workflow_id, p.run_id::text, v.place, convert_from(substring(v.val FROM 12), 'UTF8'), (SELECT run_id::text FROM page ORDER BY run_id DESC LIMIT 1)
		FROM page p CROSS JOIN LATERAL (VALUES ('runs.input', p.input), ('runs.result', p.result), ('runs.state', p.state)) v(place, val)
		WHERE substring(v.val FOR 11) = `+refPrefixHex+`
		UNION ALL
		SELECT p.ns, p.workflow_id, p.run_id::text, v.place || ' (seq ' || s.seq || ')', convert_from(substring(v.val FROM 12), 'UTF8'), NULL
		FROM page p JOIN steps s ON s.run_id = p.run_id
		CROSS JOIN LATERAL (VALUES ('steps.input', s.input), ('steps.output', s.output), ('steps.heartbeat', s.heartbeat)) v(place, val)
		WHERE substring(v.val FOR 11) = `+refPrefixHex+`
		UNION ALL
		SELECT p.ns, p.workflow_id, p.run_id::text, 'signals.payload (' || g.name || ', id ' || g.id || ')', convert_from(substring(g.payload FROM 12), 'UTF8'), NULL
		FROM page p JOIN signals g ON g.run_id = p.run_id
		WHERE substring(g.payload FOR 11) = `+refPrefixHex+`
		UNION ALL
		SELECT NULL, NULL, NULL, NULL, NULL, (SELECT run_id::text FROM page ORDER BY run_id DESC LIMIT 1)`, after, ns, runs)
	if err != nil {
		return nil, "", err
	}
	var out []PayloadRefRow
	next := ""
	for rows.Next() {
		var r PayloadRefRow
		var nsv, wid, rid, where, obj, last *string
		if err := rows.Scan(&nsv, &wid, &rid, &where, &obj, &last); err != nil {
			rows.Close()
			return nil, "", err
		}
		if last != nil {
			next = *last
		}
		if obj == nil {
			continue
		}
		r.NS, r.WorkflowID, r.RunID, r.Where, r.Object = *nsv, *wid, *rid, *where, *obj
		out = append(out, r)
	}
	rows.Close()
	return out, next, rows.Err()
}

// BulkPayloadRefs returns references held by bulk operations of ns ("" = all).
func (db *DB) BulkPayloadRefs(ctx context.Context, ns string) ([]PayloadRefRow, error) {
	rows, err := db.Pool.Query(ctx, `SELECT ns, id::text, convert_from(substring(signal_payload FROM 12), 'UTF8') FROM bulk_operations
		WHERE ($1 = '' OR ns = $1) AND substring(signal_payload FOR 11) = `+refPrefixHex, ns)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (PayloadRefRow, error) {
		var p PayloadRefRow
		var id string
		err := r.Scan(&p.NS, &id, &p.Object)
		p.Where = "bulk_operations.signal_payload (operation " + id + ")"
		return p, err
	})
}
