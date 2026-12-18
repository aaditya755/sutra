// Package auth checks API keys and roles on every /api/v1 request.
//
// A key looks like "sutra_<40 hex chars>". Only its SHA-256 hash is stored.
// Roles:
//
//	admin   everything in its namespace (keys, limits, retry-task, retention)
//	client  start/signal/cancel/terminate workflows, read, manage schedules
//	worker  the worker API (poll, complete, heartbeat) and reads
//
//	reader  reads including workflow data and history export
//
// A key whose namespace is "*" works in every namespace (super admin).
// Positive identities are revalidated against the primary on every request.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/safego"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

// DefaultCacheTTL is how long a key lookup is cached (SUTRA_AUTH_CACHE_TTL).
const DefaultCacheTTL = 30 * time.Second

// Identity is who is calling.
type Identity struct {
	Policy    *api.AccessRole
	KeyID     uuid.UUID
	Name      string
	Namespace string // "*" = all
	Role      string
}

// Allows reports whether the identity may act in ns with at least role need.
// Full read includes payloads. Viewer and custom metadata access are separate.
func (id *Identity) Allows(ns, need string) bool {
	if id == nil {
		return false
	}
	if id.Namespace != "*" && id.Namespace != ns {
		return false
	}
	// Deny unrecognized roles and route permissions, including empty values.
	switch need {
	case "metadata":
		return id.Role == api.RoleViewer || id.Role == api.RoleAdmin || id.Policy.Grants("metadata")
	case "read":
		return id.Role == api.RoleReader || id.Role == api.RoleWorker || id.Role == api.RoleClient || id.Role == api.RoleAdmin
	case api.RoleWorker, api.RoleClient, api.RoleAdmin:
		return id.Role == need || id.Role == api.RoleAdmin
	default:
		return false
	}
}

// SuperAdmin reports whether the identity is an admin of every namespace.
func (id *Identity) SuperAdmin() bool {
	return id != nil && id.Namespace == "*" && id.Role == api.RoleAdmin
}

// NewKey returns a new random key and the prefix shown in lists.
func NewKey() (key, prefix string) {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	key = "sutra_" + hex.EncodeToString(b)
	return key, key[:12]
}

func Hash(key string) []byte {
	h := sha256.Sum256([]byte(key))
	return h[:]
}

type Checker struct {
	DB       *store.DB
	Off      bool          // auth disabled (local dev only)
	CacheTTL time.Duration // 0 = DefaultCacheTTL

	mu    sync.Mutex
	cache map[[sha256.Size]byte]*cached
}

// Bound retained entries, including negative lookups. Only digests are stored.
const maxCachedKeys = 4096

type cached struct {
	ready chan struct{} // non-nil while one request is refreshing this key
	id    *Identity
	err   error
	at    time.Time
}

var (
	ErrNoKey  = errors.New("missing API key: send Authorization: Bearer <key>")
	ErrBadKey = errors.New("API key is not valid or was revoked")
)

// Identify returns who owns the request's key.
func (c *Checker) Identify(r *http.Request) (*Identity, error) {
	if c.Off {
		return &Identity{Name: "auth-off", Namespace: "*", Role: api.RoleAdmin}, nil
	}
	h := r.Header.Get("Authorization")
	key, ok := strings.CutPrefix(h, "Bearer ")
	if !ok || key == "" {
		return nil, ErrNoKey
	}
	digest := sha256.Sum256([]byte(key))
	id, err, fresh := c.identify(r.Context(), digest, c.lookup)
	// Cached identities (including shared refresh waiters) must still pass a
	// primary read started by this request. Only negative hits skip the database.
	if !fresh && err == nil {
		return c.lookup(r.Context(), digest[:])
	}
	if fresh && err == nil {
		safego.Go("auth-touch-key", func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = c.DB.TouchAPIKey(ctx, id.KeyID)
		})
	}
	return id, err
}

// Waiters can cancel independently. Recheck the cache after every wake so
// cancellation, transient errors and Forget never publish a stale identity.
func (c *Checker) identify(ctx context.Context, digest [sha256.Size]byte, lookup func(context.Context, []byte) (*Identity, error)) (*Identity, error, bool) {
	ttl := c.CacheTTL
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err, false
		}
		c.mu.Lock()
		if c.cache == nil {
			c.cache = make(map[[sha256.Size]byte]*cached)
		}
		if e := c.cache[digest]; e != nil {
			if ready := e.ready; ready != nil {
				c.mu.Unlock()
				select {
				case <-ctx.Done():
					return nil, ctx.Err(), false
				case <-ready:
					continue
				}
			}
			if time.Since(e.at) < ttl {
				c.mu.Unlock()
				return e.id, e.err, false
			}
		} else if len(c.cache) >= maxCachedKeys {
			// An arbitrary eviction only causes an earlier database lookup.
			for k := range c.cache {
				delete(c.cache, k)
				break
			}
		}
		e := &cached{ready: make(chan struct{}), at: time.Now()}
		c.cache[digest] = e
		c.mu.Unlock()

		if c.refresh(ctx, digest, e, lookup) {
			return e.id, e.err, true
		}
	}
}

// Always release waiters, including if the database driver panics. An entry
// invalidated during the lookup must never repopulate the cache.
func (c *Checker) refresh(ctx context.Context, digest [sha256.Size]byte, e *cached, lookup func(context.Context, []byte) (*Identity, error)) (current bool) {
	completed := false
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		close(e.ready)
		e.ready = nil
		current = c.cache[digest] == e
		if current && (!completed || e.err != nil && !errors.Is(e.err, ErrBadKey)) {
			delete(c.cache, digest)
		}
	}()
	e.id, e.err = lookup(ctx, digest[:])
	completed = true
	return
}

func (c *Checker) lookup(ctx context.Context, digest []byte) (*Identity, error) {
	k, err := c.DB.KeyByHash(ctx, digest)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrBadKey
	}
	if err != nil {
		return nil, err
	}
	if k.RevokedAt != nil || (strings.HasPrefix(k.Role, "custom:") && (k.Policy == nil || k.Policy.Name != k.Role || k.NS == "*")) {
		return nil, ErrBadKey
	}
	return &Identity{Policy: k.Policy, KeyID: k.ID, Name: k.Name, Namespace: k.NS, Role: k.Role}, nil
}

// Forget drops cached lookups (call after revoking a key on this replica).
func (c *Checker) Forget() {
	c.mu.Lock()
	c.cache = nil
	c.mu.Unlock()
}

// Bootstrap makes sure a super-admin key with this value exists (from SUTRA_BOOTSTRAP_ADMIN_KEY).
func (c *Checker) Bootstrap(ctx context.Context, key string) error {
	if key == "" {
		return nil
	}
	if len(key) < 16 {
		return errors.New("SUTRA_BOOTSTRAP_ADMIN_KEY must be at least 16 characters")
	}
	return c.DB.EnsureAPIKey(ctx, "*", "bootstrap", api.RoleAdmin, key[:min(12, len(key))], Hash(key))
}

type ctxKey struct{}

func With(ctx context.Context, id *Identity) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

func From(ctx context.Context) *Identity {
	id, _ := ctx.Value(ctxKey{}).(*Identity)
	return id
}
