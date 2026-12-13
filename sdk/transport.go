package sutra

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

// APIError is an error response from the Sutra server.
type APIError struct {
	Status  int
	Code    string
	Message string
	// RetryAfter is the server's "wait at least this long" (429 responses), else 0.
	RetryAfter time.Duration
}

// NamespaceLimitError is returned when a namespace limit refused to start a run
// (HTTP 429) and retries within ClientOptions.RetryFor did not get through.
// Code is api.CodeNamespaceStartRateLimited, api.CodeNamespaceOpenRunsLimit or
// api.CodeNamespaceStorageLimit. Check it with errors.As or IsNamespaceLimited:
//
//	var le *sutra.NamespaceLimitError
//	if errors.As(err, &le) { ... le.Code, le.RetryAfter ... }
type NamespaceLimitError struct{ *APIError }

func (e *NamespaceLimitError) Unwrap() error { return e.APIError }

// IsNamespaceLimited reports whether err is a namespace limit refusing a new run.
func IsNamespaceLimited(err error) bool {
	var e *NamespaceLimitError
	return errors.As(err, &e)
}

func (e *APIError) Error() string {
	return fmt.Sprintf("sutra: %s (%d): %s", e.Code, e.Status, e.Message)
}

// IsAlreadyStarted reports whether err means a run with this workflow ID is already running.
func IsAlreadyStarted(err error) bool { return hasCode(err, "ALREADY_STARTED") }

// IsNotFound reports whether err means the workflow does not exist (or is not running).
func IsNotFound(err error) bool { return hasCode(err, "NOT_FOUND") }

// IsLeaseLost reports whether err means this worker no longer owns the task.
func IsLeaseLost(err error) bool { return hasCode(err, "LEASE_LOST") }

func hasCode(err error, code string) bool {
	var e *APIError
	return errors.As(err, &e) && e.Code == code
}

// transport sends JSON requests and retries temporary failures (network errors,
// 5xx, 429) with backoff until maxElapsed. Every call Sutra makes is safe to retry.
type transport struct {
	apiKey     string
	base       string
	http       *http.Client
	maxElapsed time.Duration
}

func (t *transport) do(ctx context.Context, method, path string, in, out any) (int, error) {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return 0, err
		}
	}
	start := time.Now()
	for attempt := 0; ; attempt++ {
		status, err := t.once(ctx, method, path, body, out)
		if err == nil || !temporary(status, err) || ctx.Err() != nil || time.Since(start) > t.maxElapsed {
			return status, err
		}
		wait := min(time.Duration(100<<min(attempt, 7))*time.Millisecond, 5*time.Second) // 100ms .. 5s
		wait = jitterBackoff(wait)
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.RetryAfter > 0 {
			// The server said when to come back (429): never sooner. Spread the
			// retries a little so many clients do not all return at the same instant.
			wait = max(wait, apiErr.RetryAfter+time.Duration(rand.Int64N(int64(apiErr.RetryAfter/10)+1)))
			if time.Since(start)+wait > t.maxElapsed {
				return status, err // cannot succeed within the retry budget: say so now
			}
		}
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (t *transport) once(ctx context.Context, method, path string, body []byte, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, t.base+path, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	injectTrace(ctx, req.Header)
	if t.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+t.apiKey)
	}
	resp, err := t.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if task, ok := out.(*api.WorkflowTask); ok && resp.StatusCode == http.StatusOK {
		return resp.StatusCode, readWorkflowPoll(resp.Body, task)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, nil
	}
	if resp.StatusCode >= 300 {
		var e api.APIError
		_ = json.Unmarshal(data, &e)
		if e.Code == "" {
			e.Code, e.Message = "HTTP_ERROR", string(data)
		}
		apiErr := &APIError{Status: resp.StatusCode, Code: e.Code, Message: e.Message, RetryAfter: retryAfter(resp, e)}
		if resp.StatusCode == http.StatusTooManyRequests && strings.HasPrefix(e.Code, "NAMESPACE_") {
			return resp.StatusCode, &NamespaceLimitError{apiErr}
		}
		return resp.StatusCode, apiErr
	}
	if out != nil && len(data) > 0 {
		return resp.StatusCode, json.Unmarshal(data, out)
	}
	return resp.StatusCode, nil
}

// Keep at most 4 MiB of idle poll buffers across workers. Never wait for one.
var pollBuffers = make(chan *bytes.Buffer, 8)

func readWorkflowPoll(body io.Reader, task *api.WorkflowTask) error {
	var buf *bytes.Buffer
	select {
	case buf = <-pollBuffers:
	default:
		buf = new(bytes.Buffer)
	}
	defer func() {
		if buf.Cap() <= 512<<10 {
			buf.Reset()
			select {
			case pollBuffers <- buf:
			default:
			}
		}
	}()
	if _, err := buf.ReadFrom(body); err != nil {
		return err
	}
	if buf.Len() == 0 {
		return nil
	}
	// Unmarshal copies RawMessage fields before the buffer is reused.
	return json.Unmarshal(buf.Bytes(), task)
}

func temporary(status int, err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		// 499 here means the server cut the request off (e.g. a pod forced to stop after
		// its shutdown grace), not that we cancelled it. Every write carries a request ID
		// or lease token, so sending it again is safe.
		return status >= 500 || status == http.StatusTooManyRequests || status == 499
	}
	return !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}

func jitterBackoff(wait time.Duration) time.Duration {
	return wait/2 + time.Duration(rand.Int64N(int64(wait/2)+1))
}

// retryAfter reads the wait the server asked for: retry_after_ms in the body (precise),
// else the Retry-After header (whole seconds). Capped at 10 minutes.
func retryAfter(resp *http.Response, e api.APIError) time.Duration {
	d := time.Duration(e.RetryAfterMS) * time.Millisecond
	if d <= 0 {
		if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && secs > 0 {
			d = time.Duration(secs) * time.Second
		}
	}
	return min(d, 10*time.Minute)
}
