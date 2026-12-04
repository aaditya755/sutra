// Package matcher implements long polling: a worker asks for a task and the
// request waits (up to the poll timeout) until one is ready.
//
// Waiting costs no database connection. One LISTEN connection per server
// receives NOTIFY messages ("a task was added to ns|queue|kind") and wakes ONE
// waiter for that key, which then tries to claim. A waiter that gets a task wakes
// the next one (there may be more: one transaction can add several tasks but sends
// one NOTIFY), so a burst is picked up by a chain that stops at the first empty
// claim. Waking every waiter instead made each new task cost one claim query per
// idle poller, which saturated Postgres under load (capacity test, 2026-11-18).
// Delayed tasks (retries with backoff) are announced with their ready time and woken
// exactly then (delayed.go). A shared periodic recheck per queue still catches any
// missed notification, so a lost wake-up costs latency, never a task.
package matcher

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debrajrout/sutra/internal/metrics"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/internal/supervisor"
)

type Matcher struct {
	pool    *pgxpool.Pool
	log     *slog.Logger
	recheck time.Duration

	mu      sync.Mutex
	waiters map[string][]*waiter // per key, oldest first

	// Delayed wake-ups (see delayed.go).
	now            func() time.Time
	dmu            sync.Mutex
	delayed        wakeHeap
	lastDelayed    map[string]time.Time
	delayedChanged chan struct{}
}

// waiter is one poll waiting for a key. woken has room for one signal.
type waiter struct {
	key   string
	woken chan struct{}
}

func New(pool *pgxpool.Pool, log *slog.Logger) *Matcher {
	return &Matcher{pool: pool, log: log, recheck: time.Second, waiters: map[string][]*waiter{},
		now: time.Now, lastDelayed: map[string]time.Time{}, delayedChanged: make(chan struct{}, 1)}
}

// Key builds the notify key for a queue.
func Key(ns, queue, kind string) string { return ns + "|" + queue + "|" + kind }

// Poll calls claim until it returns a task, the timeout passes, or ctx ends.
// claim returns (nil, nil) when there is nothing to take.
// stop ends the wait early with no task (the server is draining for shutdown). It only
// stops the wait between claims: a claim in progress always finishes, so a task is
// never claimed and then dropped. A nil stop never fires.
func Poll[T any](ctx context.Context, m *Matcher, key string, timeout time.Duration, stop <-chan struct{}, claim func(context.Context) (*T, error)) (*T, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	if parts := strings.SplitN(key, "|", 3); len(parts) == 3 {
		g := metrics.PollersWaiting.WithLabelValues(parts[0], parts[1], parts[2])
		g.Inc()
		defer g.Dec()
	}
	for {
		select {
		case <-stop:
			return nil, nil
		default:
		}
		w := m.register(key) // register before claiming, so a notify in between is not lost
		t, err := claim(ctx)
		if err != nil || t != nil {
			m.leave(w)
			if t != nil {
				m.wake(key) // there may be more ready tasks: pass it on
			}
			return t, err
		}
		select {
		case <-ctx.Done():
			m.leave(w)
			return nil, nil
		case <-deadline.C:
			m.leave(w)
			return nil, nil
		case <-stop:
			m.leave(w)
			return nil, nil
		case <-w.woken: // wake already removed us from the queue
		}
	}
}

// register adds a waiter for key at the back of its queue.
func (m *Matcher) register(key string) *waiter {
	w := &waiter{key: key, woken: make(chan struct{}, 1)}
	m.mu.Lock()
	m.waiters[key] = append(m.waiters[key], w)
	m.mu.Unlock()
	return w
}

// leave removes a waiter that stops waiting. If it was woken but did not act on
// the signal (it claimed first, or timed out at the same moment), the signal is
// passed to the next waiter so it is not lost.
func (m *Matcher) leave(w *waiter) {
	m.mu.Lock()
	q := m.waiters[w.key]
	for i, x := range q {
		if x == w {
			m.waiters[w.key] = append(q[:i:i], q[i+1:]...)
			break
		}
	}
	if len(m.waiters[w.key]) == 0 {
		delete(m.waiters, w.key)
	}
	m.mu.Unlock()
	select {
	case <-w.woken:
		m.wake(w.key)
	default:
	}
}

// wake signals the oldest waiter for key, if any, and removes it from the queue.
func (m *Matcher) wake(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wakeLocked(key)
}

func (m *Matcher) wakeLocked(key string) {
	q := m.waiters[key]
	if len(q) == 0 {
		return
	}
	w := q[0]
	if len(q) == 1 {
		delete(m.waiters, key)
	} else {
		m.waiters[key] = q[1:]
	}
	w.woken <- struct{}{} // room for one; a waiter is woken at most once
}

// recheckQueues wakes one poll per active queue. Successful claims wake the
// next waiter, including when several delayed tasks become ready together.
func (m *Matcher) recheckQueues() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key := range m.waiters {
		m.wakeLocked(key)
	}
}

// RunRechecks wakes one poll per active queue every second, so a missed NOTIFY costs
// latency, never a task. The server runs it as a supervised loop.
func (m *Matcher) RunRechecks(ctx context.Context) {
	tick := time.NewTicker(m.recheck)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			supervisor.Beat(ctx)
			m.recheckQueues()
		}
	}
}

// Listen keeps a LISTEN connection open and wakes waiters on each NOTIFY.
// It reconnects on errors until ctx ends. The server also runs RunRechecks and
// RunDelayed as their own supervised loops.
func (m *Matcher) Listen(ctx context.Context) {
	for ctx.Err() == nil {
		if err := m.listenOnce(ctx); err != nil && ctx.Err() == nil {
			m.log.Warn("task listener lost; reconnecting", "error", err)
			m.recheckQueues()
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
}

func (m *Matcher) listenOnce(ctx context.Context) error {
	conn, err := m.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN "+store.NotifyChannel); err != nil {
		return err
	}
	defer conn.Exec(context.WithoutCancel(ctx), "UNLISTEN "+store.NotifyChannel) //nolint:errcheck
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		m.notify(n.Payload)
	}
}
