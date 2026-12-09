package sutra

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/debrajrout/sutra/sdk/api"
)

// A fake server: 3 pages of runs (newest first) over two types; export returns a small history.
func TestDownloadHistoriesKeepsNewestPerType(t *testing.T) {
	var exports atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/history/export"):
			exports.Add(1)
			wid, _ := url.PathUnescape(strings.Split(r.URL.EscapedPath(), "/")[6])
			typ := "A"
			if strings.HasPrefix(wid, "b") {
				typ = "B"
			}
			if wid == "a/gone" {
				w.WriteHeader(404)
				json.NewEncoder(w).Encode(api.APIError{Code: "NOT_FOUND"}) //nolint:errcheck
				return
			}
			json.NewEncoder(w).Encode(api.HistoryDocument{Format: api.HistoryFormat, Version: 1, //nolint:errcheck
				Run: api.Run{WorkflowID: wid, RunID: r.URL.Query().Get("run_id"), WorkflowType: typ}})
		case strings.HasSuffix(r.URL.Path, "/workflows"):
			if r.URL.Query().Get("order") != api.OrderCreatedDesc || r.URL.Query().Get("type") != "A,B" {
				t.Errorf("unexpected search %s", r.URL.RawQuery)
			}
			page := r.URL.Query().Get("cursor")
			var resp api.SearchRunsResponse
			add := func(typ, wid string, n int) {
				resp.Runs = append(resp.Runs, api.Run{WorkflowType: typ, WorkflowID: wid, RunID: fmt.Sprintf("r%d", n)})
			}
			switch page {
			case "":
				add("A", "a/1", 1)
				add("A", "a/gone", 2) // archived and deleted between search and export
				add("B", "b1", 3)
				resp.Next = "p2"
			case "p2":
				add("A", "a/2", 4)
				add("A", "a/3", 5) // over PerType for A
				add("B", "b2", 6)
			}
			json.NewEncoder(w).Encode(resp) //nolint:errcheck
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c, _ := NewClient(ClientOptions{URL: srv.URL})
	dir := t.TempDir()
	o := DownloadOptions{Dir: dir, PerType: 2, Search: ListOptions{SearchOptions: SearchOptions{Types: []string{"A", "B"}}}}
	res, err := DownloadHistories(context.Background(), c, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.PerType["A"] != 2 || res.PerType["B"] != 2 || len(res.Written) != 4 || res.Scanned != 6 {
		t.Fatalf("unexpected result %+v", res)
	}
	want := filepath.Join(dir, "A", "a_1_r1.json")
	b, err := os.ReadFile(want)
	if err != nil || !strings.Contains(string(b), `"workflow_id": "a/1"`) {
		t.Fatalf("want %s with the history, got %v %s", want, err, b)
	}
	// A second run keeps what exists and exports nothing new.
	before := exports.Load()
	res, err = DownloadHistories(context.Background(), c, o)
	if err != nil || res.Kept != 4 || len(res.Written) != 0 || exports.Load() != before+1 { // only a/gone is tried again
		t.Fatalf("second run: %+v %v (exports %d -> %d)", res, err, before, exports.Load())
	}
}

func TestSafeFileName(t *testing.T) {
	for in, want := range map[string]string{"order/42": "order_42", "..x": "x", "": "_", "ok-1_2.3": "ok-1_2.3", "ü": "_"} {
		if got := safeFileName(in); got != want {
			t.Errorf("%q: want %q, got %q", in, want, got)
		}
	}
}
