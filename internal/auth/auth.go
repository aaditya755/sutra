// Package auth checks API keys and roles on every /api/v1 request.
//
// A key looks like "sutra_<40 hex chars>". Only its SHA-256 hash is stored.
// Roles, from most to least power:
//
//	admin   everything in its namespace (keys, limits, retry-task, retention)
//	client  start/signal/cancel/terminate workflows, read, manage schedules
//	worker  the worker API (poll, complete, heartbeat) and reads
//
// A key whose namespace is "*" works in every namespace (super admin).
// Key lookups are cached (DefaultCacheTTL), so a revoked key stops working within that time.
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
	KeyID     uuid.UUID
	Name      string
	Namespace string // "*" = all
	Role      string
}

var rank = map[string]int{api.RoleWorker: 1, api.RoleClient: 2, api.RoleAdmin: 3}

// Allows reports whether the identity may act in ns with at least role need.
// "read" access is granted to every role.
func (id *Identity) Allows(ns, need string) bool {
	if id == nil {
		return false
	}
	if id.Namespace != "*" && id.Namespace != ns {
		return false
	}
	if need == "read" {
		return true
	}
	if need == api.RoleWorker {
		return id.Role == api.RoleWorker || id.Role == api.RoleAdmin
	}
	return rank[id.Role] >= rank[need]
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
	cache map[string]cached
}

type cached struct {
	id  *Identity
	err error
	at  time.Time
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
	c.mu.Lock()
	if c.cache == nil {
		c.cache = map[string]cached{}
	}
	ttl := c.CacheTTL
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	if e, ok := c.cache[key]; ok && time.Since(e.at) < ttl {
		c.mu.Unlock()
		return e.id, e.err
	}
	c.mu.Unlock()

	id, err := c.lookup(r.Context(), key)
	if err != nil && !errors.Is(err, ErrBadKey) {
		return nil, err // database problem: don't cache
	}
	c.mu.Lock()
	c.cache[key] = cached{id: id, err: err, at: time.Now()}
	c.mu.Unlock()
	if err == nil {
		touchCtx := context.WithoutCancel(r.Context())
		safego.Go("auth-touch-key", func() { _ = c.DB.TouchAPIKey(touchCtx, id.KeyID) }) // best effort, once per cache period
	}
	return id, err
}

func (c *Checker) lookup(ctx context.Context, key string) (*Identity, error) {
	k, err := c.DB.KeyByHash(ctx, Hash(key))
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrBadKey
	}
	if err != nil {
		return nil, err
	}
	if k.RevokedAt != nil {
		return nil, ErrBadKey
	}
	return &Identity{KeyID: k.ID, Name: k.Name, Namespace: k.NS, Role: k.Role}, nil
}

// Forget drops cached lookups (call after revoking a key on this replica).
func (c *Checker) Forget() {
	c.mu.Lock()
	c.cache = map[string]cached{}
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
