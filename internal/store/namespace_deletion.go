package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrNamespaceClosed = errors.New("namespace is being deleted or has been deleted")
var ErrNamespaceBusy = errors.New("stop all open workflows and pause all schedules before deleting this namespace")

// LockNamespace uses a separate pool so lock holders can still acquire database
// connections for normal operations. A transaction-scoped lock releases on disconnect.
func (db *DB) LockNamespace(ctx context.Context, ns string, exclusive bool) (func(), error) {
	pool := db.namespaceLocks
	if pool == nil {
		pool = db.Pool
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	release := func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}
	query := `SELECT pg_advisory_xact_lock_shared(hashtextextended($1, 72330007))`
	if exclusive {
		query = `SELECT pg_advisory_xact_lock(hashtextextended($1, 72330007))`
	}
	if _, err := tx.Exec(ctx, query, ns); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (db *DB) NamespaceClosed(ctx context.Context, ns string) (bool, error) {
	var closed bool
	err := db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM namespaces WHERE name = $1 AND deleting_at IS NOT NULL)`, ns).Scan(&closed)
	return closed, err
}

func (db *DB) BeginNamespaceDeletion(ctx context.Context, ns string, actor uuid.UUID) (done bool, err error) {
	err = db.InTx(ctx, func(tx *Tx) error {
		var deleting, deleted, protected bool
		var request *uuid.UUID
		err := tx.tx.QueryRow(ctx, `SELECT deleting_at IS NOT NULL, deleted_at IS NOT NULL,deletion_protected,deletion_id FROM namespaces WHERE name = $1 FOR UPDATE`, ns).Scan(&deleting, &deleted, &protected, &request)
		if err != nil {
			return notFound(err)
		}
		done = deleted
		if deleted {
			return nil
		}
		if protected || ns == "default" || ns == "*" {
			return ErrProtected
		}
		if deleting {
			_, err = tx.tx.Exec(ctx, `UPDATE namespaces SET deletion_error = '' WHERE name = $1`, ns)
			if err != nil {
				return err
			}
			return tx.recordSecurity(ctx, actor, ns, "namespace.retry", request, nil)
		}
		var busy bool
		// An enabled schedule blocks deletion even if its next-fire time is empty.
		if err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schedules WHERE ns = $1 AND NOT paused)
			OR EXISTS (SELECT 1 FROM runs WHERE ns = $1 AND status IN ('RUNNING', 'QUEUED'))`, ns).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrNamespaceBusy
		}
		id := uuid.New()
		var deadline time.Time
		if err := tx.tx.QueryRow(ctx, `UPDATE namespaces SET deleting_at = now(),deletion_id=$2,
 purge_after=now()+recovery_days*interval '24 hours' WHERE name = $1 RETURNING purge_after`, ns, id).Scan(&deadline); err != nil {
			return err
		}
		tag, err := tx.tx.Exec(ctx, `UPDATE api_keys SET revoked_at = now() WHERE ns = $1 AND revoked_at IS NULL`, ns)
		if err != nil {
			return err
		}
		return tx.recordSecurity(ctx, actor, ns, "namespace.delete", &id, map[string]any{"purge_after": deadline, "keys_revoked": tag.RowsAffected()})
	})
	return done, err
}

// Archive keys are derived for interrupted uploads as well as committed archives.
func (db *DB) NamespaceArchiveObjects(ctx context.Context, ns string) ([]string, error) {
	rows, err := db.Pool.Query(ctx, `SELECT DISTINCT object FROM (
		SELECT object FROM archived_runs WHERE ns = $1
		UNION ALL SELECT parquet_object FROM archived_runs WHERE ns = $1
		UNION ALL SELECT 'analytics/v1/closed_date=' || to_char(closed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD') || '/' || run_id || '.parquet' FROM archived_runs WHERE ns = $1 AND parquet_pending
		UNION ALL SELECT 'archive/' || ns || '/' || to_char(closed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD') || '/' || workflow_id || '/' || run_id || '.json.gz' FROM runs WHERE ns = $1 AND closed_at IS NOT NULL
	) AS objects WHERE object IS NOT NULL AND object <> ''`, ns)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (db *DB) FinishNamespaceDeletion(ctx context.Context, ns string) error {
	return db.InTx(ctx, func(tx *Tx) error {
		for _, query := range []string{
			`DELETE FROM schedule_backfills WHERE ns = $1`,
			`DELETE FROM schedules WHERE ns = $1`,
			`DELETE FROM bulk_operations WHERE ns = $1`, // cascades to bulk_operation_items
			`DELETE FROM api_keys WHERE ns = $1`,
			`DELETE FROM access_roles WHERE ns = $1`,
			`DELETE FROM archived_runs WHERE ns = $1`,
			`DELETE FROM runs WHERE ns = $1`, // cascades to steps, signals, tasks and events
			`DELETE FROM usage_daily WHERE ns = $1`,
			`DELETE FROM namespace_storage WHERE ns = $1`,
			`DELETE FROM closed_run_storage WHERE ns = $1`,
			`DELETE FROM closed_run_deletions WHERE ns = $1`,
			`DELETE FROM queues WHERE ns = $1`,
			`DELETE FROM concurrency_groups WHERE ns = $1`,
			`DELETE FROM namespace_open_runs WHERE ns = $1`, // limits state (0015)
			`DELETE FROM namespace_start_buckets WHERE ns = $1`,
			`UPDATE namespaces SET deleted_at = now() WHERE name = $1`,
		} {
			if _, err := tx.tx.Exec(ctx, query, ns); err != nil {
				return err
			}
		}
		return nil
	})
}

func (db *DB) PendingNamespaceDeletions(ctx context.Context) ([]string, error) {
	rows, err := db.Pool.Query(ctx, `SELECT name FROM namespaces WHERE deleting_at IS NOT NULL AND deleted_at IS NULL
		AND NOT deletion_protected AND (purge_after IS NULL OR purge_after <= now()) AND deletion_error = '' ORDER BY deleting_at LIMIT 20`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ClaimNamespacePurge runs under the exclusive namespace lock. Persist the
// irreversible transition before touching object storage, even across restarts.
func (db *DB) ClaimNamespacePurge(ctx context.Context, ns string) (bool, error) {
	tag, err := db.Pool.Exec(ctx, `UPDATE namespaces
 SET purge_started_at = coalesce(purge_started_at,clock_timestamp())
 WHERE name=$1 AND deleting_at IS NOT NULL AND deleted_at IS NULL
 AND NOT deletion_protected AND (purge_after IS NULL OR purge_after <= clock_timestamp())
 AND deletion_error=''`, ns)
	return tag.RowsAffected() == 1, err
}

func (db *DB) FailNamespaceDeletion(ctx context.Context, ns, message string) error {
	_, err := db.Pool.Exec(ctx, `UPDATE namespaces SET deletion_error = $2 WHERE name = $1 AND deleted_at IS NULL`, ns, message)
	return err
}

func (db *DB) NamespaceHasExternalData(ctx context.Context, ns string) (bool, error) {
	const ref = "0073757472612d7265663a" // payload reference prefix: NUL + sutra-ref:
	var hasData bool
	err := db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM archived_runs WHERE ns = $1 AND (coalesce(object, '') <> '' OR coalesce(parquet_object, '') <> ''))
		OR EXISTS (SELECT 1 FROM runs WHERE ns = $1 AND decode($2, 'hex') IN (substring(input for 11), substring(result for 11), substring(state for 11)))
		OR EXISTS (SELECT 1 FROM steps JOIN runs USING (run_id) WHERE ns = $1 AND decode($2, 'hex') IN (substring(steps.input for 11), substring(output for 11), substring(heartbeat for 11)))
		OR EXISTS (SELECT 1 FROM signals JOIN runs USING (run_id) WHERE ns = $1 AND substring(payload for 11) = decode($2, 'hex'))`, ns, ref).Scan(&hasData)
	return hasData, err
}
