package matcher

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

func TestParsePayload(t *testing.T) {
	if k, _, d := parsePayload("ns|q|activity"); k != "ns|q|activity" || d {
		t.Fatal("plain payload")
	}
	k, at, d := parsePayload("ns|q|activity|1764158400123")
	if k != "ns|q|activity" || !d || at.UnixMilli() != 1764158400123 {
		t.Fatalf("delayed payload: %q %v %v", k, at, d)
	}
	if k, _, d := parsePayload("ns|q|activity|nope"); d || k != "ns|q|activity|nope" {
		t.Fatal("bad time must not count as delayed")
	}
}

// A delayed notify wakes a waiter at the ready time, not before and not at the 1s recheck.
func TestDelayedWakeIsOnTime(t *testing.T) {
	m := New(nil, nil)
	m.recheck = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.RunDelayed(ctx)
	key := Key("ns", "q", "activity")
	w := m.register(key)
	ready := time.Now().Add(150 * time.Millisecond)
	m.notify(key + "|" + strconv.FormatInt(ready.UnixMilli(), 10))
	select {
	case <-w.woken:
		t.Fatal("woken before the ready time")
	case <-time.After(100 * time.Millisecond):
	}
	select {
	case <-w.woken:
		if late := time.Since(ready); late > 60*time.Millisecond {
			t.Fatalf("woken %v late", late)
		}
	case <-time.After(time.Second):
		t.Fatal("not woken at the ready time")
	}
}

// Wake-ups are kept in time order across keys, an earlier one interrupts the timer,
// near-duplicates for one key are merged, and a past time wakes at once.
func TestDelayedOrderingAndMerge(t *testing.T) {
	m := New(nil, nil)
	base := time.Now()
	m.now = func() time.Time { return base }
	m.schedule("a", base.Add(300*time.Millisecond))
	m.schedule("b", base.Add(100*time.Millisecond))
	m.schedule("b", base.Add(102*time.Millisecond)) // merged with the one above
	m.schedule("a", base.Add(200*time.Millisecond))
	if m.delayed.Len() != 3 {
		t.Fatalf("heap has %d entries, want 3", m.delayed.Len())
	}
	keys, next := m.due(base.Add(150 * time.Millisecond))
	if len(keys) != 1 || keys[0] != "b" || !next.Equal(base.Add(200*time.Millisecond)) {
		t.Fatalf("due: %v next %v", keys, next)
	}
	keys, next = m.due(base.Add(time.Second))
	if len(keys) != 2 || keys[0] != "a" || keys[1] != "a" || !next.IsZero() {
		t.Fatalf("due: %v next %v", keys, next)
	}
	w := m.register("ns|c|activity")
	m.notify("ns|c|activity|" + strconv.FormatInt(base.Add(-time.Second).UnixMilli(), 10))
	select {
	case <-w.woken:
	default:
		t.Fatal("a past ready time must wake at once")
	}
}

// A task ready a moment from now must not wake a poller before it is ready: the
// database would say "not ready" and the poller would wait for the 1s recheck.
func TestDelayedNeverWakesEarly(t *testing.T) {
	m := New(nil, nil)
	m.recheck = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.RunDelayed(ctx)
	for _, ahead := range []time.Duration{time.Millisecond, 3 * time.Millisecond, 20 * time.Millisecond} {
		key := Key("ns", "q-"+ahead.String(), "activity")
		w := m.register(key)
		ready := time.Now().Add(ahead)
		m.notify(key + "|" + strconv.FormatInt(ready.UnixMilli()+1, 10)) // the server rounds up
		select {
		case <-w.woken:
			if time.Now().Before(ready) {
				t.Fatalf("woken %v before the ready time", time.Until(ready))
			}
		case <-time.After(time.Second):
			t.Fatalf("not woken for a task %v ahead", ahead)
		}
	}
}

// A single fallback time can cover multiple tasks on both replicas.
// With the owner gone, one hint per replica must drain the whole burst.
func TestGroupedFallbackAcrossReplicas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		key := Key("ns", "q", "workflow")
		due := time.Now().Add(2 * time.Second)
		payload := key + "|" + strconv.FormatInt(due.UnixMilli(), 10)
		q := &fakeQueue{}
		other := &fakeQueue{}
		replicas := []*Matcher{New(nil, nil), New(nil, nil)}
		const workers = 8
		got := make(chan int, 2*workers)
		for _, m := range replicas {
			go m.RunDelayed(ctx)
			for range workers {
				go func() {
					task, err := PollKeys(ctx, m, []string{key, key + "~replacement"}, time.Minute, nil, q.claim)
					if err != nil {
						t.Error(err)
					}
					if task != nil {
						got <- *task
					}
				}()
			}
			go func() { _, _ = Poll(ctx, m, Key("elsewhere", "q", "workflow"), time.Minute, nil, other.claim) }()
		}
		synctest.Wait()
		for _, m := range replicas {
			for range 100 {
				m.notify(payload)
			}
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if q.claims.Load() != 2*workers {
			t.Fatalf("premature claims: %d", q.claims.Load())
		}
		q.tasks.Store(10)
		time.Sleep(wakeMargin)
		synctest.Wait()
		seen := map[int]bool{}
		for len(got) > 0 {
			seen[<-got] = true
		}
		if len(seen) != 10 || q.tasks.Load() != 0 {
			t.Fatalf("claims: %v, remaining: %d", seen, q.tasks.Load())
		}
		if extra := q.claims.Load() - 2*workers; extra > 12 {
			t.Fatalf("10 tasks caused %d polls", extra)
		}
		if other.claims.Load() != 2 {
			t.Fatal("woke another namespace")
		}
		cancel()
		synctest.Wait()
		for _, m := range replicas {
			if len(m.waiters) != 0 || len(m.lastDelayed) != 0 || len(m.delayed) != 0 {
				t.Fatal("waiter or deadline survived shutdown")
			}
		}
	})
}
