# Versioning and BLOCKED runs

## What it is

Workflow code changes over time. A run can take days, so the code that started it may be old when it wakes up. Sutra gives you two ways to roll out changes:

- **`GetVersion`** lets new code take a new path, and lets old runs keep their old path.
- **Build queues** let new runs start on a separate queue while old workers finish their existing runs.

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

| When the code calls `GetVersion` | Version it gets |
|---|---|
| First call in a new workflow task with no recorded choice | `maxSupported` (1). Saved when the task completes. |
| First call while replaying a finished task with no recorded choice | `DefaultVersion` (-1), even if that task recorded no steps. |
| A choice already saved for this change ID | The saved version, if the code still supports it. |

When no old runs are left, you can remove the old branch. Raise `minSupported` to `1` and delete the `if`. Do this only after all old runs have closed.

## Route new runs to a build queue

For a change that needs separate workers, use `sutra.BuildQueue(queue, buildID)` to get a queue name for that build. For example, `sutra.BuildQueue("orders", "v2")` returns `orders@v2` and a nil error. Handle the error before starting a run or a worker. Use nonblank names without `@` and keep the full queue name URL-safe and at most 512 bytes.

```go
queue, err := sutra.BuildQueue("orders", "v2")
if err != nil {
    return err
}
worker := sutra.NewWorker(client, queue, sutra.WorkerOptions{})
sutra.RegisterWorkflow(worker, "Order", OrderWorkflow)
worker.Start()

_, err = client.StartWorkflow(ctx, sutra.StartOptions{ID: "order-42", Queue: queue}, "Order", order)
return err
```

Start the new workers before pointing new workflow starts at their queue. If you use schedules, update their start queue too. Sutra saves the queue on each run, so a run keeps using its recorded queue after a worker restart or cache miss. Keep workers on the old queue until its runs finish. Workflow tasks wait for a worker to poll their queue.

Activities and child workflows inherit the workflow queue when their own queue is empty. If you set an explicit queue, that queue needs its own workers. Continue-as-new keeps the run's queue. Only let compatible workers poll the same build queue.

## Rollout order

1. Deploy the new server and apply migrations 0021 and 0022. Let all old server replicas finish serving requests and shut down.
2. Upgrade all SDK workflow workers before relying on the new replay checks. Older SDK clients can still submit workflow-task completions without applying these checks.
3. Upgrade starters where you want to use `BuildQueue`. Keep compatible workers on any old queue that still has open runs.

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

If the new worker code matches the journal, the task can continue the run.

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

- Give each change guarded by `GetVersion` its own `changeID`. Reusing an ID for a different change is a bug.
- `GetVersion` must be called in the same order on every replay. Do not put it inside a loop or an `if` that depends on the time or on random values.
- Use the same build queue only for mutually compatible code. A worker that never calls a version check can ignore that marker. The server does not inspect worker binaries.
- A changed calculation, return value, or pending signal name can be invisible to replay if no recorded step differs. Test the actual workflow output and waits too.
- Live workers reuse historical results when arguments change. The offline Replayer checks available inputs by default.
- For a blocked run, drain incompatible pollers before retrying. Retry accelerates pending work and cannot undo an already completed run.
- BLOCKED runs never fail on their own. Watch for runs with `blocked: true`, and fix them.

## See also

- [Workflows and the step journal](workflows-and-journal.md): what a journal is, and the "what happens when the code changes" section
- [Cancel, terminate and continue-as-new](cancel-terminate-continue-as-new.md): a second way to move old runs to new code
