package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const scoped = `{"role":"reader","namespace":"team"}`

func testClient(t *testing.T, handler http.HandlerFunc) *client {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("unexpected request")
		}
		if r.URL.Path == "/api/v1/whoami" {
			fmt.Fprint(w, scoped)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/team/") {
			t.Error("escaped namespace")
		}
		handler(w, r)
	}))
	t.Cleanup(ts.Close)
	c, err := connect(t.Context(), ts.URL, "team", "test-key")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestConfiguration(t *testing.T) {
	if c, err := connect(t.Context(), "", "", ""); err != nil || c != nil {
		t.Fatal("offline mode")
	}
	for _, base := range []string{"", "http://example.org", "http://127.0.0.1:abc", "https://user:pass@example.org", "https://example.org/extra", "https://example.org?x=a", "file:///tmp/key"} {
		if _, err := connect(t.Context(), base, "team", "k"); err == nil {
			t.Errorf("accepted %s", base)
		}
	}
	for _, who := range []string{`{"role":"admin","namespace":"team"}`, `{"role":"reader","namespace":"*"}`, `{"role":"viewer","namespace":"other"}`, `{"role":"reader","namespace":"team","auth_off":true}`, `{"role":"worker","namespace":"team"}`, `{"role":"custom:viewer","namespace":"team"}`} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, who) }))
		if _, err := connect(t.Context(), ts.URL, "team", "k"); err == nil {
			t.Errorf("accepted %s", who)
		}
		ts.Close()
	}
}

func TestRoleChangeStopsReads(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/whoami" {
			t.Error("data request after role change")
		}
		if calls.Add(1) == 1 {
			fmt.Fprint(w, scoped)
		} else {
			fmt.Fprint(w, `{"role":"viewer","namespace":"team"}`)
		}
	}))
	defer ts.Close()
	c, err := connect(t.Context(), ts.URL, "team", "k")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.stats(t.Context(), page{}); err == nil {
		t.Fatal("role change ignored")
	}
}

func TestSummaryAllowlist(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/team/workflows/order 1/summary" || r.URL.Query().Get("run_id") != "r" {
			t.Error("wrong target")
		}
		fmt.Fprint(w, `{"run":{"workflow_id":"order 1","run_id":"r","status":"RUNNING","blocked":true,
 "input":"PRIVATE","result":"PRIVATE","state":"PRIVATE","tags":{"x":"PRIVATE"},"error":{"message":"PRIVATE"},"task_error":{"message":"PRIVATE"}},
 "event_count":12,"blockers":[{"kind":"activity","detail":"PRIVATE"}],
 "pending_activities":[{"seq":2,"attempt":3,"heartbeat_details":"PRIVATE","worker":"PRIVATE","last_failure":{"message":"PRIVATE"}}]}`)
	})
	out, err := c.inspect(t.Context(), workflowQuery{"order 1", "r"})
	b, _ := json.Marshal(out)
	if err != nil || strings.Contains(string(b), "PRIVATE") || !strings.Contains(out.Guidance, "Replay diverged") || out.Events != 12 || out.Pending[0].Attempt != 3 {
		t.Fatalf("bad projection %v", err)
	}
}

func TestInspectTruncation(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		blockers, pending         int
		wantBlockers, wantPending int
		truncated                 bool
	}{
		{"both at the limit", 50, 50, 50, 50, false},
		{"both over the limit", 51, 51, 50, 50, true},
		{"only blockers over", 51, 2, 50, 2, true},
		{"only pending over", 2, 51, 2, 50, true},
		{"both short", 1, 1, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blockers := make([]string, tc.blockers)
			for i := range blockers {
				blockers[i] = fmt.Sprintf(`{"kind":"activity","seq":%d,"name":"PRIVATE","detail":"PRIVATE"}`, i+1)
			}
			pending := make([]string, tc.pending)
			for i := range pending {
				pending[i] = fmt.Sprintf(`{"seq":%d,"name":"Charge","heartbeat_details":"PRIVATE","worker":"PRIVATE","last_failure":{"message":"PRIVATE"}}`, i+1)
			}
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"run":{"workflow_id":"order-1","run_id":"r","status":"RUNNING"},"blockers":[%s],"pending_activities":[%s]}`,
					strings.Join(blockers, ","), strings.Join(pending, ","))
			})
			out, err := c.inspect(t.Context(), workflowQuery{WorkflowID: "order-1"})
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Blockers) != tc.wantBlockers || len(out.Pending) != tc.wantPending || out.Truncated != tc.truncated {
				t.Fatalf("got %d blockers, %d pending, truncated %v", len(out.Blockers), len(out.Pending), out.Truncated)
			}
			for i, b := range out.Blockers {
				if b.Seq != i+1 {
					t.Fatalf("blocker %d has seq %d", i, b.Seq)
				}
			}
			for i, a := range out.Pending {
				if a.Seq != i+1 {
					t.Fatalf("pending activity %d has seq %d", i, a.Seq)
				}
			}
			b, err := json.Marshal(out)
			if err != nil {
				t.Fatal(err)
			}
			if s := string(b); strings.Contains(s, "PRIVATE") || !strings.Contains(s, fmt.Sprintf(`"truncated":%v`, tc.truncated)) {
				t.Fatalf("unsafe or incomplete JSON: %s", s)
			}
		})
	}
}

func TestInvalidInput(t *testing.T) {
	c := testClient(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected data request") })
	for _, s := range []string{"", ".", "..", "x/y", "x\\y", "a?b", "%2f", "%252e%252e", "x#y", "a\nb", strings.Repeat("x", 257)} {
		if _, err := c.inspect(t.Context(), workflowQuery{WorkflowID: s}); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	if _, err := c.pending(t.Context(), pendingQuery{State: "BAD"}); err == nil {
		t.Error("accepted bad state")
	}
	if _, err := c.list(t.Context(), listQuery{Limit: 51}); err == nil {
		t.Error("unbounded page")
	}
	if _, err := readGuide(t.Context(), topic{"../client.go"}); err == nil {
		t.Error("read unknown guide")
	}
}

func TestHTTPFailures(t *testing.T) {
	for _, status := range []int{302, 400, 401, 403, 404, 429, 500, 200} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/namespaces/team/stats" {
				t.Error("followed redirect")
				return
			}
			w.Header().Set("Location", "/private")
			w.WriteHeader(status)
			fmt.Fprint(w, "PRIVATE")
		})
		if _, err := c.stats(t.Context(), page{}); err == nil || strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("unsafe error for %d", status)
		}
	}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"unused":"`+strings.Repeat("x", 2<<20)+`"}`)
	})
	if _, err := c.stats(t.Context(), page{}); err == nil {
		t.Error("oversized body accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.stats(ctx, page{}); err == nil {
		t.Error("ignored cancellation")
	}
}

func TestBoundedConcurrency(t *testing.T) {
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		fmt.Fprint(w, `{"queues":[]}`)
	})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := c.stats(t.Context(), page{}); err != nil {
				t.Error(err)
			}
		})
	}
	for range 4 {
		<-entered
	}
	if _, err := c.stats(t.Context(), page{}); err == nil {
		t.Error("admitted fifth read")
	}
	close(release)
	wg.Wait()
}

func TestWindow(t *testing.T) {
	rows := make([]int, 51)
	for offset, want := range map[int]int{0: 50, 50: 1, 51: 0, 99: 0} {
		got, next, err := window(rows, offset)
		if err != nil || len(got) != want || (offset == 0) != (next == 50) {
			t.Fatal(offset, next, err)
		}
	}
	if _, _, err := window(rows, -1); err == nil {
		t.Fatal("accepted negative offset")
	}
}
