// Package api holds the JSON types of Sutra's HTTP API (/api/v1).
// The server and the Go SDK share these structs, so they can never drift apart.
// See docs/reference/http-api.md.
package api

import (
	"encoding/json"
	"time"
)

// Run statuses.
const (
	StatusQueued         = "QUEUED" // waiting for a concurrency-group slot
	StatusRunning        = "RUNNING"
	StatusCompleted      = "COMPLETED"
	StatusFailed         = "FAILED"
	StatusCanceled       = "CANCELED"
	StatusTerminated     = "TERMINATED"
	StatusContinuedAsNew = "CONTINUED_AS_NEW"
	StatusTimedOut       = "TIMED_OUT" // passed its execution or run timeout
)

// Parent-close policies: what happens to a child when its parent closes.
const (
	ParentCloseTerminate     = "TERMINATE" // default
	ParentCloseRequestCancel = "REQUEST_CANCEL"
	ParentCloseAbandon       = "ABANDON"
)

// CancelSignal is the internal signal name used to deliver a cancel request to a workflow.
const CancelSignal = "sutra.cancel"

// Step kinds and statuses.
const (
	KindActivity = "activity"
	KindTimer    = "timer"
	KindLocal    = "local"
	KindSignal   = "signal"
	KindChild    = "child"

	StepScheduled = "SCHEDULED"
	StepStarted   = "STARTED"
	StepCompleted = "COMPLETED"
	StepFailed    = "FAILED"
	StepCanceled  = "CANCELED"
)

// StepClosed reports whether a step status is final.
func StepClosed(status string) bool {
	return status == StepCompleted || status == StepFailed || status == StepCanceled
}

// ID reuse policies: what to do when a closed run with the same workflow ID exists.
const (
	ReuseAllowDuplicate           = "ALLOW_DUPLICATE" // default
	ReuseAllowDuplicateFailedOnly = "ALLOW_DUPLICATE_FAILED_ONLY"
	ReuseRejectDuplicate          = "REJECT_DUPLICATE"
)

// Error is the error shape used everywhere: activity failures, workflow failures, API errors.
type Error struct {
	Type         string `json:"type"`
	Message      string `json:"message"`
	NonRetryable bool   `json:"non_retryable,omitempty"`
}

func (e *Error) Error() string {
	if e.Type == "" {
		return e.Message
	}
	return e.Type + ": " + e.Message
}

// APIError is the body of every non-2xx response.
type APIError struct {
	Code    string `json:"code"` // e.g. NOT_FOUND, ALREADY_STARTED, LEASE_LOST, BAD_REQUEST
	Message string `json:"message"`
	// RetryAfterMS is set on 429 responses: wait at least this long before retrying
	// (the Retry-After header carries the same, rounded up to whole seconds).
	RetryAfterMS int64 `json:"retry_after_ms,omitempty"`
}

// ---- client API ----

type StartWorkflowRequest struct {
	WorkflowID   string          `json:"workflow_id"`
	WorkflowType string          `json:"workflow_type"`
	Queue        string          `json:"queue"`
	Input        json.RawMessage `json:"input,omitempty"`
	RequestID    string          `json:"request_id,omitempty"` // same request_id = same run (safe retries)
	ReusePolicy  string          `json:"reuse_policy,omitempty"`
	Tags         map[string]any  `json:"tags,omitempty"`
	// ConcurrencyKey puts the run in a concurrency group; if the group is full the run waits as QUEUED.
	ConcurrencyKey string `json:"concurrency_key,omitempty"`
	Priority       int    `json:"priority,omitempty"` // higher starts first among QUEUED runs
	// ExecutionTimeout limits the whole workflow, across continue-as-new. 0 = none.
	ExecutionTimeout Duration `json:"execution_timeout,omitempty"`
	// RunTimeout limits one run; each continue-as-new run gets a fresh one. 0 = none.
	RunTimeout Duration `json:"run_timeout,omitempty"`
}

type StartWorkflowResponse struct {
	RunID   string `json:"run_id"`
	Started bool   `json:"started"` // false when an earlier call with the same request_id already started it
}

type SignalRequest struct {
	Name      string          `json:"name"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	RequestID string          `json:"request_id,omitempty"`
}

type TerminateRequest struct {
	Reason string `json:"reason"`
}

type CancelRequest struct {
	Reason string `json:"reason"`
}

type Run struct {
	RunID        string          `json:"run_id"`
	WorkflowID   string          `json:"workflow_id"`
	WorkflowType string          `json:"workflow_type"`
	Queue        string          `json:"queue"`
	Status       string          `json:"status"`
	Input        json.RawMessage `json:"input,omitempty"`
	Result       json.RawMessage `json:"result,omitempty"`
	Error        *Error          `json:"error,omitempty"`
	TaskError    *Error          `json:"task_error,omitempty"`
	// Blocked is true when the workflow code no longer matches this run's journal
	// (task_error type NonDeterminism). The run waits for fixed code; nothing is lost.
	Blocked        bool            `json:"blocked,omitempty"`
	Tags           map[string]any  `json:"tags,omitempty"`
	State          json.RawMessage `json:"state,omitempty"`
	ConcurrencyKey string          `json:"concurrency_key,omitempty"`
	Priority       int             `json:"priority,omitempty"`
	ParentRunID    string          `json:"parent_run_id,omitempty"`
	ContinuedFrom  string          `json:"continued_from,omitempty"`
	ScheduleID     string          `json:"schedule_id,omitempty"`
	// ScheduledFor is the schedule fire time this run stands for (schedule and backfill runs).
	ScheduledFor *time.Time `json:"scheduled_for,omitempty"`
	BackfillID   string     `json:"backfill_id,omitempty"`
	// Deadline: the run closes as TIMED_OUT at this time if still open.
	Deadline          *time.Time     `json:"deadline,omitempty"`
	ExecutionDeadline *time.Time     `json:"execution_deadline,omitempty"`
	RunTimeout        Duration       `json:"run_timeout,omitempty"`
	ReplayAttempts    map[int]int    `json:"replay_attempts,omitempty"` // successful workflow task attempts above one
	TaskCount         int            `json:"task_count"`
	Versions          map[string]int `json:"versions,omitempty"`
	CreatedAt         time.Time      `json:"created_at"`
	ClosedAt          *time.Time     `json:"closed_at,omitempty"`
}

type ListRunsResponse struct {
	Runs []Run `json:"runs"`
}

type Step struct {
	ActivityOptions *ActivityOptions `json:"activity_options,omitempty"`
	Seq             int              `json:"seq"`
	Kind            string           `json:"kind"`
	Name            string           `json:"name"`
	Status          string           `json:"status"`
	Input           json.RawMessage  `json:"input,omitempty"`
	Output          json.RawMessage  `json:"output,omitempty"`
	Error           *Error           `json:"error,omitempty"`
	Attempt         int              `json:"attempt"`
	Heartbeat       json.RawMessage  `json:"heartbeat,omitempty"`
	LastHeartbeatAt *time.Time       `json:"last_heartbeat_at,omitempty"`
	FireAt          *time.Time       `json:"fire_at,omitempty"`
	SignalID        int64            `json:"signal_id,omitempty"`
	CancelTask      int              `json:"cancel_task,omitempty"`    // workflow task that issued a cancellation, if recorded
	ScheduledTask   int              `json:"scheduled_task,omitempty"` // task that emitted the step, zero for legacy journals
	SeenTask        int              `json:"seen_task,omitempty"`      // workflow task that first saw the result (0 = not yet)
	CancelRequested bool             `json:"cancel_requested,omitempty"`
	ChildRunID      string           `json:"child_run_id,omitempty"`
	ScheduledAt     time.Time        `json:"scheduled_at"`
	StartedAt       *time.Time       `json:"started_at,omitempty"`
	ClosedAt        *time.Time       `json:"closed_at,omitempty"`
}

type HistoryResponse struct {
	PendingActivities map[int]PendingActivity `json:"pending_activities,omitempty"`
	Run               Run                     `json:"run"`
	Steps             []Step                  `json:"steps"`
}

// ---- worker API ----

type PollRequest struct {
	WorkerID                   string `json:"worker_id"`
	OmitConsumedSignalPayloads bool   `json:"omit_consumed_signal_payloads,omitempty"` // workflow polls only
	// StickyID names this worker process's workflow cache (docs/concepts/sticky-workers.md).
	// Workflow polls only; empty = the worker keeps no cache. The server routes a run's
	// next task to the worker that cached it and may then send only what is new.
	StickyID string `json:"sticky_id,omitempty"`
}

type Signal struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	SeenTask    int             `json:"seen_task,omitempty"`    // workflow task that first saw it (0 = not yet)
	ConsumedSeq int             `json:"consumed_seq,omitempty"` // journal seq that received it (0 = not yet)
}

// WorkflowTask is handed to a worker: "run this workflow's code until it waits again".
type WorkflowTask struct {
	TaskID     int64    `json:"task_id"`
	LeaseToken string   `json:"lease_token"`
	Attempt    int      `json:"attempt"`
	TaskNumber int      `json:"task_number"` // this task's number (run.task_count + 1)
	Run        Run      `json:"run"`
	Steps      []Step   `json:"steps"`   // the journal so far
	Signals    []Signal `json:"signals"` // every signal, oldest first; compact polls omit consumed payloads
	// Partial (sticky workers only): Steps and Signals hold only what no workflow task
	// has seen yet (seen_task is null), and Run.Input is left out. The worker applies
	// them to the workflow it cached after task TaskNumber-1. A worker that no longer
	// has that cache asks for the full task (POST .../workflow-tasks/{id}/full).
	Partial bool `json:"partial,omitempty"`
	// TraceParent is the W3C trace context of the run (tracing on), so the worker's
	// spans join the trace that started the run.
	TraceParent string `json:"trace_parent,omitempty"`
}

// FullWorkflowTaskRequest asks for the full journal of a task the worker holds
// (a sticky worker whose cache no longer has the run).
type FullWorkflowTaskRequest struct {
	LeaseToken string `json:"lease_token"`
}

// StagePayloadsRequest uploads big payloads of a workflow task before it completes,
// so the completion can carry short references instead of the bytes (big fan-outs).
type StagePayloadsRequest struct {
	LeaseToken string            `json:"lease_token"`
	Payloads   []json.RawMessage `json:"payloads"`
}

// StagedPayload is one result of StagePayloadsRequest, in the same order.
// Ref is empty when the payload is small enough to stay inline: send it as is.
type StagedPayload struct {
	Ref  string `json:"ref,omitempty"`
	Size int    `json:"size"`
}

type StagePayloadsResponse struct {
	Payloads []StagedPayload `json:"payloads"`
}

// RetryPolicy decides if and when a failed activity runs again.
// Zero values mean defaults: 1s initial, x2 backoff, max 100x initial, unlimited attempts.
type RetryPolicy struct {
	InitialInterval    Duration `json:"initial_interval,omitempty"`
	BackoffCoefficient float64  `json:"backoff_coefficient,omitempty"`
	MaxInterval        Duration `json:"max_interval,omitempty"`
	MaxAttempts        int      `json:"max_attempts,omitempty"` // 0 = unlimited
	NonRetryableTypes  []string `json:"non_retryable_types,omitempty"`
}

// ActivityOptions are stored with the step and drive retries and timeouts.
type ActivityOptions struct {
	Queue            string       `json:"queue"`
	StartToClose     Duration     `json:"start_to_close,omitempty"`    // max time for one attempt
	HeartbeatTimeout Duration     `json:"heartbeat_timeout,omitempty"` // max silence between heartbeats
	ScheduleToClose  Duration     `json:"schedule_to_close,omitempty"` // max time for all attempts
	RetryPolicy      *RetryPolicy `json:"retry_policy,omitempty"`
}

// Command kinds sent back when a workflow task completes.
const (
	CmdScheduleActivity = "schedule_activity"
	CmdStartTimer       = "start_timer"
	CmdRecordLocal      = "record_local"
	CmdConsumeSignal    = "consume_signal"
	CmdCompleteWorkflow = "complete_workflow"
	CmdFailWorkflow     = "fail_workflow"
	CmdCancelActivity   = "cancel_activity"
	CmdCancelTimer      = "cancel_timer"
	CmdStartChild       = "start_child"
	CmdCancelChild      = "cancel_child"
	CmdCancelWorkflow   = "cancel_workflow" // the workflow accepted a cancel request and closes as CANCELED
	CmdContinueAsNew    = "continue_as_new"
	CmdSetVersion       = "set_version"
	CmdSetTags          = "set_tags"
	CmdSetState         = "set_state"
)

// ChildOptions are sent with start_child.
type ChildOptions struct {
	WorkflowID        string         `json:"workflow_id"`
	Queue             string         `json:"queue"`
	ParentClosePolicy string         `json:"parent_close_policy,omitempty"`
	Tags              map[string]any `json:"tags,omitempty"`
	ExecutionTimeout  Duration       `json:"execution_timeout,omitempty"`
	RunTimeout        Duration       `json:"run_timeout,omitempty"`
}

type Command struct {
	Kind     string           `json:"kind"`
	Seq      int              `json:"seq,omitempty"`
	Name     string           `json:"name,omitempty"`
	Input    json.RawMessage  `json:"input,omitempty"`
	Output   json.RawMessage  `json:"output,omitempty"`
	Error    *Error           `json:"error,omitempty"`
	Activity *ActivityOptions `json:"activity,omitempty"`
	Duration Duration         `json:"duration,omitempty"` // timers
	SignalID int64            `json:"signal_id,omitempty"`
	Child    *ChildOptions    `json:"child,omitempty"`
	Version  int              `json:"version,omitempty"` // set_version (Name = change id)
	Tags     map[string]any   `json:"tags,omitempty"`    // set_tags (the full map)
	// InputRef / OutputRef replace Input / Output with a payload staged earlier in the
	// same task (POST .../workflow-tasks/{id}/payloads). Only refs that this task staged
	// for this namespace are accepted. *Size is the payload size, for history details.
	InputRef   string `json:"input_ref,omitempty"`
	InputSize  int    `json:"input_size,omitempty"`
	OutputRef  string `json:"output_ref,omitempty"`
	OutputSize int    `json:"output_size,omitempty"`
}

type CompleteWorkflowTaskRequest struct {
	LeaseToken  string    `json:"lease_token"`
	TaskNumber  int       `json:"task_number"`
	Commands    []Command `json:"commands"`
	SeenSteps   []int     `json:"seen_steps,omitempty"`   // closed steps this task saw for the first time
	SeenSignals []int64   `json:"seen_signals,omitempty"` // signals this task saw for the first time
	// StickyID: the worker cached the workflow after this task and would like its next
	// task (sticky workers; ignored when the server has them off).
	StickyID string `json:"sticky_id,omitempty"`
}

type WorkflowTaskHeartbeatRequest struct {
	LeaseToken string `json:"lease_token"`
}

// ---- admin API ----

type ConcurrencyGroup struct {
	Key        string `json:"key"`
	MaxRunning int    `json:"max_running"`
	Running    int    `json:"running"`
	Queued     int    `json:"queued"`
}

type QueueSettings struct {
	Name       string   `json:"name"`
	MaxRunning *int     `json:"max_running,omitempty"`
	MaxRate    *float64 `json:"max_rate,omitempty"` // activity tasks per second
	Burst      int      `json:"burst,omitempty"`
	Paused     bool     `json:"paused"`
}

type FailWorkflowTaskRequest struct {
	LeaseToken string `json:"lease_token"`
	Error      Error  `json:"error"`
}

// ActivityTask is handed to a worker: "run this activity once".
type ActivityTask struct {
	TaskID         int64           `json:"task_id"`
	LeaseToken     string          `json:"lease_token"`
	RunID          string          `json:"run_id"`
	WorkflowID     string          `json:"workflow_id"`
	WorkflowType   string          `json:"workflow_type"`
	Seq            int             `json:"seq"`
	Name           string          `json:"name"`
	Input          json.RawMessage `json:"input,omitempty"`
	Attempt        int             `json:"attempt"`
	Heartbeat      json.RawMessage `json:"heartbeat,omitempty"` // details from the last heartbeat (any attempt)
	Options        ActivityOptions `json:"options"`
	Deadline       *time.Time      `json:"deadline,omitempty"`     // end of this attempt (start-to-close)
	IdempotencyKey string          `json:"idempotency_key"`        // run_id/seq — same for every attempt
	TraceParent    string          `json:"trace_parent,omitempty"` // W3C trace context of the step (tracing on)
}

type HeartbeatRequest struct {
	LeaseToken string          `json:"lease_token"`
	Details    json.RawMessage `json:"details,omitempty"`
}

type HeartbeatResponse struct {
	CancelRequested bool `json:"cancel_requested"`
}

type CompleteActivityRequest struct {
	LeaseToken string          `json:"lease_token"`
	Output     json.RawMessage `json:"output,omitempty"`
}

type FailActivityRequest struct {
	LeaseToken string `json:"lease_token"`
	Error      Error  `json:"error"`
}

type ReleaseTaskRequest struct {
	LeaseToken string `json:"lease_token"`
}

// Duration is a time.Duration that reads and writes JSON as a string like "1m30s".
type Duration time.Duration

func (d Duration) D() time.Duration { return time.Duration(d) }

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		// Also accept a number of nanoseconds.
		var n int64
		if err2 := json.Unmarshal(b, &n); err2 != nil {
			return err
		}
		*d = Duration(n)
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

// ---- namespaces and API keys ----

// Roles: admin = everything in its namespace; client = start/signal/read and schedules;
// worker = the worker API and reads. A key with namespace "*" works in every namespace.
const (
	RoleAdmin  = "admin"
	RoleClient = "client"
	RoleReader = "reader"
	RoleWorker = "worker"
)

type Namespace struct {
	DeletionProtected bool       `json:"deletion_protected"`
	RecoveryDays      int        `json:"recovery_days"`
	DeletionID        *string    `json:"deletion_id,omitempty"`
	PurgeAfter        *time.Time `json:"purge_after,omitempty"`
	DeletionError     string     `json:"deletion_error,omitempty"`
	Deleting          bool       `json:"deleting,omitempty"`
	Name              string     `json:"name"`
	RetentionDays     int        `json:"retention_days"`
	CreatedAt         time.Time  `json:"created_at"`
}

type APIKey struct {
	ReplacesID *string    `json:"replaces_id,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	ID         string     `json:"id"`
	Namespace  string     `json:"namespace"`
	Name       string     `json:"name"`
	Role       string     `json:"role"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

type CreateAPIKeyRequest struct {
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Name      string     `json:"name"`
	Role      string     `json:"role"`
}

// CreateAPIKeyResponse holds the key itself. It is shown only once.
type CreateAPIKeyResponse struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

type WhoAmI struct {
	Policy    *AccessRole `json:"policy,omitempty"`
	Name      string      `json:"name"`
	Namespace string      `json:"namespace"`
	Role      string      `json:"role"`
	AuthOff   bool        `json:"auth_off,omitempty"`
}

// ---- schedules ----

// Overlap policies: what a schedule does when it fires while its last run is still open.
const (
	OverlapSkip           = "SKIP" // default
	OverlapBufferOne      = "BUFFER_ONE"
	OverlapAllowAll       = "ALLOW_ALL"
	OverlapCancelOther    = "CANCEL_OTHER"
	OverlapTerminateOther = "TERMINATE_OTHER"
)

// ScheduleSpec says when a schedule fires: a cron expression or a fixed interval.
type ScheduleSpec struct {
	Cron     string     `json:"cron,omitempty"`     // "*/5 * * * *", "@hourly", "0 9 * * MON-FRI"
	Interval Duration   `json:"interval,omitempty"` // e.g. "15m" (used when Cron is empty)
	Timezone string     `json:"timezone,omitempty"` // IANA name, e.g. "Asia/Kolkata"; default UTC
	Jitter   Duration   `json:"jitter,omitempty"`   // random delay up to this much, per fire
	StartAt  *time.Time `json:"start_at,omitempty"`
	EndAt    *time.Time `json:"end_at,omitempty"`
}

// ScheduleAction is the workflow each fire starts.
type ScheduleAction struct {
	WorkflowType     string          `json:"workflow_type"`
	Queue            string          `json:"queue"`
	Input            json.RawMessage `json:"input,omitempty"`
	Tags             map[string]any  `json:"tags,omitempty"`
	ConcurrencyKey   string          `json:"concurrency_key,omitempty"`
	Priority         int             `json:"priority,omitempty"`
	ExecutionTimeout Duration        `json:"execution_timeout,omitempty"`
	RunTimeout       Duration        `json:"run_timeout,omitempty"`
}

type Schedule struct {
	ID             string         `json:"id"`
	Spec           ScheduleSpec   `json:"spec"`
	Overlap        string         `json:"overlap,omitempty"`
	CatchupWindow  Duration       `json:"catchup_window,omitempty"` // default 1h
	Paused         bool           `json:"paused"`
	Note           string         `json:"note,omitempty"`
	Action         ScheduleAction `json:"action"`
	NextFireAt     *time.Time     `json:"next_fire_at,omitempty"`
	LastFireAt     *time.Time     `json:"last_fire_at,omitempty"`
	LastWorkflowID string         `json:"last_workflow_id,omitempty"`
	Buffered       int            `json:"buffered,omitempty"`
	FiresTotal     int64          `json:"fires_total"`
	SkippedTotal   int64          `json:"skipped_total"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

type ScheduleDetail struct {
	Schedule
	UpcomingFires []time.Time `json:"upcoming_fires"`
	RecentRuns    []Run       `json:"recent_runs"`
}

type PauseScheduleRequest struct {
	Paused bool   `json:"paused"`
	Note   string `json:"note,omitempty"`
}

// ---- overview ----

// WorkerLoad is a point-in-time count of valid task leases for one worker identity on one queue.
type WorkerLoad struct {
	Worker        string `json:"worker"`
	Queue         string `json:"queue"`
	WorkflowTasks int    `json:"workflow_tasks"`
	ActivityTasks int    `json:"activity_tasks"`
}

type QueueInfo struct {
	QueueSettings
	WorkflowReady      int     `json:"workflow_ready"`
	ActivityReady      int     `json:"activity_ready"`
	ActivityRunning    int     `json:"activity_running"`
	OldestReadySeconds float64 `json:"oldest_ready_seconds"`
}

type Stats struct {
	Open      map[string]int     `json:"open"`       // RUNNING / QUEUED counts
	Closed24h map[string]int     `json:"closed_24h"` // closed in the last 24 hours, by status
	Blocked   int                `json:"blocked"`
	Queues    []QueueInfo        `json:"queues"`
	Groups    []ConcurrencyGroup `json:"groups"`
	Schedules int                `json:"schedules"`
}

type ArchivedRun struct {
	WorkflowID    string    `json:"workflow_id"`
	RunID         string    `json:"run_id"`
	WorkflowType  string    `json:"workflow_type"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
	ClosedAt      time.Time `json:"closed_at"`
	Object        string    `json:"object,omitempty"`
	ParquetObject string    `json:"parquet_object,omitempty"`
}

// ---- namespace limits (docs/concepts/namespace-limits.md) ----

// Error codes of 429 responses: a namespace limit stopped a new run.
const (
	CodeNamespaceStartRateLimited = "NAMESPACE_START_RATE_LIMITED"
	CodeNamespaceOpenRunsLimit    = "NAMESPACE_OPEN_RUNS_LIMIT"
	CodeNamespaceStorageLimit     = "NAMESPACE_STORAGE_LIMIT"
)

// NamespaceLimits caps what clients of one namespace can start. A nil field means no
// limit (the default). Only external starts are limited (start workflow, and
// signal-with-start when it starts a run); child workflows, continue-as-new, schedule
// fires and backfills are never rejected but do count toward open runs.
type NamespaceLimits struct {
	// MaxStartRate: external starts per second, shared by every server replica.
	MaxStartRate *float64 `json:"max_start_rate"`
	// StartBurst: starts allowed at once after a quiet period. Default: one second of
	// MaxStartRate (at least 1).
	StartBurst *int `json:"start_burst"`
	// MaxOpenRuns: QUEUED + RUNNING runs (BLOCKED runs are RUNNING).
	MaxOpenRuns *int64 `json:"max_open_runs"`
	// MaxStorageBytes: Postgres bytes of the namespace from the hourly storage
	// measurement (a soft limit: it lags by up to SUTRA_STORAGE_INTERVAL).
	MaxStorageBytes *int64 `json:"max_storage_bytes"`
}

// NamespaceLimitsStatus is GET /namespaces/{ns}/limits: the limits and current use.
type NamespaceLimitsStatus struct {
	Namespace string          `json:"namespace"`
	Limits    NamespaceLimits `json:"limits"`
	// OpenRuns is the exact count right now.
	OpenRuns int64 `json:"open_runs"`
	// StorageBytes is the latest measurement (nil until the first one).
	StorageBytes      *int64     `json:"storage_bytes,omitempty"`
	StorageMeasuredAt *time.Time `json:"storage_measured_at,omitempty"`
	// StartsRejectedToday counts 429s today (UTC) by error code (from usage counts,
	// up to SUTRA_USAGE_FLUSH_INTERVAL late).
	StartsRejectedToday map[string]int64 `json:"starts_rejected_today,omitempty"`
}

// RecountOpenRunsResponse is POST /namespaces/{ns}/limits/recount.
type RecountOpenRunsResponse struct {
	Before int64 `json:"before"`
	After  int64 `json:"after"`
}
