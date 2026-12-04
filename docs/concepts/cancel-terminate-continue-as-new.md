# Cancel, terminate and continue-as-new

These are three ways to end or restart a run. They are different. Pick the one that fits.

| You want to | Use | The run ends as |
|---|---|---|
| Stop a run, but let the code clean up | Cancel | `CANCELED` |
| Stop a run right now, no cleanup | Terminate | `TERMINATED` |
| Keep a run going forever, but with a fresh journal | Continue-as-new | `CONTINUED_AS_NEW` (a new run starts) |

## Cancel a workflow

### How to use it

From any service:

```go
err := c.CancelWorkflow(ctx, "order-42", "customer asked to stop")
```

In the workflow, the root context is canceled. Waits return `ErrCanceled`. Clean up with a **disconnected context**. It is not canceled, so your cleanup calls still run:

```go
func CancelableWF(ctx sutra.Context, in LongWFIn) (string, error) {
    _, err := sutra.ExecuteActivity[string](ctx, "Long", in, opts).Get(ctx)
    if sutra.IsCanceled(err) {
        dctx := sutra.NewDisconnectedContext(ctx)
        sutra.ExecuteActivity[string](dctx, "Cleanup", in, cleanupOpts).Get(dctx)
        return "", err // returning the canceled error closes the run as CANCELED
    }
    return "finished", err
}
```

Under the hood, a cancel is a signal named `sutra.cancel`. That name is reserved. `SignalWorkflow` with that name returns `BAD_REQUEST`.

### On failure

| What happens | Result |
|---|---|
| The run is still `QUEUED` (waiting for a concurrency slot) | Canceled at once. It never starts. |
| The workflow returns the canceled error | Run is `CANCELED`. Error type `Canceled`. |
| The workflow returns a different error | Run is `FAILED`. |
| The workflow never returns (it ignores the cancel) | The run stays open. Use terminate to stop it. |
| Cancel sent to a run that is not open | `NOT_FOUND` (HTTP 404) |

A child the workflow is waiting on is asked to cancel too. Any other open child follows its parent-close policy when the run closes.

## Terminate a workflow

Terminate is a hard stop. No workflow code runs after it.

```go
err := c.TerminateWorkflow(ctx, "order-42", "bad input, stopping")
```

- The run ends as `TERMINATED`. Its `error` has type `Terminated` and the reason.
- Its tasks are removed.
- A worker still running one of its activities gets `LEASE_LOST` on the next heartbeat, and drops the result.
- Children follow their parent-close policy. A child with the default `TERMINATE` policy is also terminated.

Use cancel first. Use terminate only when cancel is not enough.

## Continue-as-new

Continue-as-new closes the current run and starts a fresh run with the same workflow ID. Use it for long loops, so the journal does not grow without limit. Each workflow task reloads the journal and signals, including GCS-backed results. For recurring workflows, carry the minimum state into a new run at a completed batch boundary. Choose the batch size by measuring task pickup to completion with representative payloads on your deployment.

```go
type CounterIn struct {
    N, Max, Total int
}

func CounterWF(ctx sutra.Context, in CounterIn) (CounterIn, error) {
    sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: "tick"}, opts).Get(ctx)

    var v int
    for sutra.GetSignalChannel(ctx, "add").ReceiveAsync(&v) {
        in.Total += v
    }

    if in.N < in.Max {
        in.N++
        return in, sutra.NewContinueAsNewError(ctx, in) // start a fresh run with this input
    }
    return in, nil
}
```

What carries over to the new run:

| Carried over | Not carried over |
|---|---|
| Workflow ID, type and queue | The journal (steps start empty) |
| Tags | Unread signals are **moved** to the new run |
| Parent link (for a child workflow) | The old run's state |
| Concurrency slot (no new `QUEUED` wait) | |

The old run ends as `CONTINUED_AS_NEW`. `run.Get` on the old run follows the chain and returns the final result. To look at the newest run, use `c.Describe(ctx, id, "")`.

## On failure

| What happens | Result |
|---|---|
| Worker crashes during continue-as-new | The close and the new run happen in one transaction. Nothing is half done. |
| Cancel arrives after a continue-as-new | It goes to the new run, because that is the open one. |
| Continue-as-new input cannot be turned into JSON | The workflow code panics, which shows as a `Panic` task error. Keep inputs plain data. |

## Limits

- A cancel only gets through if the workflow code runs. A workflow that is `BLOCKED` will not see it until its code is fixed. See [Versioning and BLOCKED runs](versioning-and-blocked.md).
- Terminate skips cleanup. Use it only when you must.
- Continue-as-new does not tell the parent that the run closed. The parent waits for the final run, through the chain.
- **Timeouts are not cancel.** A run that passes its timeout closes as `TIMED_OUT`, not `CANCELED`. Continue-as-new keeps the workflow's execution deadline, but gives the new run a fresh run timeout. See [Timeouts and deadlines](timeouts-and-deadlines.md).

## See also

- [Child workflows](child-workflows.md)
- [Select and cancel scopes](select-and-cancel.md)
- [Signals](signals.md)
- [Concurrency and queue limits](concurrency-and-queue-limits.md)
