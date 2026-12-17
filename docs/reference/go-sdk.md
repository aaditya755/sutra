# Go SDK overview

A quick lookup for the Go SDK. Import it like this:

```go
import sutra "github.com/debrajrout/sutra/sdk"
```

Every name and default here comes from the SDK source. For a first run, read [Getting started](../guides/getting-started.md).

## Create a client

| Call | What it does |
|---|---|
| `sutra.NewClient(opts)` | Makes a client. Set `URL`, `APIKey` and `Namespace`. |

```go
c, err := sutra.NewClient(sutra.ClientOptions{
    URL:       "http://localhost:7233",
    Namespace: "billing",
    APIKey:    os.Getenv("SUTRA_API_KEY"),
})
```

| `ClientOptions` field | What it does | Default |
|---|---|---|
| `URL` | Address of the Sutra server | none |
| `Namespace` | Keeps one project's workflows apart from another's | `default` |
| `APIKey` | Key sent with every call | none |
| `RetryFor` | How long calls retry while the server is unreachable | 2 minutes |
| `HTTPClient` | Set TLS or proxies | a client with no overall timeout |

See [Auth and namespaces](../concepts/auth-and-namespaces.md).

## Start and talk to a workflow

| Call | What it does |
|---|---|
| `StartWorkflow(ctx, opts, type, input)` | Starts a run. Returns a `*WorkflowRun`. If the ID is already open, the error passes `IsAlreadyStarted`. |
| `GetWorkflow(ctx, id)` | Returns a handle to the newest run of that ID. |
| `Get(ctx, out)` on a `*WorkflowRun` | Waits until the run closes, then decodes its result into `out`. |
| `SignalWorkflow(ctx, id, name, payload)` | Sends a named signal to the open run. See [Signals](../concepts/signals.md). |
| `SignalWithStart(ctx, opts, type, input, signalName, payload)` | Sends a signal to the open run, or starts a run and then sends the signal. See [Signal-with-start](../concepts/signal-with-start.md). |
| `Describe(ctx, id, runID)` | Returns a run. An empty `runID` means the newest run. See [Tags, search and live state](../concepts/tags-search-state.md). |
| `CancelWorkflow(ctx, id, reason)` | Asks the open run to cancel. The run can clean up, then closes as `CANCELED`. See [Cancel, terminate and continue-as-new](../concepts/cancel-terminate-continue-as-new.md). |
| `TerminateWorkflow(ctx, id, reason)` | Stops the open run now, with no cleanup. It closes as `TERMINATED`. |
| `RetryWorkflowTask(ctx, id)` | Runs a waiting (BLOCKED) workflow task now, not after its backoff. See [Versioning and BLOCKED runs](../concepts/versioning-and-blocked.md). |

```go
run, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: "order-42", Queue: "orders"}, "Order", order)
if err != nil {
    return err
}
var receipt string
err = run.Get(ctx, &receipt) // waits until the run closes
```

### StartOptions fields

| Field | What it does | Default |
|---|---|---|
| `ID` | Your workflow ID. Only one open run can have this ID. | none, required |
| `Queue` | The queue whose workers run the workflow | none, required |
| `ReusePolicy` | What to do if a closed run with this ID exists | `ALLOW_DUPLICATE` |
| `RequestID` | Makes retries of this call safe | a random ID for the call's retries |
| `Tags` | Searchable labels. `SetTags` can change them. | none |
| `ConcurrencyKey` | Puts the run in a concurrency group. If the group is full, the run waits as `QUEUED`. See [Concurrency groups](../concepts/concurrency-and-queue-limits.md). | none |
| `Priority` | Orders `QUEUED` runs in a group. Higher starts first. | 0 |
| `ExecutionTimeout` | Limit for the whole workflow, across continue-as-new runs | 0 (no limit) |
| `RunTimeout` | Limit for one run | 0 (no limit) |

## Inside a workflow

Workflow code gets a `sutra.Context`. Use the calls below for every step. Do not use `time.Now`, `time.Sleep`, random numbers or goroutines in workflow code. See [Determinism](../concepts/workflows-and-journal.md#determinism-rules).

| Call | What it does |
|---|---|
| `ExecuteActivity[T](ctx, name, input, opts)` | Runs an activity on a worker, with retries. `Get` returns the result or a `*sutra.Error`. See [Activities](../concepts/activities.md). |
| `Sleep(ctx, d)` | Waits for `d` (seconds to months). Returns `ErrCanceled` if `ctx` is canceled first. See [Timers](../concepts/timers.md). |
| `NewTimer(ctx, d)` | The same wait, as a future. Use it in a `Selector`. |
| `GetSignalChannel(ctx, name)` | Returns the channel for signals with that name. `Receive` waits for the next one. `ReceiveAsync` does not wait. See [Signals](../concepts/signals.md). |
| `NewSelector(ctx)` | Waits for the first of several futures or signal channels. Use `AddFuture`, `AddReceive`, then `Select`. If several are ready, the one added first wins. See [Select and cancel](../concepts/select-and-cancel.md). |
| `Await(ctx, cond)` | Blocks until `cond()` returns true. `cond` may only read workflow variables. See [Select and cancel](../concepts/select-and-cancel.md#await). |
| `ExecuteChildWorkflow[T](ctx, opts, type, input)` | Starts a child workflow with its own ID and returns a future for its result. If the child ID is already running, `Get` returns an error. See [Child workflows](../concepts/child-workflows.md). |
| `Run[T](ctx, name, fn)` | Runs a short `fn` once and saves its result in the journal. Do not use it for slow calls. See [Workflows and the step journal](../concepts/workflows-and-journal.md). |
| `Go(ctx, fn)` | Starts a workflow coroutine. This is the deterministic version of a goroutine. |
| `Now(ctx)` | Returns the current time, saved in the journal so replays see the same value. |
| `NewUUID(ctx)` | Returns a random UUID, saved in the journal so replays see the same value. |
| `SetState(ctx, v)` | Publishes a small state value. Read it with `Describe`. See [Tags, search and live state](../concepts/tags-search-state.md). |
| `SetTags(ctx, tags)` | Adds or changes the run's search tags. |
| `GetVersion(ctx, changeID, min, max)` | Lets you change code while runs are in flight. New runs get `max`. Runs that passed this point earlier get `DefaultVersion` (-1). See [Versioning and BLOCKED runs](../concepts/versioning-and-blocked.md). |
| `WithCancel(ctx)` | Returns a child context and its cancel function. Canceling it cancels the activities, timers and children started with it. See [Select and cancel](../concepts/select-and-cancel.md#cancel-scopes). |
| `NewDisconnectedContext(ctx)` | Returns a context that is not canceled when `ctx` is. Use it for cleanup after a cancel. |
| `NewContinueAsNewError(ctx, input)` | Return this error to close the run and start a fresh run with the same ID. See [Continue-as-new](../concepts/cancel-terminate-continue-as-new.md#continue-as-new). |
| `GetWorkflowInfo(ctx)` | Returns the workflow ID, run ID, type, queue, schedule fire time and deadline. See [Timeouts and deadlines](../concepts/timeouts-and-deadlines.md). |

```go
func OrderWorkflow(ctx sutra.Context, o Order) (string, error) {
    opts := sutra.ActivityOptions{StartToClose: 30 * time.Second}
    receipt, err := sutra.ExecuteActivity[string](ctx, "ChargeCard", o, opts).Get(ctx)
    if err != nil {
        return "", err
    }
    return receipt, nil
}
```

## Inside an activity

| Call | What it does |
|---|---|
| `GetActivityInfo(ctx)` | Returns the workflow ID, run ID, name, `Attempt` (1 for the first try), `IdempotencyKey` (the same for every attempt) and `Deadline`. See [Activities](../concepts/activities.md#info-about-the-attempt). |
| `RecordHeartbeat(ctx, details)` | Says the activity is alive. It does not block. Call it often when `HeartbeatTimeout` is set. If `ctx` is canceled, stop the work. See [Heartbeats](../concepts/activities.md#heartbeats). |
| `HeartbeatDetails(ctx, out)` | Decodes the details from the last heartbeat of an earlier attempt. Returns `false` if there are none. |
| `NewError(type, format, args...)` | Returns an error with a type. Retries follow the retry policy. |
| `NewNonRetryableError(type, format, args...)` | Returns an error that fails the activity at once, with no more attempts. |

## ActivityOptions and RetryPolicy

| `ActivityOptions` field | What it does | Default |
|---|---|---|
| `Queue` | Queue whose workers run the activity | the workflow's own queue |
| `StartToClose` | Max time for one attempt | 10 minutes, only if `HeartbeatTimeout` is also not set |
| `HeartbeatTimeout` | Max silence between heartbeats before the attempt counts as dead | no heartbeat check |
| `ScheduleToClose` | Max time for all attempts together | 0 (no limit) |
| `RetryPolicy` | How retries work | `nil` means the defaults below |

| `RetryPolicy` field | What it does | Default |
|---|---|---|
| `InitialInterval` | Wait before the second attempt | 1 second |
| `BackoffCoefficient` | Multiplies the wait after each failure | 2 |
| `MaxInterval` | Largest wait between attempts | 100 seconds (100 x `InitialInterval`) |
| `MaxAttempts` | Total attempts allowed | 0 (unlimited) |
| `NonRetryableTypes` | Error types that are not retried | none |

With `RetryPolicy: nil`, the waits are 1s, 2s, 4s, and so on, up to 100s. The activity keeps trying until it succeeds. See [Activities](../concepts/activities.md#retrypolicy).

## Run a worker

| Call | What it does |
|---|---|
| `NewWorker(c, queue, opts)` | Makes a worker for one queue. |
| `RegisterWorkflow(w, name, fn)` | Registers workflow code on a worker or a replayer. |
| `RegisterActivity(w, name, fn)` | Registers activity code on a worker. |
| `Start()` | Starts polling in the background. |
| `Stop()` | Shuts down gracefully. Waits up to `ShutdownGrace` for running tasks, then cancels the rest. |
| `Run(stop)` | Starts the worker and blocks until `stop` is closed. Then it stops gracefully. |
| `InterruptCh()` | Returns a channel that closes on SIGINT or SIGTERM. |
| `Health()` | Returns the worker's health now. |
| `HealthHandler()` | Serves health as JSON. It returns 200 when healthy and 503 when not. See [Health and supervision](../concepts/health-and-supervision.md). |
| `BuildQueue(queue, buildID)` | Returns the queue shared by one compatible build. See [Versioning and BLOCKED runs](../concepts/versioning-and-blocked.md#route-new-runs-to-a-build-queue). |

```go
w := sutra.NewWorker(c, "orders", sutra.WorkerOptions{})
sutra.RegisterWorkflow(w, "Order", OrderWorkflow)
sutra.RegisterActivity(w, "ChargeCard", ChargeCard)
w.Run(sutra.InterruptCh())
```

### WorkerOptions defaults

Zero values get these defaults. See [Task queues, workers and leases](../concepts/queues-workers-leases.md#workeroptions-defaults).

| Field | What it does | Default |
|---|---|---|
| `MaxConcurrentActivities` | Activities this worker runs at once | 100 |
| `MaxConcurrentWorkflowTasks` | Workflow tasks this worker runs at once | 10 |
| `ShutdownGrace` | Time `Stop` waits for running tasks | 10s |
| `WorkflowTaskHeartbeat` | How often a running workflow task renews its lease | 5s |
| `MaxWorkflowTaskTime` | Stops lease renewal for workflow code that runs too long | 1m |
| `WorkflowTaskCompletionTimeout` | Bounds the final save after replay | 2m |
| `Identity` | Owner name on tasks | hostname:pid:random |
| `HealthStallAfter` | Poll-loop stall time before `Health` is unhealthy | 3m (at least 2m) |
| `Logger` | Logger used by the worker | `slog.Default()` |
| `StickyCacheSize` | Workflows kept in memory. See [Sticky workers](../concepts/sticky-workers.md). | 0 (off) |
| `StagePayloadsOver` | Task completions bigger than this are staged. A negative value never stages. | 4 MiB |
| `StageMinPayload` | Smallest payload that is uploaded first | 16 KiB |
| `StageConcurrency` | Uploads at once | 4 |
| `StageBatchBytes` | Bytes per upload batch | 4 MiB |
| `StageTimeout` | Time limit for the uploads of one task | 5m |

Staging is for big fan-outs. See [Payloads and GCS](../concepts/payloads-and-gcs.md#big-fan-outs).

## Check errors

| Call | What it means |
|---|---|
| `IsAlreadyStarted(err)` | A run with this workflow ID is already open. |
| `IsCanceled(err)` | The error is, or wraps, a cancellation. |
| `IsNotFound(err)` | The workflow does not exist, or is not running. |
| `IsLeaseLost(err)` | This worker no longer owns the task. See [Leases and fencing](../concepts/queues-workers-leases.md#leases-and-fencing). |
| `IsNamespaceLimited(err)` | A namespace limit refused a new run. See [Namespace limits](../concepts/namespace-limits.md). |
| `NamespaceLimitError` | The typed error behind `IsNamespaceLimited`. It has `Code` and `RetryAfter`. Use `errors.As`. |
| `WorkflowFailedError` | Returned by `Get` when a run did not complete. `Status` is `FAILED` or `TERMINATED`. |
| `ErrCanceled` | Returned by durable calls whose context was canceled. |
| `APIError` | An error response from the server. It has `Status`, `Code`, `Message` and `RetryAfter`. |

## Schedules

Schedules live on the client and use the `api` package (`github.com/debrajrout/sutra/sdk/api`). See [Schedules](../concepts/schedules.md).

| Call | What it does |
|---|---|
| `CreateSchedule(ctx, api.Schedule)` | Creates a schedule, using a cron expression or an interval. |
| `GetSchedule(ctx, id)` | Returns the schedule with its next fire times and recent runs. |
| `ListSchedules(ctx)` | Returns all schedules. |
| `UpdateSchedule(ctx, s)` | Replaces the settings. Counters and history are kept. |
| `PauseSchedule(ctx, id, paused, note)` | Pauses or resumes a schedule. Fires missed while paused are not made up. |
| `TriggerSchedule(ctx, id)` | Starts the schedule's workflow now. Returns its workflow ID. |
| `DeleteSchedule(ctx, id)` | Deletes a schedule. |
| `PreviewBackfill`, `Backfill`, `ListBackfills`, `GetBackfill`, `CancelBackfill` | Starts runs for past fire times. Preview first. Set `RequestID` and `ExpectedCount` on `Backfill`. |

```go
s, err := c.CreateSchedule(ctx, api.Schedule{
    ID:     "daily-invoices",
    Spec:   api.ScheduleSpec{Cron: "0 2 * * *"},
    Action: api.ScheduleAction{WorkflowType: "InvoiceRun", Queue: "billing"},
})
```

The default overlap is `SKIP`. The default catch-up window is 1 hour.

## Test a change (Replayer)

A `Replayer` checks workflow code against saved histories, with no server. See [Replay testing](../guides/replay-testing.md).

| Call | What it does |
|---|---|
| `NewReplayer()` | Makes a replayer. It also checks step inputs. |
| `NewReplayerWithOptions(opts)` | Makes a replayer with options. Set `IgnoreInputs` to skip the input check. |
| `ReplayHistory(doc)` | Replays one history document. |
| `ReplayHistoryFile(path)` | Replays one JSON file. |
| `ReplayHistoryDir(dir)` | Replays every JSON file under `dir`. It returns an error if the folder is empty. |
| `ReplayHistoryJSON(b)` | Replays a history given as JSON bytes. |
| `Client.ExportHistory(ctx, id, runID)` | Gets the history of a real run. |
| `SaveHistory(path, doc)` and `LoadHistory(path)` | Write or read a history file. |
| `ReplayError` | Says why a history did not replay. It has `Kind`, `Seq` and `Message`. |

```go
r := sutra.NewReplayer()
sutra.RegisterWorkflow(r, "Order", OrderWorkflow)
if err := r.ReplayHistoryDir("testdata/histories"); err != nil {
    t.Fatal(err)
}
```

---

For every name, signature and field, see the [Go package reference on pkg.go.dev](https://pkg.go.dev/github.com/debrajrout/sutra/sdk).
