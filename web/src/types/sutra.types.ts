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
  | "TIMED_OUT"
  | "CONTINUED_AS_NEW";

export const RUN_STATUSES: RunStatus[] = [
  "RUNNING",
  "QUEUED",
  "COMPLETED",
  "FAILED",
  "CANCELED",
  "TERMINATED",
  "TIMED_OUT",
  "CONTINUED_AS_NEW",
];

export const OPEN_STATUSES: RunStatus[] = ["RUNNING", "QUEUED"];

export type StepKind = "activity" | "timer" | "local" | "signal" | "child";
export type StepStatus = "SCHEDULED" | "STARTED" | "COMPLETED" | "FAILED" | "CANCELED";

export interface AccessRole {name:`custom:${string}`; permissions:string[]; queues:string[]; workflow_types:string[]}
export type Role = "viewer" | `custom:${string}` | "admin" | "client" | "worker" | "reader";
export const ROLES: Role[] = ["admin", "client", "worker", "reader", "viewer"];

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
  /** Limits the whole workflow, across continue-as-new (Go duration, e.g. "2h"). */
  execution_timeout?: Duration;
  /** Limits one run; each continue-as-new run gets a fresh one. */
  run_timeout?: Duration;
}

/** POST /workflows/{wid}/signal-with-start: signal the open run, or start one and signal it. */
export interface SignalWithStartRequest {
  workflow_type: string;
  queue: string;
  input?: unknown;
  signal_name: string;
  signal_payload?: unknown;
  request_id?: string;
  reuse_policy?: ReusePolicy;
  tags?: Tags;
  concurrency_key?: string;
  priority?: number;
  execution_timeout?: Duration;
  run_timeout?: Duration;
}

export interface SignalWithStartResponse {
  run_id: string;
  /** True when this call started the run; false when it signaled the open one. */
  started: boolean;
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
  /** The schedule fire time this run stands for (schedule and backfill runs). */
  scheduled_for?: Timestamp;
  backfill_id?: string;
  /** The run closes as TIMED_OUT at this time if still open (the earlier of the two limits). */
  deadline?: Timestamp;
  /** The whole workflow's limit, across continue-as-new. */
  execution_deadline?: Timestamp;
  /** This run's own limit, e.g. "30m". */
  run_timeout?: Duration;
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
  deletion_protected?: boolean;
  recovery_days?: number;
  deletion_id?: string;
  purge_after?: Timestamp;
  deletion_error?: string;
  name: string;
  retention_days: number;
  created_at: Timestamp;
}

export interface APIKey {
  replaces_id?: string;
  id: string;
  namespace: string;
  name: string;
  role: Role;
  prefix: string;
  created_at: Timestamp;
  last_used_at?: Timestamp;
  revoked_at?: Timestamp;
  expires_at?: Timestamp;
}

export interface CreateAPIKeyRequest {
  expires_at?: Timestamp;
  name: string;
  role: Role;
}

/** Holds the key itself. It is shown only once. */
export interface CreateAPIKeyResponse {
  id: string;
  key: string;
}

export interface WhoAmI {
  policy?: AccessRole;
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
  execution_timeout?: Duration;
  run_timeout?: Duration;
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
  "WorkflowTimedOut",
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
  "storage_active_byte_hours",
  "storage_retained_byte_hours",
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

// ---- namespace limits (sdk/api/types.go, docs/concepts/namespace-limits.md) ----

/** Per-namespace limits on new runs. null = no limit. */
export interface NamespaceLimits {
  /** External starts per second, shared by every server replica. */
  max_start_rate: number | null;
  /** Starts allowed at once; null = one second of max_start_rate. Needs max_start_rate. */
  start_burst: number | null;
  /** QUEUED + RUNNING (including BLOCKED) runs. */
  max_open_runs: number | null;
  /** Postgres bytes, from the hourly storage measurement (a soft limit). */
  max_storage_bytes: number | null;
}

export interface NamespaceLimitsStatus {
  namespace: string;
  limits: NamespaceLimits;
  open_runs: number;
  storage_bytes?: number | null;
  storage_measured_at?: Timestamp | null;
  /** Starts refused today (UTC) by error code. */
  starts_rejected_today?: Partial<Record<NamespaceLimitCode, number>>;
}

export type NamespaceLimitCode = "NAMESPACE_START_RATE_LIMITED" | "NAMESPACE_OPEN_RUNS_LIMIT" | "NAMESPACE_STORAGE_LIMIT";

export interface RecountOpenRunsResponse {
  before: number;
  after: number;
}

// ---- schedule backfill (sdk/api/workflow_ops.go) ----

export type BackfillStatus = "RUNNING" | "COMPLETED" | "CANCELED";

/** The most fire times one backfill may cover. */
export const MAX_BACKFILL_FIRES = 1000;

export interface BackfillRequest {
  start_at: Timestamp;
  /** Must not be in the future. */
  end_at: Timestamp;
  /** 1..100, default 1 (one after another). */
  max_concurrent?: number;
  /** Default true: fire times that already have a run are skipped. */
  skip_existing?: boolean;
  request_id?: string;
  /** Must equal the preview's will_start, or the server answers 409. */
  expected_count?: number;
  note?: string;
}

export interface BackfillFire {
  scheduled_for: Timestamp;
  workflow_id: string;
  action: "START" | "SKIP" | (string & {});
  existing_run_id?: string;
  /** e.g. COMPLETED, RUNNING, ARCHIVED. */
  existing_status?: string;
}

export interface BackfillPreview {
  fires: BackfillFire[];
  total: number;
  will_start: number;
  will_skip: number;
  /** Set when a RUNNING backfill of this schedule covers part of the range; starting would 409. */
  overlapping_backfill?: string;
}

export interface Backfill {
  id: string;
  schedule_id: string;
  start_at: Timestamp;
  end_at: Timestamp;
  max_concurrent: number;
  skip_existing: boolean;
  status: BackfillStatus | (string & {});
  /** Fire times up to here are handled. */
  cursor_at?: Timestamp;
  total: number;
  started: number;
  skipped: number;
  /** Backfill runs still open. */
  open: number;
  note?: string;
  created_by?: string;
  created_at: Timestamp;
  finished_at?: Timestamp;
}

export interface ListBackfillsResponse {
  backfills: Backfill[];
}

// ---- search and bulk operations (sdk/api/search.go) ----

export type SearchOrder = "created_desc" | "created_asc" | "closed_desc";

/** The most runs a search or bulk preview counts exactly; more shows as "100000+". */
export const SEARCH_COUNT_CAP = 100_000;

/** Selects runs. Empty fields match everything. Search sends it as query parameters, bulk as JSON. */
export interface RunFilter {
  /** Any of these; may include BLOCKED. */
  status?: string[];
  type?: string[];
  queue?: string;
  id_prefix?: string;
  run_id?: string;
  /** Runs whose tags have all of these values. Keys may contain dots (sutra.backfill). */
  tags?: Record<string, string>;
  created_after?: Timestamp;
  created_before?: Timestamp;
  closed_after?: Timestamp;
  closed_before?: Timestamp;
  schedule_id?: string;
  parent_run_id?: string;
  concurrency_key?: string;
  has_task_error?: boolean;
}

export interface SearchRunsResponse {
  runs: Run[];
  /** Cursor for the next page; empty on the last page. */
  next?: string;
  /** Set when count=true: total matches, at most SEARCH_COUNT_CAP. */
  count?: number;
  count_capped?: boolean;
}

export type BulkAction = "cancel" | "terminate" | "signal";
export type BulkStatus = "PENDING" | "RUNNING" | "COMPLETED" | "CANCELED" | "FAILED";
export type BulkItemStatus = "PENDING" | "SUCCEEDED" | "SKIPPED" | "FAILED";

export const BULK_LIMITS = {
  maxRunIds: 1000,
  defaultMaxRuns: 10_000,
  hardMaxRuns: 100_000,
  defaultRate: 50,
  maxRate: 1000,
  minRate: 0.1,
} as const;

export interface BulkPreviewRequest {
  action: BulkAction;
  filter?: RunFilter;
  run_ids?: string[];
}

/** With a filter only open runs count; with run_ids every listed run counts (closed ones are SKIPPED). */
export interface BulkPreviewResponse {
  count: number;
  count_capped?: boolean;
  /** The first 20. */
  runs: Run[];
}

export interface CreateBulkOperationRequest {
  action: BulkAction;
  filter?: RunFilter;
  run_ids?: string[];
  reason: string;
  signal?: { name: string; payload?: unknown };
  request_id: string;
  /** Required with a filter; a different live count answers 409. */
  expected_count?: number;
  max_runs?: number;
  rate?: number;
}

export interface BulkOperation {
  id: string;
  namespace: string;
  action: BulkAction | (string & {});
  filter?: RunFilter;
  run_ids?: string[];
  reason: string;
  signal_name?: string;
  status: BulkStatus | (string & {});
  total: number;
  succeeded: number;
  skipped: number;
  failed: number;
  pending: number;
  rate: number;
  max_runs: number;
  created_by: string;
  canceled_by?: string;
  request_id: string;
  created_at: Timestamp;
  started_at?: Timestamp;
  finished_at?: Timestamp;
}

export interface CreateBulkOperationResponse {
  operation: BulkOperation;
  /** False when an earlier call with the same request_id created it. */
  created: boolean;
}

export interface BulkOperationsResponse {
  operations: BulkOperation[];
  next?: string;
}

export interface BulkItem {
  seq: number;
  run_id: string;
  workflow_id: string;
  status: BulkItemStatus | (string & {});
  error?: string;
  done_at?: Timestamp;
}

export interface BulkItemsResponse {
  items: BulkItem[];
  next?: string;
}
