package matcher

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// A draining server ends a waiting poll at once, with no task and no error.
func TestPollStopsWhenDraining(t *testing.T) {
	m := New(nil, nil)
	stop := make(chan struct{})
	go func() { time.Sleep(100 * time.Millisecond); close(stop) }()
	start := time.Now()
	task, err := Poll(context.Background(), m, "x|q|activity", time.Minute, stop, func(context.Context) (*int, error) { return nil, nil })
	if task != nil || err != nil {
		t.Fatalf("want (nil, nil), got (%v, %v)", task, err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("poll did not stop on drain: took %v", time.Since(start))
	}
}

// A claim already running when drain starts finishes and its task is returned, not dropped.
func TestPollKeepsTaskClaimedDuringDrain(t *testing.T) {
	m := New(nil, nil)
	stop := make(chan struct{})
	var calls atomic.Int32
	task, err := Poll(context.Background(), m, "x|q|activity", time.Minute, stop, func(ctx context.Context) (*int, error) {
		calls.Add(1)
		close(stop) // drain begins while this claim runs
		if ctx.Err() != nil {
			t.Fatal("claim context must not be cancelled by drain")
		}
		v := 7
		return &v, nil
	})
	if err != nil || task == nil || *task != 7 {
		t.Fatalf("claimed task lost: (%v, %v)", task, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("claim ran %d times", calls.Load())
	}
}

// Already draining: no claim at all (a stopping pod takes no new work).
func TestPollNoClaimWhenAlreadyDraining(t *testing.T) {
	m := New(nil, nil)
	stop := make(chan struct{})
	close(stop)
	task, err := Poll(context.Background(), m, "x|q|activity", time.Minute, stop, func(context.Context) (*int, error) {
		t.Fatal("claimed while draining")
		return nil, nil
	})
	if task != nil || err != nil {
		t.Fatalf("want (nil, nil), got (%v, %v)", task, err)
	}
}

// fakeQueue is a task queue for tests: claim takes one task if any.
type fakeQueue struct {
	tasks  atomic.Int64
	claims atomic.Int64
}

func (q *fakeQueue) claim(context.Context) (*int, error) {
	q.claims.Add(1)
	for {
		n := q.tasks.Load()
		if n <= 0 {
			return nil, nil
		}
		if q.tasks.CompareAndSwap(n, n-1) {
			v := int(n)
			return &v, nil
		}
	}
}

// startPollers starts n waiting polls and returns a channel of their results.
func startPollers(m *Matcher, q *fakeQueue, n int, key string) chan *int {
	got := make(chan *int, n)
	for range n {
		go func() {
			t, _ := Poll(context.Background(), m, key, 3*time.Second, nil, q.claim)
			got <- t
		}()
	}
	time.Sleep(200 * time.Millisecond) // all registered and waiting
	return got
}

// One new task wakes one waiter, not all of them (no thundering herd).
func TestWakeOneNotAll(t *testing.T) {
	m := New(nil, nil)
	m.recheck = time.Hour // only notifications may wake waiters in this test
	q := &fakeQueue{}
	const n = 50
	got := startPollers(m, q, n, "k")
	before := q.claims.Load() // one claim each on the way in
	q.tasks.Store(1)
	m.wake("k")
	select {
	case v := <-got:
		if v == nil {
			t.Fatal("woken poll got no task")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no poll woke up")
	}
	time.Sleep(200 * time.Millisecond)
	if extra := q.claims.Load() - before; extra > 2 {
		t.Fatalf("one task caused %d claim queries with %d waiters; want at most 2", extra, n)
	}
}

// A burst of tasks behind one notification is picked up by the chain, without
// waiting for the periodic recheck.
func TestBurstIsChained(t *testing.T) {
	m := New(nil, nil)
	m.recheck = time.Hour
	q := &fakeQueue{}
	got := startPollers(m, q, 20, "k")
	q.tasks.Store(5)
	m.wake("k") // one NOTIFY for a transaction that added 5 tasks
	deadline := time.After(2 * time.Second)
	for i := range 5 {
		select {
		case v := <-got:
			if v == nil {
				t.Fatalf("poll %d returned no task", i)
			}
		case <-deadline:
			t.Fatalf("only %d of 5 burst tasks were picked up", i)
		}
	}
	if q.tasks.Load() != 0 {
		t.Fatalf("%d tasks left behind", q.tasks.Load())
	}
}

// A signal that lands on a waiter that is leaving is passed to the next waiter.
func TestSignalPassedOnWhenLeaving(t *testing.T) {
	m := New(nil, nil)
	a, b := m.register("k"), m.register("k")
	m.wake("k")       // signals a
	m.leave(a, false) // a leaves without acting on it
	select {
	case <-b.woken:
	default:
		t.Fatal("signal was lost instead of passed to the next waiter")
	}
	if len(m.waiters) != 0 {
		t.Fatalf("waiters left registered: %v", m.waiters)
	}
}

// Idle polls share one fallback claim per queue, even without a notification.
func TestRecheckPerQueue(t *testing.T) {
	m := New(nil, nil)
	a, b := &fakeQueue{}, &fakeQueue{}
	got := startPollers(m, a, 50, "a")
	startPollers(m, b, 5, "b")
	m.recheckQueues()
	deadline := time.Now().Add(time.Second)
	for a.claims.Load() < 51 || b.claims.Load() < 6 {
		if time.Now().After(deadline) {
			t.Fatal("missing queue recheck")
		}
		time.Sleep(time.Millisecond)
	}
	if a.claims.Load() != 51 || b.claims.Load() != 6 {
		t.Fatal("redundant idle claims")
	}
	a.tasks.Store(3)
	m.recheckQueues()
	for range 3 {
		select {
		case v := <-got:
			if v == nil {
				t.Fatal("empty result")
			}
		case <-time.After(time.Second):
			t.Fatal("missed backlog")
		}
	}
}

// A notification during a successful claim and the success itself both
// suggest more work. One successor can check the queue and continue the chain.
func TestSuccessfulClaimCombinesQueueWakeups(t *testing.T) {
	m := New(nil, nil)
	var next, spare *waiter
	got, err := Poll(t.Context(), m, "q", time.Second, nil, func(context.Context) (*int, error) {
		next = m.register("q")
		spare = m.register("q")
		m.wake("q")
		v := 1
		return &v, nil
	})
	if err != nil || got == nil || len(next.woken) != 1 || len(spare.woken) != 0 {
		t.Fatalf("result %v, err %v, successor signals %d and %d", got, err, len(next.woken), len(spare.woken))
	}
	m.leave(spare, false)
}

// An owner hint and a shared queue hint are different. Both must survive.
func TestSuccessfulClaimKeepsOwnerWakeup(t *testing.T) {
	m := New(nil, nil)
	var shared, owner *waiter
	got, err := PollKeys(t.Context(), m, []string{"q", "cache"}, time.Second, nil, func(context.Context) (*int, error) {
		shared = m.register("q")
		owner = m.register("q", "cache")
		m.wake("cache")
		v := 1
		return &v, nil
	})
	if err != nil || got == nil || shared.wokenBy != "q" || owner.wokenBy != "cache" {
		t.Fatalf("result %v, err %v, shared %q owner %q", got, err, shared.wokenBy, owner.wokenBy)
	}
}

func BenchmarkWakeAndRegister(b *testing.B) {
	m := New(nil, nil)
	for range 128 {
		m.register("queue", "owner")
	}
	b.ReportAllocs()
	for b.Loop() {
		m.wake("owner")
		m.register("queue", "owner")
	}
}
