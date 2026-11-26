/**
 * JSON types of Sutra's HTTP API (/api/v1), copied from sdk/api/types.go.
 * Durations are Go duration strings ("1m30s"); times are RFC3339 strings.
 * Raw JSON fields (input, result, state, ...) arrive already parsed, so they are `unknown`.
 */

export type RunStatus =
  | "QUEUED"
  | "RUNNING"
  | "COMPLETED"
  | "FAILED"
  | "CANCELED"
  | "TERMINATED"
  | "CONTINUED_AS_NEW";

export const RUN_STATUSES: RunStatus[] = [
  "RUNNING",
  "QUEUED",
  "COMPLETED",
  "FAILED",
  "CANCELED",
  "TERMINATED",
  "CONTINUED_AS_NEW",
];

export const OPEN_STATUSES: RunStatus[] = ["RUNNING", "QUEUED"];

export type StepKind = "activity" | "timer" | "local" | "signal" | "child";
export type StepStatus = "SCHEDULED" | "STARTED" | "COMPLETED" | "FAILED" | "CANCELED";

export type Role = "admin" | "client" | "worker";
export const ROLES: Role[] = ["admin", "client", "worker"];

export type ReusePolicy = "ALLOW_DUPLICATE" | "ALLOW_DUPLICATE_FAILED_ONLY" | "REJECT_DUPLICATE";

export type OverlapPolicy = "SKIP" | "BUFFER_ONE" | "ALLOW_ALL" | "CANCEL_OTHER" | "TERMINATE_OTHER";

/** Go duration string, e.g. "1m30s". */
export type Duration = string;
/** RFC3339 timestamp. */
export type Timestamp = string;

export type Tags = Record<string, unknown>;

/** Error shape used for activity failures, workflow failures and task errors. */
export interface SutraError {
  type: string;
  message: string;
  non_retryable?: boolean;
}

/** Body of every non-2xx response. */
export interface APIErrorBody {
  code: string;
  message: string;
}

// ---- client API ----

export interface StartWorkflowRequest {
  workflow_id: string;
  workflow_type: string;
  queue: string;
  input?: unknown;
  request_id?: string;
  reuse_policy?: ReusePolicy;
  tags?: Tags;
  concurrency_key?: string;
  priority?: number;
}

export interface StartWorkflowResponse {
  run_id: string;
  started: boolean;
}

export interface SignalRequest {
  name: string;
  payload?: unknown;
  request_id?: string;
}

export interface ReasonRequest {
  reason: string;
}

export interface Run {
  run_id: string;
  workflow_id: string;
  workflow_type: string;
  queue: string;
  status: RunStatus;
  input?: unknown;
  result?: unknown;
  error?: SutraError;
  task_error?: SutraError;
  /** The workflow code no longer matches this run's journal. The run waits for fixed code. */
  blocked?: boolean;
  tags?: Tags;
  state?: unknown;
  concurrency_key?: string;
  priority?: number;
  parent_run_id?: string;
  continued_from?: string;
  schedule_id?: string;
  task_count: number;
  versions?: Record<string, number>;
  created_at: Timestamp;
  closed_at?: Timestamp;
}

export interface ListRunsResponse {
  runs: Run[];
}

export interface Step {
  activity_options?: {
    queue: string;
    start_to_close?: Duration;
    schedule_to_close?: Duration;
    heartbeat_timeout?: Duration;
    retry_policy?: Record<string, unknown>;
  };
  seq: number;
  kind: StepKind;
  name: string;
  status: StepStatus;
  input?: unknown;
  output?: unknown;
  error?: SutraError;
  attempt: number;
  heartbeat?: unknown;
  last_heartbeat_at?: Timestamp;
  fire_at?: Timestamp;
  signal_id?: number;
  seen_task?: number;
  cancel_requested?: boolean;
  child_run_id?: string;
  scheduled_at: Timestamp;
  started_at?: Timestamp;
  closed_at?: Timestamp;
}

/** The short pending-activity record that GET /history returns per step seq. */
export interface HistoryPendingActivity {
  ready_at: Timestamp;
  worker?: string;
  lease_expires_at?: Timestamp;
  attempt_deadline?: Timestamp;
  schedule_deadline?: Timestamp;
}

export interface HistoryResponse {
  pending_activities?: Record<number, HistoryPendingActivity>;
  run: Run;
  steps: Step[];
}

export interface Signal {
  id: number;
  name: string;
  payload?: unknown;
  seen_task?: number;
  consumed_seq?: number;
}

export interface ListSignalsResponse {
  signals: Signal[];
}

export interface ArchivedRun {
  workflow_id: string;
  run_id: string;
  workflow_type: string;
  status: RunStatus;
  created_at: Timestamp;
  closed_at: Timestamp;
  object?: string;
  parquet_object?: string;
}

export interface ListArchivedResponse {
  runs: ArchivedRun[];
}

// ---- queues and concurrency groups ----

export interface ConcurrencyGroup {
  key: string;
  max_running: number;
  running: number;
  queued: number;
}

export interface QueueSettings {
  name: string;
  max_running?: number | null;
  /** Activity tasks per second. */
  max_rate?: number | null;
  burst?: number;
  paused: boolean;
}

export interface WorkerLoad {
  worker: string;
  queue: string;
  workflow_tasks: number;
  activity_tasks: number;
}

export interface QueueInfo extends QueueSettings {
  workflow_ready: number;
  activity_ready: number;
  activity_running: number;
  oldest_ready_seconds: number;
}

/** PATCH /queues/{queue}: only the fields to change; null clears a limit. */
export interface QueuePatch {
  max_running?: number | null;
  max_rate?: number | null;
  burst?: number;
  paused?: boolean;
}

// ---- namespaces and API keys ----

export interface Namespace {
  deleting?: boolean;
  deletion_error?: string;
  name: string;
  retention_days: number;
  created_at: Timestamp;
}

export interface APIKey {
  id: string;
  namespace: string;
  name: string;
  role: Role;
  prefix: string;
  created_at: Timestamp;
  last_used_at?: Timestamp;
  revoked_at?: Timestamp;
}

export interface CreateAPIKeyRequest {
  name: string;
  role: Role;
}

/** Holds the key itself. It is shown only once. */
export interface CreateAPIKeyResponse {
  id: string;
  key: string;
}

export interface WhoAmI {
  name: string;
  /** "*" means the key works in every namespace. */
  namespace: string;
  role: Role;
  auth_off?: boolean;
}

// ---- schedules ----

export interface ScheduleSpec {
  cron?: string;
  interval?: Duration;
  timezone?: string;
  jitter?: Duration;
  start_at?: Timestamp;
  end_at?: Timestamp;
}

export interface ScheduleAction {
  workflow_type: string;
  queue: string;
  input?: unknown;
  tags?: Tags;
  concurrency_key?: string;
  priority?: number;
}

export interface Schedule {
  id: string;
  spec: ScheduleSpec;
  overlap?: OverlapPolicy;
  catchup_window?: Duration;
  paused: boolean;
  note?: string;
  action: ScheduleAction;
  next_fire_at?: Timestamp;
  last_fire_at?: Timestamp;
  last_workflow_id?: string;
  buffered?: number;
  fires_total: number;
  skipped_total: number;
  created_at: Timestamp;
  updated_at: Timestamp;
}

/** The fields a client sends to create or update a schedule. */
export type ScheduleInput = Pick<Schedule, "id" | "spec" | "overlap" | "catchup_window" | "paused" | "note" | "action">;

export interface ScheduleDetail extends Schedule {
  upcoming_fires: Timestamp[];
  recent_runs: Run[];
}

export interface PauseScheduleRequest {
  paused: boolean;
  note?: string;
}

export interface TriggerScheduleResponse {
  workflow_id: string;
  run_id: string;
}

// ---- overview ----

export interface Stats {
  open: Partial<Record<RunStatus, number>>;
  closed_24h: Partial<Record<RunStatus, number>>;
  blocked: number;
  queues: QueueInfo[];
  groups: ConcurrencyGroup[];
  schedules: number;
}

// ---- diagnostics (sdk/api/diagnostics.go) ----

/** Event type names (sdk/api/diagnostics.go). */
export const EVENT_TYPES = [
  "WorkflowStarted",
  "WorkflowDequeued",
  "WorkflowCancelRequested",
  "WorkflowCompleted",
  "WorkflowFailed",
  "WorkflowCanceled",
  "WorkflowTerminated",
  "WorkflowContinuedAsNew",
  "WorkflowTaskCompleted",
  "WorkflowTaskFailed",
  "WorkflowTaskTimedOut",
  "WorkflowTaskReleased",
  "WorkflowTaskRetryRequested",
  "ActivityScheduled",
  "ActivityAttemptFailed",
  "ActivityCompleted",
  "ActivityFailed",
  "ActivityTimedOut",
  "ActivityCancelRequested",
  "ActivityCanceled",
  "ActivityReleased",
  "TimerStarted",
  "TimerFired",
  "TimerCanceled",
  "SignalReceived",
  "SignalConsumed",
  "LocalStepRecorded",
  "ChildWorkflowStarted",
  "ChildWorkflowStartFailed",
  "ChildWorkflowCompleted",
  "ChildWorkflowFailed",
  "ChildWorkflowCancelRequested",
  "VersionRecorded",
  "TagsUpdated",
  "StateUpdated",
] as const;

/** Known event types; the server may add more, so any string is accepted. */
export type EventType = (typeof EVENT_TYPES)[number] | (string & {});

/** One row of a run's event history. */
export interface HistoryEvent {
  /** Global, increasing; the page cursor. */
  id: number;
  /** 1, 2, 3 ... within the run. */
  number: number;
  at: Timestamp;
  type: EventType;
  seq?: number;
  attempt?: number;
  worker?: string;
  details?: Record<string, unknown>;
}

export interface EventsResponse {
  events: HistoryEvent[];
  /** Events in this run, before filters. */
  total: number;
  /** Pass as ?cursor= for the next page. */
  next?: string;
  /**
   * Per-attempt events (ActivityAttemptFailed, WorkflowTaskFailed) kept per step:
   * attempts 1..cap, then every 100th. 0 = all kept.
   */
  attempt_event_cap: number;
}

export type PendingActivityState = "SCHEDULED" | "STARTED" | "RETRY_WAIT" | "CANCEL_REQUESTED";

/** An activity that has not finished yet: why the run is still open and what happens next. */
export interface PendingActivity {
  /** Filled in namespace-wide lists. */
  workflow_id?: string;
  run_id?: string;
  workflow_type?: string;

  seq: number;
  name?: string;
  queue?: string;
  state?: PendingActivityState | (string & {});
  /** The attempt running now, or the next one to run. */
  attempt: number;
  /** 0 = unlimited. */
  max_attempts: number;
  /** The queue is paused, so no worker will get it. */
  queue_paused?: boolean;

  scheduled_at?: Timestamp;
  ready_at: Timestamp;
  /** RETRY_WAIT only. */
  next_attempt_at?: Timestamp;
  current_retry_interval_ms?: number;
  last_started_at?: Timestamp;
  last_attempt_failed_at?: Timestamp;
  last_failure?: SutraError;

  /** Holds the lease now. */
  worker?: string;
  /** Ran the latest attempt. */
  last_worker?: string;

  lease_expires_at?: Timestamp;
  attempt_deadline?: Timestamp;
  /** The overall (schedule-to-close) deadline. */
  schedule_deadline?: Timestamp;

  last_heartbeat_at?: Timestamp;
  heartbeat_timeout_ms?: number;
  /** Only when small and inline. */
  heartbeat_details?: unknown;
  heartbeat_bytes?: number;
  cancel_requested?: boolean;
}

export interface PendingActivitiesResponse {
  pending_activities: PendingActivity[];
}

export type BlockerKind = "activity" | "timer" | "child" | "workflow_task" | "concurrency" | "idle";

/** One thing an open run is waiting on right now. */
export interface Blocker {
  kind: BlockerKind | (string & {});
  seq?: number;
  name?: string;
  state?: string;
  since?: Timestamp;
  /** Next retry, timer fire time, deadline. */
  until?: Timestamp;
  /** One plain sentence. */
  detail: string;
}

/** Billable-style actions this run used (Temporal-comparable). */
export interface RunActions {
  workflow: number;
  activity_attempts: number;
  timers: number;
  signals: number;
  child_workflows: number;
  local_steps: number;
  total: number;
}

export interface WorkflowTaskInfo {
  state: "READY" | "RUNNING" | "RETRY_WAIT" | (string & {});
  attempt: number;
  ready_at: Timestamp;
  worker?: string;
  last_worker?: string;
  started_at?: Timestamp;
  lease_expires_at?: Timestamp;
}

/** The header of a run page: what it is, how big it is, and what it waits on. */
export interface RunSummary {
  run: Run;
  parent_workflow_id?: string;
  event_count: number;
  /** Run + steps + signals + events, as stored in Postgres. */
  history_bytes: number;
  /** By step status. */
  step_counts: Partial<Record<StepStatus, number>>;
  open_children: number;
  actions: RunActions;
  blockers: Blocker[];
  pending_activities: PendingActivity[];
  workflow_task?: WorkflowTaskInfo;
  /** See EventsResponse.attempt_event_cap. */
  attempt_event_cap: number;
}

/** Usage metric names, counted per namespace per UTC day. */
export const USAGE_METRICS = [
  "workflows_started",
  "child_workflows_started",
  "continue_as_new",
  "activity_attempts",
  "activity_heartbeats",
  "signals",
  "timers",
  "local_steps",
  "workflow_tasks",
  "events",
  "payload_bytes_offloaded",
] as const;
export type UsageMetric = (typeof USAGE_METRICS)[number];

/** The metrics that count as actions (comparable to Temporal Cloud actions). */
export const ACTION_METRICS: UsageMetric[] = [
  "workflows_started",
  "child_workflows_started",
  "continue_as_new",
  "activity_attempts",
  "activity_heartbeats",
  "signals",
  "timers",
  "local_steps",
];

export interface UsageDay {
  /** YYYY-MM-DD (UTC). */
  day: string;
  metrics: Partial<Record<string, number>>;
  actions: number;
}

export interface StorageUsage {
  measured_at: Timestamp;
  open_runs: number;
  closed_runs: number;
  active_bytes: number;
  retained_bytes: number;
  events: number;
}

export interface UsageResponse {
  from: string;
  to: string;
  days: UsageDay[];
  totals: Partial<Record<string, number>>;
  actions: number;
  previous_from: string;
  previous_to: string;
  previous_actions: number;
  /** Metric totals for the previous period (same length, just before `from`). */
  previous_totals?: Partial<Record<string, number>>;
  storage?: StorageUsage;
  /** Counts reach this page up to this long after they happen. */
  flush_interval_ms: number;
}
