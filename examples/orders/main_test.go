package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

func TestInvalidOrder(t *testing.T) {
	for path, want := range map[string]int{"/orders/bad!": 400, "/orders/" + strings.Repeat("x", 65): 400, "/other": 404} {
		w := httptest.NewRecorder()
		routes(nil).ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", path, w.Code, want)
		}
	}
}

// Use an isolated demo namespace. This test starts real runs and polls orders-demo.
func TestOrderService(t *testing.T) {
	url := os.Getenv("SUTRA_ORDERS_TEST_URL")
	if url == "" {
		t.Skip("set SUTRA_ORDERS_TEST_URL for a disposable Sutra server")
	}
	c, err := sutra.NewClient(sutra.ClientOptions{URL: url, APIKey: os.Getenv("SUTRA_API_KEY"), Namespace: os.Getenv("SUTRA_NAMESPACE")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	handler := routes(c)
	call := func(method, path string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, method, path, nil))
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	id := fmt.Sprint(time.Now().UnixNano())
	path := "/orders/" + id
	call("GET", path, 404)
	var first, second sutra.WorkflowRun
	for _, out := range []*sutra.WorkflowRun{&first, &second} {
		if err := json.Unmarshal([]byte(call("POST", path, 202)), out); err != nil {
			t.Fatal(err)
		}
	}
	if !first.Started || second.Started || first.RunID == "" || first.RunID != second.RunID {
		t.Fatal("start was not deduplicated")
	}
	wait := func(path, key, want string) {
		t.Helper()
		for {
			var body map[string]any
			raw := call("GET", path, 200)
			if err := json.Unmarshal([]byte(raw), &body); err != nil {
				t.Fatal(err)
			}
			if body[key] == want {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("wanted %s=%s, got %s", key, want, raw)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	w := worker(c)
	w.Start()
	t.Cleanup(w.Stop)
	wait(path, "state", "awaiting approval")
	w.Stop()
	call("POST", path+"/approve", 202)
	w = worker(c)
	w.Start()
	defer w.Stop()
	wait(path, "status", "COMPLETED")
	wait(path, "result", "TRK-"+id)
	doc, err := c.ExportHistory(ctx, first.ID, first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	replay := sutra.NewReplayer()
	sutra.RegisterWorkflow(replay, workflow, FulfillOrder)
	if err := replay.ReplayHistory(doc); err != nil {
		t.Fatal(err)
	}
	path += "-cancel"
	call("POST", path, 202)
	wait(path, "state", "awaiting approval")
	call("POST", path+"/cancel", 202)
	wait(path, "status", "CANCELED")
}
