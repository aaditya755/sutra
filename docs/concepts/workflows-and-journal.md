# Workflows and the step journal

## What it is

A **workflow** is a normal Go function. It runs a list of steps in order. Each step can be an activity (real work), a timer (a wait), a signal (a message), or a local step (a quick call).

Sutra saves the result of every step in a **journal**. A journal is a list of saved step results, one row per step. If the worker crashes, Sutra runs the function again from the top. Steps that already have a saved result return that result at once. The function then continues from the step that did not finish.

Example of the idea:

```
Run 1:  step 1 Charge      -> saved (receipt-42)
        step 2 Sleep 3 days -> saved (timer)   worker lets go of the workflow
        ... 3 days later ...
Run 2:  step 1 Charge      -> returns saved receipt-42, no charge again
        step 2 Sleep        -> already done
        step 3 Ship         -> runs now
```

Step through it:

<!-- demo: replay -->

## How to use it

Write the workflow and register it on a worker:

```go
package orders

import (
    "time"

    sutra "github.com/debrajrout/sutra/sdk"
)

type Order struct {
    ID     string `json:"id"`
    Amount int    `json:"amount"`
}

func OrderWorkflow(ctx sutra.Context, o Order) (string, error) {
    opts := sutra.ActivityOptions{StartToClose: 30 * time.Second}

    receipt, err := sutra.ExecuteActivity[string](ctx, "Charge", o, opts).Get(ctx)
    if err != nil {
        return "", err // the workflow fails with this error
    }

    stamp := sutra.Now(ctx) // saved in the journal, so every replay sees the same time
    return receipt + " at " + stamp.Format(time.RFC3339), nil
}
```

Start it from any service:

```go
c, err := sutra.NewClient(sutra.ClientOptions{URL: "http://localhost:7233"})
if err != nil {
    return err
}
run, err := c.StartWorkflow(ctx,
    sutra.StartOptions{ID: "order-42", Queue: "orders"},
    "OrderWorkflow", Order{ID: "42", Amount: 499})
if err != nil {
    return err
}

var result string
if err := run.Get(ctx, &result); err != nil { // waits until the run closes
    return err
}
```

- `ID` is your workflow ID. Only one open run can use an ID at a time.
- `Queue` is the task queue. A worker on this queue runs the workflow code.
- The name `"OrderWorkflow"` must match the name used when the worker registered the function.
- If the function returns an error, the run ends as `FAILED`. If it returns a value, the run ends as `COMPLETED`.

### Durable calls

Each call that can wait or save a result is a durable call. Each one gets the next **sequence number** (seq 1, 2, 3, ...). Sutra saves it in the `steps` table with a **kind** and a **name**:

| Call | Kind | Name in journal |
|---|---|---|
| `sutra.ExecuteActivity` | `activity` | the activity name |
| `sutra.Sleep` / `sutra.NewTimer` | `timer` | `timer` |
| `sutra.Run`, `sutra.Now`, `sutra.NewUUID` | `local` | the step name (`sutra.now`, `sutra.uuid` for the last two) |
| `Receive` on a signal channel | `signal` | the signal name |
| `ExecuteChildWorkflow` | `child` | the child workflow type |

### Checking historical calls

On replay, Sutra checks each call against the journal. If seq 4 was an activity named `RcAdvance` but the new code calls `Sleep` at seq 4, the check fails. The worker also checks that the code visited all recorded steps before it handles new input. A historical task cannot schedule extra work or complete an open run early. For steps recorded since migration 0021, the scheduling task must match too. Migration 0022 records which task issued each workflow cancellation. Replay can use that record to detect a missing cancellation. See "What happens when the code changes" below.

## Ordered replay

Replay must show the same results in the same order, every time. Phase 2 makes this work, even when several branches finish in a different order from how they started.

Here is the problem. Two activities run in parallel: `A` and `B`.

```go
fa := sutra.ExecuteActivity[string](ctx, "A", nil, opts)
fb := sutra.ExecuteActivity[string](ctx, "B", nil, opts)

// Which one does the code check first?
sutra.NewSelector(ctx).
    AddFuture(fa, func() { fmt.Println("A first") }).
    AddFuture(fb, func() { fmt.Println("B first") }).
    Select(ctx)
```

Say `B` finished first in the real world. The workflow printed `B first`. On the next replay, `A` may already be finished, and the code could pick `A` instead. That would take a different path. Sutra prevents this.

How Sutra prevents it:
- Each step and each signal has a **seen task**. This is the workflow task that first saw its result.
- A workflow task is one run of the code, from start to the next wait. Each task has a number (1, 2, 3, ...).
- On replay, the SDK resumes the workflow as results become visible. It shows each result to the task that first saw it. When many steps are waiting, the SDK can look up results by that task number and wake just the steps whose results are ready.
- The workers report which steps and signals they saw when they complete a task. The server checks that the task number is right. A wrong number gets `409 CONFLICT`.

So in the example, `B` was seen first. The replay shows `B` first, every time, even if `A` is already done.

You do not need to do anything for this. It applies to every workflow. It is also why the order of your code matters: keep your branches and selectors in the same order on every deploy.

## Determinism rules

Replay must make the same calls in the same order every time. So workflow code must **not** do these things:

| Do not use | Use instead |
|---|---|
| `time.Now()` | `sutra.Now(ctx)` |
| `rand`, `uuid.New()` | `sutra.NewUUID(ctx)` |
| `go func() {...}()` | `sutra.Go(ctx, func(ctx sutra.Context) {...})` |
| `time.Sleep` | `sutra.Sleep(ctx, d)` |
| HTTP calls, DB calls, file reads | an activity, or `sutra.Run` for quick local work |
| Reading env vars or files that can change | pass the value in as workflow input |

`sutra.Run(ctx, name, fn)` runs `fn` once and saves its result. On replay the saved result is returned and `fn` does not run again. Use it only for short work, such as a quick DB read or a calculation. Slow calls belong in an activity.

If the worker crashes after `fn` ran but before the result was saved, `fn` runs again. So `fn` should be safe to repeat.

## What happens when the code changes

Suppose you deploy new code that changes the order of steps, while old runs are still waiting. Sutra does not fail the run. Here is what happens:

1. The worker replays the function and finds a mismatch.
2. The worker reports a **workflow task error** with type `NonDeterminism`. The message says which seq and which calls differ.
3. The run **stays `RUNNING`**. Nothing is lost.
4. Sutra tries the workflow task again with a wait between tries: 1s, 2s, 4s, and so on, up to 1 minute.
5. When a worker runs code that matches the journal, the next try works, and the run continues.

You can see the error in the run's `task_error` field (see [HTTP API](../reference/http-api.md)).

The same path is used when:
- the workflow code **panics** (`task_error` type `Panic`), or
- no worker on the queue has the workflow type (`task_error` type `UnknownWorkflowType`).

For planned changes, wrap the new path in `sutra.GetVersion`. A new change ID uses the old path while reconstructing committed tasks. Code reached for the first time in a new task can take the new path. See [Versioning and BLOCKED runs](versioning-and-blocked.md). After a fix, `RetryWorkflowTask` makes an unleased task ready now. A compatible worker still has to claim it.

## On failure

| What fails | What happens |
|---|---|
| Workflow function returns an error | Run is `FAILED`. The error is in `error`. |
| Workflow function panics | Task error `Panic`. Run stays `RUNNING` and is retried with backoff. |
| Code does not match the journal | Task error `NonDeterminism`. Run is BLOCKED. It stays `RUNNING` and is retried with backoff. |
| Worker crashes during a workflow task | The task lease runs out. Another worker replays the run. No saved step is lost. |
| Worker is slow and finishes late | Its result is rejected (`LEASE_LOST`). The journal does not change. |

## Limits

- The journal grows with every step. Each replay runs the whole function from the top. Keep loops short, or they get slow.
- The workflow task lease is 30s. The worker renews it with heartbeats while the code runs, so slow code keeps its task. Renewal stops after `MaxWorkflowTaskTime` (1 minute by default), so a stuck replay can be handed to another worker. Heavy work still belongs in activities.
- Workflow input and output are stored as JSON. Payloads over 64 KB go to GCS. The hard limit is 10 MB. See [Payloads and GCS](payloads-and-gcs.md).
- Use `Select` to wait for the first of several things. See [Select and cancel scopes](select-and-cancel.md).

## See also

- [Activities](activities.md): the real work, with retries and timeouts
- [Timers](timers.md): durable waits
- [Signals](signals.md): messages sent to a running workflow
- [Select and cancel scopes](select-and-cancel.md): wait for the first of several things
- [Child workflows](child-workflows.md): a workflow that runs another workflow
- [Cancel, terminate and continue-as-new](cancel-terminate-continue-as-new.md): ending and restarting runs
- [Versioning and BLOCKED runs](versioning-and-blocked.md): changing code safely
- [Writing workflows](../guides/writing-workflows.md): rules and patterns
