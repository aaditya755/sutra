# Integrate Sutra into a Go service

An order comes in at 9 AM. A manager approves it at noon. Your API can answer immediately, your worker can restart between those events, and the order can still ship. This guide shows how to build that flow.

[Run the example](#run-the-example) · [Use your own service](#use-your-own-service) · [Feature guide](#feature-guide) · [Deploy changes](#deploy-changes) · [Test and troubleshoot](#test-and-troubleshoot)

## Restart a real worker

From a [current source checkout](https://github.com/debrajrout/sutra) with Docker Compose v2 and Python 3.10 or newer, run `python3 examples/orders/restart.py` (Windows: `py -3 examples/orders/restart.py`). Docker builds the example and starts a disposable stack using the published Linux amd64 server and database images.

Check that both submissions return one run ID. The script kills the worker and sends approval while it is down. The restarted worker must complete that same run with `TRK-demo`. The script removes its separate project and database when done. For a closer look, follow the manual steps below.

## What runs where

| Part | Job in this example | Where to look |
| --- | --- | --- |
| Your API | Accept an order, send an approval, read progress | [HTTP handlers](../../examples/orders/main.go) |
| Sutra server | Save work, deliver signals, manage timers and retries in PostgreSQL | [Server setup](self-hosting.md) |
| Your worker | Poll a named queue for work and run your Go functions | [Worker registration](../../examples/orders/workflow.go) |
| Workflow | Decide when the order can ship | [FulfillOrder](../../examples/orders/workflow.go) |
| Activity | Perform one operation, such as calling a carrier | [Ship](../../examples/orders/workflow.go) |

The API and worker both connect to Sutra over HTTP. Neither needs your Sutra database password. A **queue** is the shared name that connects a starter to the right workers. A **signal** is a message sent to a workflow. This example simulates shipping and makes no carrier requests.

## Run the example

Use Go 1.26, Docker Compose v2 and curl. If you are new to this repository, [clone Sutra](../../README.md#build-from-source) first. Run commands from the repository root. Use a disposable local stack. The demo API binds to loopback and has no user authentication. Keep the demo key local.

### 1. Start Sutra

If you already have the [local quickstart](../../README.md#run-your-first-workflow) running on port 7233, skip this command. Otherwise build the server and PostgreSQL images from the checkout.

```sh
docker compose up -d --build --wait
curl -fsS http://localhost:7233/readyz
```

### 2. Start the API and worker

In terminal A, start the API on port 8088.

```sh
export SUTRA_URL=http://localhost:7233
export SUTRA_API_KEY=sutra_local_dev_admin_key
go run ./examples/orders api
```

In terminal B, start the worker. Leave both terminals running. Both use the default namespace, an isolated space for a project's runs and keys.

```sh
export SUTRA_URL=http://localhost:7233
export SUTRA_API_KEY=sutra_local_dev_admin_key
go run ./examples/orders worker
```

### 3. Place an order

In terminal C, run the following commands. Keep using this terminal so the shell remembers the order ID.

```sh
base=http://127.0.0.1:8088/orders
id=demo-$(date +%s)
curl -i -X POST "$base/$id"
curl -i -X POST "$base/$id"
curl -sS "$base/$id"
```

Both starts should return HTTP 202 and the same `RunID`. The first reports `Started: true`, the second `Started: false`. The worker publishes `"state":"awaiting approval"`. If state is still null, repeat the GET. **202 means accepted.** The order has not shipped yet.

### 4. See recovery for yourself

Once the order is waiting, press Ctrl+C in terminal B. Leave the API and Sutra running. Send approval from terminal C while the worker is offline.

```sh
curl -i -X POST "$base/$id/approve"
curl -sS "$base/$id"
```

Restart the worker in terminal B with `go run ./examples/orders worker`. In terminal C, repeat `curl -sS "$base/$id"` until you see `"status":"COMPLETED"` and a result of `TRK-` followed by your ID. The last published state can still say `shipping`. Use status and result to decide whether work finished.

Open the [local console](http://localhost:7233/sutra-con/console), select `default`, and search for `order-` followed by your ID. Check the approval and the Ship step. The worker reads saved steps when it resumes. It does not need the old process's memory.

### 5. Try another outcome

```sh
curl -i -X POST "$base/$id-cancel"
curl -i -X POST "$base/$id-cancel/cancel"
curl -sS "$base/$id-cancel"
```

Repeat the GET until status is `CANCELED`. For an expiry, start a fresh order and leave it unapproved for ten minutes with the worker running. The workflow returns `expired or declined` as a **completed business outcome**. The timer starts when the workflow schedules it. If both timer and approval are ready, the timer wins in this example. The separate one-hour execution deadline can close the workflow as `TIMED_OUT`.

Stop the two Go processes with Ctrl+C. If you started the local Compose stack for this exercise, run `docker compose down` from its directory. The named database volume survives.

## Use your own service

### Install and connect

In your service's Go module, use the release matching your server. This checkout uses a local SDK replacement. External applications can install the published module directly.

```sh
go get github.com/debrajrout/sutra/sdk@v0.1.0-beta.5
```

Import `sutra "github.com/debrajrout/sutra/sdk"` and, for API types and constants, `"github.com/debrajrout/sutra/sdk/api"`. The [executable example](../../examples/orders/) includes all imports and error handling. To reuse it, copy `main.go` and `workflow.go` together into a new command directory, then run `go mod tidy`.

1. Create a namespace such as `orders-dev` and [issue separate keys](../concepts/auth-and-namespaces.md). Give your API a **client** key and your worker a **worker** key. An admin manages keys and limits. All roles can read namespace data.
2. In each deployment, set `SUTRA_URL`, `SUTRA_NAMESPACE` and its own `SUTRA_API_KEY`. These are read by the example. Pass them to `sutra.NewClient` through `ClientOptions` using named fields as in [main.go](../../examples/orders/main.go). Use HTTPS, load keys from a secret store and verify the identity with `GET /api/v1/whoami`.
3. Share one client per configuration across requests. Bound API calls with request contexts. `RetryFor` controls connection retries. If supplying an `HTTPClient` for TLS or proxies, allow long polls. An expired HTTP request can leave a successfully started workflow running.
4. Authenticate callers and check order ownership on **every** route. Use a trusted tenant and order ID when constructing IDs. Keep credentials and personal data out of tags, logs and example inputs.

### Start an order from your handler

Here is the smallest part to move into an existing service. Pass your request context, a shared client and a validated order ID. This function uses the same queue, input and registered name as the example worker.

```go
func PlaceOrder(ctx context.Context, c *sutra.Client, id string) (*sutra.WorkflowRun, error) {
    return c.StartWorkflow(ctx, sutra.StartOptions{
        ID:               "order-" + id,
        Queue:            "orders-demo",
        RequestID:        "place-" + id,
        ReusePolicy:      api.ReuseRejectDuplicate,
        ExecutionTimeout: time.Hour,
    }, "FulfillOrder", id)
}
```

Import `context` and `time` from Go alongside the two SDK packages. Check the returned error before using the run. For the full HTTP response and error handling, see [the API](../../examples/orders/main.go).

### Decide what to copy

| Your code | What to do |
| --- | --- |
| Existing handler | Copy the `StartWorkflow` call. Return the workflow ID and run ID. Use `Describe(ctx, id, runID)` for that exact run, or an empty run ID for the latest. |
| Background job | Use the returned handle or `GetWorkflow(ctx, id)`, then `run.Get(ctx, &result)` with a deadline. It waits through continue-as-new. Inspect `WorkflowFailedError` for terminal failures. |
| Workflow package | Keep the decision function and JSON input types together. Keep registered names stable. Put network and database calls in activities. |
| Worker command | Register every workflow and activity for its queue before calling `w.Run(sutra.InterruptCh())`. In an existing process, pair `w.Start()` with `w.Stop()` on shutdown. |
| Carrier adapter | Replace the simulated Ship function with a client that accepts the activity context and deduplicates requests. Test a lost response after the carrier accepted a shipment. |

### Keep retries safe

For order 42, the example uses three distinct identifiers.

| Identifier | Example | When to reuse it |
| --- | --- | --- |
| Workflow ID | `order-42` | The same business order. Only one run can be open for this ID in its namespace. |
| Start request ID | `place-42` | Only repeat the same logical start, including after a lost response. Persist the key if another process may retry. |
| Run ID | Generated by Sutra | Save it to inspect one execution even if the workflow ID is reused later. |

The example chooses `api.ReuseRejectDuplicate` to reject a *different* start after closure. By default a closed ID can be reused. Pick a new ID for a new order. If saving an order and starting a workflow are separate writes, save a pending start alongside the order in your own transaction. Have a background sender retry that record with the same request ID until confirmed.

An activity may execute again after the carrier accepts a request but before the worker saves the answer. Send `sutra.GetActivityInfo(ctx).IdempotencyKey` on **every** attempt. The receiver must enforce it and return the original result. This key covers one step in one run. Use a stable business key for effects that must also be unique across new runs or manual retries.

## Feature guide

Start with the row that matches your problem. Each link opens the detailed recipe. Go names below use the `sutra` import. Client methods are called on the client, workflow functions inside your workflow, and heartbeat functions inside an activity.

[Decisions and waits](#workflow-decisions-and-waiting) · [Retries and cancellation](#activity-failures-and-cancellation) · [Schedules and capacity](#schedules-and-capacity) · [Run management](#find-and-manage-runs) · [Operations](#storage-security-and-operations)

### Workflow decisions and waiting

| I need to… | How to do it |
| --- | --- |
| [Resume saved work](../concepts/workflows-and-journal.md) | Keep the same ordered decisions on replay. Use `GetWorkflowInfo(ctx)` for run and queue details, `Now(ctx)` for time and `NewUUID(ctx)` for a recorded UUID. Sort map keys before scheduling steps. |
| [Save a small local result](writing-workflows.md#pattern-4-a-quick-local-step) | Call `Run(ctx, name, fn)` for a short repeatable operation. A crash before commit may run it again. Use an activity for remote effects. |
| [Pause until later](../concepts/timers.md) | Use `Sleep(ctx, duration)` and check its error. Use `NewTimer` for a wait that can compete with another event. A durable wait releases the worker slot. |
| [Send an approval](../concepts/signals.md) | Send `SignalWorkflow(ctx, id, name, payload)`. Match the name and JSON type in `GetSignalChannel(ctx, name).Receive(ctx, &value)`. Use `ReceiveAsync` to check without waiting. Separate calls generate separate request IDs. Deduplicate repeated webhooks by event ID or use a stable HTTP signal request ID. |
| [Handle a webhook before the run exists](../concepts/signal-with-start.md) | Use `SignalWithStart` with start options, workflow type, input, signal name and payload. Reuse the request ID for a retry of that event. Use a fresh one for the next event. |
| [Wait for the first event](../concepts/select-and-cancel.md) | Build a `NewSelector`, add futures and signal channels, then call `Select`. First ready case in registration order wins. Receive the selected message in the callback. Add `ctx.Done()` for cancellation, as in [the order](../../examples/orders/workflow.go). |
| [Run steps in parallel](writing-workflows.md#pattern-6-run-two-checks-in-parallel) | Start several `ExecuteActivity` calls before calling `Get` on their futures. A future is a handle to a later result. Bound the batch size, check every error and decide whether to cancel remaining work. For cooperating branches use `sutra.Go` and `Await` instead of raw Go channels. |
| [Delegate a whole workflow](../concepts/child-workflows.md) | Register the child. Pass a unique child ID to `ExecuteChildWorkflow`, then read its future. Choose what happens when the parent closes first. The default terminates the child. Alternatives request cancellation or leave it running. |
| [Keep history bounded](../concepts/cancel-terminate-continue-as-new.md#continue-as-new) | Return `NewContinueAsNewError(ctx, nextInput)` with the next cursor and required state. This starts a fresh run with the same workflow ID. Account for pending signals and outstanding work before switching. |

### Activity failures and cancellation

| I need to… | How to do it |
| --- | --- |
| [Retry temporary failures](../concepts/activities.md) | Set `ActivityOptions.RetryPolicy` with `InitialInterval`, `BackoffCoefficient`, `MaxInterval` and `MaxAttempts`. The first attempt counts. Nil policy retries without an attempt cap. Use `NewNonRetryableError` or `NonRetryableTypes` for permanent errors. |
| [Bound waiting](../concepts/timeouts-and-deadlines.md) | Set `StartToClose` per attempt, `ScheduleToClose` for the whole activity including queue time and retries, and `HeartbeatTimeout` for silence. On start set `RunTimeout` per run and `ExecutionTimeout` across continuations. |
| [Resume a file import](writing-workflows.md#pattern-2-a-long-activity-with-heartbeats) | Read `HeartbeatDetails` at startup, call `RecordHeartbeat` after each safe checkpoint and honor the activity context. Repeat any rows since the last saved heartbeat safely. |
| [Stop a branch](../concepts/select-and-cancel.md#cancel-scopes) | Use `WithCancel`, pass its context to the step and call the returned cancel function. A running activity learns of cancellation on a heartbeat. Losing a selector race alone does not cancel the other work. |
| [Cancel an order or reverse a charge](../concepts/cancel-terminate-continue-as-new.md#cancel-a-workflow) | Call `CancelWorkflow`. Handle `IsCanceled` in the workflow. If already charged, use `NewDisconnectedContext` to run a bounded, deduplicated refund. Check the refund result and escalate failures. Return the cancellation error after successful cleanup. |
| [Force a stop](../concepts/cancel-terminate-continue-as-new.md#terminate-a-workflow) | Use `TerminateWorkflow` only when skipping workflow cleanup is acceptable. Check external effects separately. Neither termination nor a timeout reverses a payment. |

### Schedules and capacity

| I need to… | How to do it |
| --- | --- |
| [Run every morning](../concepts/schedules.md) | Call `CreateSchedule` with an `api.Schedule`, cron and timezone or interval, workflow action, overlap policy and catch-up window. Use `GetWorkflowInfo(ctx).ScheduledFor` for the intended period. Inspect, update, pause, trigger or delete using the schedule ID. |
| [Fill missed dates](../concepts/schedules.md#backfill) | Use `PreviewBackfill` for the date range, verify expected fires, then submit `Backfill`. Track with `GetBackfill` or `ListBackfills`. Check runs already created if you call `CancelBackfill`. |
| [Limit runs per customer](../concepts/concurrency-and-queue-limits.md) | An admin sets `SetConcurrencyLimit(ctx, key, max)`. Pass the same `ConcurrencyKey` at start. Excess runs wait as `QUEUED`. Higher `Priority` goes first within the group. |
| [Protect a slow provider](../concepts/concurrency-and-queue-limits.md#queue-limits) | Route the activity to a dedicated queue with its own workers. Set `SetQueueLimits` for maximum running activities, start rate and burst. Use `PauseQueue` to pause or resume dispatch. |
| [Cap a team’s usage](../concepts/namespace-limits.md) | Inspect `NamespaceLimits`, configure start rate, burst, open runs and storage with `SetNamespaceLimits`. Handle `IsNamespaceLimited` and respect retry hints on HTTP 429. Admins can reconcile counts with `RecountOpenRuns`. |
| [Tune workers](../concepts/queues-workers-leases.md) | Set `MaxConcurrentActivities` and `MaxConcurrentWorkflowTasks` per worker based on downstream capacity. Keep `WorkflowTaskHeartbeat` below the server lease. If a worker disappears, a lease can expire and another worker can retry. |
| [Reduce repeated replay](../concepts/sticky-workers.md) | Set server `SUTRA_STICKY=on` and a positive worker `StickyCacheSize`. Measure retained memory and replay duration with `ObserveWorkflowReplay`. Eviction falls back to full replay. Sticky routing does not isolate versions. |

### Find and manage runs

| I need to… | How to do it |
| --- | --- |
| [Show progress](../concepts/tags-search-state.md) | Use `StartOptions.Tags` or `SetTags` for searchable labels and `SetState` for a small progress snapshot. Read it through `Describe`. There is no live function call into the worker to query arbitrary variables. |
| [Search across orders](../concepts/search-and-bulk-operations.md) | Use `ListWorkflows` for one page, `SearchWorkflows` for a cursor, or range over `Workflows` and handle errors. Filter by type, status, time, queue or tags such as `source=orders-demo`. |
| [Act on many runs](../concepts/search-and-bulk-operations.md#bulk-operations) | An admin calls `PreviewBulkOperation` with narrow filters, checks sample IDs and count, then uses `StartBulkOperation` for a signal, cancel or termination. Inspect `GetBulkOperation` and `ListBulkItems`. Canceling the job cannot undo processed items. |
| [Explain a slow run](../concepts/event-history.md) | Start with `RunSummary` and `PendingActivities`. Use `Events` for pages or `AllEvents` for a small timeline. `History` shows the saved steps used to resume. Check [run-specific routes](../reference/http-api.md) for children, messages, steps and archives. |
| [Measure usage](../concepts/usage.md) | Call `Usage(ctx, from, to)` with UTC dates. Compare workflow starts with activity attempts to find retry growth. Storage is sampled. |
| [Call Sutra from another language](../reference/http-api.md) | Use bearer authentication and JSON under `/api/v1/namespaces/{ns}`. Start with `POST /workflows` and read `GET /workflows/{wid}`. Use run-specific action paths when an ID can be reused. The workflow and worker examples use the Go SDK. |

For example, from terminal C you can inspect the same order directly on the local Sutra server. Replace the local key and namespace outside this demo.

```sh
export SUTRA_API_KEY=sutra_local_dev_admin_key
run=http://localhost:7233/api/v1/namespaces/default/workflows/order-$id
curl -fsS -H "Authorization: Bearer $SUTRA_API_KEY" "$run"
curl -fsS -H "Authorization: Bearer $SUTRA_API_KEY" "$run/events"
```

### Storage, security and operations

| I need to… | How to do it |
| --- | --- |
| [Isolate projects](../concepts/auth-and-namespaces.md) | Create separate namespaces and scoped keys. Rotate by deploying the replacement before revoking the old key. Use the [admin API](../reference/http-api.md) for namespace stats, retention and confirmed deletion. Deletion removes data and is irreversible. |
| [Pass large payloads](../concepts/payloads-and-gcs.md) | Prefer IDs. For large values configure `SUTRA_GCS_BUCKET` and storage permissions. The server can offload data to Google Cloud Storage. For large batches tune worker `StagePayloadsOver`, `StageConcurrency` and `StageTimeout` to upload payloads before task completion. |
| [Keep closed histories](../concepts/retention-and-archive.md) | Configure the bucket and namespace retention. Inspect archived runs by workflow ID. Check archive jobs and Parquet exports. Without a bucket, closed runs stay in PostgreSQL. |
| [Remove unused objects](../concepts/payload-cleanup.md) | Start with `SUTRA_PAYLOAD_GC=dry-run`. Verify the grace period covers the database recovery window and review candidates before enabling deletion. Follow the [restore runbook](restore-runbook.md) during recovery. |
| [Monitor health](../concepts/health-and-supervision.md) | Use server `/readyz` for traffic and `/healthz` for liveness. Put `w.HealthHandler()` on an internal worker endpoint. Watch pending work, retry rates and blocked runs using the console and [metrics](../reference/metrics.md). |
| [Trace a request](../concepts/tracing.md) | Enable `SUTRA_TRACING=on` on the server, configure an OTLP collector and install an OpenTelemetry tracer provider in your application. Propagate the request context into SDK calls. |
| [Deploy and recover](operating.md) | Follow [self-hosting](self-hosting.md) or [Helm](../../deploy/helm/sutra/README.md). Review [settings](../reference/settings.md), migrations, backups and restore drills. Allow time for worker shutdown. After `ShutdownGrace` the SDK requests cancellation and still waits for handlers to return. |

### Before taking live traffic

- Verify the API and worker use distinct scoped keys. Check authorization for each customer.
- Verify timeouts and retries against the slowest expected provider. Test whether duplicate requests can trigger a second charge.
- Set alerts for blocked workflows and growing queues. Test a worker restart and a database restore in a disposable environment.
- Confirm the previous worker build can still serve open runs. Keep a rollback plan that accounts for work already started by the new build.

## Deploy changes

Suppose a new order must pass a fraud check before shipping. An older order may already have recorded Ship at that position. Changing the sequence without a plan can block it.

1. **Teach workers both paths.** Register the new activity and keep the old names and JSON formats readable. At the insertion point use `sutra.GetVersion(ctx, "fraud-before-ship", sutra.DefaultVersion, 1)`. Run the new check only for version 1. Keep the old branch for the default version.
2. **Know when the choice is made.** A saved choice wins. An unmarked call while replaying a finished task uses the default. A first call in new work takes the maximum and records it on task commit. An order started before deployment can still reach the decision for the first time afterward.
3. **Test real histories.** Export representative runs with `ExportHistory` or [sutra-history](replay-testing.md), register workflow functions on `NewReplayer()` and call `ReplayHistoryDir` in CI. Protect inputs and results as sensitive data. Use sanitized fixtures or restricted storage. Check business outcomes separately.
4. **Separate incompatible workers.** For a new build, call `sutra.BuildQueue("orders-demo", "v2")`, check the error and use the returned queue for both the new worker and new starts. Start workers before routing traffic. Keep old workers serving their original queue until it drains. Update schedule targets and explicit activity or child queues separately. Workers sharing a queue can claim the same work.
5. **Handle a blocked order.** Inspect `blocked` and `task_error` on the run. Remove incompatible workers, deploy compatible code on the run's queue, then have an admin call `RetryWorkflowTask(ctx, id)`. Verify the next step and final outcome. This accelerates a pending retry. It cannot reverse completed actions.

**What replay can miss.** A live worker can reuse a saved activity result when only its arguments changed. Offline replay compares available activity and child inputs by default. A new calculation, a different final answer or a renamed signal still being awaited may escape both checks. Add tests for outputs and messages as well as replay.

See [version markers and build queues](../concepts/versioning-and-blocked.md), [server upgrades](upgrades.md) and [moving from Temporal](moving-from-temporal.md).

## Test and troubleshoot

Run the [example tests](../../examples/orders/main_test.go) from the checkout. For the integration test, stop any other worker on `orders-demo` and use only a disposable local server. The test starts real orders, stops its worker, sends approval, starts a replacement, verifies shipment, replays the saved history and checks a separate cancellation.

```sh
go test ./examples/orders
SUTRA_ORDERS_TEST_URL=http://localhost:7233 SUTRA_API_KEY=sutra_local_dev_admin_key \
  go test -count=1 -v ./examples/orders
```

The first command skips the server test unless the test URL is set. In your service, also test a provider failure, repeated callbacks, cancellation during an activity and the outcome after a deployment.

| Symptom | First check |
| --- | --- |
| API cannot reach Sutra | Check the URL and `/readyz`. Inside containers, localhost points to that container. Use the server's network name. |
| 401 or 403 from Sutra | Check `whoami`, namespace and role. The demo API returns 502 for unclassified upstream errors. |
| Order stays open | Compare the queue and registered names, worker health, group limits, approval name and timer. Read the run's task error and pending activities. |
| Start timed out | Look up the ID or retry with the same request ID. A new request ID could create new work. |
| Unexpected duplicate shipment | Check the provider's stored operation key and the attempt history. A unique workflow ID alone cannot deduplicate external writes. |
| A new version stops making progress | Check the blocked flag and the worker build serving this queue. Follow [Deploy changes](#deploy-changes). |

[More troubleshooting](troubleshooting.md) · [All documentation](../README.md) · [Go SDK reference](https://pkg.go.dev/github.com/debrajrout/sutra/sdk)
