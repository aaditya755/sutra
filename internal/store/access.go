package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrRoleUnavailable = errors.New("role unavailable in this namespace")

func (db *DB) CreateRole(ctx context.Context, ns string, actor uuid.UUID, policy api.AccessRole) error {
	return db.InTx(ctx, func(t *Tx) error {
		tag, err := t.tx.Exec(ctx, `INSERT INTO access_roles(ns,name,policy) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, ns, policy.Name, policy)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrRoleUnavailable
		}
		return t.recordSecurity(ctx, actor, ns, "role.create", nil, map[string]any{"policy": policy})
	})
}

func (db *DB) Roles(ctx context.Context, ns string) ([]api.AccessRole, error) {
	rows, err := db.Pool.Query(ctx, `SELECT policy FROM access_roles WHERE ns=$1 AND retired_at IS NULL ORDER BY name`, ns)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[api.AccessRole])
}

func (db *DB) RetireRole(ctx context.Context, ns string, actor uuid.UUID, name string) error {
	return db.InTx(ctx, func(t *Tx) error {
		tag, err := t.tx.Exec(ctx, `UPDATE access_roles SET retired_at=now() WHERE ns=$1 AND name=$2 AND retired_at IS NULL`, ns, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrRoleUnavailable
		}
		tag, err = t.tx.Exec(ctx, `UPDATE api_keys SET revoked_at=now() WHERE ns=$1 AND role=$2 AND revoked_at IS NULL`, ns, name)
		if err != nil {
			return err
		}
		return t.recordSecurity(ctx, actor, ns, "role.retire", nil, map[string]any{"role": name, "keys_revoked": tag.RowsAffected()})
	})
}

type SecurityEvent struct {
	ID      int64           `json:"id"`
	At      time.Time       `json:"at"`
	Actor   uuid.UUID       `json:"actor"`
	Action  string          `json:"action"`
	Target  *uuid.UUID      `json:"target,omitempty"`
	Details json.RawMessage `json:"details"`
}

func (db *DB) SecurityEvents(ctx context.Context, ns string, before int64, action string) ([]SecurityEvent, error) {
	rows, err := db.Pool.Query(ctx, `SELECT id,occurred_at,actor_key,action,target_id,details FROM security_events
 WHERE ns=$1 AND ($2::bigint=0 OR id<$2) AND ($3='' OR action=$3) ORDER BY id DESC LIMIT 51`, ns, before, action)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SecurityEvent])
}

// Exclude user-chosen workflow IDs, tags, payloads, results and error messages.
type RunCount struct {
	Queue        string `json:"queue"`
	WorkflowType string `json:"workflow_type"`
	Status       string `json:"status"`
	Count        int    `json:"count"`
}

func (db *DB) RunCounts(ctx context.Context, ns string, p *api.AccessRole) ([]RunCount, error) {
	var queues, types []string
	if p != nil {
		queues = p.Queues
		types = p.WorkflowTypes
	}
	rows, err := db.Pool.Query(ctx, `WITH recent AS (
 SELECT queue,workflow_type,status FROM runs WHERE ns=$1 AND ($2::boolean OR
 (queue=ANY($3::text[]) AND workflow_type=ANY($4::text[])))
 ORDER BY created_at DESC, run_id DESC LIMIT 500)
 SELECT queue,workflow_type,status,count(*) FROM recent GROUP BY 1,2,3 ORDER BY 1,2,3`, ns, p == nil, queues, types)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[RunCount])
}

func (db *DB) RunAllowed(ctx context.Context, ns, wid string, rid uuid.UUID, p *api.AccessRole) (bool, error) {
	var allowed bool
	err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM runs WHERE ns=$1 AND workflow_id=$2 AND run_id=$3
 AND queue=ANY($4) AND workflow_type=ANY($5))`, ns, wid, rid, p.Queues, p.WorkflowTypes).Scan(&allowed)
	return allowed, err
}

func (db *DB) TaskAllowed(ctx context.Context, ns string, id int64, p *api.AccessRole) (bool, error) {
	var kind, queue, runQueue, typ string
	err := db.Pool.QueryRow(ctx, `SELECT t.kind,t.queue,r.queue,r.workflow_type FROM tasks t JOIN runs r USING(run_id)
 WHERE t.ns=$1 AND r.ns=$1 AND t.id=$2`, ns, id).Scan(&kind, &queue, &runQueue, &typ)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return p.Grants(kind+".work") && p.Matches(queue, typ) && p.Matches(runQueue, typ), nil
}

type scopeKey struct{}

func WithTaskScope(ctx context.Context, p *api.AccessRole) context.Context {
	return context.WithValue(ctx, scopeKey{}, p)
}

func taskFilter(ctx context.Context, queues, types string) (string, []any) {
	p, _ := ctx.Value(scopeKey{}).(*api.AccessRole)
	if p == nil {
		return "", nil
	}
	return " AND EXISTS (SELECT 1 FROM runs r WHERE r.run_id=tasks.run_id AND r.ns=tasks.ns AND r.queue=ANY(" + queues + ") AND r.workflow_type=ANY(" + types + ")) ", []any{p.Queues, p.WorkflowTypes}
}

// Lock the definition before inserting a key so retirement and assignment serialize.
func (t *Tx) lockRole(ctx context.Context, ns, role string) error {
	if !strings.HasPrefix(role, "custom:") {
		return nil
	}
	var name string
	err := t.tx.QueryRow(ctx, `SELECT name FROM access_roles WHERE ns=$1 AND name=$2 AND retired_at IS NULL FOR SHARE`, ns, role).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRoleUnavailable
	}
	return err
}
