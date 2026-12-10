package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestNamespaceLockPoolLimitDB(t *testing.T) {
	dsn := os.Getenv("SUTRA_TEST_DB")
	if dsn == "" {
		t.Skip("SUTRA_TEST_DB not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db, err := Open(ctx, dsn, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if primary, locks := db.Pool.Stat().MaxConns(), db.NamespaceLockPoolStat().MaxConns(); primary != 4 || locks != 2 {
		t.Fatalf("max connections: primary=%d, locks=%d", primary, locks)
	}

	for _, ns := range []string{"pool-limit-a", "pool-limit-b"} {
		release, err := db.LockNamespace(ctx, ns, false)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	blocked, stopWaiting := context.WithTimeout(ctx, 200*time.Millisecond)
	defer stopWaiting()
	if release, err := db.LockNamespace(blocked, "pool-limit-c", false); !errors.Is(err, context.DeadlineExceeded) {
		if release != nil {
			release()
		}
		t.Fatalf("third namespace lock should wait for a connection, got %v", err)
	}
	if err := db.Ping(ctx); err != nil {
		t.Fatalf("primary pool should still be available: %v", err)
	}
}
