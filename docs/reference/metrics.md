# Metrics and alerts

Sutra exports Prometheus metrics at `GET /metrics` on every server replica. The endpoint is not behind an API key, so keep it inside your network.

Alert rules are in `deploy/prometheus/sutra-alerts.yml`. For what to do when an alert fires, see [Operating Sutra](../guides/operating.md).

## How to read the numbers

Use the aggregation that matches the metric:

- **Counters** (values that only go up) are counted **per replica**. To get the total, use `sum` across replicas, for example `sum(rate(sutra_tasks_claimed_total[5m]))`.
- **Database gauges** (values that come from Postgres) are the **same on every replica**. Use `max`, not `sum`, or you count each value twice.

Connection pool gauges describe only the replica being scraped. Check each replica separately for saturation.

Each replica refreshes the database gauges every `SUTRA_METRICS_INTERVAL` (default 15 seconds).

## Metrics

### Requests

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_http_requests_total` | counter | `route`, `code` | API calls, by route pattern and status code. |
| `sutra_http_request_duration_seconds` | histogram | `route` | How long each call takes. Long polls are not counted. |
| `sutra_workflow_start_duration_seconds` | histogram | `result` | Time to execute a workflow start after authorization and decoding. The histogram count separates new runs (`started`), idempotent replies (`replayed`), reuse conflicts (`already_started`), and requests ending with `canceled` or `error`. |
| `sutra_workflow_start_transaction_duration_seconds` | histogram | none | Time spent on the workflow start transaction, including pool acquisition and any retries. |

### Database connection pools (per replica)

`pool` is `primary` for workflow, task, and application queries or
`namespace_locks` for the pool that holds namespace advisory locks during writes.

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_db_pool_connections` | gauge | `pool`, `state` | Connections currently acquired, idle, or being established (`constructing`). |
| `sutra_db_pool_max_connections` | gauge | `pool` | Configured limit for each pool. |
| `sutra_db_pool_empty_acquires_total` | counter | `pool` | Successful acquires that had to wait because the pool had no available connection. |
| `sutra_db_pool_empty_acquire_wait_seconds_total` | counter | `pool` | Total wait time for those successful acquires. |
| `sutra_db_pool_canceled_acquires_total` | counter | `pool` | Acquires canceled before a connection was acquired. |

### Batched notifications

These series appear on each replica with `SUTRA_BATCH_NOTIFY=on`. A hint
is a request to check a queue. Check for increasing overflow or error counts
and sustained backlog alongside queue age. A missed hint can add latency
until the next recheck. Successful sends do not prove a worker claimed a task.

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_notify_pending` | gauge | none | Committed hints waiting in the buffer, excluding the batch being sent. |
| `sutra_notify_capacity` | gauge | none | Maximum hints the buffer can hold. |
| `sutra_notify_overflow_total` | counter | none | Hints discarded because the buffer was full. |
| `sutra_notify_sent_total` | counter | none | Distinct payloads sent successfully, counted once per batch. |
| `sutra_notify_batches_total` | counter | `result` | Completed batch attempts with result `success` or `error`. |

### Tasks and workflows

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_tasks_claimed_total` | counter | `kind` | Tasks handed to workers. `kind` is `workflow` or `activity`. |
| `sutra_workflow_tasks_total` | counter | `result` | Workflow tasks finished. `result` is `completed`, or the failure type. |
| `sutra_workflow_poll_response_bytes` | histogram | `format` | Uncompressed JSON response body size for workflow tasks the server successfully wrote. |
| `sutra_workflow_poll_prepare_duration_seconds` | histogram | `format`, `phase` | Successful workflow poll preparation. `journal_load` covers loading the run, steps and signals from PostgreSQL. `payload_resolution` covers assembling the task and resolving payload references. |
| `sutra_activity_attempts_total` | counter | `result` | Activity attempts finished: `completed`, `retried`, `failed` or `canceled`. |
| `sutra_leases_expired_total` | counter | `kind` | Tasks whose worker died or stalled, so the lease ran out. |
| `sutra_stale_results_rejected_total` | counter | none | Results rejected because the worker no longer held the lease. |
| `sutra_timers_fired_total` | counter | none | Durable timers fired. |
| `sutra_runs_closed_total` | counter | `status` | Runs closed, by final status. |
| `sutra_pollers_waiting` | gauge | `ns`, `queue`, `kind` | Worker long polls waiting on this replica. |

The workflow poll histograms use `compact` and `legacy` for `format`. They sample task responses written successfully by the server. Empty polls, canceled requests, and failed response writes are excluded. Preparation starts after the claim and ends before JSON encoding. Average response bytes across replicas can be read by format:

```promql
sum by (format) (rate(sutra_workflow_poll_response_bytes_sum[5m]))
/
sum by (format) (rate(sutra_workflow_poll_response_bytes_count[5m]))
```

#### SDK replay time

Set `WorkerOptions.ObserveWorkflowReplay` to export replay duration through your worker application's metrics registry. The hook runs after the worker attempts to report the task result. The sample measures SDK replay wall time and excludes HTTP and JSON decode. A replay failure includes nondeterminism or a workflow panic. A workflow that returns an error can still replay successfully. Workers may call the hook concurrently, so use a concurrency-safe, fast observer.

For a worker application that already exposes a Prometheus registry `reg`:

```go
replayTime := prometheus.NewHistogramVec(prometheus.HistogramOpts{
    Name: "sutra_sdk_workflow_replay_duration_seconds",
    Help: "SDK workflow replay duration by outcome.",
    Buckets: prometheus.ExponentialBuckets(0.00025, 2, 16),
}, []string{"result"})
reg.MustRegister(replayTime)

opts := sutra.WorkerOptions{
    ObserveWorkflowReplay: func(sample sutra.WorkflowReplayObservation) {
        result := "ok"
        if sample.Failed {
            result = "error"
        }
        replayTime.WithLabelValues(result).Observe(sample.Duration.Seconds())
    },
}
```

### Schedules and retention

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_schedule_runs_started_total` | counter | none | Runs started by schedules. |
| `sutra_archived_runs_total` | counter | `result` | Closed runs moved out of Postgres. `result` is `ok` or `error`. |
| `sutra_archiver_last_success_timestamp_seconds` | gauge | none | When the archiver last finished a pass with no errors. |

### Deadlines and backfills

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_runs_timed_out_total` | counter | none | Runs closed as `TIMED_OUT` because they passed their execution or run timeout. |
| `sutra_deadline_lag_seconds` | gauge | none | How late the most overdue open run is, past its deadline. A high value means the timer loop is behind. |
| `sutra_backfill_runs_started_total` | counter | none | Runs started by schedule backfills. |
| `sutra_bulk_items_total` | counter | `action`, `result` | Bulk operation items finished on this replica. `action` is `cancel`, `terminate` or `signal`. `result` is `succeeded`, `skipped` or `failed`. See [Search and bulk operations](../concepts/search-and-bulk-operations.md#bulk-operations). |

### Usage

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_usage_flush_errors_total` | counter | none | Failed writes of usage counts to Postgres. The counts are kept and tried again on the next flush. See [Usage](../concepts/usage.md#how-counts-are-saved). |

### Supervision and panics

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_panics_total` | counter | `where` | Panics recovered in the server. The process kept running. `where` names the goroutine that panicked. |
| `sutra_loop_restarts_total` | counter | `loop` | Background loops restarted after a panic or an unexpected return. |
| `sutra_loop_healthy` | gauge | `loop` | `1` if the background loop is healthy, `0` if it is stuck or keeps crashing. Refreshed every 5 seconds. |

See [Health and supervision](../concepts/health-and-supervision.md).

### Namespace limits

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_namespace_limit_rejections_total` | counter | `ns`, `reason` | Starts refused with `429`, by reason (`NAMESPACE_START_RATE_LIMITED`, `NAMESPACE_OPEN_RUNS_LIMIT`, `NAMESPACE_STORAGE_LIMIT`). See [Namespace limits](../concepts/namespace-limits.md). |
| `sutra_namespace_limit` | gauge | `ns`, `kind` | The limit that is set for the namespace |
| `sutra_namespace_usage` | gauge | `ns`, `kind` | Current use of that limit |
| `sutra_namespace_open_runs_drift` | gauge | `ns` | Counted open runs minus real open runs, at the last storage measurement. Should be `0`. A value other than `0` means the counter drifted: run the recount. |

### Payload cleanup

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_payload_gc_objects_total` | counter | `result` | Objects handled by the cleanup job. `result` is `deleted`, `gone` or `changed` (among others). See [Payload cleanup](../concepts/payload-cleanup.md). |
| `sutra_payload_gc_deleted_bytes_total` | counter | none | Bytes deleted by the cleanup job |
| `sutra_payload_gc_orphans` | gauge | `kind`, `unit` | Orphan objects waiting for the grace period |
| `sutra_payload_gc_last_pass_timestamp_seconds` | gauge | none | When the last pass finished (Unix time) |
| `sutra_payload_gc_backfill_done` | gauge | none | `1` when the reference backfill is done. Nothing is deleted before that. |
| `sutra_payload_gc_mode` | gauge | `mode` | The mode in use (`off`, `dry-run` or `on`) |
| `sutra_payload_bucket_soft_delete_retention_seconds` | gauge | none | The bucket's soft-delete retention, read at startup. `-1` if it could not be read. |
| `sutra_payload_bucket_soft_delete_short` | gauge | none | `1` if the retention is shorter than `SUTRA_PITR_WINDOW`, or cannot be read. Restores may then miss deleted files. |

See [Restore runbook](../guides/restore-runbook.md).

### Payload transfers, sticky workers, tracing, autovacuum

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_payload_uploads_total` | counter | `result` | GCS uploads for a completion's big payloads. `result` is `ok`, `canceled` or `error`. See [Payloads and GCS](../concepts/payloads-and-gcs.md#big-fan-outs). |
| `sutra_payload_upload_duration_seconds` | histogram | none | How long each GCS upload takes. |
| `sutra_payload_downloads_total` | counter | `result` | GCS reads of a task's payloads, by result. |
| `sutra_payloads_staged_total` | counter | `result` | Payloads in staging requests. `result` is `uploaded`, `inline` (kept small, not uploaded) or `error`. |
| `sutra_payloads_staged_bytes_total` | counter | none | Bytes uploaded by staging. |
| `sutra_staged_refs_total` | counter | `result` | Staged refs in completions. `result` is `accepted` or `rejected`. A rejected ref gets a `400`. |
| `sutra_sticky_enabled` | gauge | none | `1` when sticky workers are on (`SUTRA_STICKY=on`). See [Sticky workers](../concepts/sticky-workers.md). |
| `sutra_sticky_tasks_total` | counter | `result` | Workflow tasks for runs with a sticky worker, by result (`hit`, `fallback` or `full`). |
| `sutra_table_tuples` | gauge | `table`, `state` | Rows in a busy table, `state` is `live` or `dead`. Dead rows wait for autovacuum. See [Autovacuum](../reference/database.md#autovacuum-migration-0019). |
| `sutra_table_seconds_since_vacuum` | gauge | `table` | Seconds since the table was last vacuumed. `-1` means not since the stats were reset. |
| `sutra_tracing_enabled` | gauge | none | `1` when tracing is on (`SUTRA_TRACING=on`). See [Tracing](../concepts/tracing.md). |
| `sutra_tracing_spans_exported_total` | counter | none | Spans sent to the collector. |
| `sutra_tracing_export_errors_total` | counter | none | Failed sends to the collector. |
| `sutra_tracing_spans_dropped_total` | counter | none | Spans that were not sent. Tracing never fails a workflow. |

`sutra_table_tuples` and `sutra_table_seconds_since_vacuum` are database values, so they are the same on every replica. Use `max()`, not `sum()`. The alerts for these and for the payload transfers are in `deploy/prometheus/sutra-alerts.yml`.

### Queues and runs (from the database, same on every replica)

| Name | Type | Labels | Meaning |
|---|---|---|---|
| `sutra_queue_ready_tasks` | gauge | `ns`, `queue`, `kind` | Tasks ready and waiting for a worker. |
| `sutra_queue_oldest_ready_seconds` | gauge | `ns`, `queue`, `kind` | Age of the oldest waiting task. |
| `sutra_queue_running_tasks` | gauge | `ns`, `queue`, `kind` | Tasks leased by workers right now. |
| `sutra_runs_open` | gauge | `ns`, `status` | Open runs, by status (`RUNNING`, `QUEUED`). |
| `sutra_runs_blocked` | gauge | `ns` | Runs BLOCKED because their code no longer matches their journal. |
| `sutra_archive_lag_seconds` | gauge | none | Seconds the oldest pending archive exceeds its namespace retention. |
| `sutra_timer_lag_seconds` | gauge | none | How late the most overdue unfired timer is. |
| `sutra_schedule_lag_seconds` | gauge | none | How late the most overdue schedule fire is. |

## Example queries

```promql
# API error rate (5xx) over 5 minutes
sum(rate(sutra_http_requests_total{code=~"5.."}[5m]))
  / clamp_min(sum(rate(sutra_http_requests_total[5m])), 1)

# Workflow-start p95 by outcome
histogram_quantile(0.95,
  sum by (le, result) (rate(sutra_workflow_start_duration_seconds_bucket[5m])))

# Start request rate by outcome (idempotent retries appear as replayed)
sum by (result) (rate(sutra_workflow_start_duration_seconds_count[5m]))

# Mean wait among successful acquires that had to wait, per replica and pool
rate(sutra_db_pool_empty_acquire_wait_seconds_total[5m])
  / rate(sutra_db_pool_empty_acquires_total[5m])

# Oldest waiting activity task, per queue
max by (ns, queue) (sutra_queue_oldest_ready_seconds{kind="activity"})

# Archived runs per minute, by result
sum by (result) (rate(sutra_archived_runs_total[5m])) * 60
```

When workflow starts slow down, compare the start histogram with the transaction
histogram and connection pool waits. Use the HTTP route histogram to include
authorization and namespace locking. The two phase histograms summarize
different sets of requests, so compare their trends without subtracting
percentiles. If Sutra's server-side latency stays low, check the gateway and
client network. Queue age shows whether workers are picking up tasks after the
server accepts a start.

## Alert rules

All rules are in `deploy/prometheus/sutra-alerts.yml`. Route them to Slack with Alertmanager.

The alerts for namespace limits and payload cleanup (`SutraNamespaceLimitRejections`, `SutraNamespaceNearOpenRunsLimit`, `SutraNamespaceNearStorageLimit`, `SutraOpenRunsCounterDrift`, `SutraPayloadCleanupStuck`, `SutraPayloadCleanupDeleteFailures`, `SutraPayloadSoftDeleteShort`, `SutraPayloadCleanupBlockedByLongTransaction`) are in `deploy/prometheus/sutra-alerts.yml`. What to do for each one is in [Operating](../guides/operating.md).

| Alert | Severity | Fires when | Means |
|---|---|---|---|
| `SutraQueueHasNoWorkers` | critical | Tasks wait for 5 min and no worker is polling that queue | No worker is running for this queue. |
| `SutraBacklogOld` | warning | The oldest waiting task is over 5 min old, for 5 min | Workers are too slow or too few. |
| `SutraRunsBlocked` | critical | Any run is BLOCKED for 2 min | Code no longer matches a run's journal. |
| `SutraTimerLag` | critical | A timer is over 60 s late, for 2 min | Timers are not firing on time. |
| `SutraScheduleLag` | critical | A schedule fire is over 120 s late, for 2 min | Schedules are not firing on time. |
| `SutraServerErrors` | warning | Over 5% of API calls return 5xx, for 5 min | Often a database problem. |
| `SutraManyLeaseExpiries` | warning | Over 50 leases expire in 10 min, for 10 min | Workers are crashing, or the heartbeat timeout is too short. |
| `SutraArchiveOverdue` | warning | Oldest archive exceeds retention by over 1 hour, for 15 min | Check the archiver logs for the run ID and verify its GCS payloads. |
| `SutraArchiverStuck` | warning | No successful archiver pass for over 1 hour, for 15 min | Retention is not running, so Postgres keeps growing. |
| `SutraDown` | critical | No Sutra server is up (`up{job="sutra"}`), for 2 min | Every replica is down or not scraped. |

`SutraDown` needs a Prometheus scrape job named `sutra`. Other alerts do not depend on the job name.

## See also

- [Operating Sutra](../guides/operating.md): what to do for each alert.
- [Settings](settings.md): `SUTRA_METRICS_INTERVAL` and `SUTRA_ARCHIVE_INTERVAL`.
