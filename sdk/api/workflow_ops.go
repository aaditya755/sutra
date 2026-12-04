package api

import (
	"encoding/json"
	"time"
)

// ---- signal-with-start ----

// SignalWithStartRequest delivers a signal to the open run of a workflow ID, or, if
// none is open, starts a run and delivers the signal to it, in one transaction.
// The workflow ID comes from the URL.
type SignalWithStartRequest struct {
	WorkflowType     string          `json:"workflow_type"`
	Queue            string          `json:"queue"`
	Input            json.RawMessage `json:"input,omitempty"` // used only if a run is started
	SignalName       string          `json:"signal_name"`
	SignalPayload    json.RawMessage `json:"signal_payload,omitempty"`
	RequestID        string          `json:"request_id,omitempty"` // same request_id = same result (safe retries)
	ReusePolicy      string          `json:"reuse_policy,omitempty"`
	Tags             map[string]any  `json:"tags,omitempty"`
	ConcurrencyKey   string          `json:"concurrency_key,omitempty"`
	Priority         int             `json:"priority,omitempty"`
	ExecutionTimeout Duration        `json:"execution_timeout,omitempty"`
	RunTimeout       Duration        `json:"run_timeout,omitempty"`
}

type SignalWithStartResponse struct {
	RunID   string `json:"run_id"`
	Started bool   `json:"started"` // true when this call started the run
}

// ---- schedule backfill ----

// Backfill statuses.
const (
	BackfillRunning   = "RUNNING"
	BackfillCompleted = "COMPLETED"
	BackfillCanceled  = "CANCELED"
)

// BackfillRequest starts the schedule's workflow for its fire times in [start_at, end_at].
type BackfillRequest struct {
	StartAt time.Time `json:"start_at"`
	EndAt   time.Time `json:"end_at"` // must not be in the future
	// MaxConcurrent: at most this many backfill runs open at once (1..100, default 1 = one after another).
	MaxConcurrent int `json:"max_concurrent,omitempty"`
	// SkipExisting (default true): fire times that already have a run (open, closed or archived) are skipped.
	SkipExisting *bool  `json:"skip_existing,omitempty"`
	RequestID    string `json:"request_id,omitempty"`
	// ExpectedCount, when set, must equal the number of runs the preview said would start.
	ExpectedCount *int   `json:"expected_count,omitempty"`
	Note          string `json:"note,omitempty"`
}

// BackfillFire is one fire time in a backfill preview.
type BackfillFire struct {
	ScheduledFor   time.Time `json:"scheduled_for"`
	WorkflowID     string    `json:"workflow_id"`
	Action         string    `json:"action"` // START | SKIP
	ExistingRunID  string    `json:"existing_run_id,omitempty"`
	ExistingStatus string    `json:"existing_status,omitempty"` // e.g. COMPLETED, RUNNING, ARCHIVED
}

type BackfillPreview struct {
	Fires     []BackfillFire `json:"fires"`
	Total     int            `json:"total"`
	WillStart int            `json:"will_start"`
	WillSkip  int            `json:"will_skip"`
	// OverlappingBackfill is set when a RUNNING backfill of this schedule covers part of
	// the range. A new backfill is refused until it finishes or is canceled.
	OverlappingBackfill string `json:"overlapping_backfill,omitempty"`
}

type Backfill struct {
	ID            string     `json:"id"`
	ScheduleID    string     `json:"schedule_id"`
	StartAt       time.Time  `json:"start_at"`
	EndAt         time.Time  `json:"end_at"`
	MaxConcurrent int        `json:"max_concurrent"`
	SkipExisting  bool       `json:"skip_existing"`
	Status        string     `json:"status"`
	CursorAt      *time.Time `json:"cursor_at,omitempty"` // fire times up to here are handled
	Total         int        `json:"total"`
	Started       int        `json:"started"`
	Skipped       int        `json:"skipped"`
	Open          int        `json:"open"` // backfill runs still open
	Note          string     `json:"note,omitempty"`
	CreatedBy     string     `json:"created_by,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

type ListBackfillsResponse struct {
	Backfills []Backfill `json:"backfills"`
}

// MaxBackfillFires is the most fire times one backfill may cover.
const MaxBackfillFires = 1000
