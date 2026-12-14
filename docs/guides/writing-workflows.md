# Writing workflows

For a complete app, [run the order API and worker](service-integration.md). These patterns show individual steps. Read [Workflows and the step journal](../concepts/workflows-and-journal.md) first if you have not yet.

## The rules

1. **Same steps, same order, every time.** A worker may replay from the beginning. An incompatible recorded step can block a run with `NonDeterminism`. Some changes, including new arguments to an existing step, can go undetected.
2. **Use Sutra's versions of time and randomness.** `sutra.Now(ctx)` and `sutra.NewUUID(ctx)`, never `time.Now()` or `uuid.New()`.
3. **No direct I/O.** No HTTP calls, database queries, or file reads inside workflow code. Put them in an activity.
4. **No goroutines or channels.** Use `sutra.Go(ctx, fn)`, or just run steps in order.
5. **Keep inputs and outputs small.** Pass IDs, not whole data sets.

## What NOT to do

| Do not | Why | Do this instead |
|---|---|---|
| Call `time.Now()` or `time.Since()` | Each replay gets a different time | `sutra.Now(ctx)` |
| Call `rand` or `uuid.New()` | Each replay gets a different value | `sutra.NewUUID(ctx)` |
| Call an API or a database | Repeats on replay. Not safe. | Make an activity |
| Use `time.Sleep` | Holds a worker, and is lost on restart | `sutra.Sleep(ctx, d)` |
| Start `go func()` | Runs outside the journal | `sutra.Go(ctx, func(ctx sutra.Context) {...})` |
| Loop over a Go `map` and schedule a step per item | Go randomizes map order, so the step order changes on replay | Sort the keys first, or use a slice |
| Read an env var or config file that can change | A replay may see a different value | Pass the value in as input |
| Put a 5 MB file in the input | Large payloads increase storage and replay costs | Put the file in storage, pass the ID |
| Run a loop forever with no waits | The journal grows, and every replay gets slower | Bound the loop, or wait with `Sleep` between runs |
| Change step order in a deploy while runs are open | Open runs can block or make different decisions | [Version the change or isolate builds](service-integration.md#deploy-changes) |

## Pattern 1: retry a step after a long wait

Use `Sleep` between tries when the wait is long (minutes to days). Here the workflow controls retries, so each activity gets one attempt. Use this pattern only for repeatable operations with transient errors. Use a stable business key across steps.

```go
func SyncWorkflow(ctx sutra.Context, in SyncIn) (string, error) {
    opts := sutra.ActivityOptions{StartToClose: time.Minute, RetryPolicy: &sutra.RetryPolicy{MaxAttempts: 1}}
    for attempt := 1; attempt <= 5; attempt++ {
        res, err := sutra.ExecuteActivity[string](ctx, "Sync", in, opts).Get(ctx)
        if err == nil {
            return res, nil
        }
        if attempt == 5 || sutra.IsCanceled(err) {
            return "", err
        }
        if err := sutra.Sleep(ctx, time.Hour); err != nil {
            return "", err
        }
    }
    return "", nil
}
```

## Pattern 2: a long activity with heartbeats

Use this for work that takes minutes or hours, for example processing a big file. The heartbeat tells Sutra the work is alive. If the worker dies, the next attempt resumes from the last saved progress.

```go
// In the workflow:
opts := sutra.ActivityOptions{
    HeartbeatTimeout: 30 * time.Second,
    ScheduleToClose:  24 * time.Hour,
    RetryPolicy:      &sutra.RetryPolicy{MaxAttempts: 10},
}
total, err := sutra.ExecuteActivity[int](ctx, "ProcessFile", in, opts).Get(ctx)

// In the activity:
func ProcessFile(ctx context.Context, in FileIn) (int, error) {
    var done int
    sutra.HeartbeatDetails(ctx, &done) // where the last attempt stopped
    for i := done; i < in.Rows; i++ {
        if ctx.Err() != nil {
            return 0, ctx.Err() // lease lost or shutdown: stop now
        }
        if err := processRow(ctx, in, i); err != nil {
            return 0, err
        }
        sutra.RecordHeartbeat(ctx, i+1)
    }
    return in.Rows, nil
}
```

Rules for this pattern:
- Heartbeat at least once per `HeartbeatTimeout`. Each row above is a good heartbeat point. Keep each row's work well under the timeout.
- Save progress in the heartbeat, not in a local variable. Local variables are lost when the worker dies.
- Make `processRow` safe to repeat. Use a unique key per row, for example the activity idempotency key plus the row number.

## Pattern 3: wait for approval (signal)

```go
func ApprovalWorkflow(ctx sutra.Context, req Request) (string, error) {
    var decision string
    sutra.GetSignalChannel(ctx, "decision").Receive(ctx, &decision)
    return decision, nil
}
```

Send the decision from your app:

```go
err := c.SignalWorkflow(ctx, "req-"+reqID, "decision", "approved")
```

Notes:
- Waiting releases the worker slot. A sticky worker may retain workflow state in memory.
- For a deadline or cancellation, [select between approval, a timer and cancellation](../../examples/orders/workflow.go). A plain Receive waits for a message.
- Send signals with a stable workflow ID. If the ID is wrong, you get `404 NOT_FOUND`.

## Pattern 4: a quick local step

Use `sutra.Run` for a quick, repeatable local calculation. The result is saved, so replays do not repeat it.

```go
count, err := sutra.Run(ctx, "count-items", func() (int, error) {
    return len(in.Items), nil
})
```

Keep `fn` short. If it fails, the error is saved, and the workflow sees it. If the worker crashes before the result is saved, `fn` runs again, so it must be safe to repeat.

## Pattern 5: delegate work to a child

Register the child workflow before starting the worker. Use a stable child ID and wait on the returned future. This example assumes the child accepts an order ID and returns a tracking number.

```go
func Fulfillment(ctx sutra.Context, orderID string) (string, error) {
    return sutra.ExecuteChildWorkflow[string](ctx, sutra.ChildOptions{
        ID: "shipment-" + orderID,
    }, "Shipment", orderID).Get(ctx)
}
```

Choose a [parent close policy](../concepts/child-workflows.md) if the parent may finish first. For a separate, independent workflow started from an activity, use a client with permission to start runs and a stable request ID. A worker key alone cannot start one through the client API.

## Pattern 6: run two checks in parallel

Suppose an order needs an address check and a stock check. Both take the order ID and return a boolean. Register both activities on the worker. Start both before waiting, so either can run first. Read both results even if one failed.

```go
func CheckOrder(ctx sutra.Context, id string) (bool, error) {
    opts := sutra.ActivityOptions{
        StartToClose: 10 * time.Second,
        ScheduleToClose: time.Minute,
        RetryPolicy: &sutra.RetryPolicy{MaxAttempts: 3},
    }
    address := sutra.ExecuteActivity[bool](ctx, "CheckAddress", id, opts)
    stock := sutra.ExecuteActivity[bool](ctx, "CheckStock", id, opts)
    valid, addressErr := address.Get(ctx)
    available, stockErr := stock.Get(ctx)
    if addressErr != nil {
        return false, addressErr
    }
    if stockErr != nil {
        return false, stockErr
    }
    return valid && available, nil
}
```

For large orders, schedule a limited batch at a time. Add [queue limits](../concepts/concurrency-and-queue-limits.md#queue-limits) if other workflows share the provider.

## Checklist before you deploy a change

- [ ] Did I change the order of any `ExecuteActivity`, `Sleep`, `Receive`, `Run`, `Now` or `NewUUID` call?
- [ ] Did I add a `time.Now`, `rand`, goroutine or direct I/O to workflow code?
- [ ] Are the activity options set (`StartToClose` or `HeartbeatTimeout`)?
- [ ] Is every long activity sending heartbeats?
- [ ] Are the activities safe to run twice?
- [ ] If the order changed, did I [guard the change or isolate builds](service-integration.md#deploy-changes)?
- [ ] Did I [replay representative histories](replay-testing.md) and verify actual outputs, messages and error paths?

See the [feature guide](service-integration.md#feature-guide) for cancellation, continuation, scheduling and operations.
