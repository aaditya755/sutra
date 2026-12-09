// Package limits checks per-namespace limits on new runs (docs/concepts/namespace-limits.md):
// a start rate shared by every replica, a cap on open runs, and a soft cap on storage.
//
// Design (docs/decisions/0006-namespace-limits.md): Postgres is the only shared state.
// The start rate is one token bucket row per namespace, refilled by the database clock.
// A replica takes tokens in small batches (about TokenWindow worth of rate) and spends
// them locally, and when the bucket is empty it stops asking until a batch has refilled,
// so the bucket row sees at most about 1/TokenWindow updates per second per replica,
// however many requests arrive. The rate holds across replicas and HPA scaling because
// every token comes out of the same row.
package limits

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// Store is the database side (store.DB in production).
type Store interface {
	NamespaceLimits(ctx context.Context, ns string) (*store.LimitsSnapshot, error)
	OpenRunCount(ctx context.Context, ns string) (int64, error)
	TakeStartTokens(ctx context.Context, ns string, want int) (granted int, wait time.Duration, limited bool, err error)
}

const (
	// TokenWindow is how much rate one batch of tokens covers: a replica asks the
	// bucket at most about once per window per namespace.
	TokenWindow = 50 * time.Millisecond
	// tokenTTL: tokens a replica holds but does not use within this long are dropped,
	// so idle replicas do not hoard the rate.
	tokenTTL = time.Second
	// fullCache: after seeing the open-run cap reached, reject locally this long
	// before counting again (keeps a flood from hammering the counter).
	fullCache = 200 * time.Millisecond
	// OpenRunsRetryAfter and StorageRetryAfter are the Retry-After hints for limits
	// that do not refill on a clock.
	OpenRunsRetryAfter = time.Second
	StorageRetryAfter  = time.Minute
)

// Rejection says which limit stopped a start.
type Rejection struct {
	Code       string // api.CodeNamespace*
	Message    string
	RetryAfter time.Duration
}

// Limiter checks starts for every namespace on this replica. Safe for concurrent use.
type Limiter struct {
	DB       Store
	CacheTTL time.Duration // how long limits are cached (SUTRA_LIMITS_CACHE_TTL)
	Now      func() time.Time

	mu sync.Mutex
	ns map[string]*nsState
}

type nsState struct {
	mu           sync.Mutex
	snap         *store.LimitsSnapshot
	fetched      time.Time
	tokens       int
	tokensUntil  time.Time
	blockedUntil time.Time
	retryAfter   time.Time // when the bucket will have a token (for Retry-After)
	fullUntil    time.Time
	lastUsed     time.Time
	batch        uint64 // generation of the local tokens; bumped whenever they are replaced or dropped
}

// Permit records the start token a CheckStart spent, so Refund can give back exactly
// that token. The zero Permit holds no token (nothing to give back).
type Permit struct {
	ns    string
	batch uint64 // 0 = no token was taken
}

// HasToken reports whether the permit holds a start token.
func (p Permit) HasToken() bool { return p.batch != 0 }

// maxNamespaces bounds the per-replica state; past it, idle namespaces are dropped.
const maxNamespaces = 10000

func (l *Limiter) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

func (l *Limiter) state(ns string) *nsState {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ns == nil {
		l.ns = map[string]*nsState{}
	}
	s := l.ns[ns]
	if s == nil {
		if len(l.ns) >= maxNamespaces {
			cutoff := l.now().Add(-10 * time.Minute)
			for k, v := range l.ns {
				// TryLock: a busy state (a bucket call in flight) is in use, not idle,
				// and waiting for it here would stall every namespace behind l.mu.
				if !v.mu.TryLock() {
					continue
				}
				idle := v.lastUsed.Before(cutoff)
				v.mu.Unlock()
				if idle {
					delete(l.ns, k)
				}
			}
		}
		s = &nsState{}
		l.ns[ns] = s
	}
	return s
}

// Invalidate drops the cached limits of ns (after an admin changed them on this replica;
// other replicas pick up the change within CacheTTL).
func (l *Limiter) Invalidate(ns string) {
	s := l.state(ns)
	s.mu.Lock()
	s.snap, s.tokens, s.blockedUntil, s.fullUntil = nil, 0, time.Time{}, time.Time{}
	s.batch++
	s.mu.Unlock()
}

// Limits returns the cached limits of ns, reading them if the cache is older than CacheTTL.
func (l *Limiter) Limits(ctx context.Context, ns string) (*store.LimitsSnapshot, error) {
	s := l.state(ns)
	s.mu.Lock()
	defer s.mu.Unlock()
	return l.limitsLocked(ctx, ns, s)
}

func (l *Limiter) limitsLocked(ctx context.Context, ns string, s *nsState) (*store.LimitsSnapshot, error) {
	now := l.now()
	s.lastUsed = now
	if s.snap != nil && now.Sub(s.fetched) < l.CacheTTL {
		return s.snap, nil
	}
	snap, err := l.DB.NamespaceLimits(ctx, ns)
	if err != nil {
		return nil, err
	}
	if s.snap != nil && !sameLimits(s.snap.Limits, snap.Limits) {
		// Changed on another replica: forget waits computed with the old limits.
		s.tokens, s.blockedUntil, s.fullUntil = 0, time.Time{}, time.Time{}
		s.batch++
	}
	s.snap, s.fetched = snap, now
	return snap, nil
}

func sameLimits(a, b api.NamespaceLimits) bool {
	return eq(a.MaxStartRate, b.MaxStartRate) && eq(a.StartBurst, b.StartBurst) && eq(a.MaxOpenRuns, b.MaxOpenRuns) && eq(a.MaxStorageBytes, b.MaxStorageBytes)
}

func eq[T comparable](a, b *T) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// CheckStart decides whether one external start in ns may go ahead. It checks the
// storage cap, then the open-run cap, and takes a start token last (so a start
// rejected for another reason does not use up rate). A nil Rejection = allowed; the
// Permit holds the start token taken, if any (see Refund).
func (l *Limiter) CheckStart(ctx context.Context, ns string) (Permit, *Rejection, error) {
	s := l.state(ns)
	s.mu.Lock()
	snap, err := l.limitsLocked(ctx, ns, s)
	fullUntil := s.fullUntil
	s.mu.Unlock()
	if err != nil || !snap.Limited() {
		return Permit{}, nil, err
	}
	lim := snap.Limits
	if lim.MaxStorageBytes != nil && snap.StorageBytes != nil && *snap.StorageBytes >= *lim.MaxStorageBytes {
		at := ""
		if snap.StorageMeasuredAt != nil {
			at = " (measured " + snap.StorageMeasuredAt.UTC().Format(time.RFC3339) + ")"
		}
		return Permit{}, &Rejection{Code: api.CodeNamespaceStorageLimit, RetryAfter: StorageRetryAfter,
			Message: fmt.Sprintf("namespace %q uses %d bytes of storage%s and its limit is %d; new runs are refused until it is under the limit",
				ns, *snap.StorageBytes, at, *lim.MaxStorageBytes)}, nil
	}
	if lim.MaxOpenRuns != nil {
		if l.now().Before(fullUntil) {
			return Permit{}, openRunsRejection(ns, *lim.MaxOpenRuns), nil
		}
		// Counted outside the lock: concurrent starts check in parallel. The cap is
		// soft by the number of starts in flight at the same moment.
		n, err := l.DB.OpenRunCount(ctx, ns)
		if err != nil {
			return Permit{}, nil, err
		}
		if n >= *lim.MaxOpenRuns {
			s.mu.Lock()
			s.fullUntil = l.now().Add(fullCache)
			s.mu.Unlock()
			return Permit{}, openRunsRejection(ns, *lim.MaxOpenRuns), nil
		}
	}
	if lim.MaxStartRate == nil {
		return Permit{}, nil, nil
	}
	return l.takeToken(ctx, ns, s, lim)
}

// takeToken spends a local token, or takes a batch from the shared bucket. Holding
// s.mu during the bucket call makes it single-flight: one call serves a whole batch.
func (l *Limiter) takeToken(ctx context.Context, ns string, s *nsState, lim api.NamespaceLimits) (Permit, *Rejection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := l.now()
	rate := *lim.MaxStartRate
	if s.tokens > 0 && now.Before(s.tokensUntil) {
		s.tokens--
		return Permit{ns: ns, batch: s.batch}, nil, nil
	}
	if now.Before(s.blockedUntil) {
		return Permit{}, rateRejection(ns, rate, s.retryAfter.Sub(now)), nil
	}
	want := int(math.Max(1, math.Floor(rate*TokenWindow.Seconds())))
	if lim.StartBurst != nil {
		want = min(want, *lim.StartBurst)
	}
	granted, wait, limited, err := l.DB.TakeStartTokens(ctx, ns, want)
	if err != nil {
		return Permit{}, nil, err
	}
	if !limited {
		return Permit{}, nil, nil // the limit was removed since the cache was filled: no token taken
	}
	if granted > 0 {
		s.batch++ // a new batch: tokens of the old one (and permits for them) are gone
		s.tokens, s.tokensUntil = granted-1, now.Add(tokenTTL)
		return Permit{ns: ns, batch: s.batch}, nil, nil
	}
	// Empty: do not ask again until a whole batch has refilled (bounded bucket traffic),
	// but tell the client when the first token is due.
	refill := time.Duration(float64(want) / rate * float64(time.Second))
	s.blockedUntil, s.retryAfter = now.Add(max(wait, refill)), now.Add(wait)
	return Permit{}, rateRejection(ns, rate, wait), nil
}

// Refund gives back the token a permit holds, when the start did not create a run
// (for example a retry that found the run it had already started). Only into the
// local batch the token came from, while that batch is still live: a permit without a
// token, or from a batch that expired or was replaced, gives back nothing (the token
// is simply lost, which only makes the limit stricter). Call it at most once per permit.
func (l *Limiter) Refund(p Permit) {
	if !p.HasToken() {
		return
	}
	s := l.state(p.ns)
	s.mu.Lock()
	if s.batch == p.batch && l.now().Before(s.tokensUntil) {
		s.tokens++
	}
	s.mu.Unlock()
}

func openRunsRejection(ns string, max int64) *Rejection {
	return &Rejection{Code: api.CodeNamespaceOpenRunsLimit, RetryAfter: OpenRunsRetryAfter,
		Message: fmt.Sprintf("namespace %q has reached its limit of %d open runs; retry when some have closed", ns, max)}
}

func rateRejection(ns string, rate float64, wait time.Duration) *Rejection {
	return &Rejection{Code: api.CodeNamespaceStartRateLimited, RetryAfter: max(wait, time.Millisecond),
		Message: fmt.Sprintf("namespace %q is over its start rate of %g per second; retry after %s", ns, rate, max(wait, time.Millisecond).Round(time.Millisecond))}
}
