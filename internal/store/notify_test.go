package store

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestWakeupOverflow(t *testing.T) {
	db := &DB{wakeups: make(chan string, 1)}
	db.publishWakeups([]string{"a", "b", "c"})
	if len(db.wakeups) != 1 || <-db.wakeups != "a" || db.droppedWakeups.Load() != 2 {
		t.Fatal("a full queue should discard only excess hints")
	}
}

type notifyWarning chan struct{}

func (w notifyWarning) Write(p []byte) (int, error) {
	select {
	case w <- struct{}{}:
	default:
	}
	return len(p), nil
}

func TestCommittedWakeupsDB(t *testing.T) {
	db := openTestDB(t, "store")
	db.EnableBatchNotify()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	abort := errors.New("rollback")
	err := db.InTx(ctx, func(tx *Tx) error {
		if err := tx.notify(ctx, "ns", "rollback", "workflow"); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) || len(db.wakeups) != 0 {
		t.Fatalf("rollback leaked a hint or failed: %v", err)
	}

	attempts := 0
	err = db.InTx(ctx, func(tx *Tx) error {
		attempts++
		if attempts == 1 {
			if err := tx.notify(ctx, "ns", "retry", "activity"); err != nil {
				return err
			}
			return &pgconn.PgError{Code: "40001"}
		}
		if err := tx.notifySticky(ctx, "ns", "q", "owner", 123); err != nil {
			return err
		}
		if len(db.wakeups) != 0 {
			t.Fatal("published before commit")
		}
		return tx.notifyKeys(ctx, "ns|q|activity", "ns|q|activity", "ns|q|workflow|456")
	})
	if err != nil || attempts != 2 || len(db.wakeups) != 5 {
		t.Fatalf("attempts=%d hints=%d err=%v", attempts, len(db.wakeups), err)
	}

	// Listen on a separate connection, just like a sibling replica.
	listener, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Release()
	if _, err := listener.Exec(ctx, "LISTEN "+NotifyChannel); err != nil {
		t.Fatal(err)
	}
	warn := make(notifyWarning, 1)
	log := slog.New(slog.NewTextHandler(warn, nil))
	done := make(chan struct{})
	go func() { defer close(done); db.RunNotifier(ctx, log) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("notifier failed to stop")
		}
	}()
	want := map[string]bool{"ns|q|workflow~owner": true, "ns|q|workflow|123": true, "ns|q|activity": true, "ns|q|workflow|456": true}
	for len(want) > 0 {
		n, err := listener.Conn().WaitForNotification(ctx)
		if err != nil {
			t.Fatalf("missing %v: %v", want, err)
		}
		// The same key can arrive twice across separate batching windows.
		if n.Payload == "ns|q|activity" && !want[n.Payload] {
			continue
		}
		if !want[n.Payload] {
			t.Fatalf("unexpected notification %q", n.Payload)
		}
		delete(want, n.Payload)
	}

	// PostgreSQL rejects oversized NOTIFY payloads. The original write must
	// remain committed, and the next batch must still reach the listener.
	attempts = 0
	err = db.InTx(ctx, func(tx *Tx) error {
		attempts++
		if _, err := tx.tx.Exec(ctx, "CREATE TABLE notify_commit_check (id int)"); err != nil {
			return err
		}
		return tx.notifyKeys(ctx, strings.Repeat("x", 9000))
	})
	if err != nil || attempts != 1 {
		t.Fatalf("attempts=%d err=%v", attempts, err)
	}
	defer db.Pool.Exec(context.Background(), "DROP TABLE IF EXISTS notify_commit_check")
	select {
	case <-warn:
		s := db.NotifyStats()
		if s.Failed != 1 || s.Batches < 1 || s.Sent < 4 || s.Dropped != 0 {
			t.Fatalf("bad notification stats: %+v", s)
		}
	case <-ctx.Done():
		t.Fatal("missing notification failure warning")
	}
	if _, err := listener.Exec(ctx, "SELECT * FROM notify_commit_check"); err != nil {
		t.Fatal(err)
	}
	db.publishWakeups([]string{"ns|after|workflow"})
	n, err := listener.Conn().WaitForNotification(ctx)
	if err != nil || n.Payload != "ns|after|workflow" {
		t.Fatalf("notifier did not recover: %v %v", n, err)
	}
}

// Simulate a server stopping between commit and flush. A different replica
// must still be able to claim the task once its matcher rechecks the queue.
func TestLostWakeupDB(t *testing.T) {
	writer := openTestDB(t, "store")
	writer.EnableBatchNotify()
	writer.StickyTimeout = time.Second
	run := stickyRun(t, writer, "missed-"+uuid.NewString(), "owner")
	enqueue(t, writer, run)
	if len(writer.wakeups) != 2 {
		t.Fatal("expected owner and timeout hints")
	}
	writer.Close()
	reader := openTestDB(t, "store")
	reader.StickyTimeout = time.Second
	task, err := reader.ClaimWorkflowTask(context.Background(), run.NS, run.Queue, "worker", "owner", time.Minute)
	if err != nil || task.RunID != run.RunID || !task.StickyClaim {
		t.Fatalf("claim after missing wakeup: %+v %v", task, err)
	}
}

func TestStickyFallbackHints(t *testing.T) {
	db := &DB{StickyTimeout: 2 * time.Second}
	db.EnableBatchNotify()
	tx := &Tx{db: db}
	for i := range 100 {
		if err := tx.notifySticky(t.Context(), "ns", "q", "owner", 1000+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	distinct := map[string]bool{}
	for i := range 100 {
		if tx.wakeups[2*i] != StickyNotifyKey("ns", "q", "owner") {
			t.Fatal("owner hint changed")
		}
		key := tx.wakeups[2*i+1]
		distinct[key] = true
		want := 1000 + ((i+24)/25)*25
		if key != "ns|q|workflow|"+strconv.Itoa(want) {
			t.Fatalf("ready at %d, got %q", 1000+i, key)
		}
	}
	if len(distinct) != 5 {
		t.Fatalf("got %d fallback times", len(distinct))
	}
}

func TestShortStickyTimeoutBoundsFallbackDelay(t *testing.T) {
	db := &DB{StickyTimeout: 100 * time.Millisecond}
	db.EnableBatchNotify()
	tx := &Tx{db: db}
	for _, ms := range []int64{1001, 1005, 1006} {
		if err := tx.notifySticky(t.Context(), "ns", "q", "owner", ms); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []string{"1005", "1005", "1010"} {
		if got := tx.wakeups[2*i+1]; got != "ns|q|workflow|"+want {
			t.Fatalf("got %q, want fallback at %s", got, want)
		}
	}
}

func TestFullWakeupBufferDB(t *testing.T) {
	writer := openTestDB(t, "store")
	writer.EnableBatchNotify()
	writer.StickyTimeout = 25 * time.Millisecond
	run := stickyRun(t, writer, "overflow-"+uuid.NewString(), "offline")
	// Leave no room for either the owner hint or the fallback deadline.
	for len(writer.wakeups) < cap(writer.wakeups) {
		writer.wakeups <- "other|queue|activity"
	}
	enqueue(t, writer, run)
	if stats := writer.NotifyStats(); stats.Dropped != 2 || stats.Pending != stats.Capacity {
		t.Fatalf("expected both hints to be dropped: %+v", stats)
	}
	reader := openTestDB(t, "store")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	claim := func() (*TaskRow, error) {
		return reader.ClaimWorkflowTask(ctx, run.NS, run.Queue, "replacement", "other", time.Minute)
	}
	// The original worker is gone. A different replica must be able to
	// discover the task by polling once the sticky reservation expires.
	for {
		task, err := claim()
		if errors.Is(err, ErrNotFound) && ctx.Err() == nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if err != nil || task == nil || task.RunID != run.RunID || task.StickyClaim || task.StickyPrev != "offline" {
			t.Fatalf("fallback after overflow: %+v %v", task, err)
		}
		break
	}
	if task, err := claim(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("already leased task claimed again: %+v %v", task, err)
	}
}
