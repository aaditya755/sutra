package sutra

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// ActivityInfo describes the running activity attempt.
type ActivityInfo struct {
	WorkflowID   string
	RunID        string
	WorkflowType string
	Name         string
	Attempt      int // 1 for the first attempt
	// IdempotencyKey is the same for every attempt of this activity (run_id/seq).
	// Pass it to outside systems so a retried attempt does not do the work twice.
	IdempotencyKey string
	// Deadline is when this attempt's start-to-close timeout ends (zero if none).
	Deadline time.Time
}

type activityState struct {
	info ActivityInfo
	prev json.RawMessage // heartbeat details from the last attempt

	mu         sync.Mutex
	details    json.RawMessage
	dirty      bool
	recordedAt time.Time
}

type activityKey struct{}

func activityFrom(ctx context.Context) *activityState {
	s, _ := ctx.Value(activityKey{}).(*activityState)
	return s
}

// GetActivityInfo returns information about the current activity attempt.
func GetActivityInfo(ctx context.Context) ActivityInfo {
	if s := activityFrom(ctx); s != nil {
		return s.info
	}
	return ActivityInfo{}
}

// RecordHeartbeat tells Sutra this activity is alive, with optional progress details
// (e.g. rows done). It never blocks: the SDK sends the latest details in the background.
// Activities with a HeartbeatTimeout must call it more often than that timeout.
//
// If Sutra says this worker no longer owns the activity (it timed out and was
// retried elsewhere, or the workflow was terminated), ctx is canceled — stop work.
func RecordHeartbeat(ctx context.Context, details any) {
	s := activityFrom(ctx)
	if s == nil {
		return
	}
	var b json.RawMessage
	if details != nil {
		b, _ = json.Marshal(details)
	}
	s.mu.Lock()
	s.details, s.dirty, s.recordedAt = b, true, time.Now()
	s.mu.Unlock()
}

// HeartbeatDetails decodes the details saved by the last heartbeat of an earlier
// attempt into out. Returns false if there are none. Use it to resume where the
// previous attempt stopped.
func HeartbeatDetails(ctx context.Context, out any) bool {
	s := activityFrom(ctx)
	if s == nil || len(s.prev) == 0 || string(s.prev) == "null" {
		return false
	}
	return json.Unmarshal(s.prev, out) == nil
}

func (s *activityState) takeHeartbeat() (json.RawMessage, time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil, time.Time{}, false
	}
	s.dirty = false
	return s.details, s.recordedAt, true
}

// Retry a failed checkpoint only while the original progress report is fresh.
// A concurrent RecordHeartbeat supersedes it, including a heartbeat with no details.
func (s *activityState) retryHeartbeat(details json.RawMessage, recordedAt time.Time, timeout time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty && time.Since(recordedAt) < timeout {
		s.details, s.recordedAt, s.dirty = details, recordedAt, true
	}
}
