package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// A successful change and its event always commit together. Only pass allowlisted metadata.
func (t *Tx) recordSecurity(ctx context.Context, actor uuid.UUID, ns, action string, target *uuid.UUID, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	_, err := t.tx.Exec(ctx, `INSERT INTO security_events(namespace_id,ns,actor_key,action,target_id,details)
 VALUES ((SELECT id FROM namespaces WHERE name=$1),$1,$2,$3,$4,$5)`, ns, actor, action, target, details)
	return err
}

var ErrPolicyConflict = errors.New("namespace unavailable or deletion can no longer be cancelled")
var ErrProtected = errors.New("disable namespace deletion protection separately before deleting")

func (db *DB) SetDeletionPolicy(ctx context.Context, ns string, actor uuid.UUID, protect bool, days int) error {
	return db.InTx(ctx, func(t *Tx) error {
		tag, err := t.tx.Exec(ctx, `UPDATE namespaces SET deletion_protected=$2,recovery_days=$3
 WHERE name=$1 AND deleting_at IS NULL AND name NOT IN ('default','*')`, ns, protect, days)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrPolicyConflict
		}
		return t.recordSecurity(ctx, actor, ns, "namespace.policy", nil, map[string]any{"protected": protect, "recovery_days": days})
	})
}

// Caller holds the same exclusive namespace lock as the cleanup worker.
func (db *DB) CancelDeletion(ctx context.Context, ns string, actor, request uuid.UUID) error {
	return db.InTx(ctx, func(t *Tx) error {
		tag, err := t.tx.Exec(ctx, `UPDATE namespaces SET deletion_protected=true,deleting_at=NULL,
 deletion_id=NULL,purge_after=NULL WHERE name=$1 AND deletion_id=$2 AND deleted_at IS NULL
 AND deletion_error='' AND purge_started_at IS NULL AND purge_after > clock_timestamp()`, ns, request)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrPolicyConflict
		}
		return t.recordSecurity(ctx, actor, ns, "namespace.cancel", &request, nil)
	})
}

var ErrReplacementExists = errors.New("an unrevoked replacement already exists")

// PrepareRotation leaves the old credential usable until the operator verifies
// the replacement and explicitly revokes the old ID. Never reissue a secret.
func (db *DB) PrepareRotation(ctx context.Context, ns string, actor, oldID, newID uuid.UUID, prefix string, hash []byte, expires time.Time) error {
	return db.InTx(ctx, func(t *Tx) error {
		var name, role string
		if err := t.tx.QueryRow(ctx, "SELECT role FROM api_keys WHERE ns=$1 AND id=$2", ns, oldID).Scan(&role); err != nil {
			return notFound(err)
		}
		if err := t.lockRole(ctx, ns, role); err != nil {
			return err
		}
		err := t.tx.QueryRow(ctx, `SELECT name,role FROM api_keys WHERE ns=$1 AND id=$2
 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>clock_timestamp()) FOR UPDATE`, ns, oldID).Scan(&name, &role)
		if err != nil {
			return notFound(err)
		}
		var valid bool
		if err = t.tx.QueryRow(ctx, "SELECT $1::timestamptz > clock_timestamp()", expires).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return ErrInvalidExpiry
		}
		tag, err := t.tx.Exec(ctx, `INSERT INTO api_keys(id,ns,name,role,prefix,hash,expires_at,replaces_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT (replaces_id) WHERE replaces_id IS NOT NULL AND revoked_at IS NULL DO NOTHING`, newID, ns, name, role, prefix, hash, expires, oldID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrReplacementExists
		}
		return t.recordSecurity(ctx, actor, ns, "key.replace", &newID, map[string]any{"role": role, "expires_at": expires, "replaces_id": oldID})
	})
}
