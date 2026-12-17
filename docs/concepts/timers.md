# Timers

## What it is

A **timer** is a durable wait inside a workflow. You call `sutra.Sleep` and the workflow waits. The wait can be seconds or days. The timer is stored in Postgres, so it survives worker restarts, server restarts and deploys.

While a workflow sleeps, no worker holds it in memory. The run costs one database row.

Stop the servers and move time forward:

<!-- demo: timer -->

## How to use it

Sleep for a fixed time:

```go
func ReminderWorkflow(ctx sutra.Context, in Reminder) (string, error) {
    if err := sutra.Sleep(ctx, 3*24*time.Hour); err != nil { // wait 3 days
        return "", err // canceled while waiting
    }

    _, err := sutra.ExecuteActivity[string](ctx, "SendReminder", in,
        sutra.ActivityOptions{StartToClose: time.Minute}).Get(ctx)
    return "sent", err
}
```

`Sleep` returns an error. It is `nil` when the time has passed. It is not `nil` when the wait was canceled.

Or create a timer future, so you can wait for it later:

```go
t := sutra.NewTimer(ctx, 10*time.Minute) // starts the timer now
// ... other steps can run here ...
t.Get(ctx) // waits for the timer to fire
```

`sutra.Sleep(ctx, d)` is the same as `sutra.NewTimer(ctx, d).Get(ctx)`.

### Cancel a timer

Make the timer from a cancelable context. Cancel it, and the timer stops at once:

```go
tctx, cancel := sutra.WithCancel(ctx)
timer := sutra.NewTimer(tctx, time.Hour)

// Wait for the timer, or a "go" signal, whichever comes first.
out := ""
sutra.NewSelector(ctx).
    AddFuture(timer, func() { out = "timer" }).
    AddReceive(sutra.GetSignalChannel(ctx, "go"), func(ch sutra.SignalChannel) {
        ch.Receive(ctx, nil)
        out = "signal"
    }).
    Select(ctx)
cancel() // the timer is no longer needed: remove it
```

A canceled timer's step ends as `CANCELED`. Its future returns `ErrCanceled`. See [Select and cancel scopes](select-and-cancel.md).

### A retry loop with waits

A common pattern is "try, wait, try again". Use `Sleep` for the wait. The wait is durable, so it can be days long:

```go
func SyncWorkflow(ctx sutra.Context, in SyncIn) (string, error) {
    opts := sutra.ActivityOptions{StartToClose: time.Minute}
    for attempt := 1; attempt <= 5; attempt++ {
        res, err := sutra.ExecuteActivity[string](ctx, "Sync", in, opts).Get(ctx)
        if err == nil {
            return res, nil
        }
        if attempt == 5 {
            return "", err
        }
        sutra.Sleep(ctx, time.Hour) // wait an hour before the next try
    }
    return "", nil
}
```

## How it works

1. When the workflow calls `Sleep`, Sutra saves a `timer` step with a `fire_at` time. The worker sends this to the server and stops running the code.
2. A **timer loop** runs on every server replica. It runs every `SUTRA_TIMER_INTERVAL` (500 milliseconds by default).
3. When a timer is due, the loop marks it done and puts a workflow task on the queue.
4. A worker picks up the task, replays the workflow, and the `Sleep` call returns.

Each pass looks up the earliest 500 due timer rows using a deadline index, locks available runs, and fires their due timers. Outages, contention and backlog can delay the fire. The workflow then waits for an available worker.

Each timer fires once. Replicas do not fire the same timer twice, because the loop locks the run row while it works.

## On failure

| What happens | Result |
|---|---|
| Worker crashes during a sleep | No effect. The timer is in the database. |
| Server restarts or deploys | No effect. The timer is kept. |
| Postgres is down when the timer is due | The loop logs a warning and tries again on the next tick. It fires when the database is back. |
| Servers are down when the timer is due | It fires soon after they come back. |
| Duration is zero or negative | It fires on the next timer check |
| The timer's context is canceled | It stops at once. `Sleep` or `Get` returns `ErrCanceled`. The step ends `CANCELED`. |

## Limits

- Precision is about 0.5 seconds, plus the time a worker takes to run the workflow again.
- Durations are measured in milliseconds. A duration under 1 millisecond is treated as 0.
- The timer step name is always `timer` in the journal.
- Tests that sleep take real time. There is no test kit with time skipping yet (`sdk/sutratest` is empty).
- There is no API yet to list timers. Cancel one with its context, from inside the workflow.

## See also

- [Workflows and the step journal](workflows-and-journal.md)
- [Signals](signals.md)
- [Select and cancel scopes](select-and-cancel.md)
- [Settings](../reference/settings.md): `SUTRA_TIMER_INTERVAL`
