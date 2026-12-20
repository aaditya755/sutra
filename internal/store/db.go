// Package store holds every SQL query Sutra runs. No other package talks to Postgres.
//
// Locking rule (prevents deadlocks): a transaction that changes a run's state locks
// the run row first, then its task rows, then its step rows. Background loops lock
// runs with SKIP LOCKED so they never wait. Claims and heartbeats touch only a task
// row (then its step), never a run row.
package store

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type DB struct {
	Pool           *pgxpool.Pool
	namespaceLocks *pgxpool.Pool

	// Usage collects committed usage counts until the next flush (see usage.go).
	Usage *UsageCounter
	// History controls which events are written (see events.go).
	History HistoryOptions
	// StickyTimeout > 0 turns sticky workers on (docs/concepts/sticky-workers.md): a
	// run's next workflow task waits this long for the worker that cached it.
	StickyTimeout  time.Duration
	wakeups        chan string
	droppedWakeups atomic.Uint64
	notifyBatches  atomic.Uint64
	notifyFailures atomic.Uint64
	notifySent     atomic.Uint64
}

func Open(ctx context.Context, url string, maxConns, namespaceLockMaxConns int32) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = maxConns
	cfg.MaxConnIdleTime = 5 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	lockCfg := cfg.Copy()
	lockCfg.MaxConns = namespaceLockMaxConns
	lockCfg.MinConns, lockCfg.MinIdleConns = 0, 0
	locks, err := pgxpool.NewWithConfig(ctx, lockCfg)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return &DB{Pool: pool, namespaceLocks: locks, Usage: NewUsageCounter(), History: DefaultHistoryOptions()}, nil
}

func (db *DB) Close() {
	if db.namespaceLocks != nil {
		db.namespaceLocks.Close()
	}
	db.Pool.Close()
}

// NamespaceLockPoolStat is the replica's pool snapshot for namespace advisory locks.
func (db *DB) NamespaceLockPoolStat() *pgxpool.Stat {
	return db.namespaceLocks.Stat()
}

func (db *DB) Ping(ctx context.Context) error { return db.Pool.Ping(ctx) }

// Tx is a running transaction. All write queries are methods on Tx.
type Tx struct {
	tx      pgx.Tx
	db      *DB
	wakeups []string   // private to this attempt until commit
	events  []Event    // written in one INSERT just before commit
	usage   usageDelta // added to db.Usage only after the commit succeeds
}

// InTx runs fn in a READ COMMITTED transaction. It retries a few times on
// deadlocks and serialization failures, which Postgres can raise under load.
func (db *DB) InTx(ctx context.Context, fn func(*Tx) error) error {
	return db.inTx(ctx, db.Pool, fn)
}

// Both the pool and an already acquired connection can start a transaction.
type txBeginner interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

func (db *DB) inTx(ctx context.Context, source txBeginner, fn func(*Tx) error) error {
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		err = db.inTxOnce(ctx, source, fn)
		if !isRetryable(err) {
			return err
		}
		time.Sleep(time.Duration(attempt+1) * 10 * time.Millisecond)
	}
	return err
}

func (db *DB) inTxOnce(ctx context.Context, source txBeginner, fn func(*Tx) error) error {
	tx, err := source.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // no-op after commit
	t := &Tx{tx: tx, db: db}
	if err := fn(t); err != nil {
		return err
	}
	if err := t.flushEvents(ctx); err != nil {
		return err
	}
	// Once the work is done, commit even if the caller has gone away (a worker that
	// disconnected mid-claim). A cancel during COMMIT would leave the outcome unknown:
	// Postgres may commit while we report an error, and the usage counts below would be lost.
	if err := tx.Commit(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	// Count only what really committed. A retried transaction starts with a fresh Tx.
	db.Usage.merge(t.usage)
	db.publishWakeups(t.wakeups)
	return nil
}

func isRetryable(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "40P01" || pgErr.Code == "40001" // deadlock, serialization failure
	}
	return false
}

// IsUniqueViolation reports whether err is a unique-index violation.
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// ErrNotFound is returned when a row the caller asked for does not exist.
var ErrNotFound = errors.New("not found")

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
