package api

import (
	"encoding/json"
	"time"
)

// ---- search ----

// Search orders for GET /workflows (the "order" parameter).
const (
	OrderCreatedDesc = "created_desc" // newest first (default)
	OrderCreatedAsc  = "created_asc"  // oldest first
	OrderClosedDesc  = "closed_desc"  // most recently closed first; lists closed runs only
)

// StatusBlocked is a search-only status: open runs whose code no longer matches their journal.
const StatusBlocked = "BLOCKED"

// SearchCountCap is the most runs a search or bulk preview counts exactly.
// A larger result is reported as CountCap with CountCapped = true ("100000+").
const SearchCountCap = 100_000

// RunFilter selects runs. Empty fields match everything. Used by search
// (as query parameters) and by bulk operations (as JSON).
type RunFilter struct {
	Statuses       []string          `json:"status,omitempty"` // any of these; may include BLOCKED
	Types          []string          `json:"type,omitempty"`   // any of these workflow types
	Queue          string            `json:"queue,omitempty"`
	IDPrefix       string            `json:"id_prefix,omitempty"` // workflow IDs starting with this
	RunID          string            `json:"run_id,omitempty"`
	Tags           map[string]string `json:"tags,omitempty"`           // runs whose tags have all of these values
	CreatedAfter   *time.Time        `json:"created_after,omitempty"`  // created_at >= this
	CreatedBefore  *time.Time        `json:"created_before,omitempty"` // created_at < this
	ClosedAfter    *time.Time        `json:"closed_after,omitempty"`   // closed_at >= this
	ClosedBefore   *time.Time        `json:"closed_before,omitempty"`  // closed_at < this
	ScheduleID     string            `json:"schedule_id,omitempty"`
	ParentRunID    string            `json:"parent_run_id,omitempty"`
	ConcurrencyKey string            `json:"concurrency_key,omitempty"`
	HasTaskError   *bool             `json:"has_task_error,omitempty"`
}

// SearchRunsResponse is the reply of GET /workflows.
type SearchRunsResponse struct {
	Runs []Run `json:"runs"`
	// Next is the cursor for the next page ("" = this was the last page).
	Next string `json:"next,omitempty"`
	// Count is set when the request had count=true: how many runs match in total,
	// at most SearchCountCap. CountCapped means "at least that many".
	Count       *int `json:"count,omitempty"`
	CountCapped bool `json:"count_capped,omitempty"`
}

// ---- bulk operations ----

// Bulk actions.
const (
	BulkActionCancel    = "cancel"
	BulkActionTerminate = "terminate"
	BulkActionSignal    = "signal"
)

// Bulk operation states.
const (
	BulkPending   = "PENDING"
	BulkRunning   = "RUNNING"
	BulkCompleted = "COMPLETED"
	BulkCanceled  = "CANCELED"
	BulkFailed    = "FAILED"
)

// Bulk item states.
const (
	BulkItemPending   = "PENDING"
	BulkItemSucceeded = "SUCCEEDED"
	BulkItemSkipped   = "SKIPPED"
	BulkItemFailed    = "FAILED"
)

// Bulk limits.
const (
	BulkMaxRunIDs      = 1000    // run_ids per request
	BulkDefaultMaxRuns = 10_000  // max_runs when not set
	BulkHardMaxRuns    = 100_000 // max_runs can't be higher
	BulkDefaultRate    = 50      // items per second (Temporal's batcher default is also 50)
	BulkMaxRate        = 1000
	BulkMinRate        = 0.1
)

// BulkSignal is the signal a bulk "signal" operation sends.
type BulkSignal struct {
	Name    string          `json:"name"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// BulkPreviewRequest asks which runs an operation would act on. Nothing is written.
type BulkPreviewRequest struct {
	Action string     `json:"action"`
	Filter *RunFilter `json:"filter,omitempty"`
	RunIDs []string   `json:"run_ids,omitempty"`
}

// BulkPreviewResponse: how many runs would be acted on and the first 20 of them.
// With a filter only open runs count. With run_ids every listed run counts
// (closed or unknown ones will be SKIPPED).
type BulkPreviewResponse struct {
	Count       int   `json:"count"`
	CountCapped bool  `json:"count_capped,omitempty"`
	Runs        []Run `json:"runs"`
}

// CreateBulkOperationRequest starts a bulk operation.
type CreateBulkOperationRequest struct {
	Action string      `json:"action"`
	Filter *RunFilter  `json:"filter,omitempty"`
	RunIDs []string    `json:"run_ids,omitempty"`
	Reason string      `json:"reason"`
	Signal *BulkSignal `json:"signal,omitempty"`
	// RequestID makes the call safe to retry: the same ID returns the same operation.
	RequestID string `json:"request_id"`
	// ExpectedCount is the number the operator confirmed (from preview). Required with a
	// filter. If the live count differs, the call fails with 409 and nothing is created.
	ExpectedCount *int `json:"expected_count,omitempty"`
	// MaxRuns refuses the operation if more runs match. Default 10,000, at most 100,000.
	MaxRuns int `json:"max_runs,omitempty"`
	// Rate is the most runs acted on per second, across all replicas. Default 50, 0.1 to 1000.
	Rate float64 `json:"rate,omitempty"`
}

// BulkOperation is one bulk operation and its progress.
type BulkOperation struct {
	ID         string     `json:"id"`
	Namespace  string     `json:"namespace"`
	Action     string     `json:"action"`
	Filter     *RunFilter `json:"filter,omitempty"`
	RunIDs     []string   `json:"run_ids,omitempty"`
	Reason     string     `json:"reason"`
	SignalName string     `json:"signal_name,omitempty"`
	Status     string     `json:"status"`
	Total      int        `json:"total"`
	Succeeded  int        `json:"succeeded"`
	Skipped    int        `json:"skipped"`
	Failed     int        `json:"failed"`
	Pending    int        `json:"pending"`
	Rate       float64    `json:"rate"`
	MaxRuns    int        `json:"max_runs"`
	CreatedBy  string     `json:"created_by"`
	CanceledBy string     `json:"canceled_by,omitempty"`
	RequestID  string     `json:"request_id"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// CreateBulkOperationResponse: Created is false when an earlier call with the same
// request_id already created this operation.
type CreateBulkOperationResponse struct {
	Operation BulkOperation `json:"operation"`
	Created   bool          `json:"created"`
}

// BulkOperationsResponse is one page of bulk operations, newest first.
type BulkOperationsResponse struct {
	Operations []BulkOperation `json:"operations"`
	Next       string          `json:"next,omitempty"`
}

// BulkItem is one run of a bulk operation and what happened to it.
type BulkItem struct {
	Seq        int        `json:"seq"`
	RunID      string     `json:"run_id"`
	WorkflowID string     `json:"workflow_id"`
	Status     string     `json:"status"`
	Error      string     `json:"error,omitempty"`
	DoneAt     *time.Time `json:"done_at,omitempty"`
}

// BulkItemsResponse is one page of a bulk operation's items, in snapshot order.
type BulkItemsResponse struct {
	Items []BulkItem `json:"items"`
	Next  string     `json:"next,omitempty"`
}
