# Versioning and BLOCKED runs

## What it is

Workflow code changes over time. A run can take days, so the code that started it may be old when it wakes up. Two tools help:

- **`GetVersion`** lets new code take a new path, and lets old runs keep their old path.
- **BLOCKED** is what happens when the code does not match a run's journal. The run is not lost. It waits until you deploy code that matches.

## How to use it

Wrap a planned change in `GetVersion`:

```go
func OrderWorkflow(ctx sutra.Context, o Order) (string, error) {
    if sutra.GetVersion(ctx, "add-fraud-check", sutra.DefaultVersion, 1) == 1 {
        if _, err := sutra.ExecuteActivity[string](ctx, "FraudCheck", o, opts).Get(ctx); err != nil {
            return "", err
        }
    }

    return sutra.ExecuteActivity[string](ctx, "Charge", o, opts).Get(ctx)
}
```

The arguments are `(ctx, changeID, minSupported, maxSupported)`:
- `changeID` names the change. Use a new name for each change.
- `maxSupported` is the version new runs get. Here it is `1`.
- `minSupported` is the oldest version the code still accepts. `sutra.DefaultVersion` (-1) means "runs from before this change".

How the version is picked:

| Run | Version it gets |
|---|---|
| A new run, started after the deploy | `maxSupported` (1). Saved with the run. |
| A run that was already past this point before the deploy | `DefaultVersion` (-1) |

The choice is saved in the run, so a run always keeps the same branch.

When no old runs are left, you can remove the old branch. Raise `minSupported` to `1` and delete the `if`. Do this only after all old runs have closed.

## BLOCKED runs

A run is **BLOCKED** when its code no longer matches its journal. For example, a step was renamed, or a step was removed without `GetVersion`.

What Sutra does:
1. The worker replays the run and finds a different call at some seq.
2. The worker reports a task error with type `NonDeterminism`.
3. The run **stays `RUNNING`**. It is marked `blocked`.
4. Sutra retries the task with a wait: 1s, 2s, 4s, and so on, up to 1 minute.

Check a run:

```go
run, _ := c.Describe(ctx, "order-42", "")
fmt.Println(run.Status, run.Blocked)   // RUNNING true
fmt.Println(run.TaskError.Type)        // NonDeterminism
```

Fix the code, deploy it, then retry now instead of waiting for the backoff:

```go
err := c.RetryWorkflowTask(ctx, "order-42")
```

The run continues from where it stopped. No step is lost.

Over HTTP, the same call is `POST /api/v1/namespaces/{ns}/workflows/{wid}/retry-task`.

## On failure

| What happens | Result |
|---|---|
| Code does not match the journal | `task_error` `NonDeterminism`. Run is BLOCKED. Retries back off. |
| Workflow code panics | `task_error` `Panic`. Run stays `RUNNING`. Retries back off. |
| No worker has this workflow type | `task_error` `UnknownWorkflowType`. Retries back off. |
| `GetVersion` finds a version outside your range | `NonDeterminism`. Run is BLOCKED. |
| Code is fixed and deployed | The next retry runs the code and clears `task_error`. |
| Code is never fixed | The run stays BLOCKED. It does **not** fail by itself. Terminate it, or fix the code. |

## Limits

- Every planned change needs its own `GetVersion` with its own `changeID`. Reusing an ID for a different change is a bug.
- `GetVersion` must be called in the same order on every replay. Do not put it inside a loop or an `if` that depends on the time or on random values.
- `GetVersion` only protects code paths you wrapped. A change you did not wrap still causes BLOCKED.
- BLOCKED runs never fail on their own. Watch for runs with `blocked: true`, and fix them.

## See also

- [Workflows and the step journal](workflows-and-journal.md): what a journal is, and the "what happens when the code changes" section
- [Cancel, terminate and continue-as-new](cancel-terminate-continue-as-new.md): a second way to move old runs to new code
