package sutra

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/debrajrout/sutra/sdk/api"
)

// stageServer is a fake server for the staging endpoint and workflow-task heartbeats.
type stageServer struct {
	mu       sync.Mutex
	inFlight int
	peak     int
	requests int
	payloads int
	failOn   int // fail the n-th staging request (1-based; 0 = never)
	status   int // status of the failure
	notFound bool
}

func (s *stageServer) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/heartbeat"):
			w.Write([]byte(`{}`)) //nolint:errcheck
			return
		case !strings.HasSuffix(r.URL.Path, "/payloads"):
			t.Errorf("unexpected request %s", r.URL.Path)
			return
		}
		if s.notFound {
			http.NotFound(w, r)
			return
		}
		var req api.StagePayloadsRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.LeaseToken != "lease" {
			t.Errorf("bad staging request: %v %q", err, req.LeaseToken)
		}
		s.mu.Lock()
		s.requests++
		n := s.requests
		s.inFlight++
		s.peak = max(s.peak, s.inFlight)
		s.payloads += len(req.Payloads)
		s.mu.Unlock()
		defer func() { s.mu.Lock(); s.inFlight--; s.mu.Unlock() }()
		time.Sleep(5 * time.Millisecond)
		if n == s.failOn {
			w.WriteHeader(s.status)
			json.NewEncoder(w).Encode(api.APIError{Code: "PAYLOAD_TOO_LARGE", Message: "no"}) //nolint:errcheck
			return
		}
		resp := api.StagePayloadsResponse{}
		for i, p := range req.Payloads {
			ref := ""
			if len(p) > 100 { // like the server: small payloads stay inline
				ref = fmt.Sprintf("payloads/ns/2026-12-10/%08d-0000-4000-8000-%012d", n, i)
			}
			resp.Payloads = append(resp.Payloads, api.StagedPayload{Ref: ref, Size: len(p)})
		}
		json.NewEncoder(w).Encode(resp) //nolint:errcheck
	})
}

func stagingWorker(t *testing.T, srv *stageServer, o WorkerOptions) *Worker {
	ts := httptest.NewServer(srv.handler(t))
	t.Cleanup(ts.Close)
	c, err := NewClient(ClientOptions{URL: ts.URL, RetryFor: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return NewWorker(c, "q", o)
}

func fanOutRequest(n, size int) *api.CompleteWorkflowTaskRequest {
	req := &api.CompleteWorkflowTaskRequest{LeaseToken: "lease", TaskNumber: 1}
	for i := 0; i < n; i++ {
		in, _ := json.Marshal(strings.Repeat("x", size))
		req.Commands = append(req.Commands, api.Command{Kind: api.CmdScheduleActivity, Seq: i + 1, Name: "A", Input: in,
			Activity: &api.ActivityOptions{Queue: "q"}})
	}
	req.Commands = append(req.Commands, api.Command{Kind: api.CmdRecordLocal, Seq: n + 1, Name: "small", Output: json.RawMessage(`1`)})
	return req
}

var stageTask = &api.WorkflowTask{TaskID: 7, LeaseToken: "lease", TaskNumber: 1, Run: api.Run{WorkflowID: "w"}}

func TestStageBigCompletion(t *testing.T) {
	srv := &stageServer{}
	w := stagingWorker(t, srv, WorkerOptions{StagePayloadsOver: 1 << 20, StageMinPayload: 1 << 10, StageBatchBytes: 256 << 10, StageConcurrency: 3})
	req := fanOutRequest(400, 20<<10) // 400 x 20 KiB = 8 MiB
	if _, err := w.stagePayloads(context.Background(), stageTask, req); err != nil {
		t.Fatal(err)
	}
	for i, c := range req.Commands[:400] {
		if c.InputRef == "" || c.Input != nil || c.InputSize < 20<<10 {
			t.Fatalf("command %d not staged: ref=%q input=%d size=%d", i, c.InputRef, len(c.Input), c.InputSize)
		}
	}
	if small := req.Commands[400]; small.OutputRef != "" || string(small.Output) != "1" {
		t.Fatalf("a small payload was staged: %+v", small)
	}
	if srv.payloads != 400 || srv.peak > 3 || srv.peak < 2 || srv.requests < 30 {
		t.Fatalf("payloads %d, requests %d, peak in flight %d", srv.payloads, srv.requests, srv.peak)
	}
	b, _ := json.Marshal(req)
	if len(b) > 200<<10 {
		t.Fatalf("completion still %d bytes", len(b))
	}
}

func TestStageSmallCompletionUntouched(t *testing.T) {
	srv := &stageServer{}
	w := stagingWorker(t, srv, WorkerOptions{})
	req := fanOutRequest(50, 20<<10) // 1 MiB < 4 MiB default
	if _, err := w.stagePayloads(context.Background(), stageTask, req); err != nil || srv.requests != 0 || req.Commands[0].InputRef != "" {
		t.Fatalf("err %v, requests %d", err, srv.requests)
	}
}

// One failed staging request fails the task: no command is changed (the completion is
// not sent; the task is retried after its lease and stages again).
func TestStageFirstErrorChangesNothing(t *testing.T) {
	srv := &stageServer{failOn: 3, status: http.StatusRequestEntityTooLarge}
	// Register before stagingWorker so its server closes first. Canceled
	// requests can still be executing in the handler after stagePayloads returns.
	t.Cleanup(func() {
		if srv.requests > 6 {
			t.Errorf("%d staging requests after the failure; the rest should stop", srv.requests)
		}
	})
	w := stagingWorker(t, srv, WorkerOptions{StagePayloadsOver: 1 << 20, StageMinPayload: 1 << 10, StageBatchBytes: 256 << 10, StageConcurrency: 2})
	req := fanOutRequest(400, 20<<10)
	_, err := w.stagePayloads(context.Background(), stageTask, req)
	if err == nil || !strings.Contains(err.Error(), "PAYLOAD_TOO_LARGE") {
		t.Fatalf("want the staging error, got %v", err)
	}
	for i, c := range req.Commands[:400] {
		if c.InputRef != "" || len(c.Input) == 0 {
			t.Fatalf("command %d changed after a failed staging", i)
		}
	}
}

func TestStageOldServerFallsBack(t *testing.T) {
	srv := &stageServer{notFound: true}
	w := stagingWorker(t, srv, WorkerOptions{StagePayloadsOver: 1 << 20, StageMinPayload: 1 << 10})
	req := fanOutRequest(100, 20<<10)
	if _, err := w.stagePayloads(context.Background(), stageTask, req); err != nil || req.Commands[0].InputRef != "" {
		t.Fatalf("err %v ref %q", err, req.Commands[0].InputRef)
	}
}

// With no span in the context (tracing off) no header is added; with one, the W3C
// traceparent is sent.
func TestTraceparentHeader(t *testing.T) {
	var got atomic.Value
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Get("traceparent"))
		w.Write([]byte(`{}`)) //nolint:errcheck
	}))
	defer ts.Close()
	c, _ := NewClient(ClientOptions{URL: ts.URL})
	if _, err := c.t.do(context.Background(), http.MethodGet, "/x", nil, nil); err != nil {
		t.Fatal(err)
	}
	if got.Load().(string) != "" {
		t.Fatalf("header sent with tracing off: %q", got.Load())
	}
	tid, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled}))
	if _, err := c.t.do(ctx, http.MethodGet, "/x", nil, nil); err != nil {
		t.Fatal(err)
	}
	if want := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"; got.Load().(string) != want {
		t.Fatalf("traceparent %q, want %q", got.Load(), want)
	}
	// A task's trace context becomes the parent of the worker's spans.
	pctx := withTraceParent(context.Background(), "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	if sc := trace.SpanContextFromContext(pctx); sc.TraceID() != tid || !sc.IsRemote() {
		t.Fatalf("parent not extracted: %+v", sc)
	}
}

// BenchmarkTracingOff: what tracing costs a request and a worker task when the
// application installed no TracerProvider (the default).
func BenchmarkTracingOff(b *testing.B) {
	h := http.Header{}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		ctx, span := tracer().Start(withTraceParent(context.Background(), ""), "sutra.WorkflowTask x")
		injectTrace(ctx, h)
		span.End()
	}
}

// Mixed versions / rollback: staging reached a new replica, but the completion reaches
// an old one (no /complete-staged route; its /complete ignores unknown *_ref fields).
// The worker must fall back to sending the payloads inline to /complete, never send
// references there. (Mutation check: sending the staged request to /complete makes
// this fail with empty inputs.)
func TestCompleteStagedFallsBackOnOldServer(t *testing.T) {
	for _, newServer := range []bool{false, true} {
		t.Run(fmt.Sprintf("new_server=%v", newServer), func(t *testing.T) {
			stage := &stageServer{}
			var mu sync.Mutex
			got := map[string]api.CompleteWorkflowTaskRequest{}
			inner := stage.handler(t)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/complete-staged") && !newServer:
					http.NotFound(w, r) // old server: no such route
				case strings.HasSuffix(r.URL.Path, "/complete-staged"), strings.HasSuffix(r.URL.Path, "/complete"):
					// Decode like an old server would: only the fields it knows.
					var old struct {
						Commands []struct {
							Kind  string          `json:"kind"`
							Input json.RawMessage `json:"input"`
						} `json:"commands"`
					}
					b, _ := io.ReadAll(r.Body)
					json.Unmarshal(b, &old) //nolint:errcheck
					var full api.CompleteWorkflowTaskRequest
					json.Unmarshal(b, &full) //nolint:errcheck
					mu.Lock()
					got[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]] = full
					mu.Unlock()
					w.Write([]byte(`{}`)) //nolint:errcheck
				default:
					inner.ServeHTTP(w, r)
				}
			}))
			defer ts.Close()
			c, _ := NewClient(ClientOptions{URL: ts.URL, RetryFor: time.Second})
			w := NewWorker(c, "q", WorkerOptions{StagePayloadsOver: 1 << 20, StageMinPayload: 1 << 10})
			req := fanOutRequest(100, 20<<10)
			undo, err := w.stagePayloads(context.Background(), stageTask, req)
			if err != nil || undo == nil {
				t.Fatalf("stage: %v", err)
			}
			if err := w.completeTask(context.Background(), stageTask, req, undo); err != nil {
				t.Fatal(err)
			}
			if newServer {
				r, ok := got["complete-staged"]
				if !ok || got["complete"].Commands != nil || r.Commands[0].InputRef == "" {
					t.Fatalf("new server: want refs on /complete-staged only, got %v", keys(got))
				}
				return
			}
			r, ok := got["complete"]
			if !ok {
				t.Fatalf("old server: no fallback to /complete: %v", keys(got))
			}
			for i, c := range r.Commands[:100] {
				if c.InputRef != "" || len(c.Input) < 20<<10 {
					t.Fatalf("old server: command %d sent ref %q / %d inline bytes (an old server would commit an empty input)", i, c.InputRef, len(c.Input))
				}
			}
		})
	}
}

func keys(m map[string]api.CompleteWorkflowTaskRequest) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// A task that finishes after Stop must not cache its paused workflow.
func TestStickyPutAfterStopReleases(t *testing.T) {
	c := newStickyCache(10)
	c.clear() // Stop
	s := newSim(t, "wf", def(stickyWorkflow), 1)
	_, out, failure := replayKeep(s.def, &api.WorkflowTask{TaskNumber: 1, Run: s.doc.Run}, true)
	if failure != nil {
		t.Fatal(failure)
	}
	before := runtime.NumGoroutine()
	c.put(&cachedRun{runID: "r", taskNumber: 1, out: out})
	time.Sleep(50 * time.Millisecond)
	if c.len() != 0 || runtime.NumGoroutine() >= before {
		t.Fatalf("cached after stop: len %d, goroutines %d -> %d", c.len(), before, runtime.NumGoroutine())
	}
}
