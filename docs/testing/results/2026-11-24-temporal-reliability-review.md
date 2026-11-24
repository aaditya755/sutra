# Sutra scheduling and worker reliability review

## Decisions

| Path | Temporal behavior | Sutra decision |
|---|---|---|
| Timers | Temporal Server v1.32.2 stores scheduled tasks by shard and deadline. A bounded look-ahead arms a local timer and new work can advance it. | Keep PostgreSQL as the clock and source of truth. Index timer rows by deadline and include the run ID. Keep the existing polling interval, run locking and transactional wake-up. |
| Cron and interval schedules | Temporal Schedules have explicit overlap, catch-up and jitter policies. Jitter is bounded by the time until the next scheduled action. | Preserve the configured overlap and catch-up window. Cap newly calculated jitter at the next occurrence. A buffered fire becomes eligible after its previous run closes. Due nominal fires are still checked while a run is open so the overlap policy can apply. |
| Worker matching | Temporal Matching uses task queues, long polls and partitions. SDK execution slots limit how much work a worker accepts. | Keep the existing worker slots, oldest-waiter notification and database claim. Share the one-second missed-notification check across all waiting polls on the same replica, namespace, queue and task kind. Add jitter to error backoff when pollers reconnect. |
| Workflow replay | Temporal workers use sticky execution to cache workflow state. A cache miss can replay persisted history. | Keep deterministic full replay. Fetch results and replay metadata from PostgreSQL while omitting activity inputs, options and heartbeat payloads from the replay query. Full history and archive reads retain them. Use Continue-As-New at a completed batch boundary for long loops. |
| Activity heartbeats | The Temporal Go SDK batches progress, retains the latest details and can learn of cancellation on a heartbeat response. Its default throttle can reach 80% of the timeout, with a cap. | Keep Sutra's existing one-third timeout margin and 30-second cap. Remove the old 200 ms minimum that could outlast a short lease. Retry a fresh checkpoint after a temporary failure. Newer progress supersedes it, and an old checkpoint expires even if the worker process is still alive. |
| Overall activity deadline | Temporal Schedule-To-Close covers queue time, execution and retry delays from the original scheduling time. | Persist a single deadline. PostgreSQL rejects expired claims and lease updates, and the reaper closes the step and schedules workflow replay. The Go worker skips an expired delivery. |
| Crashes, retries and external effects | Temporal can retry failed activities. A downstream side effect can succeed before the worker reports completion. | Keep lease-token and expiry checks, backoff, non-retryable errors, and the stable run/step idempotency key. The receiving system must deduplicate the side effect. |

Temporal sources: [scheduled queue](https://github.com/temporalio/temporal/blob/v1.32.2/service/history/queues/queue_scheduled.go), [PostgreSQL schema](https://github.com/temporalio/temporal/blob/v1.32.2/schema/postgresql/v12/temporal/schema.sql), [schedule implementation](https://github.com/temporalio/temporal/blob/v1.32.2/service/worker/scheduler/workflow.go), [schedule policies](https://docs.temporal.io/schedule), [task queues](https://docs.temporal.io/task-queue), [worker slots](https://github.com/temporalio/documentation/blob/main/docs/develop/worker-performance/configuration.mdx), [sticky execution](https://docs.temporal.io/sticky-execution), [Go SDK heartbeat implementation](https://github.com/temporalio/sdk-go/blob/v1.51.0/internal/internal_task_handlers.go), [retry policies](https://docs.temporal.io/encyclopedia/retry-policies), [activity timeouts](https://docs.temporal.io/encyclopedia/detecting-activity-failures).

## Measurements

These local results describe specific fixtures. They establish neither a production capacity limit nor a latency guarantee.

- **Worker polling.** In the matcher regression test, 50 idle waiters on one queue caused one additional claim on a fallback tick. A second queue independently made one claim. When three tasks became ready without a notification, successful claims woke subsequent waiters until all three were claimed. Incoming long polls still perform their own first claim.
- **Schedules.** PostgreSQL 15, 1,000 future schedules, 500 buffered with an open run, no fires due. The previous query selected and locked 100 ineligible rows per pass, triggering further engine work. The revised query selected zero. Median selection time alone was 0.205 ms versus 0.191 ms across seven warm runs.
- **Workflow replay.** For 1,000 completed steps with an 8 KiB input and 1 KiB heartbeat each, PostgreSQL binary COPY of the old versus revised step projection produced 9,354,021 versus 135,021 bytes. This isolates database transfer and excludes run inputs, signals, GCS reads and workflow CPU.
- **Mixed load.** Two native Sutra replicas, local PostgreSQL 15, four timer worker processes targeting one API endpoint, and a separate cron worker. The existing L2 load scenario started 5,000 timer workflows. A fixture seeded 1,000 distinct schedules with first fires in the same burst window and one three-activity workflow per fire. All 5,000 timer workflows and all 1,000 scheduled workflows completed in each run. Baseline commit `e680a6b` had p99 timer lag of 2.60 s. A prototype that combined all timer wake-ups into one SQL statement had p99 of 5.53 s and was discarded. The retained timer implementation plus the deadline index and other changes had p99 of 1.86 s. These are individual laptop runs with different background activity, not a controlled throughput comparison. The load harness prints a Docker/PG17 heading unconditionally; this specific mixed test used native PG15.
- **Heartbeat failures.** The SDK regression tests exercise a temporary HTTP failure followed by successful retry and cancellation, replacement by newer progress, and expiration of a stale checkpoint. The worker-crash test kills an activity process after a checkpoint and verifies that attempt two resumes from saved progress. The frozen-worker test verifies that a stale completion cannot overwrite the replacement result.

**Docker verification before the overall activity deadline change.** All 39 end-to-end tests passed on the retained implementation in 196 seconds. The separate heartbeat load completed 600 of 600 workflows with no activity reattempts and no observed false lease expiries. It used 20-second activities with three-second heartbeat timeouts. The race-enabled unit suites and Go vet also passed. PostgreSQL restarts were exercised locally; a managed Cloud SQL failover remains unverified.

### Overall activity deadlines

Baseline commit `e680a6b` on local PostgreSQL 15 left an unserved activity queued at 4.573 s despite a 1.2 s budget. A second activity continued heartbeating and incorrectly completed at 4.026 s with the same budget.

Three runs of the deadline tests on Docker PostgreSQL 17 with two API replicas and a 500 ms reaper interval produced these ranges. Times start at the original activity scheduling timestamp and end when PostgreSQL records the terminal step.

| Scenario | Total budget | Recorded timeout | Starts per run |
|---|---:|---:|---:|
| No activity worker | 1.2 s | 1.272–1.513 s | 0 |
| Worker sending heartbeats | 1.2 s | 1.230–1.379 s | 1 |
| First worker killed, replacement retries | 3.5 s | 3.524–3.848 s | 2 |

With the reaper deliberately blocked, tests verified that PostgreSQL rejected a late claim and rejected a completion-token check, heartbeat and release even for a legacy lease extending beyond the overall deadline. An on-time activity completed successfully. The migration tests exercised eight legacy option encodings, including queued and leased rows, and inserts from older writers.

**Simultaneous expiry.** One transaction seeded 5,000 runs with one queued activity each, all with the same two-second budget and no workers. All 5,000 timed out, zero started, and all 5,000 workflow wake-ups were enqueued. The elapsed time **after the deadline** until the database recorded the timeout was 1.798 s at p50, 4.063 s at p99 and 4.091 s maximum. This measures recording and enqueueing under a burst. It excludes subsequent worker pickup.

**Verification.** All 41 Docker end-to-end tests passed in 203 seconds. The final deadline and migration tests passed three consecutive times. Server and SDK race-enabled unit tests and Go vet passed. A separate heartbeat load run completed 600 of 600 workflows in 21 seconds with zero reattempts, failures or stuck workflows.

## Repeat the repository checks

From the application repository, `make test` runs server and SDK unit tests with the race detector. `make e2e` starts a Docker stack with two API replicas, PostgreSQL 17, nginx and a GCS emulator, and runs the fault scenarios. With that local stack available, `go run ./test/load -scenario L3` exercises 600 long activities with three-second heartbeat timeouts. `go run ./test/load -scenario L2 -timers 5000` measures timer lag and checks terminal outcomes; by itself it does not seed the 1,000 concurrent schedules described above.

## Rollout and limits

Deploy the server migration and update services using the Go SDK to obtain the worker-side changes. The existing migration runner builds the PostgreSQL index inside a transaction. On a populated tasks table, measure index-build time and the resulting write-lock duration before scheduling the rollout.

For the first GKE exercise, run the mixed load with production-shaped payloads and realistic cron alignment. Capture p95/p99 deadline-to-fire and ready-to-worker-start separately. Record idle claim queries per second, connection-pool wait, database CPU, false lease expiries, workflow replay time and duplicate downstream effects. Repeat across a worker restart and a Cloud SQL failover.

For heartbeat capacity, estimate reports per second from active heartbeating activities and the SDK send interval. For example, 600 continuously reporting activities with a three-second heartbeat timeout can send about 600 heartbeats per second. Each accepted request renews the task lease and updates step progress. Measure database write latency and cancellation delivery before lengthening that interval.

The subsequent ScheduleToClose change persists the overall deadline, fences late writes and expires queued activities without a worker. All serving replicas need the updated binary for the stricter behavior. Sticky caching would need worker affinity, bounded eviction and deterministic recovery after a cache miss. Add queue partitioning or adaptive look-ahead only when profiling identifies queue contention or idle polling as the limiting factor.
