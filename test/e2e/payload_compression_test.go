//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// compressionOn mirrors SUTRA_PAYLOAD_COMPRESSION in docker-compose.e2e.yml
// (E2E_PAYLOAD_COMPRESSION, default zstd).
func compressionOn() bool { return getenv("E2E_PAYLOAD_COMPRESSION", "zstd") == "zstd" }

const zstdPrefix = "\x00sutra-zst:"

// orderText is JSON-like text that compresses well, like real workflow data.
func orderText(n int) string {
	var b strings.Builder
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, `{"order_id":"ord-%06d","sku":"SKU-%05d","qty":%d,"status":"PAID"},`, i, i*7919%20000, i%5+1)
	}
	return b.String()[:n]
}

// PZ1: with compression on, payloads are stored compressed inline (under the 1 KB
// e2e inline limit) and as compressed GCS objects (over it), and every read path
// returns the original bytes: workflow and activity tasks, signals, the result,
// describe, history and history export. With E2E_PAYLOAD_COMPRESSION=off the same
// test checks that everything is stored raw, as before.
func TestPZ1_CompressedPayloadsEndToEnd(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	for _, tc := range []struct {
		name     string
		in, sig  string
		inlineIn bool
	}{
		{"inline", orderText(500), orderText(400), true}, // JSON-escaped: ~600 bytes, under the 1 KB e2e inline limit,
		{"gcs", orderText(200_000), orderText(150_000), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uniq(t)
			run := start(t, q, id, "BigWF", tc.in)
			time.Sleep(300 * time.Millisecond)
			if err := client.SignalWorkflow(bg, id, "big", tc.sig); err != nil {
				t.Fatal(err)
			}
			var out string
			if err := result(t, run, &out, 30*time.Second); err != nil {
				t.Fatal(err)
			}
			if out != tc.in+tc.sig {
				t.Fatalf("result corrupted: got %d bytes, want %d", len(out), len(tc.in)+len(tc.sig))
			}

			// Stored forms.
			var input, result, stepIn, stepOut, sigPayload []byte
			if err := db.QueryRow(bg, `SELECT r.input, r.result, s.input, s.output, g.payload FROM runs r
				JOIN steps s ON s.run_id = r.run_id AND s.kind = 'activity'
				JOIN signals g ON g.run_id = r.run_id
				WHERE r.workflow_id = $1`, id).Scan(&input, &result, &stepIn, &stepOut, &sigPayload); err != nil {
				t.Fatal(err)
			}
			for name, v := range map[string][]byte{"runs.input": input, "steps.input": stepIn, "steps.output": stepOut, "signals.payload": sigPayload} {
				isZ, isRef := bytes.HasPrefix(v, []byte(zstdPrefix)), bytes.HasPrefix(v, []byte("\x00sutra-ref:"))
				switch {
				case tc.inlineIn && compressionOn() && !isZ:
					t.Errorf("%s: want the compressed form, got %q...", name, head(v))
				case tc.inlineIn && !compressionOn() && v[0] == 0:
					t.Errorf("%s: compression is off but the value is not raw JSON", name)
				case !tc.inlineIn && !isRef:
					t.Errorf("%s: want a GCS reference, got %q...", name, head(v))
				case !tc.inlineIn && isRef:
					body := gcsObject(t, strings.TrimPrefix(string(v), "\x00sutra-ref:"))
					if compressionOn() != bytes.HasPrefix(body, []byte(zstdPrefix)) {
						t.Errorf("%s: object body compressed = %v, want %v", name, !compressionOn(), compressionOn())
					}
				}
			}
			if compressionOn() && tc.inlineIn {
				want, _ := json.Marshal(tc.in)
				t.Logf("inline input: %d bytes stored for a %d-byte payload", len(input), len(want))
			}

			// Read paths return the original bytes.
			want, _ := json.Marshal(tc.in)
			d, err := client.Describe(bg, id, "")
			if err != nil || !bytes.Equal(d.Input, want) {
				t.Fatalf("describe input: %v (%d bytes, want %d)", err, len(d.Input), len(want))
			}
			h, err := client.History(bg, id, "")
			if err != nil {
				t.Fatal(err)
			}
			var stepSeen bool
			for _, s := range h.Steps {
				if s.Kind == "activity" {
					stepSeen = true
					if !bytes.Equal(s.Input, want) || !bytes.Equal(s.Output, want) {
						t.Fatalf("history step: input %d bytes, output %d bytes, want %d", len(s.Input), len(s.Output), len(want))
					}
				}
			}
			if !stepSeen {
				t.Fatal("history has no activity step")
			}
			doc, err := client.ExportHistory(bg, id, "")
			if err != nil || !bytes.Equal(doc.Run.Input, want) {
				t.Fatalf("export: %v", err)
			}
			// History events report payload sizes, not stored sizes.
			evs := events(t, id, run.RunID)
			signalJSON, _ := json.Marshal(tc.sig)
			resultJSON, _ := json.Marshal(tc.in + tc.sig)
			for _, check := range []struct {
				event, field string
				size         int
			}{
				{"WorkflowStarted", "input_bytes", len(want)},
				{"ActivityScheduled", "input_bytes", len(want)},
				{"ActivityCompleted", "output_bytes", len(want)},
				{"SignalReceived", "payload_bytes", len(signalJSON)},
				{"WorkflowCompleted", "result_bytes", len(resultJSON)},
			} {
				got := firstOf(t, evs, check.event).Details[check.field]
				if got != float64(check.size) {
					t.Errorf("%s %s = %v, want %d", check.event, check.field, got, check.size)
				}
			}
		})
	}
}

func head(b []byte) []byte {
	if len(b) > 16 {
		return b[:16]
	}
	return b
}

// gcsObject reads a payload object from the fake GCS server used by the e2e stack.
func gcsObject(t *testing.T, name string) []byte {
	t.Helper()
	host := os.Getenv("STORAGE_EMULATOR_HOST")
	if host == "" {
		host = "localhost:4443"
	}
	u := fmt.Sprintf("http://%s/storage/v1/b/sutra-e2e/o/%s?alt=media", host, url.PathEscape(name))
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: %d %s", u, resp.StatusCode, head(b))
	}
	return b
}
