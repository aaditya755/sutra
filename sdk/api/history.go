package api

import "time"

// History export (GET /workflows/{wid}/history/export).
//
// A HistoryDocument holds everything a worker needs to replay one run: the run
// (type, input, versions, task count), its journal steps with their results, and its
// signals in the order workflow tasks saw them. It is a stable, versioned JSON format:
// fields are only ever added, and a breaking change gets a new HistoryFormatVersion.
// The SDK's Replayer (sutra.NewReplayer) reads it; services keep a folder of them as
// CI fixtures (docs/guides/replay-testing.md).
const (
	HistoryFormat        = "sutra.history"
	HistoryFormatVersion = 1
)

// History sources: where the export read the run from.
const (
	HistorySourceLive    = "live"    // Postgres (open runs and closed runs not yet archived)
	HistorySourceArchive = "archive" // the run's archive file in GCS (past retention)
)

type HistoryDocument struct {
	Format     string    `json:"format"`  // always HistoryFormat
	Version    int       `json:"version"` // HistoryFormatVersion
	ExportedAt time.Time `json:"exported_at"`
	Namespace  string    `json:"namespace"`
	Source     string    `json:"source"`
	// Run: workflow type, input (resolved), versions, task_count, status.
	Run Run `json:"run"`
	// Steps: the journal in seq order, with outputs and errors resolved. Step inputs are
	// included (resolved) when Inputs is true, for the replay checker's input check;
	// heartbeat details and retry options are left out (replay never reads them).
	Steps []Step `json:"steps"`
	// Inputs is true when Steps carry their inputs (exports since 2026-12; ?inputs=false
	// leaves them out). Older documents have no inputs: the input check skips them.
	Inputs bool `json:"inputs,omitempty"`
	// Signals: every signal of the run in id order, with payloads resolved; seen_task
	// and consumed_seq give the order the workflow saw and received them.
	Signals []Signal `json:"signals"`
}
