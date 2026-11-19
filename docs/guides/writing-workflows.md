# Writing workflows

This guide gives the rules first, then patterns you can copy. Read [Workflows and the step journal](../concepts/workflows-and-journal.md) first if you have not yet.

## The rules

1. **Same steps, same order, every time.** The workflow code replays from the top on every task. If a step's order changes, the run gets stuck with a `NonDeterminism` error until the old order returns.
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
| Put a 5 MB file in the input | Large inputs are stored in the database | Put the file in storage, pass the ID |
| Run a loop forever with no waits | The journal grows, and every replay gets slower | Bound the loop, or wait with `Sleep` between runs |
| Change step order in a deploy while runs are open | Open runs get `NonDeterminism` and stop | Keep the order, or wait for open runs to finish |

## Pattern 1: retry a step after a long wait

Use `Sleep` between tries when the wait is long (minutes to days). Activity retries cover short waits.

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
        sutra.Sleep(ctx, time.Hour)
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
- Make `processRow` safe to repeat. Use `info.IdempotencyKey` with outside systems.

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
- A workflow waiting on a signal uses no memory. It can wait for days.
- Phase 1 has no timeout on a signal wait. If you need "approve within 3 days, else reject", wait for `Select` (Phase 2) or send a reminder with a separate workflow.
- Send signals with a stable workflow ID. If the ID is wrong, you get `404 NOT_FOUND`.

## Pattern 4: a quick local step

Use `sutra.Run` for a quick read or a calculation. The result is saved, so replays do not repeat it.

```go
count, err := sutra.Run(ctx, "count-open-items", func() (int, error) {
    return db.CountOpen(context.Background(), in.AccountID) // quick query only
})
```

Keep `fn` short. If it fails, the error is saved, and the workflow sees it. If the worker crashes before the result is saved, `fn` runs again, so it must be safe to repeat.

## Pattern 5: start another workflow from an activity

An activity can start a new workflow. Give the new one a stable ID, so a retry of the activity does not start it twice:

```go
// c is a *sutra.Client made once at startup and shared.
func StartPipeline(ctx context.Context, c *sutra.Client, in PipeIn) (string, error) {
    run, err := c.StartWorkflow(ctx, sutra.StartOptions{
        ID:    "pipe-" + in.JobID,          // stable: same job, same ID
        Queue: "pipeline",
    }, "ExportReport", in)
    if sutra.IsAlreadyStarted(err) {
        return "already running", nil
    }
    if err != nil {
        return "", err
    }
    return run.RunID, nil
}
```

Note: this is safe to repeat only because the ID is stable. Child workflows (Phase 2) are the cleaner way to do this.

## Checklist before you deploy a change

- [ ] Did I change the order of any `ExecuteActivity`, `Sleep`, `Receive`, `Run`, `Now` or `NewUUID` call?
- [ ] Did I add a `time.Now`, `rand`, goroutine or direct I/O to workflow code?
- [ ] Are the activity options set (`StartToClose` or `HeartbeatTimeout`)?
- [ ] Is every long activity sending heartbeats?
- [ ] Are the activities safe to run twice?
- [ ] If the order changed, are there open runs on the old order? If yes, wait for them to finish, or keep the old order.

## Limits in Phase 1

- No `Select`, no child workflows, no cancel, no continue-as-new, no `Version` marker.
- No test kit with time skipping yet.
- Activities cannot be cancelled on request.

See [Activities](../concepts/activities.md) and [Timers](../concepts/timers.md) for details.
