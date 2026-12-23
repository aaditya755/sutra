# Moving from Temporal

This page is for teams that know the Temporal Go SDK. It maps each call to its Sutra version. It also lists the differences that will bite you. Still deciding? Read [when to use Sutra](when-to-use-sutra.md).

## The main differences

- **Names are strings.** Temporal lets you pass a function. Sutra uses a name, such as `"Charge"`. The worker registers the name. A typo shows up only when the code runs.
- **Sutra uses plain JSON.** There are no custom data converters.
- **There is no query call.** Use `SetState` in the workflow, and `Describe` from outside. See the table below.
- **Sutra has no workflow update call.** Send a signal, and have the workflow reply with a signal or with `SetState`.
- **`GetVersion` is only needed for runs that are open during a deploy.** New runs take the new path. See [Versioning and BLOCKED runs](../concepts/versioning-and-blocked.md).

## Client calls

| Temporal Go SDK | Sutra Go SDK | Notes |
|---|---|---|
| `client.ExecuteWorkflow(ctx, opts, wf, args)` | `c.StartWorkflow(ctx, sutra.StartOptions{ID, Queue, Tags, ConcurrencyKey, Priority}, "WorkflowName", input)` | Pass the name as a string. `TaskQueue` is `Queue`. |
| `client.GetWorkflow(ctx, id, runID).Get(ctx, &out)` | `c.GetWorkflow(ctx, id)` then `run.Get(ctx, &out)` | Follows continue-as-new on its own. |
| `client.SignalWorkflow(ctx, id, runID, name, arg)` | `c.SignalWorkflow(ctx, id, name, arg)` | No run ID. It goes to the open run. |
| `client.CancelWorkflow(ctx, id, runID)` | `c.CancelWorkflow(ctx, id, reason)` | Canceled workflow closes as `CANCELED`. |
| `client.TerminateWorkflow(ctx, id, runID, reason)` | `c.TerminateWorkflow(ctx, id, reason)` | Same idea. No run ID. |
| `client.DescribeWorkflowExecution(ctx, id, runID)` | `c.Describe(ctx, id, runID)` | Shows `state`, `tags`, `blocked`, `task_error`. |
| `client.ListWorkflow(ctx, req)` | `c.ListWorkflows(ctx, sutra.ListOptions{...})` | Search by `Tags`, not by search attributes. |
| Query (`client.QueryWorkflow`) | `c.Describe(ctx, id, "").State` | Not live. It returns the last value `SetState` saved. Works with no worker running. |

## Workflow calls

| Temporal Go SDK | Sutra Go SDK | Notes |
|---|---|---|
| `workflow.ExecuteActivity(ctx, Fn, args)` | `sutra.ExecuteActivity[T](ctx, "Name", input, opts)` | Returns a future. Call `.Get(ctx)`. |
| `workflow.ExecuteLocalActivity` | `sutra.Run(ctx, name, fn)` | Use only for quick work. The result is saved. |
| `workflow.Sleep(ctx, d)` | `sutra.Sleep(ctx, d)` | Returns an error. Check it. It returns `ErrCanceled` if canceled. |
| `workflow.NewTimer(ctx, d)` | `sutra.NewTimer(ctx, d)` | Future. Cancel it with `WithCancel`. |
| `workflow.GetSignalChannel(ctx, name)` | `sutra.GetSignalChannel(ctx, name)` | Same shape. |
| `ch.Receive(ctx, &v)` | `ch.Receive(ctx, &v)` | Same. |
| `ch.ReceiveAsync(&v)` | `ch.ReceiveAsync(&v)` | Same. |
| `workflow.NewSelector(ctx)` with `AddFuture` / `AddReceive` / `Select` | `sutra.NewSelector(ctx)` with `AddFuture` / `AddReceive` / `Select` | When two cases are ready, the first one added wins. |
| `workflow.WithCancel(ctx)` | `sutra.WithCancel(ctx)` | Returns `(ctx, cancel)`, same as Temporal. |
| `workflow.NewDisconnectedContext(ctx)` | `sutra.NewDisconnectedContext(ctx)` | Use it for cleanup after a cancel. |
| `temporal.IsCanceledError(err)` | `sutra.IsCanceled(err)` | |
| `workflow.ExecuteChildWorkflow(ctx, opts, wf, args)` | `sutra.ExecuteChildWorkflow[T](ctx, sutra.ChildOptions{ID, Queue, ParentClosePolicy}, "Name", input)` | Policies: `api.ParentCloseTerminate`, `api.ParentCloseRequestCancel`, `api.ParentCloseAbandon` (import `github.com/debrajrout/sutra/sdk/api`). |
| `workflow.SetQueryHandler(ctx, name, fn)` | `sutra.SetState(ctx, v)` | Push the value when it changes. Keep it small. |
| `workflow.UpsertSearchAttributes(ctx, m)` | `sutra.SetTags(ctx, m)` | No registration needed. |
| `workflow.GetVersion(ctx, id, minV, maxV)` | `sutra.GetVersion(ctx, id, minV, maxV)` | Same shape. Use `sutra.DefaultVersion` (-1). |
| `workflow.NewContinueAsNewError(ctx, wf, args)` | `sutra.NewContinueAsNewError(ctx, input)` | Pass only the input. The workflow type stays the same. |
| `workflow.Go(ctx, fn)` | `sutra.Go(ctx, func(ctx sutra.Context) {...})` | Starts a workflow coroutine. |
| `workflow.Await(ctx, cond)` | `sutra.Await(ctx, cond)` | Same idea. |
| `workflow.Now(ctx)` | `sutra.Now(ctx)` | Saved, so replays see the same time. |
| `workflow.SideEffect` | `sutra.Run(ctx, name, fn)` | Closest match. The value is saved. |
| `workflow.GetInfo(ctx)` | `sutra.GetWorkflowInfo(ctx)` | |

## Activity options and helpers

| Temporal | Sutra | Notes |
|---|---|---|
| `StartToCloseTimeout` | `StartToClose` | Same meaning, per attempt. |
| `HeartbeatTimeout` | `HeartbeatTimeout` | Same. Heartbeats extend the lease. |
| `ScheduleToCloseTimeout` | `ScheduleToClose` | One absolute deadline includes queue waits, retries and active attempts. |
| `TaskQueue` | `Queue` | Default: the workflow's queue. |
| `RetryPolicy{InitialInterval, BackoffCoefficient, MaximumInterval, MaximumAttempts, NonRetryableErrorTypes}` | `sutra.RetryPolicy{InitialInterval, BackoffCoefficient, MaxInterval, MaxAttempts, NonRetryableTypes}` | Same defaults: 1s start, x2, unlimited attempts. |
| `activity.RecordHeartbeat(ctx, d)` | `sutra.RecordHeartbeat(ctx, d)` | Does not block. |
| `activity.GetHeartbeatDetails(ctx, &out)` | `sutra.HeartbeatDetails(ctx, &out)` | |
| `activity.GetInfo(ctx)` | `sutra.GetActivityInfo(ctx)` | Has `IdempotencyKey`. Same for every attempt. |

## Plan the move

Temporal histories cannot be imported, so run both for a while.

1. Start with your simplest workflow. Send new runs to Sutra behind a flag you can turn off.
2. Let runs that are already on Temporal finish there.
3. Move the next workflow once the first has survived a deploy and a worker restart.

### Check before you move

- **Workflow IDs.** The code that sends a signal must use the same ID as the code that started the run. Compare both sides, including the prefixes on child workflow IDs.
- **Local activities.** Use `sutra.Run` for short, safe work. Use a normal activity for anything that calls another service.
- **Errors used as timers.** If an activity fails on purpose so that it is retried later, a loop with `sutra.Sleep` is easier to read.
- **Limits in your own code.** If you count running workflows before starting another, a [concurrency group](../concepts/concurrency-and-queue-limits.md) can do that for you.
- **Old version markers.** New runs on Sutra have no earlier history, so you can leave old `GetVersion` branches behind.

## See also

- [Writing workflows](writing-workflows.md)
- [Select and cancel scopes](../concepts/select-and-cancel.md)
- [Child workflows](../concepts/child-workflows.md)
- [Cancel, terminate and continue-as-new](../concepts/cancel-terminate-continue-as-new.md)
- [Versioning and BLOCKED runs](../concepts/versioning-and-blocked.md)
- [Tags, search and state](../concepts/tags-search-state.md)
- [Concurrency and queue limits](../concepts/concurrency-and-queue-limits.md)
