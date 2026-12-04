# Health and supervision

## What it is

Sutra runs some background jobs inside the server. Examples are the timer loop, the reaper (it fixes expired leases), the scheduler and the archiver. **Supervision** means something watches these jobs and keeps them running. **Health checks** let Kubernetes see if a pod is working.

## Background loops

Each background job is called a **loop**. Every loop runs under a supervisor.

- **Crash:** if a loop panics (a crash inside the code) or returns early, the supervisor restarts it. The rest of the server keeps running.
- **Restart pause:** the pause grows each time: 1s, 2s, 4s, and so on, up to 1 minute. A loop that runs stably for 5 minutes resets the pause to 1s. A loop whose current run has lasted longer than the longest pause (1 minute) no longer counts as crash-looping (its restart count stays). So a burst of crashes followed by a good run does not make the loop unhealthy later.
- **Heartbeat:** a healthy loop reports "I am still making progress" at least once per tick. If a loop stops reporting, it is **stuck**. Each loop has its own stall time (3 minutes, or 3 times its interval if that is longer).
- **Unhealthy:** a loop is unhealthy when it is stuck, or when it keeps crashing with no stable run for `SUTRA_LOOP_DOWN_AFTER` (default `5m`).
- **Fatal exit:** if a loop stays unhealthy for `SUTRA_LOOP_FATAL_AFTER` (default `5m`), the process exits when `SUTRA_LOOP_FATAL_EXIT=true` (the default). Kubernetes then starts a new pod. A stuck goroutine cannot be killed from inside Go, so exiting is the only way to get a clean start.

- **Database down:** the health watcher pings the database every 5 seconds. While the ping fails, time does not count toward any loop's stall limit. So a database outage or freeze never makes `/healthz` return `503` or triggers the fatal exit. `/healthz` shows `"database":"unreachable"` while it lasts. A loop still stuck for its normal stall time after the database is back is reported as usual.
- **Shutdown:** the server waits at most 10 seconds for background loops to stop. If one is still hung, it logs `background loops did not stop in time` and exits anyway.

Example: the timer loop hangs on a database call. It stops sending heartbeats. After 3 minutes it is stuck, so `/healthz` returns 503. After 5 more minutes the process exits, and Kubernetes starts a new pod.

## Panic-safe goroutines

A panic in a side goroutine (a `go` statement) crashes the whole process. So every goroutine in the server starts through the `safego` package. It catches the panic, logs it with the stack, and counts it in `sutra_panics_total`. The server keeps serving.

## Health endpoints

| Endpoint | Question it answers | Checks |
|---|---|---|
| `/healthz` | Is the process itself working? (liveness) | The process and its loops. The database is shown in the body only, never a reason for `503`. |
| `/readyz` | Should this pod get traffic? (readiness) | Starting, shutting down, and a database ping |

**`/healthz` replies:**
- `200` with `"starting"` while the server is still starting.
- `200` with `"ok"` when every loop is healthy.
- `503` with `"unhealthy"` and the list of loops when a loop is not healthy.

The database is never a reason for `503`. If the database is down, restarting pods would not fix it, so the liveness check must not fail for that reason. During a database outage the body shows `"database":"unreachable"`.

**`/readyz` replies `503` when:** the server is starting, is shutting down (draining), or the database does not answer a ping within 2 seconds.

The HTTP server starts before migrations run. So `/healthz` answers during a slow start, and the API answers `503` until the server is ready.

## SDK worker health

Your service runs a Sutra worker from the Go SDK. The worker has its own health check.

- `Worker.Health()` returns the state now.
- `Worker.HealthHandler()` serves that state as JSON. Mount it in your service, for example at `/health/sutra`.

**Meaning of the fields:**
- **Healthy: false** only when a restart could help. Either a poll loop is stuck (no poll finished for `HealthStallAfter`, default `3m`, while a slot was free), or it keeps crashing (3 panics in a row).
- **Degraded: true** when the Sutra server cannot be reached (3 or more failed polls in a row). The worker stays Healthy, because restarting your service would not fix that. Use Degraded for alerts or readiness, not for a liveness probe.
- **Busy** is a poll state, not a failure. It means every slot is in use, so the worker is not polling. A busy worker counts as healthy.

Example: your worker has 10 slots and all 10 are running long activities. It shows `busy` and stays healthy.

- **Overdue activities and workflow tasks** (`overdue_activities`, `overdue_workflow_tasks`): tasks whose code is still running more than 1 minute after its limit. For an activity the limit is its deadline, lost lease or cancel. For a workflow task it is `MaxWorkflowTaskTime`. If some slots are held, the worker is Degraded. If all slots of one kind are held, Healthy is false, because only a restart frees them.

Set the stall limit with the `HealthStallAfter` option. Its minimum is 2 minutes, because a long poll can last up to 90 seconds. The stall time counts from when a slot became free, so a long task does not make the next poll look stuck.

## Panics in the SDK

- If your activity code panics, the SDK catches it and the attempt fails with error type `Panic`. It retries like any other failure.
- If your workflow code panics, the workflow task fails and is tried again (the run is not lost).
- If the SDK's own code panics while handling a task, the SDK catches it too. The task fails with error type `WorkerPanic`, and the worker keeps running.

## Related

- [Operating Sutra](../guides/operating.md): what to do when a loop is unhealthy
- [Settings](../reference/settings.md): the `SUTRA_LOOP_*` variables
- [Metrics](../reference/metrics.md): `sutra_loop_healthy` and related counters
- [HTTP API](../reference/http-api.md): the health routes
