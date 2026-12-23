# Database (Postgres)

Postgres is the only place Sutra keeps state. Every change happens in one transaction. The numbered SQL files in `migrations/` define the schema. Almost all SQL lives in `internal/store/`. The one exception is the `LISTEN` connection in `internal/matcher/`, which wakes waiting workers.

Phase 1 made four tables. Phase 2 adds two more (`concurrency_groups` and `queues`) and new columns on `runs`, `steps` and `signals`. Phase 3 adds four more (`namespaces`, `api_keys`, `schedules`, `archived_runs`) and a `schedule_id` column on `runs`. Later migrations add namespace identity (`0023`), usage identity (`0024`) and metadata timestamps (`0025`). A table named `schema_migrations` is made by the migration runner.

## Locking rule

From the package comment in `internal/store/db.go`:

> A transaction that changes a run's state locks the run row first, then its task rows, then its step rows. Background loops lock runs with SKIP LOCKED so they never wait. Claims and heartbeats touch only a task row (then its step), never a run row.

Why it matters: if every transaction locks in the same order, two transactions cannot wait on each other forever (a deadlock). Background loops (timers, reaper) use `SKIP LOCKED`. They skip runs that another replica is working on, and try again next time.

If Postgres still reports a deadlock (`40P01`) or a serialization failure (`40001`), Sutra retries the transaction up to 4 times.

## `runs`

One row per workflow run. A run is one execution of a workflow ID.

| Column | Type | Meaning |
|---|---|---|
| `run_id` | uuid, primary key | A time-ordered UUID (version 7) made by the server. Older runs keep their random (version 4) IDs. Both kinds work everywhere. |
| `ns` | text | Namespace (for example `default`) |
| `workflow_id` | text | Your workflow ID |
| `workflow_type` | text | Name of the workflow function, for example `OrderWorkflow` |
| `queue` | text | Queue saved for the run, including any build suffix from `BuildQueue` |
| `status` | text | `QUEUED`, `RUNNING`, `COMPLETED`, `FAILED`, `CANCELED`, `TERMINATED` or `CONTINUED_AS_NEW` |
| `request_id` | text, optional | The start call's `request_id`. Used to make start calls safe to retry. |
| `input` | bytea | The workflow input, as JSON bytes |
| `result` | bytea | The output, once `COMPLETED` |
| `error` | jsonb | Why the run `FAILED` or was `TERMINATED` (`type`, `message`, `non_retryable`) |
| `task_error` | jsonb | The last workflow-task error. The run stays `RUNNING` while it is set. Cleared when a task succeeds. |
| `created_at` | timestamptz | When the run started |
| `updated_at` | timestamptz | When the row last changed |
| `closed_at` | timestamptz | When the run closed (null while `RUNNING` or `QUEUED`) |
| `replay_attempts` | jsonb, optional | Workflow task number to successful attempt number, stored only for attempts above 1. |
| `task_count` | int | Workflow tasks finished so far. The next task's number is this + 1. |
| `parent_run_id` | uuid, optional | Child runs: the parent run |
| `parent_seq` | int, optional | Child runs: the parent's step seq for this child |
| `parent_close_policy` | text, optional | Child runs: `TERMINATE`, `REQUEST_CANCEL` or `ABANDON` |
| `tags` | jsonb | Search tags. Default `{}`. |
| `state` | bytea, optional | The last value saved with `SetState` |
| `versions` | jsonb | `GetVersion` choices: change ID to version. Default `{}`. |
| `concurrency_key` | text, optional | The concurrency group of the run |
| `priority` | int | Higher starts first among `QUEUED` runs of a group. Default 0. |
| `continued_from` | uuid, optional | The run this one continued (continue-as-new) |

Indexes:

| Index | Columns | Rule | Used for |
|---|---|---|---|
| `runs_open_workflow_id` | `(ns, workflow_id)` | **Unique**, only where `status` is `RUNNING` or `QUEUED` | Makes sure only one open run exists per workflow ID |
| `runs_by_workflow_id` | `(ns, workflow_id, created_at DESC)` | | Finding the newest run of a workflow ID |
| `runs_queued` | `(ns, concurrency_key, priority DESC, created_at)` | Only where `QUEUED` | Picking the next queued run of a group |
| `runs_group_running` | `(ns, concurrency_key)` | Only where `RUNNING` and a key is set | Counting running runs in a group |
| `runs_open_children` | `(parent_run_id)` | Only where a parent is set and the run is open | Closing children when a parent closes |
| `runs_tags` | `tags` (GIN) | | Searching by tags |

## `steps`

The journal. One row per durable call a workflow makes (activity, timer, local step, or signal).

| Column | Type | Meaning |
|---|---|---|
| `run_id` | uuid | The run. Deleted with the run (`ON DELETE CASCADE`). |
| `seq` | int | The call's sequence number in the run: 1, 2, 3, ... |
| `kind` | text | `activity`, `timer`, `local`, `signal` or `child` |
| `name` | text | Activity name, timer name (`timer`), local step name, signal name, or child workflow type |
| `status` | text | `SCHEDULED`, `STARTED`, `COMPLETED`, `FAILED` or `CANCELED` |
| `input` | bytea | Activity input |
| `output` | bytea | Result: activity output, local step output, timer (none), or the signal payload |
| `error` | jsonb | Last error. For an activity that is retrying, this is the last failed attempt. |
| `options` | jsonb | Activity options: queue, timeouts, retry policy |
| `attempt` | int | Attempt number of the current or last try. 0 before the first claim. |
| `heartbeat` | bytea | Details from the last heartbeat |
| `last_heartbeat_at` | timestamptz | Time of the last heartbeat |
| `fire_at` | timestamptz | Timers only: when the timer fires |
| `signal_id` | bigint | Signal steps only: the `signals.id` that was received |
| `scheduled_at` | timestamptz | When the call was journaled. Used for `ScheduleToClose`. |
| `started_at` | timestamptz | When the current attempt started |
| `closed_at` | timestamptz | When the step finished (`COMPLETED`, `FAILED` or `CANCELED`) |
| `scheduled_task` | int | Workflow task that added this step to the journal. Zero means the task number was never recorded. |
| `cancel_task` | int, optional | Workflow task that first issued a cancellation for this step. Null when there is no recorded workflow cancellation. |
| `seen_task` | int, optional | The workflow task number that first saw this step's result. Keeps replay in order. |
| `cancel_requested` | boolean | An activity was asked to cancel (it learns on its next heartbeat) |
| `child_run_id` | uuid, optional | Child steps: the child run's ID |

Primary key: `(run_id, seq)`. Each seq exists once per run. A second write with the same seq fails with `409 CONFLICT`.

## `tasks`

The work queue. A row exists only while there is work to hand out, or work in progress. When the work is done, the row is deleted. Timer rows are deleted when they fire.

| Column | Type | Meaning |
|---|---|---|
| `id` | bigserial, primary key | Task ID. Sent to workers as `task_id`. |
| `ns` | text | Namespace |
| `queue` | text | Queue name. Empty (`''`) for timers, because the server fires them. |
| `kind` | text | `workflow`, `activity` or `timer` |
| `run_id` | uuid | The run. Deleted with the run. |
| `seq` | int | The step's seq. 0 for workflow tasks. |
| `ready_at` | timestamptz | The task can be claimed from this time on. Used for timers and retry waits. |
| `attempt` | int | Try number of this task. Starts at 1. Goes up on each failure. |
| `rerun` | boolean | Set when something new happened while a workflow task was leased. The task runs again after the current worker finishes. |
| `lease_token` | uuid, optional | The fencing token. Null when the task is not leased. |
| `lease_owner` | text, optional | Worker identity that holds the lease (for debugging) |
| `lease_expires_at` | timestamptz, optional | When the lease runs out. The reaper looks at this. |
| `schedule_deadline` | timestamptz, optional | Absolute activity deadline anchored to the original step scheduling time. Survives retries and lease releases. |
| `attempt_deadline` | timestamptz, optional | Activities: end of this attempt, capped by the overall deadline |
| `heartbeat_ms` | bigint, optional | Activities: heartbeat timeout in milliseconds. Null if none. |
| `claimed_at` | timestamptz, optional | When the current or last attempt started. Shown as the start time in events and pending activities. |
| `last_worker` | text, optional | Worker that ran the last attempt. `lease_owner` is cleared on a retry, so this keeps the name. |
| `last_attempt_at` | timestamptz, optional | When the last failed attempt ended. The next try starts at `ready_at`. |
| `created_at` | timestamptz | When the row was made |

Indexes:

| Index | Columns | Rule | Used for |
|---|---|---|---|
| `tasks_one_workflow_task` | `(run_id)` | **Unique**, only where `kind = 'workflow'` | At most one workflow task per run |
| `tasks_one_per_step` | `(run_id, seq)` | **Unique**, only where `kind <> 'workflow'` | At most one activity or timer task per step |
| `tasks_due_timers` | `(ready_at) INCLUDE (run_id)` | Only timer rows | Find the next batch of due timers |
| `tasks_ready` | `(ns, queue, kind, ready_at)` | Only where `lease_token IS NULL` | Finding the next ready task to claim |
| `tasks_next_expiry` | `LEAST(lease_expires_at, schedule_deadline)` | Only non-null effective deadlines | Reaping queued and running tasks in deadline order |
| `tasks_leased_by_queue` | `(ns, queue, kind)` | Only where `lease_token IS NOT NULL` | Counting running activities for queue limits |
| `tasks_run_id` | `(run_id)` | | Closing runs and checking cascades during archival |

Claiming uses `FOR UPDATE SKIP LOCKED`. So many workers can claim at once, and no two get the same task.

## `signals`

The mailbox. One row per signal sent to a run.

| Column | Type | Meaning |
|---|---|---|
| `id` | bigserial, primary key | Signal ID. Gives the order: lower IDs were sent first. |
| `run_id` | uuid | The run it was sent to. Deleted with the run. |
| `name` | text | Signal name, for example `approve` |
| `payload` | bytea | The payload, as JSON bytes |
| `request_id` | text, optional | The request's `request_id`. Used to store a retried send only once. |
| `consumed_seq` | int, optional | The seq of the journal step that received it. Null while unread. |
| `seen_task` | int, optional | The workflow task number that first saw this signal |
| `created_at` | timestamptz | When the signal arrived |

Indexes:

| Index | Columns | Rule | Used for |
|---|---|---|---|
| `signals_unconsumed` | `(run_id, id)` | Only where `consumed_seq IS NULL` | Finding unread signals in order |
| `signals_by_run` | `(run_id, id)` | | All signals of a run, in order. Added in migration 0011. Every workflow task and run summary reads them this way, so without it each read scanned the whole table. |
| `signals_request_id` | `(run_id, request_id)` | **Unique**, only where `request_id IS NOT NULL` | Dropping duplicate sends |

When a workflow receives a signal, `consumed_seq` is set in the same transaction that writes the journal step. The update only happens if `consumed_seq` is still null. So a signal is received only once.

## `concurrency_groups`

Limits for concurrency groups. A run with a `concurrency_key` counts against its group. A group with no row has no limit.

| Column | Type | Meaning |
|---|---|---|
| `namespace_id` | bigint | Namespace ID |
| `created_at` | timestamptz, optional | Creation time if known |
| `ns` | text | Namespace |
| `key` | text | The group key, for example `batch:acme` |
| `max_running` | int | Max runs of the group in `RUNNING` at once. 0 or more. |
| `updated_at` | timestamptz | When the limit last changed |

Primary key: `(namespace_id, key)`. The pair `(ns, key)` remains unique.

## `queues`

Limits for activity tasks on a queue. A queue with no row has no limits.

| Column | Type | Meaning |
|---|---|---|
| `namespace_id` | bigint | Namespace ID |
| `created_at` | timestamptz, optional | Creation time if known |
| `ns` | text | Namespace |
| `name` | text | Queue name |
| `max_running` | int, optional | Max activity tasks leased at once. Null means no limit. |
| `max_rate` | double, optional | Max activity tasks started per second. Null means no limit. |
| `burst` | int | Token bucket size for `max_rate`. Default 1. |
| `tokens` | double | Tokens left in the bucket at `tokens_at` |
| `tokens_at` | timestamptz | When `tokens` was last updated |
| `paused` | boolean | `true` stops new activity starts on this queue |
| `updated_at` | timestamptz | When the limits last changed |

Primary key: `(namespace_id, name)`. The pair `(ns, name)` remains unique.

## `namespaces`

One row per namespace. Made on first use, or by the migration for namespaces that already had runs.

| Column | Type | Meaning |
|---|---|---|
| `id` | bigint, primary key | Generated identity. Use it for internal joins. |
| `name` | text, unique | Stable namespace name, for example `billing` |
| `retention_days` | int | Days a closed run stays in Postgres before it is archived. Default 30. Must be 1 or more. |
| `created_at` | timestamptz | When it was made |
| `updated_at` | timestamptz | Last configuration or deletion update |

The migration also adds a row named `default`.

## `api_keys`

API keys. Only a SHA-256 hash of each key is stored. The key itself is shown once, when it is created.

| Column | Type | Meaning |
|---|---|---|
| `namespace_id` | bigint, optional | NULL for global keys only |
| `updated_at` | timestamptz | Latest known update |
| `id` | uuid, primary key | Key ID, used to revoke it |
| `ns` | text | Namespace name. A global admin key uses `*`. |
| `name` | text | A label, for example `invoice-service` |
| `role` | text | Built-in role or namespace-local custom role |
| `prefix` | text | The first characters of the key, so people can recognise it in lists |
| `hash` | bytea, unique | SHA-256 of the key. Verified on the primary before authorizing each request from beta.4. |
| `created_at` | timestamptz | When it was made |
| `last_used_at` | timestamptz, optional | Last time it was used. Updated about once per cache period, not on every call. |
| `replaces_id` | uuid, optional | ID of the source credential. Each key permits one unrevoked replacement. |
| `expires_at` | timestamptz, optional | Migration 0031. Null means no expiry. |
| `revoked_at` | timestamptz, optional | Set when revoked. A revoked key is rejected. |

Index: `api_keys_ns (ns, created_at DESC)`.

## Access policy migration 0031 (beta.4)

Back up PostgreSQL and object data. Resolve pending deletions and stop all old replicas before upgrading. Older cleanup workers ignore deadlines and older key readers ignore expiry. Before rollback, resolve pending deletions and revoke expiring and reader keys. Older servers cannot enforce the new policy.

The namespace columns `deletion_protected` and `recovery_days` default to true and seven. Each new request fixes a `deletion_id` and `purge_after`. The cleanup worker records `purge_started_at` before removing files. Jobs inherited from beta.3 are already irreversible.

The `security_events` table records committed key creation, revocation, deletion policy changes, deletion requests, retries and cancellations. These events survive namespace cleanup. Inspect by namespace and descending ID. The actor is the key UUID, or zero UUID with authentication off. Keep database access restricted. Export to protected storage and define a retention policy. There is no automatic pruning or tamper-proof external storage. Failed authorization attempts go to the server log.

## Scoped roles migration 0032 (beta.4)

The `access_roles` table has a primary key on namespace and role name. It stores the fixed permissions, queues and workflow types as JSON. Assignment and replacement lock the active definition before creating a key. Retirement marks the definition retired and revokes matching keys atomically. Names remain reserved until namespace cleanup. The security history survives cleanup. Revoke viewer and custom keys before reverting to an older server.

## `schedules`

One row per schedule. The scheduler reads the rows that are due.

| Column | Type | Meaning |
|---|---|---|
| `ns`, `id` | text | Namespace name and schedule ID. The pair remains unique. |
| `namespace_id` | bigint | Primary key together with `id`. |
| `spec` | jsonb | Cron or interval, timezone, jitter, start and end times |
| `overlap` | text | `SKIP` (default), `BUFFER_ONE`, `ALLOW_ALL`, `CANCEL_OTHER` or `TERMINATE_OTHER` |
| `catchup_ms` | bigint | Catch-up window in milliseconds. Default 1 hour. |
| `paused` | boolean | `true` stops fires |
| `note` | text | Why it was paused, or any note you add. A bad spec found at fire time writes `paused by Sutra: ...` here. |
| `action` | jsonb | What each fire starts: workflow type, queue, input, tags, concurrency key, priority |
| `next_nominal_at` | timestamptz | Next fire time (the one used in the workflow ID) |
| `next_fire_at` | timestamptz | When that fire actually starts (nominal time plus jitter) |
| `last_fire_at` | timestamptz | When the last run was started |
| `last_workflow_id` | text | Workflow ID of the last run |
| `buffered` | int | `BUFFER_ONE` only: 1 when a fire waits for the open run to finish |
| `fires_total` | bigint | Runs started, including manual triggers |
| `skipped_total` | bigint | Fires not started (overlap, or missed beyond the catch-up window) |
| `created_at`, `updated_at` | timestamptz | When it was made and last changed |

Indexes:
- `schedules_due (next_fire_at)` where not paused and next fire is set. The scheduler uses it.
- `schedules_buffered (ns, id)` where `buffered > 0`.

## `archived_runs`

An index of runs moved to GCS. One row per archived run. The archive file itself is in GCS. See [Retention and archive](../concepts/retention-and-archive.md).

| Column | Type | Meaning |
|---|---|---|
| `run_id` | uuid, primary key | The archived run |
| `ns`, `workflow_id` | text | Where the run was |
| `workflow_type` | text | Workflow type |
| `status` | text | Final status |
| `created_at`, `closed_at` | timestamptz | When it started and closed |
| `object` | text, optional | GCS object name. An empty value on a legacy row means an earlier version deleted the run without an archive copy. |
| `parquet_object` | text, optional | Queryable Parquet object. Earlier JSON-only archives have a null value. |
| `archived_at` | timestamptz | When it was archived |

Index: `archived_runs_wid (ns, workflow_id, closed_at DESC)`. Used by `GET .../workflows/{wid}/archived`.


## `run_events`

The event history: one row per event that happened to a run. Added by migration `0008_events_usage.sql`. See [Event history](../concepts/event-history.md).

Each event is written in the same transaction as the change it describes.

| Column | Type | Meaning |
|---|---|---|
| `run_id` | uuid | The run. Deleted with the run (`ON DELETE CASCADE`). |
| `id` | bigint | Global ID from the sequence `run_events_id_seq`. Sorting by `id` gives the order things happened. |
| `at` | timestamptz | When the event was written (database clock) |
| `type` | text | Event name, for example `ActivityAttemptFailed` |
| `seq` | int, optional | The journal step the event is about. Null when it is about the run itself. |
| `attempt` | int, optional | The attempt or task number, where it applies |
| `worker` | text, optional | The worker that did the work |
| `details` | jsonb, optional | Small facts only (ids, sizes, errors). Never payloads. Errors are cut to 2 KB. |

Primary key: `(run_id, id)`.

The run's event number (`number` in the API, 1 to N) is not stored. The API counts it when it reads the events.

## `usage_daily`

Daily usage counts per namespace. Added by `0008_events_usage.sql`. Each server adds its in-memory counts here in one upsert every `SUTRA_USAGE_FLUSH_INTERVAL`. See [Usage](../concepts/usage.md).

| Column | Type | Meaning |
|---|---|---|
| `namespace_id` | bigint | Namespace ID |
| `ns` | text | Namespace |
| `day` | date | The UTC day the counts belong to |
| `metric` | text | Metric name, for example `activity_attempts` |
| `value` | bigint | Count for that day. Default 0. |

Primary key: `(namespace_id, day, metric)` after migration 0024; `(ns, day, metric)` remains a unique compatibility key. Rows are deleted when the namespace is deleted.

## `namespace_storage`

The latest storage measurement per namespace. Added by `0008_events_usage.sql`. Measured every `SUTRA_STORAGE_INTERVAL` by one server at a time. See [Usage](../concepts/usage.md#storage).

| Column | Type | Meaning |
|---|---|---|
| `ns` | text, unique | Namespace name |
| `namespace_id` | bigint, primary key | Namespace ID |
| `measured_at` | timestamptz | When this measurement was made |
| `open_runs` | bigint | Runs that are still open |
| `closed_runs` | bigint | Closed runs still in Postgres (not archived yet) |
| `active_bytes` | bigint | Space used by open runs: run, steps, signals and events |
| `retained_bytes` | bigint | Space used by closed runs still in Postgres |
| `events` | bigint | Number of history events |

Each measurement replaces the row. Rows are deleted when the namespace is deleted.

## Storage totals migration 0033 (beta.6)

These tables let a [storage measurement](../concepts/usage.md#storage) read each finished run once. They are internal.

| Table | Meaning |
|---|---|
| `closed_run_storage` | One row per namespace: the number, size and events of the finished runs measured so far, and the position (`closed_through`, `run_through`) reached |
| `closed_run_deletions` | One row per finished run deleted since the last measurement, with its size. The next measurement subtracts it and removes the row |

The trigger `runs_record_closed_delete` writes `closed_run_deletions` in the same transaction that deletes the run. The function `sutra_run_size(run_id)` calculates a run's size. The migration only adds objects. Creating the trigger blocks run writes for a moment.

Servers on beta.5 can run at the same time during the upgrade. If you go back to beta.5, `closed_run_deletions` grows with every archived run until you upgrade again. With `SUTRA_STORAGE_INTERVAL=0`, a server clears both tables once nothing has been measured for 7 days.

## Changes to `runs`

- `schedule_id` (text, optional): the schedule that started the run. Set only for scheduled runs.
- Index `runs_by_schedule (ns, schedule_id, created_at DESC)`, for scheduled runs only.
- Index `runs_closed_at (ns, closed_at)`, for closed runs only. The archiver used it to find runs past retention. Migration 0010 dropped it (see below).

### Migration 0009: deadlines and backfills

File: `migrations/0009_deadlines_backfill.sql`. It adds five columns to `runs`:

| Column | Type | Meaning |
|---|---|---|
| `deadline` | timestamptz, optional | The run closes as `TIMED_OUT` at this time. It is the earlier of `execution_deadline` and the run timeout. |
| `execution_deadline` | timestamptz, optional | The deadline for the whole workflow. Kept across continue-as-new. |
| `run_timeout_ms` | bigint, optional | The run timeout in milliseconds. Each continue-as-new run gets a fresh one. |
| `scheduled_for` | timestamptz, optional | For schedule and backfill runs: the fire time this run stands for. |
| `backfill_id` | uuid, optional | Set for runs started by a backfill. |

New indexes on `runs`:
- `runs_due_deadline (deadline)`: only rows with a deadline, and only `RUNNING` or `QUEUED`. The timer loop uses it to find runs that are due.
- `runs_open_backfill (backfill_id)`: only rows with a backfill, and only `RUNNING` or `QUEUED`.

New table `schedule_backfills`: one row per backfill.

| Column | Type | Meaning |
|---|---|---|
| `namespace_id` | bigint | Namespace ID |
| `updated_at` | timestamptz | Latest known update |
| `id` | uuid, primary key | The backfill ID |
| `ns`, `schedule_id` | text | The namespace and schedule |
| `start_at`, `end_at` | timestamptz | The range. Both included. |
| `max_concurrent` | int | At most this many backfill runs open at once |
| `skip_existing` | boolean | Default true. Fire times with a run are skipped. |
| `status` | text | `RUNNING`, `COMPLETED` or `CANCELED` |
| `cursor_at` | timestamptz, optional | Fire times up to here are handled |
| `total` | int | Fire times in the range |
| `started`, `skipped` | int | Counts so far. Default 0. |
| `request_id` | text | Makes create safe to retry. Unique with `ns` and `schedule_id`. |
| `note` | text | Short note, default empty |
| `created_by` | text | Who created it, default empty |
| `created_at` | timestamptz | Default now() |
| `finished_at` | timestamptz, optional | Set when the backfill ends |

Indexes on `schedule_backfills`:
- `schedule_backfills_active (created_at)`: only `RUNNING` rows. The scheduler loop reads it.
- `schedule_backfills_by_schedule (ns, schedule_id, created_at DESC)`: for the list route.

See [Timeouts and deadlines](../concepts/timeouts-and-deadlines.md) and [Schedules](../concepts/schedules.md#backfill).

### Migration 0010: search indexes and bulk operations

File: `migrations/0010_search_bulk.sql`. It adds indexes for [search](../concepts/search-and-bulk-operations.md) and two tables for [bulk operations](../concepts/search-and-bulk-operations.md#bulk-operations).

Search indexes on `runs`. Each list is sorted by `(time, run_id)`, so a cursor can resume exactly where the last page ended. The runs search indexes are built by migration 0011 (see below), not here, so they do not block writes on a big database.

| Index | Columns | Rule | Used for |
|---|---|---|---|
| `runs_search_created` | `(ns, created_at DESC, run_id DESC)` | | Newest and oldest runs |
| `runs_search_type` | `(ns, workflow_type, created_at DESC, run_id DESC)` | | Runs of one type |
| `runs_search_type_status` | `(ns, workflow_type, status, created_at DESC, run_id DESC)` | | Type and status together, such as failed runs of type X |
| `runs_search_queue` | `(ns, queue, created_at DESC, run_id DESC)` | | Runs in one queue |
| `runs_search_status` | `(ns, status, created_at DESC, run_id DESC)` | | Runs with one status |
| `runs_search_closed` | `(ns, closed_at DESC, run_id DESC)` | Only where `closed_at` is set | Recently closed runs |
| `runs_search_wid_prefix` | `(ns, workflow_id text_pattern_ops)` | | Workflow IDs that start with a prefix |
| `runs_search_parent` | `(parent_run_id, created_at DESC)` | Only where a parent is set | Children of a run |
| `runs_search_ckey` | `(ns, concurrency_key, created_at DESC)` | Only where a key is set | Runs in a concurrency group |
| `runs_search_task_error` | `(ns, created_at DESC, run_id DESC)` | Only where `task_error` is set | Runs with a failed workflow task |

Dropped indexes:
- `runs_by_status`: replaced by `runs_search_status`.
- `runs_closed_at`: replaced by `runs_search_closed`.

New table `bulk_operations`: one row per bulk cancel, terminate or signal.

| Column | Type | Meaning |
|---|---|---|
| `namespace_id` | bigint | Namespace ID |
| `updated_at` | timestamptz | Latest known update |
| `id` | uuid, primary key | The operation ID |
| `ns` | text | Namespace |
| `action` | text | `cancel`, `terminate` or `signal` |
| `filter` | jsonb, optional | The search filter used. Null when `run_ids` was given. |
| `run_ids` | uuid[], optional | The explicit run IDs. Null when a filter was used. |
| `reason` | text | Free text. Default empty. |
| `signal_name`, `signal_payload` | text, bytea, optional | For `signal`. The payload is inline or a GCS reference. |
| `signal_bytes` | bigint, optional | Original JSON size for bulk signals, added in migration 0030. Older writers leave it null. |
| `status` | text | `PENDING`, `RUNNING`, `COMPLETED`, `CANCELED` or `FAILED` |
| `total` | int | Items in the snapshot |
| `succeeded`, `skipped`, `failed` | int | Final counts, written when the operation ends |
| `rate` | double | Max items per second, all replicas together. Must be above 0. |
| `next_batch_at` | timestamptz | Rate limit: the next batch may start at this time |
| `max_runs` | int | The limit set when the operation was created |
| `created_by` | text | API key name |
| `canceled_by` | text, optional | API key name that canceled it |
| `request_id` | text | Unique per namespace. The same ID returns the same operation. |
| `created_at`, `started_at`, `finished_at` | timestamptz | When it was created, started and ended |

Indexes on `bulk_operations`:
- `bulk_operations_active (created_at)`: only `PENDING` and `RUNNING` rows. Workers read it.
- `bulk_operations_by_ns (ns, created_at DESC, id DESC)`: for the list route.
- Unique `(ns, request_id)`.

New table `bulk_operation_items`: one row per run in an operation's snapshot. A worker claims an item with `FOR UPDATE SKIP LOCKED` and finishes it in the same transaction that acts on the run. So each run is handled once, even with many replicas and restarts.

| Column | Type | Meaning |
|---|---|---|
| `op_id` | uuid | The operation. Deleted with it (`ON DELETE CASCADE`). |
| `seq` | int | Snapshot order, oldest run first |
| `run_id` | uuid | The exact run to act on |
| `workflow_id` | text | For display |
| `status` | text | `PENDING`, `SUCCEEDED`, `SKIPPED` or `FAILED` |
| `error` | text | Why it was skipped or failed. Default empty. |
| `attempts` | int | Failed tries. The item is `FAILED` after 3. |
| `retry_at` | timestamptz, optional | After a failed try: not claimed again before this time |
| `done_at` | timestamptz, optional | When it finished |

Keys and indexes on `bulk_operation_items`:
- Primary key `(op_id, seq)`. Unique `(op_id, run_id)`, so a run is in a snapshot once.
- `bulk_items_pending (op_id, seq)`: only `PENDING` rows. Workers read it.
- `bulk_items_by_status (op_id, status, seq)`: for the items list route.

See [Search and bulk operations](../concepts/search-and-bulk-operations.md) and [HTTP API: Bulk operations](http-api.md#bulk-operations).

### Migration 0011: concurrent indexes

File: `migrations/0011_concurrent_indexes.sql`. It builds the indexes on big tables without blocking writes. It holds the runs search indexes (moved out of 0010) and `signals_by_run` (see the `signals` table above).

It starts with the line `-- sutra:no-transaction`, so its statements run one by one, outside a transaction. `CREATE INDEX CONCURRENTLY` cannot run inside a transaction. Every statement uses `IF [NOT] EXISTS`, so the file can run again safely if the process stops half way.

If an earlier build was interrupted, Postgres leaves the index marked `INVALID`. The runner drops such an index and builds it again. A unit test checks that a no-transaction file only uses the statements that are allowed.

## Namespace limits

Added by `0015_namespace_limits.sql`. See [Namespace limits](../concepts/namespace-limits.md).

**New columns on `namespaces`.** `NULL` means no limit.

| Column | Type | Meaning |
|---|---|---|
| `max_start_rate` | double precision | External starts per second. Must be above 0. |
| `start_burst` | integer | Starts allowed at once. Must be at least 1. Default: one second of the rate. |
| `max_open_runs` | bigint | Most `QUEUED` plus `RUNNING` runs. Must be 0 or more. |
| `max_storage_bytes` | bigint | Most Postgres bytes, from the hourly storage measurement. Must be 0 or more. |

**`namespace_start_buckets`.** The shared token bucket of each limited namespace. One row per namespace.

| Column | Type | Meaning |
|---|---|---|
| `ns` | text, primary key | Namespace |
| `tokens` | double precision | Tokens in the bucket |
| `updated_at` | timestamptz | When the bucket was last changed (database clock) |

**`namespace_open_runs`.** Open-run counter, 16 shard rows per namespace. The count is the sum of the `n` values. A shard can go below zero. Triggers on `runs` keep it up to date at commit. The migration counts the open runs once, and it locks `runs` briefly (`SHARE ROW EXCLUSIVE`) while it does.

| Column | Type | Meaning |
|---|---|---|
| `ns` | text | Namespace (part of the key) |
| `shard` | smallint | `0` to `15` (part of the key) |
| `n` | bigint | This shard's part of the count |

Both tables' rows are deleted when the namespace is deleted.

## Payload cleanup

Added by `0016_payload_refs.sql`. See [Payload cleanup](../concepts/payload-cleanup.md) and the [payload reference map](../concepts/payload-cleanup.md#payload-reference-map).

**`payload_refs`.** One row per payload reference. Triggers on `runs`, `steps`, `signals` and `bulk_operations` keep it up to date in the same transaction. Its index `payload_refs_object` is on `object`.

| Column | Type | Meaning |
|---|---|---|
| `src` | smallint | Which column holds the reference (`1` to `8`, see the map) |
| `key` | text | The row: run ID, `<run ID>/<seq>`, signal ID or bulk operation ID |
| `object` | text | The GCS object name |

Primary key: `(src, key)`.

**`payload_orphans`.** Objects with no reference, found by the job. A row starts as a candidate, and is confirmed after the transaction barrier. Only confirmed rows can be deleted.

| Column | Type | Meaning |
|---|---|---|
| `object` | text, primary key | The GCS object name |
| `generation` | bigint | The GCS generation seen. The delete only happens if it still matches. |
| `size_bytes` | bigint | Size of the object |
| `created_at` | timestamptz | Object creation time in GCS |
| `marked_at` | timestamptz | When the job first saw the object with no reference (a candidate) |
| `unreferenced_since` | timestamptz | Empty while the row is a candidate. Set to `marked_at` when the transaction barrier confirms it (`NULL` = candidate). The row is deleted when a reference is written. |
| `deleting_at` | timestamptz | Set just before the GCS delete. While it is set, a new reference to this object fails with `SU001`. |

**`payload_gc_state`.** Progress of the job. One row (`id = 1`), so a pass can stop at its time slice and the next pass continues.

| Column | Type | Meaning |
|---|---|---|
| `id` | int, primary key | Always `1` |
| `backfill_table` | text | Next table to backfill (`runs` at first, `''` when done) |
| `backfill_cursor` | text | Backfill position in that table |
| `backfill_done_at` | timestamptz | When the backfill finished |
| `scan_cursor` | text | Last object name seen in the bucket listing |
| `scan_started_at` | timestamptz | When the current listing started |
| `last_full_scan_at` | timestamptz | When a full listing last finished |
| `updated_at` | timestamptz | Last change |

## Namespace identity and metadata

The SDK still accepts names such as `billing`. Namespace names and IDs are immutable because request hashes, locks and archive paths still use names. Keep using the same name when retrying requests. Execution rows, task leases and event history are unchanged.

Migration 0023 gives queues, concurrency groups, schedules, API keys, bulk operations, schedule backfills and storage measurements a numeric namespace ID. It registers names found only in those tables with default settings. Review these names before upgrading. Global API keys keep a NULL ID. An insert trigger handles older clients that supply only `ns`. A composite foreign key prevents a mismatched ID and name. For example, join `namespace_storage s` to `namespaces n` on `s.namespace_id = n.id`. Old and new writers use the same name-based conflict targets to avoid races during upgrades. Keeping both unique indexes takes extra space.

Migration 0024 applies the same key scheme to daily usage. Usage reporting skips absent or deleting namespaces. Before upgrading, check for metrics without an owner.

```sql
SELECT DISTINCT u.ns FROM usage_daily u
WHERE NOT EXISTS (SELECT FROM namespaces n WHERE n.name = u.ns);
```

If any unowned rows remain after 0023, 0024 rolls back. Earlier migrations stay applied. Verify ownership before restoring a missing namespace or correcting the source data, then rerun the migrator. Do not create a namespace solely to silence this check.

Migration 0025 leaves unknown creation times NULL for existing queues and groups. New records default to database time. For API keys, bulk operations and schedule backfills, the initial update time comes from the latest recorded lifecycle timestamp. Subsequent metadata updates use the database clock. Queue token debits leave the configuration timestamp alone.

**Deployment.** Test a restored backup, check free disk space for rebuilt indexes and WAL, and schedule a maintenance window. Drain writers and run `sutra migrate` before starting the new servers. These migrations hold exclusive locks during backfills and index builds. The lock timeout only bounds the wait to acquire a lock. Large usage tables can take significant time. Verify counts, key scopes, a retried start and a storage reading before resuming traffic. For a binary rollback, keep the migrated schema and use the previous name-based writers. Rehearse a restore separately if you need to revert the schema.

## `schema_migrations`

Made by the migration runner (`internal/store/migrate.go`), not by a migration file.

| Column | Type | Meaning |
|---|---|---|
| `version` | text, primary key | Migration file name without `.sql`, for example `0001_init` |
| `applied_at` | timestamptz | When it ran |

The runner takes a Postgres advisory lock (ID `7233_0001`), so only one process migrates at a time. Each file runs in its own transaction, except a file that starts with `-- sutra:no-transaction`. Those run one statement at a time, outside a transaction (needed for `CREATE INDEX CONCURRENTLY`). Their statements must be safe to run again (`IF [NOT] EXISTS`). An `INVALID` index left by an interrupted build is dropped and built again. Old migration files must not change. Add a new numbered file instead.

## `workflow_request_receipts`

The primary key is a SHA-256 digest of the operation, namespace, workflow ID, and request ID. Each receipt stores the original `run_id`, `started` flag, and namespace for cleanup. Receipts and archive locators let a request or reuse policy find its prior execution after the live journal is deleted. The run insert and archive triggers capture start requests while old and new server versions coexist. New signal-with-start requests persist their receipt in the signal transaction. The namespace deletion transaction clears all receipts for that namespace.

The live run request digest index covers pre-migration rows until they archive. `archived_runs_latest` retrieves the newest archived execution by creation time for the reuse-policy lookup. `runs_open_by_schedule` covers scheduler checks for a schedule’s open executions.

## How migrations take locks

Migration files that run in a transaction take their table locks with a timeout. Each attempt runs with `SET LOCAL lock_timeout` (default `5s`, `DefaultMigrationLockTimeout`).

Why: a migration that waits for a table lock blocks every newer writer of that table behind it. With the timeout, writers wait at most about `lock_timeout`, and then the migration gives up its place.

If a migration gets a lock timeout (`55P03`) or a deadlock (`40P01`), the runner retries it, up to 20 times (`DefaultMigrationAttempts`). The wait starts at 1 second and doubles up to 30 seconds, with jitter. Each retry is logged with the migration name, the attempt number, and the wait.

Migrations `0015` and `0016` take their locks first, in a fixed order (`runs` first), so they cannot wait on each other in a cycle.

## Notes

- Timestamps use `timestamptz`. Sutra uses the database clock (`now()`) for every time that matters, so replicas agree.
- Payloads are `bytea` (raw JSON bytes). Payloads up to `SUTRA_PAYLOAD_INLINE_MAX` (64 KB) are kept inline. Bigger ones go to GCS, and the column holds a reference that starts with a zero byte. See [Payloads and GCS](../concepts/payloads-and-gcs.md).
- When a run closes, its `tasks` rows are deleted. Its `runs`, `steps` and `signals` rows stay until retention passes. Then the archiver writes the run to GCS, adds a row to `archived_runs`, and deletes the run. Its steps and signals go with it (`ON DELETE CASCADE`). See [Retention and archive](../concepts/retention-and-archive.md).

## Migration 0017 and 0018: sticky workers and trace context

Migration `0017` adds five nullable columns. Nothing is rewritten, so it is fast on big tables.

| Table | Column | Meaning |
|---|---|---|
| `runs` | `sticky_worker` | The worker that keeps this run in memory. See [Sticky workers](../concepts/sticky-workers.md). |
| `runs` | `trace_ctx` | Trace context of the run, so its tasks join the same trace. See [Tracing](../concepts/tracing.md). |
| `steps` | `trace_ctx` | Trace context saved on each step, so its activity joins the trace. |
| `tasks` | `sticky_worker` | The worker that must take this task first. |
| `tasks` | `sticky_ready_at` | When other workers may take this task (after the sticky timeout). |

Migration `0018` builds the index `tasks_sticky_ready` with `CREATE INDEX CONCURRENTLY`. It is in a file that starts with `-- sutra:no-transaction`, so writes are not blocked while it builds. See [How migrations take locks](#how-migrations-take-locks).

## Autovacuum (migration 0019)

Autovacuum is Postgres's background cleanup. It removes old row versions that updates and deletes leave behind, and it keeps the planner's statistics current.

Migration `0019` sets these per-table settings with `ALTER TABLE ... SET (...)`. The lock it takes (`SHARE UPDATE EXCLUSIVE`) does not block `INSERT`, `UPDATE` or `DELETE`. It runs with the migration runner's lock timeout and retry. A test with 16 writers and a long open transaction showed the migration took about 16 ms, and the slowest write took 56 ms.

| Table | Settings | Why |
|---|---|---|
| `tasks` | vacuum: scale `0`, threshold `2000`. insert: scale `0`, threshold `5000`. analyze: scale `0`, threshold `5000`. cost delay `0`. | Task rows are added and deleted all the time. A fixed count (not a share of the table size) keeps vacuum running often. Cost delay `0` lets vacuum run at full speed. |
| `runs`, `steps` | vacuum: scale `0.05`. insert: scale `0.05`. analyze: scale `0.02`. fillfactor `90`. | These tables grow and are updated. Fillfactor `90` leaves free room in each page, so updates can stay on the same page. |
| `signals` | vacuum: scale `0.05`. analyze: scale `0.02`. fillfactor `90`. | Same idea as `runs` and `steps`. |
| `run_events`, `workflow_request_receipts` | insert: scale `0.05`. analyze: scale `0.02`. | Rows are only added. The insert setting keeps the table's visibility map fresh. Analyze keeps the planner's numbers current. |
| `payload_refs` | vacuum: scale `0.05`. insert: scale `0.05`. analyze: scale `0.02`. | Reference rows are added and removed. Vacuum clears the removed ones. |
| `usage_daily`, `namespace_storage`, `namespace_open_runs`, `namespace_start_buckets` | vacuum: threshold `200`, scale `0`. cost delay `0`. | Small tables that are updated often. A fixed count of 200 dead rows keeps them clean. |

Fillfactor only affects pages written after the change. Existing pages are not rewritten.

Watch the table health with `sutra_table_tuples{state="dead"}` and `sutra_table_seconds_since_vacuum`. See [Metrics](metrics.md#payload-transfers-sticky-workers-tracing-autovacuum). A value of `-1` for seconds since vacuum means no vacuum since the stats were reset.

## Replay boundaries (migration 0021)

`migrations/0021_replay_boundaries.sql` adds `steps.scheduled_task` and `runs.replay_attempts`. The server records these fields when it saves a workflow task. Old steps keep `scheduled_task=0`, which skips the task-number check during replay. Old runs and history exports can lack an attempt entry, so historical replay uses attempt `1` for those tasks.

### Workflow cancellations (migration 0022)

`migrations/0022_workflow_cancellations.sql` adds `steps.cancel_task` for workflow-issued activity, timer, and child cancellations. It leaves existing rows unchanged. Legacy children with no scheduling task stay unmarked because a repeated cancellation cannot prove when the first request occurred. Without a recorded task number, replay can miss an omitted cancellation.

Deploy the server with both migrations and drain all old server replicas before upgrading SDK workers. Older SDK clients can still submit workflow-task completions without the new replay checks.

---
## Schema hardening (migrations 0026–0029)

These changes keep indexes compact, reject bad values, and add two missing timestamps. All are safe for a rolling deploy.

### Time-ordered run IDs

Run, bulk operation and backfill IDs are UUIDv7. The first 48 bits are the creation time in milliseconds. The rest is random. New IDs go to the right edge of every index that starts with `run_id` (`runs`, `steps`, `run_events`, `tasks`, `signals`), instead of random pages.

Measured with 2 million run IDs: the primary-key index was 60 MB with v7 and 75 MB with v4. Pages were 90% full with v7 and 72% full with v4.

No migration is needed. Old IDs stay valid.

**Note.** The leading characters of a v7 ID are a timestamp. Never use a slice of an ID as a random suffix. API key IDs and payload object names stay random v4.

### New timestamps (migration 0026)

| Table | Column | Meaning |
|---|---|---|
| `workflow_request_receipts` | `created_at` | When the request first arrived. This makes a future receipt-retention rule possible. Receipts are otherwise kept until the namespace is deleted. |
| `usage_daily` | `updated_at` | The last flush. A `touch_metadata` trigger sets it, so older servers' upserts also stamp it. |

Old rows keep `NULL`, because their real time is unknown. This is the same rule as migration 0025: never use the migration date.

Other tables did not get new timestamps. `tasks` already has `created_at`, `claimed_at` and `last_attempt_at`. An `updated_at` would add a write to every claim and heartbeat, the busiest path. `steps` has `scheduled_at`, `started_at` and `closed_at`. `signals` and `run_events` are written once, with a time. `bulk_operation_items` uses its operation's times plus `done_at`. `payload_refs` and `namespace_open_runs` are internal bookkeeping. `payload_orphans` has its own times.

### Value checks (migrations 0027 and 0028)

| Constraint | Table | Allowed values |
|---|---|---|
| `runs_status_known` | `runs` | `QUEUED`, `RUNNING`, `COMPLETED`, `FAILED`, `CANCELED`, `TERMINATED`, `CONTINUED_AS_NEW`, `TIMED_OUT` |
| `archived_runs_status_known` | `archived_runs` | `COMPLETED`, `FAILED`, `CANCELED`, `TERMINATED`, `CONTINUED_AS_NEW`, `TIMED_OUT` |
| `tasks_kind_known` | `tasks` | `workflow`, `activity`, `timer` |
| `steps_kind_known` | `steps` | `activity`, `timer`, `local`, `signal`, `child` |
| `steps_status_known` | `steps` | `SCHEDULED`, `STARTED`, `COMPLETED`, `FAILED`, `CANCELED` |

Migration 0027 adds the checks as `NOT VALID`. New and changed rows are checked right away. The table lock lasts only milliseconds, because existing rows are not scanned.

Migration 0028 runs `VALIDATE` on each check, in its own transaction. This only scans the table. It does not block reads or writes.

If an existing row breaks a rule, 0028 fails with error `23514` and changes nothing. Fix the row, then start the migration again.

**Future rule.** A new status or kind needs a migration that widens the check. Deploy that migration before any server writes the new value.

### Dropped index (migration 0029)

`tasks_leased` had no reader since migration 0006. The lease reaper uses `tasks_next_expiry`, and the workers view uses `tasks_leased_by_queue`. But Postgres still updated `tasks_leased` on every task claim and release. Under load it had 0 scans, while `tasks_ready` had 239,723.

Migration 0029 drops it with `DROP INDEX CONCURRENTLY` in a `-- sutra:no-transaction` file, so writes continue during the drop.

### Tried and not adopted: lz4 compression

We tested lz4 for payload columns on 5,000 JSON payloads of about 13 KB:

| Setting | Write time | Stored size per value | Read time |
|---|---|---|---|
| pglz (default) | 637 ms | 3.2 KB | 127 ms |
| lz4 | 209 ms | 4.6 KB (44% larger) | 115 ms |

lz4 wrote 3 times faster, but stored values were 44% larger. Compact storage matters more, so payload columns keep the default pglz.
