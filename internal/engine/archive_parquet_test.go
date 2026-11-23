package engine

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/debrajrout/sutra/sdk/api"
)

func TestArchiveParquetRecords(t *testing.T) {
	closed := time.Date(2026, 11, 23, 1, 2, 3, 456789000, time.UTC)
	doc := ArchivedDoc{
		Run:     api.Run{RunID: "r", WorkflowID: "w", WorkflowType: "Order", Status: "COMPLETED", CreatedAt: closed.Add(-time.Hour), ClosedAt: &closed},
		Steps:   []api.Step{{Seq: 7, Name: "charge", Output: json.RawMessage(`{"value":42}`)}},
		Signals: []api.Signal{{ID: 91, Name: "accept", Payload: json.RawMessage(`"yes"`)}},
	}
	var buf bytes.Buffer
	if err := writeArchiveParquet(&buf, "billing", &doc); err != nil {
		t.Fatal(err)
	}
	rows, err := parquet.Read[archiveRow](bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d records", len(rows))
	}
	for i, kind := range []string{"run", "step", "signal"} {
		r := rows[i]
		if r.RecordType != kind || r.Namespace != "billing" || r.RunID != "r" || r.ClosedAt != closed.UnixMicro() {
			t.Fatalf("unexpected %s row: %+v", kind, r)
		}
	}
	if rows[0].StepSeq != nil || rows[0].SignalID != nil || rows[1].StepSeq == nil || *rows[1].StepSeq != 7 || rows[2].SignalID == nil || *rows[2].SignalID != 91 {
		t.Fatal("record identifiers did not round-trip")
	}
	for i, record := range []any{doc.Run, doc.Steps[0], doc.Signals[0]} {
		want, err := json.Marshal(record)
		if err != nil || rows[i].RecordJSON != string(want) {
			t.Fatalf("record %d failed to round-trip", i)
		}
	}
}
