# Timeouts and deadlines (workflow)

## What it is

A **timeout** is a time limit on a workflow. A **deadline** is the exact moment the limit ends (start time plus the timeout).

Sutra has two workflow timeouts:

| Timeout | What it limits | Example |
|---|---|---|
| `ExecutionTimeout` | The whole workflow, across all its runs (including runs made by continue-as-new) | "The whole signup flow must finish within 7 days" |
| `RunTimeout` | One run only. Each continue-as-new run gets a fresh one | "Each batch run must finish within 1 hour" |

When a run is still open at its deadline, Sutra closes it with status `TIMED_OUT`. The run cannot retry or go on. Its error type is:
- `WorkflowExecutionTimeout` when the execution limit was the one that ended it.
- `WorkflowRunTimeout` when the run limit was.

These errors are never retried.

Activity timeouts are a different thing. See [Activities](activities.md#timeouts).

## How to use it

Set the limits when you start the workflow:

```go
run, err := c.StartWorkflow(ctx, sutra.StartOptions{
    ID:               "signup-7",
    Queue:            "signup",
    ExecutionTimeout: 7 * 24 * time.Hour, // whole signup, across continue-as-new
    RunTimeout:       time.Hour,          // each run of it
}, "SignupWorkflow", input)
```

For a child workflow, use `ChildOptions` the same way:

```go
child := sutra.ExecuteChildWorkflow[string](ctx, sutra.ChildOptions{
    ID:               "invoice-" + inv.ID,
    Queue:            "billing",
    ExecutionTimeout: 24 * time.Hour,
    RunTimeout:       10 * time.Minute,
}, "InvoiceWorkflow", inv)
```

A workflow can read its own deadline:

```go
info := sutra.GetWorkflowInfo(ctx)
if info.Deadline != nil {
    left := time.Until(*info.Deadline) // time left for this run
    // for example, skip optional work when little time is left
    _ = left
}
```

`info.Deadline` is the earlier of the two deadlines. It is `nil` when there is no timeout.

Other ways to set them:
- **Signal-with-start**: `ExecutionTimeout` and `RunTimeout` on the start options. See [Signal-with-start](signal-with-start.md).
- **Schedules**: `execution_timeout` and `run_timeout` in the schedule's `action`. Each scheduled run gets them. See [Schedules](schedules.md).
- **HTTP**: `execution_timeout` and `run_timeout` fields in the start request. See [HTTP API](../reference/http-api.md).

### How the two deadlines work together

- `execution_timeout` sets one deadline when the **first** run starts. Later continue-as-new runs keep that same deadline. It does not reset.
- `run_timeout` sets a new deadline for each run, from the moment that run starts.
- The run's deadline (`runs.deadline`) is the earlier of the two.

Example: `ExecutionTimeout` is 7 days and `RunTimeout` is 1 hour. A run that starts on day 6 at 10:00 has a run deadline of 11:00 that day. Its execution deadline is day 7 at 10:00. The earlier one, 11:00 on day 6, is the run's deadline.

## What happens when a run times out

A timeout uses the same rules as any close:

1. The run is marked `TIMED_OUT`. An event `WorkflowTimedOut` is written to its history. Its details include `deadline`, `late_ms` (how many ms after the deadline it closed), `abandoned_activities`, `abandoned_timers` and `was_queued`.
2. Running activities are abandoned, as on terminate. Their results are ignored.
3. Child workflows follow their **parent-close policy** (for example, cancel, terminate or leave running).
4. The parent workflow's child step fails with the timeout error.
5. The concurrency slot is freed, so a waiting run can start.

A run still waiting for a concurrency slot (`QUEUED`) can time out too. It closes the same way.

### Checks run on a timer

A timer loop runs on every server replica every `SUTRA_TIMER_INTERVAL` (500 ms by default). It finds runs past their deadline and closes them. Replicas do not close the same run twice.

Because of the loop, a run usually closes within about 0.5 s after its deadline. Under heavy load it can be later. The metric `sutra_deadline_lag_seconds` shows how late the most overdue run is.

### If the servers were down

If the servers were down past a deadline, the loop closes the overdue runs as soon as a server is back. Their `late_ms` shows how late they were.

## Failure cases

| Case | What happens |
|---|---|
| A run is still open at its deadline | It closes as `TIMED_OUT`, as above |
| The run finishes just before the deadline | It stays `COMPLETED`. No timeout. |
| A negative `ExecutionTimeout` or `RunTimeout` | `400 BAD_REQUEST`. Nothing is started. |
| Zero (or not set) | No limit |
| Continue-as-new before the run deadline | The new run gets a fresh run deadline. The execution deadline stays the same. |
| Parent times out with children still open | Children follow their parent-close policy |

## Limits

- Timeouts are checked about every 500 ms, so they are not exact to the millisecond. The run closes a little after its deadline.
- A run time limit is stored in milliseconds. Anything under 1 ms is rounded up to 1 ms.
- A timeout does not stop an activity that is already running on a worker. The activity is abandoned, and its result is ignored. The worker learns about it on its next heartbeat or result. Activities should check `ctx.Done()` so they stop early.
- Load test L12 started 5,000 runs that all timed out together. Each closed a median of 0.13 s after its deadline (p99 0.44 s). See [Testing](../testing/README.md).

## See also

- [Cancel, terminate, continue-as-new](cancel-terminate-continue-as-new.md)
- [Child workflows](child-workflows.md)
- [Activities: timeouts](activities.md#timeouts)
- [Metrics](../reference/metrics.md): `sutra_runs_timed_out_total` and `sutra_deadline_lag_seconds`
