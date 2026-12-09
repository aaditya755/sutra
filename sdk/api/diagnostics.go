package api

import (
	"encoding/json"
	"time"
)

// ---- event history ----

// Event types. Every event is written in the same database transaction as the
// state change it describes. See docs/concepts/event-history.md.
const (
	EventWorkflowStarted         = "WorkflowStarted"
	EventWorkflowDequeued        = "WorkflowDequeued" // a QUEUED run got a concurrency slot
	EventWorkflowCancelRequested = "WorkflowCancelRequested"
	EventWorkflowCompleted       = "WorkflowCompleted"
	EventWorkflowFailed          = "WorkflowFailed"
	EventWorkflowCanceled        = "WorkflowCanceled"
	EventWorkflowTerminated      = "WorkflowTerminated"
	EventWorkflowContinuedAsNew  = "WorkflowContinuedAsNew"
	EventWorkflowTimedOut        = "WorkflowTimedOut"

	EventWorkflowTaskCompleted      = "WorkflowTaskCompleted"
	EventWorkflowTaskFailed         = "WorkflowTaskFailed"
	EventWorkflowTaskTimedOut       = "WorkflowTaskTimedOut"
	EventWorkflowTaskReleased       = "WorkflowTaskReleased"
	EventWorkflowTaskRetryRequested = "WorkflowTaskRetryRequested"

	EventActivityScheduled       = "ActivityScheduled"
	EventActivityAttemptFailed   = "ActivityAttemptFailed" // one attempt failed or timed out; another will run
	EventActivityCompleted       = "ActivityCompleted"
	EventActivityFailed          = "ActivityFailed"
	EventActivityTimedOut        = "ActivityTimedOut"
	EventActivityCancelRequested = "ActivityCancelRequested"
	EventActivityCanceled        = "ActivityCanceled"
	EventActivityReleased        = "ActivityReleased" // the worker gave the attempt back while shutting down

	EventTimerStarted  = "TimerStarted"
	EventTimerFired    = "TimerFired"
	EventTimerCanceled = "TimerCanceled"

	EventSignalReceived = "SignalReceived"
	EventSignalConsumed = "SignalConsumed"

	EventLocalStepRecorded = "LocalStepRecorded"

	EventChildWorkflowStarted         = "ChildWorkflowStarted"
	EventChildWorkflowStartFailed     = "ChildWorkflowStartFailed"
	EventChildWorkflowCompleted       = "ChildWorkflowCompleted"
	EventChildWorkflowFailed          = "ChildWorkflowFailed"
	EventChildWorkflowCancelRequested = "ChildWorkflowCancelRequested"

	EventVersionRecorded = "VersionRecorded"
	EventTagsUpdated     = "TagsUpdated"
	EventStateUpdated    = "StateUpdated"
)

// Event is one row of a run's event history.
type Event struct {
	ID      int64          `json:"id"`     // global, increasing; use as a page cursor
	Number  int            `json:"number"` // 1, 2, 3 ... within the run
	At      time.Time      `json:"at"`
	Type    string         `json:"type"`
	Seq     *int           `json:"seq,omitempty"`
	Attempt *int           `json:"attempt,omitempty"`
	Worker  string         `json:"worker,omitempty"`
	Details map[string]any `json:"details,omitempty"`
}

type EventsResponse struct {
	Events []Event `json:"events"`
	Total  int     `json:"total"`          // events in this run (before filters)
	Next   string  `json:"next,omitempty"` // pass as ?cursor= for the next page
	// AttemptEventCap: per-attempt events (ActivityAttemptFailed, WorkflowTaskFailed) are
	// kept for attempts 1..cap of a step, then only every 100th. 0 = all are kept.
	AttemptEventCap int `json:"attempt_event_cap"`
}

// ---- pending activities ----

// Pending activity states.
const (
	PendingScheduled       = "SCHEDULED"        // ready, waiting for a worker to pick it up
	PendingStarted         = "STARTED"          // a worker is running an attempt
	PendingRetryWait       = "RETRY_WAIT"       // the last attempt failed; the next one starts at next_attempt_at
	PendingCancelRequested = "CANCEL_REQUESTED" // running, and the workflow asked it to stop
)

// PendingActivity is an activity that has not finished yet, as seen right now.
// It answers "why is this workflow still running, and what happens next?".
type PendingActivity struct {
	WorkflowID   string `json:"workflow_id,omitempty"` // filled in namespace-wide lists
	RunID        string `json:"run_id,omitempty"`
	WorkflowType string `json:"workflow_type,omitempty"`

	Seq         int    `json:"seq"`
	Name        string `json:"name,omitempty"`
	Queue       string `json:"queue,omitempty"`
	State       string `json:"state,omitempty"`
	Attempt     int    `json:"attempt"`      // the attempt running now, or the next one to run
	MaxAttempts int    `json:"max_attempts"` // 0 = unlimited
	// QueuePaused is true when the activity's queue is paused, so no worker will get it.
	QueuePaused bool `json:"queue_paused,omitempty"`

	ScheduledAt            *time.Time `json:"scheduled_at,omitempty"`    // when the workflow scheduled the activity
	ReadyAt                time.Time  `json:"ready_at"`                  // when the current/next attempt may start
	NextAttemptAt          *time.Time `json:"next_attempt_at,omitempty"` // RETRY_WAIT only
	CurrentRetryIntervalMS *int64     `json:"current_retry_interval_ms,omitempty"`
	LastStartedAt          *time.Time `json:"last_started_at,omitempty"`
	LastAttemptFailedAt    *time.Time `json:"last_attempt_failed_at,omitempty"`
	LastFailure            *Error     `json:"last_failure,omitempty"`

	Worker     *string `json:"worker,omitempty"`      // holds the lease now
	LastWorker string  `json:"last_worker,omitempty"` // ran the latest attempt

	LeaseExpiresAt   *time.Time `json:"lease_expires_at,omitempty"`
	AttemptDeadline  *time.Time `json:"attempt_deadline,omitempty"`
	ScheduleDeadline *time.Time `json:"schedule_deadline,omitempty"` // the overall (schedule-to-close) deadline

	LastHeartbeatAt    *time.Time      `json:"last_heartbeat_at,omitempty"`
	HeartbeatTimeoutMS *int64          `json:"heartbeat_timeout_ms,omitempty"`
	HeartbeatDetails   json.RawMessage `json:"heartbeat_details,omitempty"` // only when small and inline
	HeartbeatBytes     int             `json:"heartbeat_bytes,omitempty"`
	CancelRequested    bool            `json:"cancel_requested,omitempty"`
}

type PendingActivitiesResponse struct {
	PendingActivities []PendingActivity `json:"pending_activities"`
}

// ---- run summary ----

// Blocker is one thing an open run is waiting on right now.
type Blocker struct {
	Kind   string     `json:"kind"` // activity | timer | child | workflow_task | concurrency | idle
	Seq    *int       `json:"seq,omitempty"`
	Name   string     `json:"name,omitempty"`
	State  string     `json:"state,omitempty"`
	Since  *time.Time `json:"since,omitempty"`
	Until  *time.Time `json:"until,omitempty"` // next retry, timer fire time, deadline
	Detail string     `json:"detail"`          // one plain sentence
}

// RunSummary is the header of a run page: what it is, how big it is, and what it waits on.
type RunSummary struct {
	Run               Run               `json:"run"`
	ParentWorkflowID  string            `json:"parent_workflow_id,omitempty"`
	EventCount        int               `json:"event_count"`
	HistoryBytes      int64             `json:"history_bytes"` // run + steps + signals + events, as stored in Postgres
	StepCounts        map[string]int    `json:"step_counts"`   // by step status
	OpenChildren      int               `json:"open_children"`
	Actions           RunActions        `json:"actions"`
	Blockers          []Blocker         `json:"blockers"`
	PendingActivities []PendingActivity `json:"pending_activities"`
	WorkflowTask      *WorkflowTaskInfo `json:"workflow_task,omitempty"`
	AttemptEventCap   int               `json:"attempt_event_cap"` // see EventsResponse
}

// RunActions counts the billable-style actions this run used (Temporal-comparable).
type RunActions struct {
	Workflow         int `json:"workflow"` // 1 for the start
	ActivityAttempts int `json:"activity_attempts"`
	Timers           int `json:"timers"`
	Signals          int `json:"signals"`
	ChildWorkflows   int `json:"child_workflows"` // child starts; each is 2 actions in Total
	LocalSteps       int `json:"local_steps"`
	Total            int `json:"total"`
}

// WorkflowTaskInfo describes the run's workflow task, if it has one now.
type WorkflowTaskInfo struct {
	State          string     `json:"state"` // READY | RUNNING | RETRY_WAIT
	Attempt        int        `json:"attempt"`
	ReadyAt        time.Time  `json:"ready_at"`
	Worker         *string    `json:"worker,omitempty"`
	LastWorker     string     `json:"last_worker,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	LeaseExpiresAt *time.Time `json:"lease_expires_at,omitempty"`
}

// ---- namespace usage ----

// Usage metric names, counted per namespace per UTC day.
const (
	UsageWorkflowsStarted      = "workflows_started"       // client and schedule starts
	UsageChildWorkflowsStarted = "child_workflows_started" // started by a parent workflow
	UsageContinueAsNew         = "continue_as_new"
	UsageActivityAttempts      = "activity_attempts" // every attempt handed to a worker, retries included
	UsageActivityHeartbeats    = "activity_heartbeats"
	UsageSignals               = "signals"
	UsageTimers                = "timers"
	UsageLocalSteps            = "local_steps"
	UsageWorkflowTasks         = "workflow_tasks" // engine work, not an action
	UsageEvents                = "events"         // history events written
	UsagePayloadBytesOffloaded = "payload_bytes_offloaded"
	// Starts rejected by a namespace limit (HTTP 429), by error code: the metric name is
	// "starts_rejected." + the code, e.g. starts_rejected.NAMESPACE_START_RATE_LIMITED.
	UsageStartsRejectedPrefix = "starts_rejected."
	// Storage over time, from the periodic storage measurement (byte-hours per UTC day).
	// Divide by 1,048,576 for MB-hours. Not actions.
	UsageStorageActiveByteHours   = "storage_active_byte_hours"
	UsageStorageRetainedByteHours = "storage_retained_byte_hours"
)

// ActionWeight is how many actions one unit of a metric counts as. Like Temporal Cloud,
// starting a child workflow is 2 actions (recording the intent, then starting it).
func ActionWeight(metric string) int64 {
	if metric == UsageChildWorkflowsStarted {
		return 2
	}
	return 1
}

// ActionMetrics are the usage metrics that count as "actions" (comparable to Temporal Cloud actions).
var ActionMetrics = []string{UsageWorkflowsStarted, UsageChildWorkflowsStarted, UsageContinueAsNew,
	UsageActivityAttempts, UsageActivityHeartbeats, UsageSignals, UsageTimers, UsageLocalSteps}

type UsageDay struct {
	Day     string           `json:"day"` // YYYY-MM-DD (UTC)
	Metrics map[string]int64 `json:"metrics"`
	Actions int64            `json:"actions"`
}

type StorageUsage struct {
	MeasuredAt    time.Time `json:"measured_at"`
	OpenRuns      int64     `json:"open_runs"`
	ClosedRuns    int64     `json:"closed_runs"`
	ActiveBytes   int64     `json:"active_bytes"`
	RetainedBytes int64     `json:"retained_bytes"`
	Events        int64     `json:"events"`
}

type UsageResponse struct {
	From            string           `json:"from"`
	To              string           `json:"to"`
	Days            []UsageDay       `json:"days"`
	Totals          map[string]int64 `json:"totals"`
	Actions         int64            `json:"actions"`
	PreviousFrom    string           `json:"previous_from"`
	PreviousTo      string           `json:"previous_to"`
	PreviousActions int64            `json:"previous_actions"`
	PreviousTotals  map[string]int64 `json:"previous_totals"`
	Storage         *StorageUsage    `json:"storage,omitempty"`
	// FlushIntervalMS: counts reach this page up to this long after they happen.
	FlushIntervalMS int64 `json:"flush_interval_ms"`
}
