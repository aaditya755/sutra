package engine

import (
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestBackoff(t *testing.T) {
	p := api.RetryPolicy{InitialInterval: api.Duration(15 * time.Second), BackoffCoefficient: 2, MaxInterval: api.Duration(2 * time.Minute)}
	want := []time.Duration{15 * time.Second, 30 * time.Second, 60 * time.Second, 2 * time.Minute, 2 * time.Minute}
	for i, w := range want {
		if got := Backoff(p, i+1); got != w {
			t.Errorf("attempt %d: got %v want %v", i+1, got, w)
		}
	}
	// defaults: 1s, x2, max 100s
	if got := Backoff(api.RetryPolicy{}, 1); got != time.Second {
		t.Errorf("default first: %v", got)
	}
	if got := Backoff(api.RetryPolicy{}, 50); got != 100*time.Second {
		t.Errorf("default cap: %v", got)
	}
}

func TestNextRetry(t *testing.T) {
	now := time.Now()
	opts := api.ActivityOptions{RetryPolicy: &api.RetryPolicy{MaxAttempts: 3, NonRetryableTypes: []string{"BadInput"}}}

	if _, ok := NextRetry(opts, 1, &api.Error{Type: "X"}, now, now); !ok {
		t.Error("attempt 1 of 3 should retry")
	}
	if _, ok := NextRetry(opts, 3, &api.Error{Type: "X"}, now, now); ok {
		t.Error("attempt 3 of 3 should not retry")
	}
	if _, ok := NextRetry(opts, 1, &api.Error{Type: "BadInput"}, now, now); ok {
		t.Error("non-retryable type should not retry")
	}
	if _, ok := NextRetry(opts, 1, &api.Error{Type: "X", NonRetryable: true}, now, now); ok {
		t.Error("non-retryable flag should not retry")
	}
	unlimited := api.ActivityOptions{}
	if _, ok := NextRetry(unlimited, 1000, &api.Error{}, now, now); !ok {
		t.Error("unlimited should retry")
	}
	stc := api.ActivityOptions{ScheduleToClose: api.Duration(10 * time.Second)}
	if _, ok := NextRetry(stc, 1, &api.Error{}, now.Add(-9500*time.Millisecond), now); ok {
		t.Error("retry would pass schedule-to-close; should stop")
	}
	if _, ok := NextRetry(stc, 1, &api.Error{}, now, now); !ok {
		t.Error("inside schedule-to-close; should retry")
	}
}
