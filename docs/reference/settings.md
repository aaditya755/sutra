# Settings (environment variables)

Sutra reads its server settings from `SUTRA_*` environment variables. If a variable is missing or empty, the default is used. A bad value (for example, `SUTRA_TIMER_INTERVAL=fast`) stops the server at start with a config error.

The source of truth is `internal/config/config.go`. `.env.example` shows the same values.

## Server settings

| Variable | Default | Meaning |
|---|---|---|
| `SUTRA_HTTP_ADDR` | `:7233` | Address the HTTP server listens on |
| `SUTRA_DATABASE_URL` | none (**required**) | Postgres connection string. The server will not start without it. Both forms work: `postgres://<user>:<password>@<host>:5432/<db>?sslmode=verify-full` or `host=<host> user=<user> password=<password> dbname=<db> sslmode=verify-full`. Use `sslmode=verify-full` or stricter outside local dev. In production, point it at a [highly available PostgreSQL](../guides/self-hosting.md#production-database). |
| `SUTRA_DB_MAX_CONNS` | `20` | Max connections in the primary pool, per server process. Guarded writes and deletion use a separate namespace-lock pool. |
| `SUTRA_DB_NAMESPACE_LOCK_MAX_CONNS` | `8` | Max connections in the separate namespace-lock pool, per server process. It is used by guarded writes and namespace deletion; workflow-task heartbeat renewals use the primary pool without taking a namespace lock. |
| `SUTRA_STARTUP_DB_WAIT` | `2m` | How long the server keeps retrying the database at start before it exits. Retries wait 1s, 2s, 4s, up to 10s between tries. |
| `SUTRA_PAYLOAD_MAX` | `10485760` (10 MB) | Max size of one payload (request body, minus 64 KB of slack). Larger bodies get `413 PAYLOAD_TOO_LARGE`. |
| `SUTRA_POLL_TIMEOUT` | `60s` | How long a worker's poll waits for a task before it gets `204`. Also the cap for `?wait=` on `GET workflow`. |
| `SUTRA_WORKFLOW_TASK_LEASE` | `30s` | How long a worker may hold a workflow task without finishing it. After this, the reaper hands the task to another worker. |
| `SUTRA_TIMER_INTERVAL` | `500ms` | How often the timer loop checks for due timers. Large bursts or outages can delay firing beyond one interval. |
| `SUTRA_REAPER_INTERVAL` | `1s` | How often the reaper checks for expired leases |
| `SUTRA_SHUTDOWN_GRACE` | `30s` | On SIGINT or SIGTERM, how long the server waits for in-flight HTTP requests before it stops |
| `SUTRA_LOG_LEVEL` | `info` | Log level: `debug`, `info`, `warn` or `error` |

Durations use Go format: `500ms`, `30s`, `5m`, `1h`.

## Background loop settings

These control when a stuck or crashing background loop counts as unhealthy, and when the process exits. See [Health and supervision](../concepts/health-and-supervision.md).

| Variable | Default | Meaning |
|---|---|---|
| `SUTRA_LOOP_DOWN_AFTER` | `5m` | A loop that keeps crashing with no stable run for this long counts as unhealthy (`/healthz` returns 503) |
| `SUTRA_LOOP_FATAL_AFTER` | `5m` | A loop that stays unhealthy for this long is reported as fatal |
| `SUTRA_LOOP_FATAL_EXIT` | `true` | `true`: the process exits after a fatal loop, so Kubernetes restarts it. `false`: the process keeps running and only reports it |

## Payload settings (Phase 2)

Big payloads go to Google Cloud Storage (GCS). See [Payloads and GCS](../concepts/payloads-and-gcs.md).

| Variable | Default | Meaning |
|---|---|---|
| `SUTRA_PAYLOAD_INLINE_MAX` | `65536` (64 KB) | Payloads up to this size stay in Postgres. Bigger ones go to GCS. |
| `SUTRA_GCS_BUCKET` | empty | Bucket for big payloads. Empty keeps everything in Postgres (dev only). |
| `STORAGE_EMULATOR_HOST` | not set | Not read by Sutra's config. The Google Cloud client reads it. Set it to a fake GCS server (`host:port`) in local tests. Leave it unset in production. |

Server auth to GCS uses Workload Identity or Application Default Credentials. There is no key setting.

## Phase 3 settings: auth, schedules, archive, metrics

| Variable | Default | Meaning |
|---|---|---|
| `SUTRA_AUTH` | `on` | `on` requires an API key on every `/api/v1` call. `off` turns it off and makes every call a super admin. Use `off` only for local dev. Any other value stops the server. |
| `SUTRA_BOOTSTRAP_ADMIN_KEY` | empty | When set, the server makes sure a super-admin key (name `bootstrap`) with this value exists at start. Must be at least 16 characters. Keep it in your secret store. Local compose uses `sutra_local_dev_admin_key`. |
| `SUTRA_AUTH_CACHE_TTL` | `30s` | From beta.4 this controls negative caching and last-used refreshes. Positive authorizations always require a primary read. In beta.3 this also bounds the revocation delay. |
| `SUTRA_SCHEDULER_INTERVAL` | `1s` | How often every replica checks for due schedules. |
| `SUTRA_ARCHIVE_INTERVAL` | `10m` | How often the retention archiver runs. Only one replica does the work at a time. |
| `SUTRA_METRICS_INTERVAL` | `15s` | How often each replica refreshes the database gauges on `/metrics` (queue backlog, open runs, blocked runs, lag). |

Notes:
- Retention (how many days closed runs stay in Postgres) is set per namespace with the API, not with a setting. The default is 30 days. See [Retention and archive](../concepts/retention-and-archive.md).
- The archive needs `SUTRA_GCS_BUCKET`. Without it, closed runs stay in Postgres. The Helm deployment sets `SUTRA_REQUIRE_GCS_BUCKET=true` so startup fails if the bucket name is missing.
- Example for tests: `SUTRA_ARCHIVE_INTERVAL=2s` and `SUTRA_AUTH_CACHE_TTL=1s` make the e2e tests run fast (see `deploy/compose/docker-compose.e2e.yml`).


## History and usage settings

These control the event history and usage counts. See [Event history](../concepts/event-history.md) and [Usage](../concepts/usage.md).

| Variable | Default | Meaning |
|---|---|---|
| `SUTRA_HISTORY` | `on` | `on` writes the event history. `off` writes no events. Any other value stops the server. |
| `SUTRA_HISTORY_MAX_ATTEMPT_EVENTS` | `50` | Per step, the first 50 failed attempts get an event. After that, only every 100th attempt does. `0` records every attempt (not recommended for retry-forever activities). |
| `SUTRA_USAGE_FLUSH_INTERVAL` | `10s` | How often each server saves its usage counts to Postgres. A crash can lose at most this much of the counts. |
| `SUTRA_STORAGE_INTERVAL` | `1h` | How often storage is measured per namespace. Use the same value on every server. `0` turns measurement off. On a large database with beta.5 or earlier, use `24h` and read [Usage](../concepts/usage.md#storage) first. |

Example: a busy namespace with long retries, and a database with a lot of data:

```bash
SUTRA_HISTORY=on
SUTRA_HISTORY_MAX_ATTEMPT_EVENTS=50
SUTRA_USAGE_FLUSH_INTERVAL=10s
SUTRA_STORAGE_INTERVAL=6h
```

## Namespace limits settings

These control how fast namespaces are checked against their limits. See [Namespace limits](../concepts/namespace-limits.md). The limits themselves are set with the API, not with env vars.

| Variable | Default | Meaning |
|---|---|---|
| `SUTRA_LIMITS_CACHE_TTL` | `2s` | How long each replica caches a namespace's limits. A limit change can take this long to reach every replica. |

## Payload cleanup settings

These control the job that deletes unused payload files from GCS, and the restore check. See [Payload cleanup](../concepts/payload-cleanup.md) and the [Restore runbook](../guides/restore-runbook.md).

| Variable | Default | Meaning |
|---|---|---|
| `SUTRA_PAYLOAD_GC` | `off` | `off` does nothing. `dry-run` scans and reports only. `on` deletes orphans. Any other value stops the server. `on` runs as `dry-run` unless `SUTRA_PAYLOAD_GC_GRACE` is at least `SUTRA_PITR_WINDOW` plus one day. |
| `SUTRA_PAYLOAD_GC_GRACE` | `216h` | An object must have no reference, and be older than this, before it can be deleted. Keep it at least `SUTRA_PITR_WINDOW` plus one day. |
| `SUTRA_PAYLOAD_GC_INTERVAL` | `1h` | Time between passes. Must be positive. |
| `SUTRA_PAYLOAD_GC_SLICE` | `5m` | Most time one pass may take. The next pass continues where this one stopped. Must be positive. |
| `SUTRA_PAYLOAD_GC_PAGE` | `500` | Objects or rows per step. Must be from 1 to 10000. |
| `SUTRA_PITR_WINDOW` | `168h` | The oldest point the database could be restored to: the larger of the Cloud SQL PITR window and the automated backup retention. Set it to the real value for your instance. Used to check the grace period and the bucket's soft-delete retention. Must not be negative. |

Example: a dry run for the first week:

```bash
SUTRA_PAYLOAD_GC=dry-run
SUTRA_PAYLOAD_GC_GRACE=216h
SUTRA_PITR_WINDOW=168h
```

## Scale and observability settings

These control big fan-outs, sticky workers and tracing. See [Payloads and GCS](../concepts/payloads-and-gcs.md#big-fan-outs), [Sticky workers](../concepts/sticky-workers.md) and [Tracing](../concepts/tracing.md).

| Variable | Default | Meaning |
|---|---|---|
| `SUTRA_PAYLOAD_CONCURRENCY` | `16` (1 to 256) | Most GCS transfers the server runs at once, for one completion's big payloads or one task's payload reads. The first error cancels the rest. |
| `SUTRA_PAYLOAD_COMPRESSION` | `off` | `off` or `zstd`. `zstd` writes new payloads compressed (inline and in GCS). Reading compressed payloads always works. Turn it on only after every replica runs a version that reads them. Any other value stops the server. See [payload compression](../concepts/payloads-and-gcs.md#compression). |
| `SUTRA_STAGE_MAX_BYTES` | `1073741824` (1 GiB; `0` = no cap) | Most payload bytes one workflow-task lease may stage for a big fan-out. Over it, staging gets `413`. |
| `SUTRA_BATCH_NOTIFY` | `off` | Experimental. Use `on` to group task wakeups after commit on busy queues. See [notification batching](#notification-batching). |
| `SUTRA_STICKY` | `off` | `on` turns on sticky workers. A run's next task goes to the worker that ran its last task. |
| `SUTRA_STICKY_TIMEOUT` | `5s` (100ms to 1m) | How long a sticky task waits for its worker before any worker may take it. |
| `SUTRA_TRACING` | `off` | `on` sends spans over OTLP/HTTP. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | standard OpenTelemetry | Where spans are sent. Used when `SUTRA_TRACING=on`. |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | standard OpenTelemetry | Endpoint for traces only. Used when `SUTRA_TRACING=on`. |
| `OTEL_EXPORTER_OTLP_HEADERS` | standard OpenTelemetry | Extra headers sent with each export (for example, an auth token). Used when `SUTRA_TRACING=on`. |
| `OTEL_SERVICE_NAME` | standard OpenTelemetry | Service name shown in the trace view. Used when `SUTRA_TRACING=on`. |
| `OTEL_TRACES_SAMPLER_ARG` | `1` | Share of traces the server keeps (0 to 1), decided by trace ID. The server ignores a caller's "sampled" flag, so a client cannot force it to record everything. `OTEL_TRACES_SAMPLER` is not used by the server. |
| `OTEL_BSP_*` | standard OpenTelemetry | Batch settings for sending spans. Used when `SUTRA_TRACING=on`. |

Example: sticky workers and tracing on, with a collector in the cluster:

```bash
SUTRA_STICKY=on
SUTRA_STICKY_TIMEOUT=5s
SUTRA_TRACING=on
OTEL_EXPORTER_OTLP_ENDPOINT=http://jaeger:4318
OTEL_SERVICE_NAME=sutra
OTEL_TRACES_SAMPLER_ARG=0.05
```

### Notification batching

By default, task writes and PostgreSQL notifications commit together. With
`SUTRA_BATCH_NOTIFY=on`, each server gathers committed wakeups for about 1 ms
or until it has 256 distinct payloads. It sends one SQL statement through the
existing pool to wake listeners on every replica. Sticky owner IDs and retry
deadlines remain distinct. With either setting, nearby [sticky reservation
expirations](../concepts/sticky-workers.md#on-failure) on the same queue can
share a fallback check. No schema or worker changes are needed.

The server buffers up to 4,096 pending hints. A crash, shutdown, full buffer
or failed send can lose hints. Tasks stay in PostgreSQL. Active queues recheck
every second, so missed hints can increase latency. A recheck is not a deadline
for task execution. Look for `task wakeups missed` in server logs after send
errors or overflow. Compare queue latency and throughput on your own workload,
especially with sparse traffic. Set the option back to `off` and restart the
replicas to restore transactional notifications. The local development Compose
stack reads this variable from the host when it creates the server containers.

## Worker settings (SDK, not env vars)

Workers do not read `SUTRA_*` variables. Their settings are Go options, set in code. See [Task queues, workers and leases](../concepts/queues-workers-leases.md).

| Option | Default |
|---|---|
| `WorkerOptions.MaxConcurrentActivities` | 100 |
| `WorkerOptions.MaxConcurrentWorkflowTasks` | 10 |
| `WorkerOptions.ShutdownGrace` | 10s |
| `WorkerOptions.WorkflowTaskHeartbeat` | 5s |
| `WorkerOptions.MaxWorkflowTaskTime` | 1m |
| `WorkerOptions.WorkflowTaskCompletionTimeout` | 2m. Time limit for the final save after replay and staged uploads. |
| `WorkerOptions.StickyCacheSize` | 0 (off). How many runs the worker keeps in memory for sticky workers. |
| `WorkerOptions.StagePayloadsOver` | 4 MiB. A completion bigger than this stages its big payloads first. |
| `WorkerOptions.StageMinPayload` | 16 KiB. Smaller payloads stay inline when staging. |
| `WorkerOptions.StageConcurrency` | 4. Most staging upload requests at once. |
| `WorkerOptions.StageBatchBytes` | 4 MiB. Most bytes in one staging upload request. |
| `WorkerOptions.StageTimeout` | 5m. Time limit for all staging uploads of one task. |
| `ClientOptions.RetryFor` | 2m |
| `ClientOptions.Namespace` | `default` |

## Example: a production-style setting block

```bash
SUTRA_HTTP_ADDR=:7233
SUTRA_DATABASE_URL=postgres://<user>:<password>@<database-hostname>:5432/sutra?sslmode=verify-full
SUTRA_DB_MAX_CONNS=40
SUTRA_DB_NAMESPACE_LOCK_MAX_CONNS=8
SUTRA_POLL_TIMEOUT=60s
SUTRA_WORKFLOW_TASK_LEASE=30s
SUTRA_TIMER_INTERVAL=500ms
SUTRA_REAPER_INTERVAL=1s
SUTRA_SHUTDOWN_GRACE=30s
SUTRA_LOG_LEVEL=info
```

Do not commit real passwords. Keep them in your secret store.

With the example primary-pool value of 40 and the default namespace-lock pool of 8, six production pods use 288 steady connections (240 primary plus 48 lock-pool connections). A rolling update with `maxSurge: 25%` rounds up to two extra pods, for 384 connections at peak (320 primary plus 64 lock-pool connections) before spare capacity and migrations.

## Notes

- `SUTRA_WORKFLOW_TASK_LEASE` and `SUTRA_SHUTDOWN_GRACE` are separate from the worker's `ShutdownGrace`. The worker's value controls when a worker gives up on its running activities. The server's value controls when the HTTP server stops.
- If you change `SUTRA_POLL_TIMEOUT`, workers may see `204` after a different wait. This does not lose any work.
- The server runs database migrations when it starts. You can also run them alone with `sutra migrate`.
- Run `sutra --help` to list the binary's commands before configuring the server; help and `sutra version` require no settings.
