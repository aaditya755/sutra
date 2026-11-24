# Sutra — Architecture

> **Sutra** (सूत्र, "thread"): the thread that holds a long job together.
> A small, self-hosted, highly reliable workflow engine for example services. It does the jobs we use Temporal for today, with one Go binary and Postgres.

Status: **Draft v1 — for review** · Owner: Debaraj · Date: 2026-11-17

---

## 1. Why

Temporal works, but it is heavy to self-host: several server services, Cassandra or Postgres, Elasticsearch for search, and a lot of tuning. On Temporal Cloud we pay per action (heartbeats included) and fight its limits.

What we need is smaller and very specific. We need long jobs that survive crashes and deploys, workers, retries, timers, signals, schedules, and concurrency limits. Sutra gives exactly that, as a **shared service** any example project can use.

### Goals
- **Reliable.** No lost job, no job run twice by mistake, no stuck job after a crash, a deploy or a DB failover.
- **Light.** One Go binary plus Postgres (and a GCS bucket for big payloads). No Redis, no Elasticsearch, no Cassandra.
- **Simple to use.** A Go SDK that feels like Temporal's, so moving import-service is mostly mechanical.
- **Shared.** Many projects, each in its own namespace with its own API keys.
- **Easy to run.** Deploys on GKE with a Helm chart. Has a UI, metrics and alerts.

### Non-goals (v1)
- Multi-region or cross-cluster replication.
- Temporal's "Update" API, sessions, interceptors, Nexus.
- SDKs other than Go. Other languages can call the plain HTTP API.
- Holding business data. Big data (CSV rows, files) stays in the app's DB or GCS. Sutra carries IDs.

---

## 2. Use cases Sutra must cover

Taken from a full read of `import-service` (all 3 workflows) plus common Temporal use.

| # | Use case | import-service example today |
|---|---|---|
| 1 | **Workflows with saved steps** — resume from the next step after a crash | ExportReport: Start → RcReverse → RcAdvance → Finish |
| 2 | **Unique workflow ID**, idempotent start, ID reuse rules | batch PID / client `group_id`; `ALLOW_DUPLICATE` for next-queued |
| 3 | **Workers and task queues** — separate lines of work | 5 queues: batch, webhook, download, pipeline, async |
| 4 | **Activities** (the real work) with retry policy and non-retryable errors | Init: 15s ×2, max 2m, 6 tries |
| 5 | **Very long activities with heartbeats** | ProcessBatch: up to 365 days, heartbeat timeout 15m |
| 6 | **All timeouts**: start-to-close, heartbeat, schedule-to-close | Download 24h; local check 2m |
| 7 | **Local (inline) steps** — quick DB/Kafka calls inside the workflow | CheckLimit, SyncBatchDB |
| 8 | **Signals** — send a message to a running job | start / pause / stop / handler / start_webhook / pause_webhook |
| 9 | **Wait for the first of many** (step done, signal, timer) + **cancel a running activity** | Pause cancels ProcessBatch; TPM change restarts it |
| 10 | **Durable timers** (seconds to months) | Pipeline sleeps 3 days between retries, ~90 days total |
| 11 | **Child workflows** + parent-close policy | Batch → Webhook child, killed if batch stops |
| 12 | **Start another workflow from an activity** (fire and forget) | ProcessBatch starts one Pipeline per job |
| 13 | **Concurrency limit with a waiting line** | Max 5 CSV + 5 async batches; next queued starts when one ends |
| 14 | **Search / list by tags** | ProductArn, OrgID, batch_state, created_at |
| 15 | **Read a job's live state** (query) | `get_state` |
| 16 | **Safe code changes for running jobs** (versioning) | 8 `GetVersion` markers |
| 17 | **Cancel and terminate** from outside | (stop is a signal today) |
| 18 | **Schedules / cron**, exactly once per fire | Cleanup cron (built by hand with robfig/cron + advisory lock) |
| 19 | **Continue-as-new** for very long loops | — |
| 20 | **Namespaces, API keys, TLS** | Temporal Cloud API key + namespace |
| 21 | **UI, metrics, alerts** | Temporal UI |

---

## 3. The big picture

```
   example services (import-service, other-service, ...)
   ┌───────────────────────────────────────────────┐
   │  app code ──StartWorkflow / Signal / Cancel──┐ │
   │  Sutra Go SDK workers ──Poll / Complete / Heartbeat─┐
   └────────────────────────────────────────────────┼──┘
                                                     │ HTTP/JSON, TLS, API key
                                    ┌────────────────▼─────────────────┐
                                    │  Sutra server (GKE, 3 replicas)    │
                                    │  stateless — any replica serves any│
                                    │  request                           │
                                    │  ┌ API        ┌ Matcher (long poll)│
                                    │  ├ Timer loop ├ Lease reaper       │
                                    │  ├ Scheduler  ├ Archiver (leader)  │
                                    │  └ Web UI     └ /metrics           │
                                    └───────┬────────────────┬─────────┘
                                            │                │
                              ┌─────────────▼───┐   ┌────────▼────────────┐
                              │ Cloud SQL        │   │ GCS bucket           │
                              │ Postgres (HA+PITR)│   │ big payloads + archive│
                              │ = the only state │   └─────────────────────┘
                              └──────────────────┘
```

Three rules hold the design together:

1. **Postgres is the only source of truth.** Every state change is one DB transaction. Server replicas keep nothing important in memory, so any replica can die at any time.
2. **Workers pull, the server never pushes.** Workers long-poll for tasks. This works across clusters and firewalls, and a slow worker can't be overloaded.
3. **Every claim is a lease with a fencing token.** A worker owns a task only while its lease is alive. Results from a worker whose lease expired are rejected, so a "zombie" worker can never overwrite newer work.

---

## 4. How a workflow runs (execution model)

Sutra uses a **step journal**. It is simpler than Temporal's event-history replay, but gives the same guarantee.

- The **workflow function** is normal Go code that runs in the app's worker.
- Every durable call (`ExecuteActivity`, `Sleep`, `Receive` a signal, `ExecuteChild`, `Run` a local step, `Version`) gets the next **sequence number** (seq 1, 2, 3...).
- The result of each call is saved in the **journal** (table `steps`) under `(run_id, seq)`.
- When the workflow must wait (for an activity, a timer, a signal or a child), the worker sends its new commands to the server and **drops the workflow from memory**. A run waiting 3 days costs nothing but a DB row.
- When the thing it waits for is done, the server puts a **workflow task** on the queue. A worker picks it up, runs the function again from the top, and every call already in the journal returns its saved result instantly. The code then continues past the point where it stopped.

```
Workflow code                   Journal (steps)                  What happens
-------------                   ---------------                  ------------
a := Run("load")          → seq1 local  "load"    done ✓        replay: returns saved value
r := Activity("RcReverse")→ seq2 activity         done ✓        replay: returns saved value
Sleep(3 days)             → seq3 timer            waiting ⏳     worker suspends, frees memory
                                                                  ... 3 days later timer fires,
                                                                  server queues a workflow task
Activity("RcAdvance")     → seq4 activity         new → queued   continues from here
```

**The one rule for workflow code:** the order of durable calls must be the same every time it runs. No `time.Now()`, random values or direct I/O in workflow code; use `ctx.Now()`, `ctx.UUID()` and `ctx.Run()` instead. This is the same rule Temporal has, but easier to keep:

- Each journal row stores the call's **kind + name**. If replay hits a different call at the same seq (because code changed), Sutra does not corrupt anything. It parks the run as **BLOCKED** with a clear message ("seq 4 expected activity RcAdvance, code called Sleep"), alerts, and resumes on its own after a fixed deploy.
- `ctx.Version("change-id", min, max)` handles planned changes, like Temporal's `GetVersion`.

### 4.1 Two kinds of tasks

| Task | Who runs it | Length | Lease |
|---|---|---|---|
| **Workflow task** — "run the workflow code until it waits again" | worker on the workflow's queue | milliseconds to seconds | 30s, extendable |
| **Activity task** — "do the real work" | worker on the activity's queue | seconds to a year | heartbeat timeout, or start-to-close |

Timers and schedules are fired by the **server** itself, not by workers.

### 4.2 Workflow task lifecycle

```
something happens (start, activity done, timer fired, signal, child done, cancel)
        │
        ▼
server inserts ONE pending workflow task for the run (unique per run; if a task is
already running, it sets run.needs_rerun = true so nothing is lost)
        │
        ▼
worker polls → gets: run info, input, full journal, unread signals, lease token
        │
        ▼
SDK replays code → new commands: [schedule activity, start timer, start child,
  consume signal #12, local step result, set tags, set state, complete/fail, ...]
        │
        ▼
CompleteWorkflowTask(lease token, commands) → server applies ALL in one transaction
(only if the lease token still matches; otherwise rejected as stale)
```

### 4.3 Activity lifecycle

```
SCHEDULED ──poll──▶ RUNNING ──complete──▶ COMPLETED ──▶ wake workflow
    ▲                 │  │
    │  retry after    │  └─ heartbeat (extends lease; reply says "cancel requested?")
    │  backoff        ▼
    └────────── FAILED / TIMED OUT ── attempts left & retryable? ── no ──▶ FAILED ──▶ wake workflow
```

- **Retry policy** per activity: initial interval, backoff factor, max interval, max attempts (0 = unlimited), non-retryable error types. Same shape as Temporal's.
- **Timeouts:** `StartToClose` (one attempt), `Heartbeat` (max silence), `ScheduleToClose` (all attempts together), `ScheduleToStart` (max wait in queue; optional).
- **Cancel:** if the activity hasn't started, it is removed from the queue. If it is running, the next heartbeat reply says `cancel_requested=true` and the SDK cancels the activity's `ctx`.
- **Heartbeat details** (e.g. "processed 41,200 / 100,000") are saved and shown in the UI, and given back to the next attempt.
- **Idempotency key:** every activity gets `info.IdempotencyKey = <run_id>/<seq>`, the same for every attempt. Use it when calling outside systems.
- **Fast handover on deploy:** when a worker shuts down it **releases** its running activities (`ReleaseTask`) so another pod picks them up at once. This fixes import-service's "heartbeat-timeout wave" ~5 min after every rolling restart.

### 4.4 Signals
- `SignalWorkflow(workflow_id, name, payload)` stores the signal in the run's **mailbox** (table `signals`) and queues a workflow task, in one transaction.
- The workflow reads signals with `ctx.SignalChannel("pause_batch").Receive()`. When a signal is consumed, its id is saved in the journal at that seq, so replay always sees the same signals in the same order.
- Signals are never lost, delivered in order per run, and consumed **exactly once**.
- `SignalWithStart` starts the workflow if it isn't running, then signals it, atomically.

### 4.5 Selector (wait for the first of many)
`ctx.Select(activityFuture, timerFuture, pauseChan, stopChan)` returns whichever is ready first. Replay is deterministic because the winner is saved in the journal. This is how ImportFile races ProcessBatch against pause / stop / TPM signals.

### 4.6 Child workflows
- `ctx.ExecuteChild(opts, "SendReceipt", input)` returns a future. The child has its own ID, queue and tags.
- **Parent-close policy:** `TERMINATE` (default), `REQUEST_CANCEL`, or `ABANDON`. Applied by the server in the same transaction that closes the parent.
- Starting an independent workflow (fire and forget) from a workflow or an activity is just `StartWorkflow` with an idempotent ID.

### 4.7 Cancel, terminate, continue-as-new
- **Cancel:** a request delivered to the workflow (its `ctx.Done()` fires). The code can clean up (e.g. compensation) and finish as CANCELED.
- **Terminate:** hard stop by the server. Pending tasks and timers are removed, children follow their policy. For operators.
- **Continue-as-new:** closes the run and starts a fresh run with the same workflow ID and a new input, so very long loops keep a small journal.

### 4.8 Query (live state)
Instead of calling into running code, a workflow publishes its state with `ctx.SetState(v)`. It is saved with each workflow task. `GetWorkflow` returns it. This works even when no worker is up. (Replaces `get_state`.)

---

## 5. Features that Temporal does not give us out of the box

These are built in because import-service built them by hand:

### 5.1 Concurrency groups (limit + waiting line)
```go
client.StartWorkflow(ctx, sutra.StartOptions{
    ID: batchPID, Queue: "batch", ConcurrencyKey: "csv-batches",
}, "ImportFile", input)
// limit set once per namespace:  sutra concurrency set csv-batches --limit 5
```
- If the group is full, the run is created as **QUEUED** (in order of priority, then age).
- When a run in the group closes, the server **promotes the next one in the same transaction**. No race, no lost slot, no "start next" activity.
- Replaces `CheckLimit` + `StartNext`.

### 5.2 Queue limits
Per queue, optional: **max running tasks** across all workers, and **max dispatch rate** (tasks/sec). Per worker: `MaxConcurrentActivities`, `MaxConcurrentWorkflowTasks`.
Fine-grained per-call TPM (e.g. one batch's provider speed) stays inside the activity, as today, with an SDK helper `sutra.RateLimiter` whose speed can be changed by a signal without restarting the activity.

### 5.3 Tags without registration
Tags (search attributes) are a JSON column with a GIN index. No need to register them first, no "Text vs Keyword" mistakes that can't be undone. `ctx.SetTags(map)` updates them. `ListWorkflows` filters by type, status, time and tags.

---

## 6. Schedules (cron)
- Cron expression or fixed interval, with timezone, jitter, start/end dates, pause, "trigger now".
- **Overlap policy:** `SKIP` (default), `BUFFER_ONE`, `ALLOW_ALL`, `CANCEL_OTHER`.
- **Catch-up window:** after downtime, run missed fires within the window, skip older ones.
- **Exactly once per fire:** the workflow ID is `<schedule_id>-<fire_time>`, so even if two server replicas race, only one run starts.

---

## 7. Data and storage

### 7.1 What goes where
| Data | Where | Why |
|---|---|---|
| Runs, steps, tasks, timers, signals, schedules, leases | **Postgres** | Must change together, in transactions |
| Payloads (inputs, results, signal bodies, heartbeat details) **≤ 64 KB** | Postgres (`bytea`) | Fast, simple |
| Payloads **> 64 KB** (hard limit 10 MB) | **GCS** `gs://<bucket>/<ns>/<run>/<seq>-<kind>`, link saved in Postgres | Keeps the DB small |
| Closed runs older than retention | **GCS archive** (JSONL.gz), then removed from Postgres | DB stays small forever |
| Business data (CSV rows, files, results) | **The app's own DB / GCS** | Sutra carries IDs only |

No Redis: it can lose writes on crash or failover, and Postgres already gives us everything we need (`SKIP LOCKED` to claim tasks, `LISTEN/NOTIFY` to wake pollers, `wake_at` columns for timers).

### 7.2 Hot and cold tables

> **v1 implementation:** see [decision 0004](decisions/0004-retention-by-archive-and-delete.md) (archive + delete instead of partitions). v1 does not use `runs_history` or `steps_history`. The archiver writes each closed run to GCS, records it in `archived_runs`, and deletes it from the live tables in small batches.
- **Hot tables** hold only *open* runs: `runs`, `steps`, `tasks`, `signals`. They stay small (62k open runs × ~60 steps ≈ 4M small rows).
- When a run closes, its rows are **moved** to **cold tables** `runs_history`, `steps_history`, partitioned **by close day**.
- The **archiver** (one leader, via Postgres advisory lock) copies each day past retention to GCS, checks the copy, then **drops the whole partition**. Dropping a partition is instant and leaves no bloat. No slow `DELETE`s.
- Retention is per namespace (default **30 days**). Archived runs can still be opened from the UI (read from GCS).

### 7.3 Main tables (simplified)
```sql
namespaces(id, name, retention_days, created_at)
api_keys(id, namespace_id, name, hash, role, created_at, revoked_at)  -- role: admin | worker | client

runs(run_id uuid pk, ns, workflow_id, type, queue, status, -- QUEUED|RUNNING|BLOCKED
     input_ref, state_ref, tags jsonb, parent_run_id, parent_close_policy,
     concurrency_key, priority, cancel_requested, needs_rerun,
     attempt, created_at, started_at, updated_at)
  unique (ns, workflow_id) where open          -- one live run per workflow ID
  gin (tags)

steps(run_id, seq, kind, name, status, input_ref, output_ref, error,
      attempt, retry_policy, timeouts, heartbeat_ref, last_heartbeat_at,
      cancel_requested, scheduled_at, started_at, closed_at,
      primary key (run_id, seq))

tasks(id bigserial pk, ns, queue, kind,        -- workflow | activity | timer
      run_id, seq, ready_at, priority,
      lease_token, lease_owner, lease_expires_at, attempt)
  index (ns, queue, kind, priority desc, ready_at) where lease_token is null
  index (lease_expires_at) where lease_token is not null

signals(id bigserial pk, run_id, name, payload_ref, created_at, consumed_seq)
schedules(id, ns, spec, timezone, overlap, catchup_window, paused,
          workflow_template jsonb, next_fire_at, last_fire_at)
concurrency_groups(ns, key, limit, running, primary key (ns, key))
queues(ns, name, max_running, max_rate, paused)

runs_history / steps_history  -- same columns + closed_at, result_ref; PARTITION BY RANGE (closed_at)
```

### 7.4 Claiming a task (the core query)
```sql
UPDATE tasks SET lease_token = $token, lease_owner = $worker,
                 lease_expires_at = now() + $lease
WHERE id = (
  SELECT id FROM tasks
  WHERE ns = $ns AND queue = $queue AND kind = $kind
    AND lease_token IS NULL AND ready_at <= now()
  ORDER BY priority DESC, ready_at
  FOR UPDATE SKIP LOCKED
  LIMIT 1)
RETURNING *;
```
Many workers can run this at once; each gets a different task and none waits on another.

---

## 8. The server

One Go binary: `sutra server`. Every replica runs every loop below. Loops use `SKIP LOCKED`, so replicas never step on each other. Only the archiver uses a single leader.

| Part | Job |
|---|---|
| **API** | Plain HTTP/JSON (`/api/v1/...`) on Go's `net/http`. Used by the Go SDK, curl, or any language. See decision 0002. |
| **Matcher** | Long poll, up to 60s. Tries to claim; if the queue is empty it waits **in memory** for a `NOTIFY` (one `LISTEN` connection per replica) or a shared one-second recheck per active namespace, queue and task kind. **No DB connection is held while waiting.** |
| **Timer loop** | Every ~1s, claims due timers (`ready_at <= now()`), marks the step done, queues a workflow task. |
| **Lease reaper** | Finds expired leases (dead workers). Activities → retry or fail per policy. Workflow tasks → queued again. |
| **Scheduler** | Fires due schedules (section 6). |
| **Archiver** (leader) | Moves old history to GCS, creates future partitions, drops old ones. |
| **UI** | Built into the binary: list/search runs, run timeline (steps, attempts, errors, heartbeats), signals, schedules, queues and backlog, concurrency groups, BLOCKED runs. Actions: signal, cancel, terminate, retry a BLOCKED run, pause a queue or schedule. |
| **/metrics, /healthz** | Prometheus metrics; health checks for GKE. |

**Phase 3 loops (as built).** Each server process starts these background loops when it starts. The API does not wait for them.

- **Scheduler**: every `SUTRA_SCHEDULER_INTERVAL` (1s), every replica fires due schedules. Schedule rows are locked with `SKIP LOCKED`, and each fire's workflow ID is fixed by its nominal time, so a fire starts at most one run. See [Schedules](concepts/schedules.md).
- **Archiver**: every `SUTRA_ARCHIVE_INTERVAL` (10m), one replica does the work. It takes a Postgres advisory lock, so only the leader archives. See [Retention and archive](concepts/retention-and-archive.md).
- **Metrics collector**: every `SUTRA_METRICS_INTERVAL` (15s), every replica reads the queue, run and lag numbers from Postgres for `/metrics`. See [Metrics and alerts](reference/metrics.md).

### API (v1)
```
Client:  StartWorkflow, SignalWorkflow, SignalWithStart, CancelWorkflow, TerminateWorkflow,
         GetWorkflow (status, result, state, tags), ListWorkflows, GetHistory,
         CreateSchedule / Update / Pause / Trigger / Delete / List
Worker:  PollWorkflowTask, CompleteWorkflowTask, FailWorkflowTask,
         PollActivityTask, HeartbeatActivity, CompleteActivity, FailActivity, ReleaseTask
Admin:   namespaces, api keys, queues (limits, pause), concurrency groups, retry BLOCKED runs
```
All write calls are idempotent: a client can safely retry on any network error.

---

## 9. The Go SDK

Kept close to Temporal's SDK so moving code is mostly renaming.

```go
// workflow
func ExportReport(ctx sutra.Context, in PipelineInput) (Result, error) {
    if _, err := sutra.ExecuteActivity[StartOut](ctx, StartPipe, in, startOpts).Get(ctx); err != nil {
        return Result{}, err
    }
    for attempt := 1; attempt <= in.MaxAttempts; attempt++ {
        out, err := sutra.ExecuteActivity[RcOut](ctx, RcReverse, in, rcOpts).Get(ctx)
        if err == nil && !out.Retryable { break }
        sutra.Sleep(ctx, in.RetryInterval)          // durable: may be 3 days
    }
    // ...
}

// worker
w := sutra.NewWorker(client, "pipeline", sutra.WorkerOptions{MaxConcurrentActivities: 200})
w.RegisterWorkflow(PipelineWorkflow)
w.RegisterActivity(StartPipe, RcReverse, RcAdvance, FinishPipe)
w.Run(sutra.InterruptCh())                          // graceful stop + lease release
```

Includes: futures and `Select`, signal channels, `Sleep`/`NewTimer`, `ExecuteChild`, `Run` (local step), `Version`, `SetTags`, `SetState`, `ContinueAsNew`, `Now`/`UUID`, typed errors (`NonRetryable`, `Canceled`, `Timeout`), activity `Heartbeat(details)` (sent in the background, never blocks the activity), `RateLimiter`.

**Test kit:** `sutratest` runs workflows against an in-memory engine with **time skipping** (a 3-day sleep passes instantly) and lets tests mock activities and send signals.

---

## 10. Reliability: what can fail and what happens

| Failure | What Sutra does | Result |
|---|---|---|
| Worker crashes mid-activity | Heartbeat stops → lease expires → retried per policy on another worker | Activity runs again (at-least-once) |
| Worker crashes mid-workflow-task | Lease (30s) expires → task queued again → replay from journal | No progress lost |
| Worker is slow / paused (zombie) and reports late | Lease token no longer matches → result rejected | No double write |
| Worker deploy (rolling restart) | SDK stops polling, finishes short tasks, releases long activities | Picked up by new pods in seconds |
| A server replica dies | Load balancer sends calls to the others; SDK retries | No effect |
| All server replicas down | Workers keep running current activities, buffer results and retry | Resumes when server is back; nothing lost |
| Postgres failover (Cloud SQL HA) | ~1 min of errors; server and SDK retry with backoff | Resumes; committed state is safe |
| Disaster / bad data | Cloud SQL point-in-time restore | Restore to any second |
| Code change breaks replay | Run goes **BLOCKED** (not FAILED) + alert | Deploy a fix, run resumes |
| Duplicate start / signal / API call | Workflow ID uniqueness + idempotent APIs | One effect |
| Huge payload | > 64 KB → GCS; > 10 MB → rejected with a clear error | DB stays healthy |

### Guarantees
- **Workflow state changes:** exactly once (one transaction + fencing token).
- **Activities:** at least once. Make them idempotent; use `info.IdempotencyKey`.
- **Signals:** never lost, in order per run, consumed exactly once.
- **Timers:** fire at or after their time (about 1 second precision), even across restarts.
- **Schedules:** each fire time starts at most one run.

---

## 11. Deployment (GKE)

All deploy files (production Dockerfile, Helm chart, env files, CI pipelines) live in the **`deployment`** repo under `deployment/sutra/`, the same shape as other example services. Traffic goes through Istio (mesh mTLS + AuthorizationPolicy), like the rest of the stack.

```
GKE cluster (a single region)
├─ Deployment  sutra-server   3 replicas, spread across zones, PDB minAvailable=2
│    ├─ container sutra (server)         readiness: DB ping · liveness: /healthz
│    └─ Cloud SQL Go connector (in-binary, IAM auth, private IP)
├─ HPA on CPU (3 → 6)
├─ Service + internal load balancer      sutra.internal:443 (TLS)  — not public
├─ Job  sutra-migrate                    Helm pre-upgrade hook (schema migrations)
└─ Workload Identity → GCS bucket + Cloud SQL

Cloud SQL Postgres 17 — dedicated instance "sutra", regional HA + PITR, 2 vCPU / 8 GB to start
GCS bucket "sutra-<env>" — payloads/ (retain for replay and database restore) · archive/ (lifecycle: keep 1 year)
```

- **Dedicated Cloud SQL instance**, not the shared metadata instance, so Sutra's writes never slow down other apps (and theirs never slow down Sutra).
- **Graceful shutdown:** on SIGTERM a replica stops taking new polls, answers open long polls with "empty", finishes in-flight calls (30s).
- **Auth:** each namespace gets API keys with a role (`admin`, `worker`, `client`). Keys are stored hashed. TLS on the internal load balancer.
- **Envs:** `dev`, `uat`, `prod` — one Sutra per env; namespaces per project inside it (e.g. `import-service`, `cdc-connect`).
- **Local dev:** `docker compose up` (Sutra + Postgres + fake GCS) — one command.

---

## 12. Observability

**Metrics (Prometheus):**
- Per queue: backlog size, oldest task age, schedule-to-start latency, active pollers.
- Per workflow/activity type: started, completed, failed, retried, timed out, duration.
- Leases expired, stale results rejected, BLOCKED runs, timer lag, schedule misses.
- DB: query latency, pool usage, errors. Archive: last success, rows moved.

**Alerts (to Slack):** a queue has no pollers; backlog older than N minutes; any BLOCKED run; timer lag > 1 min; archiver failing; DB errors.

**Logs:** JSON with `ns`, `workflow_id`, `run_id`, `seq`. **Tracing:** OpenTelemetry context passes from `StartWorkflow` through every activity.

---

## 13. Scale targets (v1)
| Measure | Target | import-service need |
|---|---|---|
| Open runs | 500k | ~62k |
| Task dispatch | 2,000 / sec | ~17 / sec (1000 TPM) |
| Heartbeats | 5,000 / sec | a few / sec |
| Sleeping timers | millions (just rows) | ~60k |

Proven by a load test before import-service moves.

---

## 15. Build plan

| Phase | What | Done when |
|---|---|---|
| **0. Design** | This doc reviewed and agreed | Sign-off |
| **1. Core** | Schema + migrations; API; workflow & activity tasks; leases + fencing; retries + timeouts; timers; signals; Go SDK basics; test kit | A pipeline-like workflow survives killing workers mid-step |
| **2. Full model** | Select + activity cancel; child workflows; cancel/terminate; continue-as-new; versioning + BLOCKED; tags + list; SetState; concurrency groups; queue limits; GCS payloads | import-service's 3 workflows ported in a branch and passing tests |
| **3. Operate** | Schedules; UI; metrics + alerts; auth + namespaces; archiver + partitions; Helm chart | Runs on a dev GKE cluster |
| **4. Prove** | Chaos tests (kill pods, DB failover, network cuts); load test to section 13 targets | All pass, numbers recorded |
| **5. Adopt** | import-service: Pipeline → Webhook → Batch, behind a flag; then other-service backfills | Temporal drained and turned off |

---

## 16. Open decisions
1. Dedicated Cloud SQL instance for Sutra (recommended) or a database on an existing instance?
2. Default retention: 30 days?
3. Inline payload threshold: 64 KB?
4. Who besides import-service will be the second user (to keep the API general)?
