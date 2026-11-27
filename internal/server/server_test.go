package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestRetryStartup(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	calls := 0
	err := retryStartup(context.Background(), log, 10*time.Second, func() error {
		calls++
		if calls < 3 {
			return errors.New("database is starting up")
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
	// Gives up after the wait, returning the last error.
	start := time.Now()
	err = retryStartup(context.Background(), log, 1500*time.Millisecond, func() error { return errors.New("down") })
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
}
