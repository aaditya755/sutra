# Activities

## What it is

An **activity** is a normal Go function that does the real work: call an API, write to a database, send a file. A workflow calls an activity by name. Sutra runs the activity on a worker, retries it if it fails, and gives the result back to the workflow.

Activities run **at least once**. A crash can make an attempt run again after it already did its work. Make activities safe to repeat (see "Idempotency" below).

## How to use it

Write the activity function. It takes a `context.Context` and an input, and returns an output and an error:

```go
func Charge(ctx context.Context, o Order) (string, error) {
    // call the payment API here
    return "receipt-" + o.ID, nil
}
```

Register it on the worker, then call it from the workflow:

```go
w := sutra.NewWorker(c, "orders", sutra.WorkerOptions{})
sutra.RegisterWorkflow(w, "OrderWorkflow", OrderWorkflow)
sutra.RegisterActivity(w, "Charge", Charge)
```

```go
opts := sutra.ActivityOptions{
    StartToClose: 30 * time.Second,
    RetryPolicy: &sutra.RetryPolicy{
        InitialInterval: time.Second,
        MaxAttempts:     5,
        NonRetryableTypes: []string{"CardDeclined"},
    },
}

receipt, err := sutra.ExecuteActivity[string](ctx, "Charge", o, opts).Get(ctx)
if err != nil {
    return "", err // all attempts failed, or the error was not retryable
}
```

`ExecuteActivity[T]` returns a future. `Get(ctx)` waits for the result and decodes it into `T`.

### ActivityOptions

| Field | Meaning | Default when not set |
|---|---|---|
| `Queue` | The queue whose workers run the activity | The workflow's own queue |
| `StartToClose` | Max time for **one attempt** | 10 minutes, but only if `HeartbeatTimeout` is also not set |
| `HeartbeatTimeout` | Max silence between heartbeats before the attempt counts as dead | No heartbeat check |
| `ScheduleToClose` | Time from scheduling through queue waits, attempts and retry backoff | No limit |
| `RetryPolicy` | How retries work (see below) | Retry forever (see below) |

If you set `HeartbeatTimeout` and not `StartToClose`, there is no time limit on one attempt. The heartbeat rule is the only limit.

### RetryPolicy

| Field | Meaning | Default |
|---|---|---|
| `InitialInterval` | Wait before the second attempt | 1 second |
| `BackoffCoefficient` | Multiply the wait by this after each failure | 2 (values below 1 also use 2) |
| `MaxInterval` | Largest wait between attempts | 100 x `InitialInterval` (100 seconds by default) |
| `MaxAttempts` | Total attempts allowed. 0 means no limit | Unlimited |
| `NonRetryableTypes` | Error types that should not be retried | none |

With the defaults, the waits are 1s, 2s, 4s, 8s, ... and stop growing at 100s. The activity keeps trying forever, until it succeeds or hits a non-retryable error.

If you pass `RetryPolicy: nil`, you get all the defaults.

Move the sliders to see how a policy behaves.

<!-- demo: retry -->

## Errors

Return an error to fail an attempt. Use the helpers so the error has a **type**:

```go
// Retryable: Sutra will try again (per the retry policy).
return "", sutra.NewError("GatewayDown", "payment gateway returned %d", code)

// Not retryable: the attempt fails for good, at once.
return "", sutra.NewNonRetryableError("BadInput", "amount must be positive")
```

Rules:
- `NewError` is retried, unless its type is in `NonRetryableTypes`.
- `NewNonRetryableError` is never retried.
- A plain Go error (from `errors.New`, for example) is retried, with type `Error`.
- A panic inside the activity is retried, with type `Panic`.

When every attempt has failed, the workflow's `Get` returns the last error. You can check its type with `errors.As` on `*sutra.Error`.

## Timeouts

Sutra has two timeouts that apply to each attempt:

| Timeout | Error type when it fires | When it fires |
|---|---|---|
| `StartToClose` | `StartToCloseTimeout` | One attempt ran longer than this |
| `HeartbeatTimeout` | `HeartbeatTimeout` | The activity did not send a heartbeat within this time |
| `ScheduleToClose` | `ScheduleToCloseTimeout` | The overall deadline elapsed while queued or running |

The per-attempt timeouts follow the retry policy unless the type is in `NonRetryableTypes`.

Sutra stores one absolute `ScheduleToClose` deadline when the activity is scheduled. Queue waits and retry backoff consume the same budget. The worker receives the earlier of the overall and per-attempt deadlines. PostgreSQL fences late claims, heartbeats and results even before the reaper runs. The reaper records `ScheduleToCloseTimeout` and wakes the workflow, including when no worker polls the activity queue. If another failure already rules out a retry within the remaining budget, the activity can fail earlier with its last error. Activities should observe their context deadline and use the idempotency key for external writes.

## Heartbeats

A long activity should tell Sutra it is alive. Set `HeartbeatTimeout` and call `RecordHeartbeat` often:

```go
opts := sutra.ActivityOptions{HeartbeatTimeout: 30 * time.Second}

func ProcessFile(ctx context.Context, in FileIn) (int, error) {
    var done int
    sutra.HeartbeatDetails(ctx, &done) // progress from the last attempt, if any

    for i := done; i < in.Rows; i++ {
        // ... process row i ...
        sutra.RecordHeartbeat(ctx, i+1) // "rows done so far"
    }
    return in.Rows, nil
}
```

How heartbeats work:
- `RecordHeartbeat(ctx, details)` never blocks. It saves the latest details in memory.
- The SDK sends the latest details to the server in the background. It checks for fresh progress every `HeartbeatTimeout / 3` (1 ms minimum, 30 s maximum). After a temporary send failure, it can retry a recent checkpoint. A newer report replaces it. Choose a timeout that leaves room for network and database delays.
- Each heartbeat extends the lease by `HeartbeatTimeout`.
- If no heartbeat arrives for `HeartbeatTimeout`, the server fails the attempt with type `HeartbeatTimeout`, and the retry policy decides what happens next.
- If you have a heartbeat timeout but never call `RecordHeartbeat`, the attempt will time out. Call it even when you have no details: `sutra.RecordHeartbeat(ctx, nil)`.
- The details are saved on the step. The next attempt reads them with `HeartbeatDetails(ctx, &out)`. It returns `false` if there are none.

If the server says this worker no longer owns the attempt (for example, the attempt timed out and was given to another worker, or the run was terminated), the context is canceled. Stop the work when `ctx.Done()` fires.

## Cancel

The workflow can cancel an activity. Use a cancel scope:

```go
actCtx, cancel := sutra.WithCancel(ctx)
f := sutra.ExecuteActivity[string](actCtx, "Long", in,
    sutra.ActivityOptions{StartToClose: time.Minute, HeartbeatTimeout: 10 * time.Second})

// ... later, when it is no longer wanted ...
cancel()
```

What happens:
- An activity that has not started is removed from the queue. Its step ends `CANCELED`.
- A running activity is flagged. Its next heartbeat reply says `cancel_requested: true`. The SDK then cancels the activity's `ctx`. Stop the work when `ctx.Done()` fires.
- A canceled activity is **not retried**.

A running activity can only learn about a cancel through a heartbeat. So set `HeartbeatTimeout` on any activity you may need to cancel. See [Select and cancel scopes](../concepts/select-and-cancel.md).

## Info about the attempt

```go
info := sutra.GetActivityInfo(ctx)
info.WorkflowID     // your workflow ID
info.RunID          // the run's ID
info.Name           // the activity name
info.Attempt        // 1 for the first attempt, 2 for the second, ...
info.IdempotencyKey // "<run_id>/<seq>": the same for every attempt
info.Deadline       // when this attempt's StartToClose ends (zero if none)
```

### Idempotency

An attempt can finish its work and then crash before it reports success. The next attempt then runs again. To avoid doing the work twice, pass `info.IdempotencyKey` to the other system. Most payment and messaging APIs accept an idempotency key.

```go
info := sutra.GetActivityInfo(ctx)
req.Header.Set("Idempotency-Key", info.IdempotencyKey)
```

## On failure

| What happens | Result |
|---|---|
| Activity returns a retryable error | Waits by the retry policy, then tries again |
| Activity returns a non-retryable error | Fails at once. The workflow gets the error. |
| Attempt runs past `StartToClose` | Fails with `StartToCloseTimeout`, retried per policy |
| No heartbeat within `HeartbeatTimeout` | Fails with `HeartbeatTimeout`, retried per policy |
| Worker crashes during an attempt | The lease runs out, which counts as a timeout. Retried per policy. |
| Worker shuts down cleanly (SIGTERM) | The attempt is handed back at once. This does **not** count as a failed attempt. |
| Worker's late result arrives after the lease ran out | Rejected (`LEASE_LOST`). The result is dropped. |
| A worker on the queue does not have this activity name | That attempt fails with `UnknownActivity` and follows the retry policy |
| The workflow cancels the activity | Not retried. The step ends `CANCELED`. See "Cancel" below. |
| The run is terminated while the activity runs | The next heartbeat gets `LEASE_LOST`. The worker drops the result. |

## Seeing a stuck activity

An activity can wait a long time. No worker may be free, a retry may be waiting, or the queue may be paused. Three views show what is going on.

**Pending activities** list every activity of a run that has not finished yet:

```bash
curl -s "http://localhost:7233/api/v1/namespaces/default/workflows/order-42/pending-activities" \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

Each row has a `state`:

| State | Meaning |
|---|---|
| `SCHEDULED` | Ready. It waits for a worker on its queue. |
| `STARTED` | A worker is running an attempt now. |
| `RETRY_WAIT` | The last attempt failed. The next one starts at `next_attempt_at`. |
| `CANCEL_REQUESTED` | Running, and the workflow asked it to stop. The worker learns this on its next heartbeat. |

The useful fields are:
- `attempt`: the attempt running now, or the next one. Shown as "3 / 5" when there is a limit, or "3 / ∞" when `max_attempts` is 0 (no limit).
- `last_failure`: the error from the last failed attempt.
- `worker` and `last_worker`: who holds the attempt now, and who ran the last one.
- `queue_paused`: `true` means the queue is paused, so no worker gets this activity.

**Run summary** explains the same run in plain sentences. Each item is a "blocker", the thing the run waits on:

```bash
curl -s "http://localhost:7233/api/v1/namespaces/default/workflows/order-42/summary" \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

```json
"blockers": [
  {"kind": "activity", "seq": 3, "name": "Charge", "state": "RETRY_WAIT",
   "until": "2026-11-26T10:05:00Z",
   "detail": "Charge is waiting to retry: attempt 3 / 5 starts in 42s. Last failure: GatewayDown: payment gateway returned 503"}
]
```

**Namespace list** finds stuck activities across all runs, most retried first:

```bash
curl -s "http://localhost:7233/api/v1/namespaces/default/pending-activities?state=RETRY_WAIT&min_attempt=100&limit=50" \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

From Go, the SDK has `client.PendingActivities(ctx, workflowID, runID)` and `client.RunSummary(ctx, workflowID, runID)`.

The run's event history shows the past: every failed attempt, with its error and wait. See [Event history](event-history.md).

## Many activities at once

When one workflow task starts many activities (a fan-out), they are saved in one batch. So a fan-out of 1,000 activities commits quickly, not one write at a time.

## Limits

- Activities run at least once. Make them idempotent.
- A running activity learns about a cancel only on its next heartbeat. Without `HeartbeatTimeout`, it cannot learn at all.
- Input and output are stored as JSON. Payloads over 64 KB go to GCS. The hard limit is about 10 MB, set by `SUTRA_PAYLOAD_MAX`. See [Payloads and GCS](payloads-and-gcs.md).
- Heartbeat details are also stored as JSON. Keep them small, for example a count, not the whole data set.
- `ScheduleToStart` (time in queue) is not built yet.
- Queue limits can hold activity tasks back (max running, max rate, pause). See [Concurrency and queue limits](concurrency-and-queue-limits.md).

## See also

- [Workflows and the step journal](workflows-and-journal.md)
- [Queues, workers and leases](queues-workers-leases.md)
- [Select and cancel scopes](select-and-cancel.md)
- [Writing workflows](../guides/writing-workflows.md)
