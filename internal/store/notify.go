package store

import (
	"context"
	"log/slog"
	"time"
)

const notifySQL = `SELECT pg_notify($1, k) FROM unnest($2::text[]) AS k`

// EnableBatchNotify must be called before serving requests or starting loops.
func (db *DB) EnableBatchNotify() { db.wakeups = make(chan string, 4096) }

func (t *Tx) notifyKeys(ctx context.Context, keys ...string) error {
	if t.db.wakeups != nil {
		t.wakeups = append(t.wakeups, keys...)
		return nil
	}
	var err error
	switch len(keys) {
	case 1:
		_, err = t.tx.Exec(ctx, `SELECT pg_notify($1, $2)`, NotifyChannel, keys[0])
	case 2:
		_, err = t.tx.Exec(ctx, `SELECT pg_notify($1, $2), pg_notify($1, $3)`, NotifyChannel, keys[0], keys[1])
	default:
		_, err = t.tx.Exec(ctx, notifySQL, NotifyChannel, keys)
	}
	return err
}

// The task is durable. Never block a committed request or retry it on a lost
// hint. Every matcher rechecks active queues even when LISTEN is disconnected.
func (db *DB) publishWakeups(keys []string) {
	for i, k := range keys {
		select {
		case db.wakeups <- k:
		default:
			db.droppedWakeups.Add(uint64(len(keys) - i))
			return
		}
	}
}

// RunNotifier sends one statement per burst, on the existing pool. Keep full
// payloads distinct, including sticky IDs and absolute retry deadlines.
func (db *DB) RunNotifier(ctx context.Context, log *slog.Logger) {
	seen := make(map[string]bool)
	keys := make([]string, 0, 256)
	var reported uint64
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case first := <-db.wakeups:
			seen[first] = true
		}
		timer := time.NewTimer(time.Millisecond)
	collect:
		for len(seen) < cap(keys) {
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				break collect
			case k := <-db.wakeups:
				seen[k] = true
			}
		}
		timer.Stop()
		for k := range seen {
			keys = append(keys, k)
		}
		send, cancel := context.WithTimeout(ctx, time.Second)
		_, err := db.Pool.Exec(send, notifySQL, NotifyChannel, keys)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			db.notifyFailures.Add(1)
		} else {
			db.notifyBatches.Add(1)
			db.notifySent.Add(uint64(len(keys)))
		}
		total := db.droppedWakeups.Load()
		if dropped := total - reported; err != nil || dropped > 0 {
			reported = total
			log.Warn("task wakeups missed; relying on queue rechecks", "overflow", dropped, "batch_size", len(keys), "error", err)
		}
		clear(seen)
		clear(keys)
		keys = keys[:0]
	}
}

// NotifyStats snapshots this replica's asynchronous notifications without DB I/O.
type NotifyStats struct {
	Pending, Capacity              int
	Batches, Failed, Sent, Dropped uint64
}

func (db *DB) NotifyStats() NotifyStats {
	return NotifyStats{Pending: len(db.wakeups), Capacity: cap(db.wakeups),
		Batches: db.notifyBatches.Load(), Failed: db.notifyFailures.Load(),
		Sent: db.notifySent.Load(), Dropped: db.droppedWakeups.Load()}
}
