package limits

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// fakeStore is an in-memory Store with a token bucket on a fake clock.
type fakeStore struct {
	mu        sync.Mutex
	limits    api.NamespaceLimits
	storage   *int64
	open      int64
	tokens    float64
	last      time.Time
	clock     func() time.Time
	limitsN   atomic.Int64 // NamespaceLimits calls
	countN    atomic.Int64 // OpenRunCount calls
	takeN     atomic.Int64 // TakeStartTokens calls
	takeDelay time.Duration
	err       error
}

func (f *fakeStore) NamespaceLimits(ctx context.Context, ns string) (*store.LimitsSnapshot, error) {
	f.limitsN.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return &store.LimitsSnapshot{Limits: f.limits, StorageBytes: f.storage}, nil
}

func (f *fakeStore) OpenRunCount(ctx context.Context, ns string) (int64, error) {
	f.countN.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.open, nil
}

func (f *fakeStore) TakeStartTokens(ctx context.Context, ns string, want int) (int, time.Duration, bool, error) {
	f.takeN.Add(1)
	if f.takeDelay > 0 {
		time.Sleep(f.takeDelay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.limits.MaxStartRate == nil {
		return 0, 0, false, nil
	}
	rate := *f.limits.MaxStartRate
	burst := rate
	if f.limits.StartBurst != nil {
		burst = float64(*f.limits.StartBurst)
	}
	now := f.clock()
	if f.last.IsZero() {
		f.tokens = burst
	} else {
		f.tokens = min(burst, f.tokens+rate*now.Sub(f.last).Seconds())
	}
	f.last = now
	got := min(want, int(f.tokens))
	if got > 0 {
		f.tokens -= float64(got)
		return got, 0, true, nil
	}
	return 0, time.Duration((1 - f.tokens) / rate * float64(time.Second)), true, nil
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func setup(lim api.NamespaceLimits) (*Limiter, *fakeStore, *clock) {
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	f := &fakeStore{limits: lim, clock: c.now}
	return &Limiter{DB: f, CacheTTL: 2 * time.Second, Now: c.now}, f, c
}

func ptr[T any](v T) *T { return &v }

func TestNoLimitsAllowsEverything(t *testing.T) {
	l, f, _ := setup(api.NamespaceLimits{})
	for i := 0; i < 100; i++ {
		if _, rej, err := l.CheckStart(context.Background(), "ns"); rej != nil || err != nil {
			t.Fatalf("unlimited: %v %v", rej, err)
		}
	}
	if f.limitsN.Load() != 1 || f.countN.Load() != 0 || f.takeN.Load() != 0 {
		t.Fatalf("unlimited namespace must cost one cached read: limits=%d count=%d take=%d", f.limitsN.Load(), f.countN.Load(), f.takeN.Load())
	}
}

func TestLimitsAreCachedForTTL(t *testing.T) {
	l, f, c := setup(api.NamespaceLimits{})
	ctx := context.Background()
	l.CheckStart(ctx, "ns")
	c.add(1900 * time.Millisecond)
	l.CheckStart(ctx, "ns")
	if f.limitsN.Load() != 1 {
		t.Fatalf("within TTL: want 1 read, got %d", f.limitsN.Load())
	}
	c.add(200 * time.Millisecond)
	l.CheckStart(ctx, "ns")
	if f.limitsN.Load() != 2 {
		t.Fatalf("after TTL: want 2 reads, got %d", f.limitsN.Load())
	}
	l.Invalidate("ns")
	l.CheckStart(ctx, "ns")
	if f.limitsN.Load() != 3 {
		t.Fatalf("after Invalidate: want 3 reads, got %d", f.limitsN.Load())
	}
}

func TestDBErrorIsReturnedNotSwallowed(t *testing.T) {
	l, f, _ := setup(api.NamespaceLimits{})
	f.err = errors.New("db down")
	if _, _, err := l.CheckStart(context.Background(), "ns"); err == nil {
		t.Fatal("want the db error")
	}
}

func TestStartRateBatchesAndRejects(t *testing.T) {
	// 100/s, burst 10: a batch is 5 tokens (50ms of rate).
	l, f, c := setup(api.NamespaceLimits{MaxStartRate: ptr(100.0), StartBurst: ptr(10)})
	ctx := context.Background()
	allowed := 0
	var last *Rejection
	for i := 0; i < 50; i++ {
		_, rej, err := l.CheckStart(ctx, "ns")
		if err != nil {
			t.Fatal(err)
		}
		if rej == nil {
			allowed++
		} else {
			last = rej
		}
	}
	if allowed != 10 {
		t.Fatalf("burst 10 with no time passing: allowed %d", allowed)
	}
	if last == nil || last.Code != api.CodeNamespaceStartRateLimited || last.RetryAfter <= 0 || last.RetryAfter > 50*time.Millisecond {
		t.Fatalf("rejection: %+v", last)
	}
	// 2 batches to drain the burst + 1 empty call; the rest were rejected locally.
	if n := f.takeN.Load(); n != 3 {
		t.Fatalf("bucket calls: want 3 (batches + one empty), got %d", n)
	}
	// After 1 second, 100 more are allowed but at most the burst at once.
	c.add(time.Second)
	allowed = 0
	for i := 0; i < 50; i++ {
		if _, rej, _ := l.CheckStart(ctx, "ns"); rej == nil {
			allowed++
		}
	}
	if allowed != 10 {
		t.Fatalf("after refill: want burst 10 allowed, got %d", allowed)
	}
}

func TestStartRateOverTimeHoldsTheRate(t *testing.T) {
	l, _, c := setup(api.NamespaceLimits{MaxStartRate: ptr(50.0), StartBurst: ptr(5)})
	ctx := context.Background()
	allowed := 0
	for step := 0; step < 1000; step++ { // 10s in 10ms steps, 5 attempts per step
		for i := 0; i < 5; i++ {
			if _, rej, _ := l.CheckStart(ctx, "ns"); rej == nil {
				allowed++
			}
		}
		c.add(10 * time.Millisecond)
	}
	if allowed > 5+500 || allowed < 400 {
		t.Fatalf("50/s for 10s: allowed %d, want 400..505", allowed)
	}
}

func TestLocalTokensExpire(t *testing.T) {
	l, f, c := setup(api.NamespaceLimits{MaxStartRate: ptr(1000.0), StartBurst: ptr(1000)})
	ctx := context.Background()
	l.CheckStart(ctx, "ns") // takes a batch of 50, uses 1
	c.add(tokenTTL + time.Millisecond)
	before := f.takeN.Load()
	l.CheckStart(ctx, "ns")
	if f.takeN.Load() != before+1 {
		t.Fatal("expired local tokens must not be used")
	}
}

func TestBucketCallIsSingleFlight(t *testing.T) {
	l, f, _ := setup(api.NamespaceLimits{MaxStartRate: ptr(10000.0), StartBurst: ptr(10000)})
	f.takeDelay = 20 * time.Millisecond
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, rej, err := l.CheckStart(context.Background(), "ns"); rej != nil || err != nil {
				t.Errorf("%v %v", rej, err)
			}
		}()
	}
	wg.Wait()
	// 200 starts at 500 tokens per batch: one bucket call serves them all.
	if n := f.takeN.Load(); n != 1 {
		t.Fatalf("want 1 bucket call for 200 concurrent starts, got %d", n)
	}
}

// Rate 100/s, burst 5: one bucket call gives a batch of 5 (100 x 50ms).
func TestRefundReturnsToken(t *testing.T) {
	l, f, _ := setup(api.NamespaceLimits{MaxStartRate: ptr(100.0), StartBurst: ptr(5)})
	ctx := context.Background()
	var last Permit
	for i := 0; i < 5; i++ {
		p, rej, _ := l.CheckStart(ctx, "ns")
		if rej != nil || !p.HasToken() {
			t.Fatalf("start %d: %+v %+v", i, p, rej)
		}
		last = p
	}
	calls := f.takeN.Load()
	l.Refund(last) // the start did not create a run
	if _, rej, _ := l.CheckStart(ctx, "ns"); rej != nil {
		t.Fatalf("refunded token must be usable: %+v", rej)
	}
	if f.takeN.Load() != calls {
		t.Fatal("the refunded token must come from the local batch, not the bucket")
	}
	if _, rej, _ := l.CheckStart(ctx, "ns"); rej == nil {
		t.Fatal("exactly one token was refunded; the next start must be limited")
	}
}

// Refund never adds a token that was not taken: a permit with no token (no rate
// limit, or a start the bucket let through because the limit was removed), or a token
// from a batch that has since been replaced or expired.
func TestRefundNeverAddsUntakenToken(t *testing.T) {
	ctx := context.Background()
	// 1. Only an open-runs limit: no token, and Refund is a no-op even after a rate
	// limit appears.
	l, f, c := setup(api.NamespaceLimits{MaxOpenRuns: ptr(int64(100))})
	p, rej, _ := l.CheckStart(ctx, "ns")
	if rej != nil || p.HasToken() {
		t.Fatalf("open-runs only: %+v %+v", p, rej)
	}
	f.mu.Lock()
	f.limits = api.NamespaceLimits{MaxStartRate: ptr(100.0), StartBurst: ptr(5)}
	f.mu.Unlock()
	c.add(3 * time.Second) // cache expires
	for i := 0; i < 5; i++ {
		if _, rej, _ := l.CheckStart(ctx, "ns"); rej != nil {
			t.Fatalf("start %d: %+v", i, rej)
		}
	}
	l.Refund(p)
	if _, rej, _ := l.CheckStart(ctx, "ns"); rej == nil {
		t.Fatal("a refund of a permit without a token added a token")
	}

	// 2. A token from an old batch is not put into the new one.
	l, f, c = setup(api.NamespaceLimits{MaxStartRate: ptr(100.0), StartBurst: ptr(5)})
	old, _, _ := l.CheckStart(ctx, "ns") // batch 1: 5 tokens, 1 used
	c.add(2 * time.Second)               // batch 1 expires (token life 1s); the bucket refills
	for i := 0; i < 5; i++ {             // batch 2: 5 tokens, all used
		if _, rej, _ := l.CheckStart(ctx, "ns"); rej != nil {
			t.Fatalf("batch 2 start %d: %+v", i, rej)
		}
	}
	calls := f.takeN.Load()
	l.Refund(old)
	_, rej, _ = l.CheckStart(ctx, "ns")
	if rej == nil && f.takeN.Load() == calls {
		t.Fatal("a token from an expired batch was refunded into the new batch")
	}

	// 3. After Invalidate (limits changed), old permits give nothing back.
	l, _, _ = setup(api.NamespaceLimits{MaxStartRate: ptr(100.0), StartBurst: ptr(5)})
	var ps []Permit
	for i := 0; i < 5; i++ {
		p, _, _ := l.CheckStart(ctx, "ns")
		ps = append(ps, p)
	}
	l.Invalidate("ns")
	for _, p := range ps {
		l.Refund(p)
	}
	s := l.state("ns")
	s.mu.Lock()
	tokens := s.tokens
	s.mu.Unlock()
	if tokens != 0 {
		t.Fatalf("refunds after Invalidate added %d tokens", tokens)
	}
}

func TestOpenRunsLimit(t *testing.T) {
	l, f, c := setup(api.NamespaceLimits{MaxOpenRuns: ptr(int64(3))})
	ctx := context.Background()
	f.open = 2
	if _, rej, _ := l.CheckStart(ctx, "ns"); rej != nil {
		t.Fatalf("2 of 3: %+v", rej)
	}
	f.open = 3
	_, rej, _ := l.CheckStart(ctx, "ns")
	if rej == nil || rej.Code != api.CodeNamespaceOpenRunsLimit || rej.RetryAfter != OpenRunsRetryAfter {
		t.Fatalf("3 of 3: %+v", rej)
	}
	// While full, the counter is not read again for fullCache.
	n := f.countN.Load()
	for i := 0; i < 20; i++ {
		l.CheckStart(ctx, "ns")
	}
	if f.countN.Load() != n {
		t.Fatal("full namespace must be rejected locally for a short time")
	}
	f.open = 1
	c.add(fullCache + time.Millisecond)
	if _, rej, _ := l.CheckStart(ctx, "ns"); rej != nil {
		t.Fatalf("after runs closed: %+v", rej)
	}
}

func TestOpenRunsRejectionDoesNotSpendRate(t *testing.T) {
	l, f, _ := setup(api.NamespaceLimits{MaxOpenRuns: ptr(int64(0)), MaxStartRate: ptr(1.0)})
	for i := 0; i < 5; i++ {
		l.CheckStart(context.Background(), "ns")
	}
	if f.takeN.Load() != 0 {
		t.Fatal("a start refused for open runs must not take a rate token")
	}
}

func TestStorageLimit(t *testing.T) {
	l, f, c := setup(api.NamespaceLimits{MaxStorageBytes: ptr(int64(1000))})
	ctx := context.Background()
	if _, rej, _ := l.CheckStart(ctx, "ns"); rej != nil {
		t.Fatalf("no measurement yet = no rejection: %+v", rej)
	}
	f.mu.Lock()
	f.storage = ptr(int64(1000))
	f.mu.Unlock()
	c.add(3 * time.Second)
	_, rej, _ := l.CheckStart(ctx, "ns")
	if rej == nil || rej.Code != api.CodeNamespaceStorageLimit || rej.RetryAfter != StorageRetryAfter {
		t.Fatalf("at the limit: %+v", rej)
	}
}

func TestLimitChangeResetsLocalState(t *testing.T) {
	l, f, c := setup(api.NamespaceLimits{MaxStartRate: ptr(1.0), StartBurst: ptr(1)})
	ctx := context.Background()
	l.CheckStart(ctx, "ns")
	if _, rej, _ := l.CheckStart(ctx, "ns"); rej == nil {
		t.Fatal("want limited")
	}
	// Another replica clears the limit: within the cache TTL this replica sees it.
	f.mu.Lock()
	f.limits = api.NamespaceLimits{}
	f.mu.Unlock()
	c.add(2 * time.Second)
	if _, rej, _ := l.CheckStart(ctx, "ns"); rej != nil {
		t.Fatalf("cleared limit must apply after the cache TTL: %+v", rej)
	}
}

func TestStateIsBounded(t *testing.T) {
	l, _, c := setup(api.NamespaceLimits{})
	for i := 0; i < maxNamespaces; i++ {
		l.state(string(rune(i)) + "x")
	}
	c.add(11 * time.Minute)
	l.state("new")
	if len(l.ns) > 2 {
		t.Fatalf("idle namespaces must be dropped at the cap, have %d", len(l.ns))
	}
}
