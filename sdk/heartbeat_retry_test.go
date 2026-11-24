package sutra

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestRetryHeartbeatPreservesNewProgressAndExpires(t *testing.T) {
	s := &activityState{}
	ctx := context.WithValue(context.Background(), activityKey{}, s)
	RecordHeartbeat(ctx, 1)
	old, at, _ := s.takeHeartbeat()
	s.retryHeartbeat(old, at, time.Minute)
	details, retryAt, dirty := s.takeHeartbeat()
	if !dirty || string(details) != "1" || retryAt != at {
		t.Fatal("lost original checkpoint or extended its freshness")
	}
	RecordHeartbeat(ctx, 2)
	s.retryHeartbeat(old, at, time.Minute)
	details, _, dirty = s.takeHeartbeat()
	if !dirty || string(details) != "2" {
		t.Fatal("older retry replaced newer progress")
	}
	s.retryHeartbeat(old, time.Now().Add(-time.Minute), time.Minute)
	if _, _, dirty := s.takeHeartbeat(); dirty {
		t.Fatal("stalled activity would renew from stale progress")
	}
}

func TestHeartbeatLoopRetriesSameCheckpoint(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req api.HeartbeatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || string(req.Details) != "42" {
			t.Errorf("unexpected checkpoint: %s (%v)", req.Details, err)
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		json.NewEncoder(w).Encode(api.HeartbeatResponse{CancelRequested: true})
	}))
	defer server.Close()
	client, err := NewClient(ClientOptions{URL: server.URL, RetryFor: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	w := NewWorker(client, "q", WorkerOptions{})
	s := &activityState{}
	ctx, cancel := context.WithCancelCause(context.WithValue(context.Background(), activityKey{}, s))
	defer cancel(nil)
	RecordHeartbeat(ctx, 42)
	done := make(chan struct{})
	go w.heartbeatLoop(ctx, cancel, &api.ActivityTask{TaskID: 1}, s, 150*time.Millisecond, done)
	select {
	case <-done:
		if context.Cause(ctx) != errCancelRequested || calls.Load() != 2 {
			t.Fatalf("unexpected termination: %v (%d calls)", context.Cause(ctx), calls.Load())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("checkpoint was lost after first temporary failure")
	}
}
