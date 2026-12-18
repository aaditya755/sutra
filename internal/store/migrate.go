package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debrajrout/sutra/migrations"
)

// migrateLockID is the Postgres advisory lock that makes sure only one
// process applies migrations at a time (e.g. several pods starting together).
const migrateLockID = 7233_0001

// MigrateOptions controls how transactional migrations wait for table locks.
//
// A migration that changes a busy table (CREATE TRIGGER, LOCK TABLE, ALTER TABLE)
// needs a lock that conflicts with ordinary writes. While it waits in the lock queue,
// every newer writer of that table queues behind it, so one long transaction (a slow
// report, an idle-in-transaction session) could stop all run writes during a rolling
// deploy. Each attempt therefore runs with lock_timeout: if a lock is not granted in
// time, the attempt rolls back (releasing the queue), waits, and tries again.
type MigrateOptions struct {
	LockTimeout time.Duration // per attempt; 0 = DefaultMigrationLockTimeout
	Attempts    int           // per migration; 0 = DefaultMigrationAttempts
	Backoff     time.Duration // first wait between attempts (doubles, capped at 30s); 0 = 1s
	Log         *slog.Logger  // optional: logs each retry
}

const (
	DefaultMigrationLockTimeout = 5 * time.Second
	DefaultMigrationAttempts    = 20
)

// Migrate applies every migrations/*.sql file not yet applied, in name order,
// each in its own transaction. Safe to run many times and from many pods.
func (db *DB) Migrate(ctx context.Context) ([]string, error) {
	return db.MigrateWith(ctx, MigrateOptions{})
}

// MigrateWith is Migrate with lock-wait options.
func (db *DB) MigrateWith(ctx context.Context, o MigrateOptions) ([]string, error) {
	return db.migrateFrom(ctx, migrations.FS, o)
}

func (db *DB) migrateFrom(ctx context.Context, files fs.FS, o MigrateOptions) ([]string, error) {
	if o.LockTimeout <= 0 {
		o.LockTimeout = DefaultMigrationLockTimeout
	}
	if o.Attempts <= 0 {
		o.Attempts = DefaultMigrationAttempts
	}
	if o.Backoff <= 0 {
		o.Backoff = time.Second
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrateLockID); err != nil {
		return nil, fmt.Errorf("take migration lock: %w", err)
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, migrateLockID) //nolint:errcheck

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}

	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)

	var applied []string
	for _, name := range names {
		version := strings.TrimSuffix(name, ".sql")
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&exists); err != nil {
			return applied, err
		}
		if exists {
			continue
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return applied, err
		}
		if strings.HasPrefix(string(body), noTransaction) {
			if err := applyWithoutTransaction(ctx, conn, name, string(body)); err != nil {
				return applied, err
			}
			if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
				return applied, err
			}
			applied = append(applied, version)
			continue
		}
		if err := applyInTransaction(ctx, conn, name, version, string(body), o); err != nil {
			return applied, err
		}
		applied = append(applied, version)
	}
	return applied, nil
}

// applyInTransaction runs one migration in a transaction with lock_timeout, retrying
// when a lock was not granted in time or Postgres broke a deadlock.
func applyInTransaction(ctx context.Context, conn *pgxpool.Conn, name, version, body string, o MigrateOptions) error {
	wait := o.Backoff
	for attempt := 1; ; attempt++ {
		err := applyOnce(ctx, conn, version, body, o.LockTimeout)
		if err == nil {
			return nil
		}
		if !lockRetryable(err) || attempt >= o.Attempts {
			return fmt.Errorf("migration %s (attempt %d of %d): %w", name, attempt, o.Attempts, err)
		}
		if o.Log != nil {
			o.Log.Warn("migration waited too long for a table lock; retrying (writers were not held up longer than the lock timeout)",
				"migration", name, "attempt", attempt, "lock_timeout", o.LockTimeout, "retry_in", wait, "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait + time.Duration(rand.Int64N(int64(wait)/4+1))):
		}
		wait = min(wait*2, 30*time.Second)
	}
}

func applyOnce(ctx context.Context, conn *pgxpool.Conn, version, body string, lockTimeout time.Duration) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, fmt.Sprintf(`SET LOCAL lock_timeout = '%dms'`, lockTimeout.Milliseconds())); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, body); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// lockRetryable: lock_not_available (lock_timeout) or deadlock_detected.
func lockRetryable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "55P03" || pgErr.Code == "40P01")
}

// noTransaction marks a migration whose statements must run outside a transaction
// (CREATE INDEX CONCURRENTLY). Its statements run one by one and must be safe to rerun:
// if the process stops half way, the next start runs the whole file again.
const noTransaction = "-- sutra:no-transaction"

var concurrentIndex = regexp.MustCompile(`(?i)CREATE\s+(?:UNIQUE\s+)?INDEX\s+CONCURRENTLY\s+IF\s+NOT\s+EXISTS\s+(\w+)\s+ON\s+([\w.]+)\s*\(`)

func applyWithoutTransaction(ctx context.Context, conn *pgxpool.Conn, name, body string) error {
	for _, stmt := range splitStatements(body) {
		// An interrupted concurrent build leaves an INVALID index that IF NOT EXISTS
		// would keep forever. Drop it so the build runs again.
		if m := concurrentIndex.FindStringSubmatch(stmt); m != nil {
			// CREATE INDEX puts the index in the table's schema. The first
			// matching index on search_path may belong to another table.
			var schema, index string
			err := conn.QueryRow(ctx, `SELECT n.nspname, c.relname
				FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
				JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE i.indrelid = to_regclass($2) AND c.relname = $1 AND NOT i.indisvalid`,
				strings.ToLower(m[1]), m[2]).Scan(&schema, &index)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("migration %s: %w", name, err)
			}
			if err == nil {
				if _, err := conn.Exec(ctx, `DROP INDEX CONCURRENTLY IF EXISTS `+pgx.Identifier{schema, index}.Sanitize()); err != nil {
					return fmt.Errorf("migration %s: drop invalid index %s: %w", name, m[1], err)
				}
			}
		}
		if _, err := conn.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return nil
}

// splitStatements splits a no-transaction migration into statements. These files
// hold simple statements only (no function bodies), each ending with ";" at line end.
func splitStatements(body string) []string {
	var out []string
	var cur strings.Builder
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "--") {
			continue
		}
		cur.WriteString(line)
		cur.WriteString("\n")
		if strings.HasSuffix(t, ";") {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}
