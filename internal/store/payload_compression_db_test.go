package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/payload/codec"
)

// Compressed payloads ("\x00sutra-zst:" + zstd) in every payload column: the GCS
// reference registry ignores them, namespace deletion does not mistake them for GCS
// data, and the pending-activities heartbeat preview shows the decoded JSON.
func TestCompressedPayloadColumnsDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	ns := "zst-" + uuid.NewString()[:8]
	exec(t, db, `INSERT INTO namespaces(name) VALUES ($1)`, ns)

	mk := func(n int) []byte {
		rows := make([]map[string]any, n)
		for i := range rows {
			rows[i] = map[string]any{"i": i, "sku": fmt.Sprintf("SKU-%04d", i), "state": "processing"}
		}
		b, _ := json.Marshal(rows)
		return b
	}
	input, output, state, signal := mk(40), mk(60), mk(30), mk(25)
	heartbeat := mk(35) // ~1.5 KB raw, a few hundred bytes compressed
	c := func(b []byte) []byte {
		out := codec.Compress(b)
		if !codec.IsCompressed(out) {
			t.Fatalf("setup: %d-byte payload did not compress", len(b))
		}
		return out
	}

	runID := uuid.New()
	exec(t, db, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, input, state)
		VALUES ($1, $2, 'wf', 'T', 'q', 'RUNNING', $3, $4)`, runID, ns, c(input), c(state))
	exec(t, db, `INSERT INTO steps (run_id, seq, kind, name, status, input, heartbeat, attempt)
		VALUES ($1, 1, 'activity', 'charge', 'STARTED', $2, $3, 1)`, runID, c(input), c(heartbeat))
	exec(t, db, `INSERT INTO steps (run_id, seq, kind, name, status, output, attempt)
		VALUES ($1, 2, 'local', 'calc', 'COMPLETED', $2, 1)`, runID, c(output))
	exec(t, db, `INSERT INTO signals (run_id, name, payload) VALUES ($1, 'go', $2)`, runID, c(signal))
	exec(t, db, `INSERT INTO tasks (ns, queue, kind, run_id, seq) VALUES ($1, 'q', 'activity', $2, 1)`, ns, runID)
	exec(t, db, `UPDATE runs SET result = $2 WHERE run_id = $1`, runID, c(output))

	var refs int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM payload_refs WHERE key LIKE $1 || '%'`, runID.String()).Scan(&refs); err != nil {
		t.Fatal(err)
	}
	if refs != 0 {
		t.Fatalf("%d payload_refs rows for compressed inline values, want 0", refs)
	}

	external, err := db.NamespaceHasExternalData(ctx, ns)
	if err != nil || external {
		t.Fatalf("NamespaceHasExternalData = %v, %v; compressed values are inline, not GCS data", external, err)
	}

	pending, err := db.PendingActivitiesOf(ctx, runID)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending: %v %d", err, len(pending))
	}
	if !bytes.Equal(pending[0].HeartbeatDetails, heartbeat) || pending[0].HeartbeatBytes != len(heartbeat) {
		t.Fatalf("heartbeat preview: %d bytes (reported %d), want the decoded %d bytes",
			len(pending[0].HeartbeatDetails), pending[0].HeartbeatBytes, len(heartbeat))
	}

	// A heartbeat that is a GCS reference is still left out of the preview (as before).
	exec(t, db, `UPDATE steps SET heartbeat = $2 WHERE run_id = $1 AND seq = 1`, runID, []byte("\x00sutra-ref:payloads/"+ns+"/2026-12-15/x"))
	pending, err = db.PendingActivitiesOf(ctx, runID)
	if err != nil || len(pending) != 1 || pending[0].HeartbeatDetails != nil {
		t.Fatalf("ref heartbeat: %v, details %q", err, pending[0].HeartbeatDetails)
	}
	exec(t, db, `DELETE FROM runs WHERE run_id = $1`, runID)
}
