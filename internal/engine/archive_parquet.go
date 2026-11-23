package engine

import (
	"encoding/json"
	"io"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress/snappy"
)

// Each row represents one API record. Common filters are typed columns so a
// query can skip the full JSON payload when it only needs counts or timings.
type archiveRow struct {
	Namespace    string `parquet:"namespace,dict"`
	RunID        string `parquet:"run_id,dict"`
	WorkflowID   string `parquet:"workflow_id,dict"`
	WorkflowType string `parquet:"workflow_type,dict"`
	RunStatus    string `parquet:"run_status,dict"`
	CreatedAt    int64  `parquet:"run_created_at,timestamp(microsecond)"`
	ClosedAt     int64  `parquet:"run_closed_at,timestamp(microsecond)"`
	RecordType   string `parquet:"record_type,dict"`
	Name         string `parquet:"name,dict"`
	StepSeq      *int64 `parquet:"step_seq,optional"`
	SignalID     *int64 `parquet:"signal_id,optional"`
	RecordJSON   string `parquet:"record_json"`
}

func writeArchiveParquet(out io.Writer, ns string, doc *ArchivedDoc) error {
	w := parquet.NewGenericWriter[archiveRow](out, parquet.Compression(&snappy.Codec{}), parquet.MaxRowsPerRowGroup(128))
	run := &doc.Run
	row := archiveRow{Namespace: ns, RunID: run.RunID, WorkflowID: run.WorkflowID, WorkflowType: run.WorkflowType,
		RunStatus: run.Status, CreatedAt: run.CreatedAt.UnixMicro(), ClosedAt: run.ClosedAt.UnixMicro()}
	write := func(kind, name string, seq, signal *int64, record any) error {
		data, err := json.Marshal(record)
		if err != nil {
			return err
		}
		row.RecordType, row.Name, row.StepSeq, row.SignalID, row.RecordJSON = kind, name, seq, signal, string(data)
		_, err = w.Write([]archiveRow{row})
		return err
	}
	if err := write("run", run.WorkflowType, nil, nil, run); err != nil {
		return err
	}
	for i := range doc.Steps {
		st := &doc.Steps[i]
		seq := int64(st.Seq)
		if err := write("step", st.Name, &seq, nil, st); err != nil {
			return err
		}
	}
	for i := range doc.Signals {
		sig := &doc.Signals[i]
		if err := write("signal", sig.Name, nil, &sig.ID, sig); err != nil {
			return err
		}
	}
	return w.Close()
}
