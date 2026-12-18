# Operating Sutra

See [self-hosting](self-hosting.md) for setup.

## Database connections

In production, run Sutra on a [highly available PostgreSQL](self-hosting.md#production-database).

The server defaults to 20 primary and 8 namespace-lock connections. The sizing example below assumes a configured primary maximum of 40. A connection is one open line from a pod to the database. The primary pool is `SUTRA_DB_MAX_CONNS`; the lock pool is `SUTRA_DB_NAMESPACE_LOCK_MAX_CONNS`.

- With three replicas, reserve up to 144 connections in steady state and 192 with one extra replica during a rollout.
- With six replicas, reserve 288 steady connections. A 25% surge adds two replicas, raising the budget to 384.

Add headroom for migrations, database maintenance and other clients. Check PostgreSQL max_connections before scaling.

## Daily check: the console

Open the console at `https://<your-sutra>/sutra-con/console`. Overview shows:

- open runs (`RUNNING`, `QUEUED`) and runs closed in the last 24 hours
- BLOCKED runs (click through to see them)
- each queue's ready and running tasks, and the oldest waiting task
- concurrency groups and how full they are
- schedules, retrying activities, and recent failures

**Queue backlog** shows ready workflow and activity tasks across the namespace, how many queues have a task waiting over five minutes, and the oldest wait. The table fits its rows up to the scroll limit, so quiet queues use less space. Browse five queues per page, sorted by longest wait or largest backlog. Select a queue name to inspect its limits. Expand **Concurrency groups** for slot usage and waiting runs.

**Run outcomes** shows counts and shares of runs closed in the last 24 hours. Select a status to open matching runs. Recent failures and the **View failed runs** link are sorted by failure time (the run's closed time), newest first. **Show all outcomes** includes statuses with zero runs. Overview statistics refresh every 20 seconds, while the five recent failures and retrying activities refresh every 30 seconds. The Refresh button updates all three. Automatic polling pauses when the browser tab is in the background. If a refresh fails, the console keeps the last available counts and shows a retry control.

From **Workflows**, open a run and choose **Pending** to see unfinished steps or **With errors** to find failures and retrying activities. Expand an activity to see its queue, worker, last heartbeat, configured timeouts and available deadlines. The history search also accepts a step number such as `#42`. To inspect a run removed by retention, enter its exact workflow ID and select **Look up archive by exact ID**. The archive lists the recorded history and Parquet object paths.

When you open a run from a later Workflows search page, browser Back or the Workflows breadcrumb returns to that same result page. The console keeps the cursor trail in the browser history entry for the list; changing the search or queue starts again on page one.

**Workers** groups currently leased tasks by worker identity and queue. An idle process will disappear once it releases its last lease. Use queue backlog and poller metrics when investigating missing workers.

Settings shows the namespace's retention and its API keys.

A healthy system has no BLOCKED runs, no old waiting tasks, and no queue with work but no workers.

### Read the time axis

Open a run and choose **Timeline → Time axis**. **Elapsed** shows the run's
duration, including for runs that finish in under a second. Short axes use
millisecond ticks. Each row is a step, and each page shows up to 15 steps. Open a step name for details, or focus
the track to see timestamps and the latest attempt's duration.

A dashed line covers earlier attempts when an activity retries or a worker
releases it. A red tick marks a recorded failure and a hollow dot marks a
worker release. The solid bar shows the latest attempt. Open **Event history**
for the sequence of events, including events outside the visible time window.

## Health probes and unhealthy loops

Kubernetes uses two probes on each pod:

- **Liveness** uses `/healthz`. It returns `503` when a background loop is stuck or keeps crashing. Kubernetes restarts the pod after repeated failures.
- **Readiness** uses `/readyz`. It returns `503` while the pod is starting or shutting down, or when the database does not answer. Kubernetes stops sending traffic to that pod, but does not restart it.

`/healthz` returns the list of loops in its body. Each loop shows `healthy`, `state`, `restarts` and a `reason`.

When a loop is unhealthy:

1. Read the `reason` in the `/healthz` body. "no progress" means the loop is stuck. "crashing and restarting" means it panics or returns over and over.
2. Search the logs for `background loop`. `background loop failed; restarting` shows the panic and its stack. `background loop unhealthy` shows when it went bad.
3. Check `sutra_loop_restarts_total{loop=...}` and `sutra_loop_healthy{loop=...}` in Prometheus. Check `sutra_panics_total` for panics in other goroutines.
4. If the loop stays unhealthy past `SUTRA_LOOP_FATAL_AFTER`, the process exits and the pod restarts. If the restarts keep happening, the fault is in the code or in the database, not the pod. Fix that first.

A database outage alone does not make `/healthz` fail. Check `/readyz` and the database for that. During an outage the `/healthz` body shows `"database":"unreachable"`.

If the log says `background loops did not stop in time`, a loop ignored shutdown. The process exits after 10 seconds anyway. Find that loop in the logs.

## Alerts and what to do

### SutraQueueHasNoWorkers (critical)

Tasks are waiting, but no worker is polling that queue.

1. Check that the worker deployment for the queue is running. Look at its pod or process list.
2. Check the worker logs for connection errors to Sutra. A wrong or revoked key gets `401`. A worker key used to start workflows gets `403`.
3. If the workers were deployed under a new key, check the key is valid: `GET /api/v1/whoami` with that key should return `"role": "worker"`.
4. Start the workers. The waiting tasks run once they poll.

### SutraBacklogOld (warning)

The oldest waiting task is over 5 minutes old.

1. Check `sutra_queue_ready_tasks` for that queue. Is the backlog growing?
2. Check the queue's limits. A queue `paused`, or with a low `max_running` or `max_rate`, waits on purpose. Use `GET .../queues/{queue}` to check.
3. Check the concurrency group for the run. A full group leaves runs `QUEUED`.
4. Add workers, or raise the limit if the system can take the load:

```bash
curl -s -X PATCH http://localhost:7233/api/v1/namespaces/billing/queues/sync \
  -H "Authorization: Bearer $ADMIN_KEY" -H 'Content-Type: application/json' \
  -d '{"max_running": 50}'
```

### SutraRunsBlocked (critical): BLOCKED runs

A run is `BLOCKED` when its workflow code no longer matches what the run already did. Nothing is lost. The run waits for code that matches it. See [Versioning and BLOCKED runs](../concepts/versioning-and-blocked.md).

1. Open the BLOCKED runs in the console (or `GET .../workflows?status=BLOCKED`). Read the `task_error`. It says what changed, for example `NonDeterminism`.
2. Fix the code. The usual fix is to put the old call back, or to wrap new code in `GetVersion` so old runs keep their path.
3. Deploy the fixed workers. Wait until the new version is running on every worker.
4. Retry the waiting task of each run now. This needs an **admin** key:

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/billing/workflows/order-42/retry-task \
  -H "Authorization: Bearer $ADMIN_KEY" -H 'Content-Type: application/json' -d '{}'
```

The run moves on at once. If it is still `BLOCKED`, the fix does not match yet. Go back to step 1.

Do not terminate BLOCKED runs just to clear the alert. You would lose their work.

### SutraTimerLag (critical)

Timers are more than 60 seconds late.

1. Check that every server replica is up and ready: `GET /readyz` on each.
2. Check Postgres. Slow queries or a full connection pool delay every loop. Look at `SUTRA_DB_MAX_CONNS` and the database CPU.
3. Check the server logs for errors from the timer loop.
4. Once the database is healthy, lag falls on its own. Timers fire late but are not lost.

### SutraScheduleLag (critical)

Schedule fires are more than 2 minutes late.

1. Same first steps as timer lag: replicas up, database healthy.
2. Look for `fire schedules failed` in the server logs. That is the scheduler loop failing.
3. Look for many schedules due at once. Use jitter to spread them out.
4. A schedule paused by Sutra has a note `paused by Sutra: ...`. Fix the spec, then resume it.

### SutraServerErrors (warning)

More than 5% of API calls return 5xx.

1. Check `/readyz`. A `503` means the database does not answer in 2 seconds.
2. Check Postgres: connections, locks, disk space, failover events.
3. Check the server logs. Each 5xx is logged with its error.
4. Clients retry `503 UNAVAILABLE` with backoff, so work is not lost while the database recovers.

### SutraManyLeaseExpiries (warning)

Many tasks lost their lease in 10 minutes. The worker stopped sending heartbeats in time.

1. Check worker pods for restarts or out-of-memory kills.
2. Check the heartbeat timeout. Long activities need a heartbeat timeout longer than the time between heartbeats.
3. Check `sutra_leases_expired_total` by `kind`. `activity` points at slow or crashing workers. `workflow` points at slow workflow code.

### SutraArchiverStuck (warning)

The archiver has not finished a pass in over an hour.

1. Check the logs for `archiver pass failed` and for `archive run ...` errors.
2. Check the bucket: `SUTRA_GCS_BUCKET` is set, the server can write to it, and its service account has permission.
3. Check `sutra_archived_runs_total{result="error"}`. A rising count means writes fail.
4. Until it is fixed, closed runs stay in Postgres. Watch database size.

### SutraDown (critical)

Prometheus cannot see any Sutra server.

1. Check the pods or containers. Are they crash-looping? Look at the last exit reason.
2. Check the Prometheus scrape job is named `sutra` and can reach the port.
3. Check `/healthz` from inside the cluster.

## Common tasks

### Rotate an API key

After beta.3, choose **Rotate** on the key in Settings and select a future expiry. Copy the replacement once. It inherits the namespace and role. Both keys can work until the old key expires or you revoke it. Check the prefix carefully before revocation. If the response is lost, find the replacement by its source ID, revoke it and try again.

Keys can be changed with no downtime. Keep the same namespace and role. Set an explicit expiry on the replacement and agree on a deadline for retiring the old ID. If a key is compromised, revoke it immediately. Changing the bootstrap environment variable does not revoke earlier keys.

1. Create a new key for the same service and role:

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/billing/api-keys \
  -H "Authorization: Bearer $ADMIN_KEY" -H 'Content-Type: application/json' \
  -d '{"name":"invoice-service-2026-11","role":"client"}'
```

2. Put the new key in your secret store and roll out the service.
3. Check the traffic uses the new key. `GET .../api-keys` shows `last_used_at` for each key.
4. Revoke the old key once nothing uses it:

```bash
curl -s -X DELETE http://localhost:7233/api/v1/namespaces/billing/api-keys/<old key id> \
  -H "Authorization: Bearer $ADMIN_KEY"
```

On beta.3 allow `SUTRA_AUTH_CACHE_TTL` (30 seconds by default) for other replicas. After migration 0031 and a full server upgrade, revocation affects new requests on all replicas after commit. Verify the replacement works before retiring planned rotation credentials.

### Change retention

```bash
curl -s -X PUT http://localhost:7233/api/v1/namespaces/billing \
  -H "Authorization: Bearer $ADMIN_KEY" -H 'Content-Type: application/json' \
  -d '{"retention_days": 90}'
```

The new value applies at the next archiver pass. Raising it saves nothing that was already archived. Lowering it moves more runs out at the next pass, so check the bucket has room.

### Read an archived run

1. Find the run: `GET /api/v1/namespaces/billing/workflows/<workflow id>/archived`. Each row has an `object` name.
2. Download and unzip it:

```bash
gcloud storage cat gs://YOUR_BUCKET/<object> | gunzip | jq .
```

See [Retention and archive](../concepts/retention-and-archive.md).

### Trigger a schedule by hand

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/billing/schedules/daily-invoices/trigger \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' -d '{}'
```

It starts one run now and ignores the overlap policy.

## Namespace limits

Limits stop one namespace from using up the server. A start over a limit gets `429`, and the SDK waits and retries. Set and read limits with the API, and see the counts in the console Settings and Usage pages. See [Namespace limits](../concepts/namespace-limits.md).

- If `NAMESPACE_START_RATE_LIMITED` or `NAMESPACE_OPEN_RUNS_LIMIT` keeps firing, the namespace is over its limit. Check whether the traffic is real. Raise the limit only if it is.
- If `SutraOpenRunsCounterDrift` fires, run the recount (`POST .../limits/recount`, global admin key). Then find out why the counter drifted.

## Payload cleanup and restores

The cleanup job is off by default. Turn it on in two steps: `dry-run` first, then `on`. The grace period is 9 days by default, and must be at least the restore window plus one day. Before any database restore, turn it off and check the payload references afterwards. The full steps are in the [Restore runbook](restore-runbook.md).

- `SutraPayloadCleanupStuck`: the job is not finishing passes. Check the logs for the job's errors, and whether the backfill is done.
- `SutraPayloadCleanupDeleteFailures`: deletes are failing. Check the bucket's permissions and the logs.
- `SutraPayloadCleanupBlockedByLongTransaction`: the job could not confirm orphans in 3 or more passes, because a database transaction stayed open a long time. Check `pg_stat_activity` for old `xact_start` values (idle transactions, stuck reports) and end them.
- `SutraPayloadSoftDeleteShort`: the bucket keeps deleted files for less time than the PITR window. Run `gcloud storage buckets update gs://BUCKET --soft-delete-duration=7d` (see the runbook), then check the alert clears.

## Replay checks

Before you deploy a workflow change, replay real histories against it. See [Replay testing](replay-testing.md).

