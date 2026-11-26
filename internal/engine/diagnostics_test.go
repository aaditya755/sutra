package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

func TestBlockers(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	run := &store.RunRow{RunID: uuid.New(), Status: api.StatusRunning, Queue: "q", CreatedAt: now.Add(-200 * 24 * time.Hour)}
	next := now.Add(90 * time.Minute)
	pending := []api.PendingActivity{{Seq: 2, Name: "PostWebhookData", State: api.PendingRetryWait, Attempt: 214, ReadyAt: next,
		NextAttemptAt: &next, LastFailure: &api.Error{Type: "WebhookDown", Message: "503"}}}
	b := Blockers(run, &store.RunFacts{}, pending, now)
	if len(b) != 1 || b[0].Kind != "activity" || !strings.Contains(b[0].Detail, "attempt 214 / ∞ starts at the next retry time") ||
		!strings.Contains(b[0].Detail, "WebhookDown: 503") || b[0].Until == nil || !b[0].Until.Equal(next) {
		t.Fatalf("retrying activity: %+v", b)
	}

	// Nothing scheduled: the run waits for a signal or condition.
	if b := Blockers(run, &store.RunFacts{}, nil, now); len(b) != 1 || b[0].Kind != "idle" {
		t.Fatalf("idle: %+v", b)
	}

	// A blocked run (code no longer matches history) says so first.
	blocked := *run
	blocked.TaskError = &api.Error{Type: "NonDeterminism", Message: "step 3 changed"}
	f := &store.RunFacts{WorkflowTask: &api.WorkflowTaskInfo{State: "RETRY_WAIT", Attempt: 4, ReadyAt: now.Add(time.Minute)}}
	if b := Blockers(&blocked, f, nil, now); len(b) != 1 || b[0].State != "BLOCKED" {
		t.Fatalf("blocked: %+v", b)
	}

	// QUEUED runs only report the concurrency group.
	key := "tenant-1"
	queued := *run
	queued.Status, queued.ConcurrencyKey = api.StatusQueued, &key
	if b := Blockers(&queued, f, pending, now); len(b) != 1 || b[0].Kind != "concurrency" || !strings.Contains(b[0].Detail, key) {
		t.Fatalf("queued: %+v", b)
	}

	// Timers and paused queues.
	fire := now.Add(72 * time.Hour)
	f = &store.RunFacts{OpenTimers: []store.StepRow{{Seq: 5, Name: "wait-3d", FireAt: &fire}}}
	sched := []api.PendingActivity{{Seq: 6, Name: "Upload", State: api.PendingScheduled, Attempt: 1, MaxAttempts: 3, Queue: "uploads", ReadyAt: now.Add(-time.Minute), QueuePaused: true}}
	b = Blockers(run, f, sched, now)
	if len(b) != 2 || !strings.Contains(b[0].Detail, "1 / 3") || !strings.Contains(b[0].Detail, "paused") || !strings.Contains(b[1].Detail, "2026-11-29 12:00:00 UTC") || b[1].Until == nil {
		t.Fatalf("timer/paused: %+v", b)
	}
}
