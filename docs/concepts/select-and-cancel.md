# Select and cancel scopes

## What it is

Often a workflow must wait for **the first of several things**. For example: "the activity finishes, or a pause signal comes, whichever is first."

- **Select** waits for the first ready case and runs only that case.
- A **cancel scope** is a context you can cancel. Cancel it, and the waits inside it stop. Any running activity inside it is asked to stop too.

Phase 1 could only wait for one thing at a time. Phase 2 adds both.

## How to use it

### Select

Make a selector. Add cases. Then call `Select`. The first case that is ready runs, and the others are ignored:

```go
f := sutra.ExecuteActivity[string](ctx, "Long", in, opts)

var result string
var err error
paused := false

sutra.NewSelector(ctx).
    AddFuture(f, func() { result, err = f.Get(ctx) }).
    AddReceive(sutra.GetSignalChannel(ctx, "pause"), func(ch sutra.SignalChannel) {
        ch.Receive(ctx, nil) // you must take the signal here
        paused = true
    }).
    Select(ctx)
```

Rules:
- For a future, the function should call `Get` on it.
- For a signal channel, the function must call `Receive` to take the signal. If it does not, the signal stays unread.
- If two cases are ready at the same time, the **one added first wins**. This is the same on every replay.

### Await

`sutra.Await(ctx, cond)` waits until `cond()` returns true. Use it when you want to wait for a condition in your own code:

```go
var done int
sutra.Go(ctx, func(ctx sutra.Context) {
    for i := 0; i < 3; i++ {
        sutra.ExecuteActivity[string](ctx, "Step", i, opts).Get(ctx)
        done++
    }
})
sutra.Await(ctx, func() bool { return done == 3 }) // waits until the goroutine finishes three steps
```

### ReceiveAsync

`ReceiveAsync(&out)` takes a signal if one is waiting. It never waits. It returns `true` if it took one:

```go
var v int
for sutra.GetSignalChannel(ctx, "add").ReceiveAsync(&v) {
    total += v
}
```

### Cancel scopes

Make a cancelable context from the workflow context. Keep the cancel function:

```go
actCtx, cancel := sutra.WithCancel(ctx)
f := sutra.ExecuteActivity[string](actCtx, "Long", in, opts)

// ... later, when you no longer need it ...
cancel()
```

When you cancel, this happens:

| What was waiting | What happens |
|---|---|
| A pending activity that has not started | Removed from the queue. Its step is `CANCELED`. Its future returns an error that `sutra.IsCanceled` detects. |
| A running activity | Flagged. The worker learns on its next heartbeat. Its own context is canceled, so its code can stop. The step ends `CANCELED`. It is **not** retried. |
| A timer | Canceled at once. Its future returns `ErrCanceled`. |
| A child workflow | The child is asked to cancel. The future returns `ErrCanceled`. |

Check for a cancel with `sutra.IsCanceled(err)`:

```go
res, err := f.Get(ctx)
if sutra.IsCanceled(err) {
    // we stopped it on purpose. Not a failure.
}
```

### Tell an activity to stop

A running activity only learns about a cancel on a heartbeat. So set `HeartbeatTimeout` and call `RecordHeartbeat` often. Then watch `ctx` in the activity code:

```go
opts := sutra.ActivityOptions{HeartbeatTimeout: 10 * time.Second}

func Long(ctx context.Context, in LongIn) (string, error) {
    for i := 0; i < in.Steps; i++ {
        select {
        case <-ctx.Done():
            return "", ctx.Err() // canceled: stop now
        case <-time.After(time.Second):
        }
        sutra.RecordHeartbeat(ctx, i) // "steps done so far"
    }
    return "done", nil
}
```

## On failure

| What happens | Result |
|---|---|
| Cancel a running activity with no heartbeat timeout | The activity cannot learn about the cancel. Set `HeartbeatTimeout` for any activity you may need to cancel. |
| Cancel a scope whose work is already done | Nothing happens. |

## Limits

- Cancel reaches a running activity only through its heartbeat. The SDK sends heartbeats about every `HeartbeatTimeout / 3`, so the activity learns within about that time.
- When several cases are ready, the first one added wins. Add the case you care about most first.
- `Sleep` also returns an error now. It returns `ErrCanceled` if its context was canceled. See [Timers](timers.md).
- The workflow context is canceled only by `WithCancel`, or by a workflow cancel. See [Cancel, terminate and continue-as-new](cancel-terminate-continue-as-new.md).

## See also

- [Activities](activities.md): heartbeats and retries
- [Signals](signals.md): receiving signals
- [Timers](timers.md): timers and cancel
- [Child workflows](child-workflows.md)
