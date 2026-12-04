package matcher

import (
	"container/heap"
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/debrajrout/sutra/internal/supervisor"
)

// Delayed wake-ups. A task requeued with a backoff (an activity retry, a failed
// workflow task) is announced with "ns|queue|kind|<ready unix ms>". Every replica
// keeps these in a time-ordered heap and wakes one poller for the key at that
// moment, so retries start on time instead of at the next 1s recheck. The heap is
// bounded; if it is full the 1s recheck still picks the task up (a late start,
// never a lost task).

const (
	maxDelayed  = 100_000
	delayedSlop = 5 * time.Millisecond // merge wake-ups for one key closer than this
	// wakeMargin: wake a little after the ready time. The database decides whether a
	// task is ready (ready_at <= now()); a poller woken even a millisecond early finds
	// nothing and would wait for the 1s recheck. The margin also covers small clock
	// differences between server replicas and the database.
	wakeMargin = 10 * time.Millisecond
)

type delayedWake struct {
	at  time.Time
	key string
}

type wakeHeap []delayedWake

func (h wakeHeap) Len() int           { return len(h) }
func (h wakeHeap) Less(i, j int) bool { return h[i].at.Before(h[j].at) }
func (h wakeHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *wakeHeap) Push(x any)        { *h = append(*h, x.(delayedWake)) }
func (h *wakeHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// parsePayload splits a NOTIFY payload into the waiter key and an optional ready time.
func parsePayload(p string) (key string, at time.Time, delayed bool) {
	parts := strings.Split(p, "|")
	if len(parts) == 4 {
		if ms, err := strconv.ParseInt(parts[3], 10, 64); err == nil {
			return strings.Join(parts[:3], "|"), time.UnixMilli(ms), true
		}
	}
	return p, time.Time{}, false
}

// notify handles one NOTIFY payload: wake now, or schedule a wake-up.
func (m *Matcher) notify(payload string) {
	key, at, delayed := parsePayload(payload)
	if !delayed {
		m.wake(key)
		return
	}
	at = at.Add(wakeMargin)
	if !at.After(m.now()) {
		m.wake(key)
		return
	}
	m.schedule(key, at)
}

func (m *Matcher) schedule(key string, at time.Time) {
	m.dmu.Lock()
	defer m.dmu.Unlock()
	if last, ok := m.lastDelayed[key]; ok && absDur(at.Sub(last)) < delayedSlop {
		return // a wake-up for this key at about this time is already planned
	}
	if m.delayed.Len() >= maxDelayed {
		return // full: the periodic recheck covers it
	}
	heap.Push(&m.delayed, delayedWake{at: at, key: key})
	m.lastDelayed[key] = at
	if m.delayed[0].at.Equal(at) {
		select {
		case m.delayedChanged <- struct{}{}:
		default:
		}
	}
}

// due pops every wake-up whose time has come and returns the next one's time.
func (m *Matcher) due(now time.Time) (keys []string, next time.Time) {
	m.dmu.Lock()
	defer m.dmu.Unlock()
	for m.delayed.Len() > 0 && !m.delayed[0].at.After(now) {
		w := heap.Pop(&m.delayed).(delayedWake)
		if m.lastDelayed[w.key].Equal(w.at) {
			delete(m.lastDelayed, w.key)
		}
		keys = append(keys, w.key)
	}
	if m.delayed.Len() > 0 {
		next = m.delayed[0].at
	}
	return keys, next
}

// RunDelayed fires scheduled wake-ups at their time. The server runs it as a
// supervised loop; it wakes at least every 30s to report a heartbeat.
func (m *Matcher) RunDelayed(ctx context.Context) {
	t := time.NewTimer(time.Hour)
	defer t.Stop()
	for {
		supervisor.Beat(ctx)
		keys, next := m.due(m.now())
		for _, k := range keys {
			m.wake(k)
		}
		wait := 30 * time.Second
		if next.IsZero() {
			supervisor.Idle(ctx) // nothing scheduled: waiting is not a stall
		} else {
			wait = min(max(next.Sub(m.now()), 0), wait)
		}
		t.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.delayedChanged:
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
		}
	}
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
