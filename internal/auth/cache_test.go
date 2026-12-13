package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSharedRefresh(t *testing.T) {
	c := &Checker{}
	key := sha256.Sum256([]byte("shared"))
	var calls, touches atomic.Int32
	lookup := func(context.Context, []byte) (*Identity, error) {
		calls.Add(1)
		return &Identity{Name: "shared"}, nil
	}
	for round := 1; round <= 2; round++ {
		var group sync.WaitGroup
		for range 64 {
			group.Go(func() {
				id, err, fresh := c.identify(t.Context(), key, lookup)
				if err != nil || id == nil || id.Name != "shared" {
					t.Errorf("identity=%v err=%v", id, err)
				}
				if fresh {
					touches.Add(1)
				}
			})
		}
		group.Wait()
		if int(calls.Load()) != round || int(touches.Load()) != round {
			t.Fatalf("lookups=%d touches=%d", calls.Load(), touches.Load())
		}
		c.cache[key].at = time.Now().Add(-time.Minute)
	}
}

func TestInvalidateInFlight(t *testing.T) {
	c := &Checker{}
	key := sha256.Sum256([]byte("revoked"))
	var calls int
	lookup := func(context.Context, []byte) (*Identity, error) {
		calls++
		if calls == 1 {
			c.Forget()
			return &Identity{}, nil
		}
		return nil, ErrBadKey
	}
	for range 2 {
		id, err, _ := c.identify(t.Context(), key, lookup)
		if id != nil || !errors.Is(err, ErrBadKey) {
			t.Fatalf("stale identity=%v err=%v", id, err)
		}
	}
	if calls != 2 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestRefreshCancellationAndErrors(t *testing.T) {
	c := &Checker{}
	key := sha256.Sum256([]byte("retry"))
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		c.identify(t.Context(), key, func(context.Context, []byte) (*Identity, error) {
			close(entered)
			<-release
			return nil, context.DeadlineExceeded
		})
	}()
	<-entered
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	_, err, _ := c.identify(ctx, key, nil)
	close(release)
	<-done
	if !errors.Is(err, context.DeadlineExceeded) || len(c.cache) != 0 {
		t.Fatalf("err=%v entries=%d", err, len(c.cache))
	}
}

func TestCacheBound(t *testing.T) {
	c := &Checker{}
	for i := range maxCachedKeys + 100 {
		c.identify(t.Context(), sha256.Sum256([]byte(strconv.Itoa(i))), func(context.Context, []byte) (*Identity, error) { return nil, ErrBadKey })
	}
	if len(c.cache) > maxCachedKeys {
		t.Fatal("negative cache is unbounded")
	}
}

func TestRefreshPanicReleasesKey(t *testing.T) {
	c := &Checker{}
	digest := sha256.Sum256([]byte("panic"))
	func() {
		defer func() {
			if recover() == nil {
				t.Error("expected lookup panic")
			}
		}()
		c.identify(t.Context(), digest, func(context.Context, []byte) (*Identity, error) { panic("lookup") })
	}()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	id, err, _ := c.identify(ctx, digest, func(context.Context, []byte) (*Identity, error) { return &Identity{}, nil })
	if id == nil || err != nil {
		t.Fatalf("refresh after panic: %v", err)
	}
}
