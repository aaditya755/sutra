package sutra

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

func limitServer(t *testing.T, rejections int, retryMS int64, header string) (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if int(calls.Add(1)) <= rejections {
			if header != "" {
				w.Header().Set("Retry-After", header)
			}
			w.WriteHeader(http.StatusTooManyRequests)
			json.NewEncoder(w).Encode(api.APIError{Code: api.CodeNamespaceStartRateLimited, Message: "slow down", RetryAfterMS: retryMS}) //nolint:errcheck
			return
		}
		json.NewEncoder(w).Encode(api.StartWorkflowResponse{RunID: "r1", Started: true}) //nolint:errcheck
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// A 429 is retried after the server's Retry-After, then the start succeeds.
func TestStartRetriesNamespaceLimitAfterRetryAfter(t *testing.T) {
	srv, calls := limitServer(t, 2, 300, "1")
	c, _ := NewClient(ClientOptions{URL: srv.URL, RetryFor: 5 * time.Second})
	began := time.Now()
	run, err := c.StartWorkflow(context.Background(), StartOptions{ID: "x", Queue: "q"}, "T", nil)
	if err != nil || run.RunID != "r1" || calls.Load() != 3 {
		t.Fatalf("want success on 3rd call, got %v %+v calls=%d", err, run, calls.Load())
	}
	if took := time.Since(began); took < 600*time.Millisecond {
		t.Fatalf("retries must wait for retry_after_ms (2 x 300ms), took %s", took)
	}
}

// When the server's wait does not fit in RetryFor, the typed error comes back at once.
func TestNamespaceLimitErrorWhenBudgetTooShort(t *testing.T) {
	srv, calls := limitServer(t, 100, 0, "30") // header only: 30 s
	c, _ := NewClient(ClientOptions{URL: srv.URL, RetryFor: 2 * time.Second})
	began := time.Now()
	_, err := c.StartWorkflow(context.Background(), StartOptions{ID: "x", Queue: "q"}, "T", nil)
	var le *NamespaceLimitError
	if !errors.As(err, &le) || le.Code != api.CodeNamespaceStartRateLimited || le.RetryAfter != 30*time.Second || !IsNamespaceLimited(err) {
		t.Fatalf("want NamespaceLimitError with RetryAfter 30s, got %#v", err)
	}
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusTooManyRequests {
		t.Fatalf("NamespaceLimitError must unwrap to *APIError, got %#v", err)
	}
	if time.Since(began) > time.Second || calls.Load() != 1 {
		t.Fatalf("should give up at once (calls=%d, took %s)", calls.Load(), time.Since(began))
	}
}

// Short waits keep retrying until RetryFor runs out, then return the typed error.
func TestNamespaceLimitRetriesUntilBudget(t *testing.T) {
	srv, calls := limitServer(t, 1000, 100, "")
	c, _ := NewClient(ClientOptions{URL: srv.URL, RetryFor: 1500 * time.Millisecond})
	_, err := c.StartWorkflow(context.Background(), StartOptions{ID: "x", Queue: "q"}, "T", nil)
	if !IsNamespaceLimited(err) || calls.Load() < 4 {
		t.Fatalf("want several retries then NamespaceLimitError, got %v after %d calls", err, calls.Load())
	}
}
