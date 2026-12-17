# Task queues, workers and leases

## What it is

- A **task queue** is a named line of work, for example `orders` or `pipeline`.
- A **worker** is a process you run. It listens to one queue and runs the workflows and activities registered on it.
- A **lease** is a worker's temporary claim on a task. While the lease is alive, only that worker may finish the task.
- A **fencing token** is the lease token (a random ID). The worker must send it with every result. Sutra rejects a result with the wrong token.

Sutra never pushes work to workers. Workers ask for work (this is called **long polling**).

## How to use it

Create a worker for one queue, register the code, and run it:

```go
c, err := sutra.NewClient(sutra.ClientOptions{URL: "http://localhost:7233"})
if err != nil {
    log.Fatal(err)
}

w := sutra.NewWorker(c, "orders", sutra.WorkerOptions{
    MaxConcurrentActivities:    100,
    MaxConcurrentWorkflowTasks: 10,
    ShutdownGrace:              10 * time.Second,
})
sutra.RegisterWorkflow(w, "OrderWorkflow", OrderWorkflow)
sutra.RegisterActivity(w, "Charge", Charge)

w.Run(sutra.InterruptCh()) // blocks; stops cleanly on Ctrl+C or SIGTERM
```

Use `w.Start()` and `w.Stop()` instead if you want to run the worker inside your own program loop. `examples/hello/main.go` does this.

Which queue is used:
- A **workflow** runs on the queue in `StartOptions.Queue`.
- An **activity** runs on `ActivityOptions.Queue`. If you leave it empty, it uses the workflow's queue.

So one workflow can call activities on another queue, for example a `download` queue for heavy work.

### WorkerOptions defaults

| Option | Meaning | Default |
|---|---|---|
| `MaxConcurrentActivities` | Activities this worker runs at once | 100 |
| `MaxConcurrentWorkflowTasks` | Workflow tasks this worker runs at once | 10 |
| `ShutdownGrace` | Time `Stop` waits for running activities before it hands them back | 10 seconds |
| `Identity` | Name shown as the owner of a task | `hostname:pid:random` |
| `WorkflowTaskHeartbeat` | How often a running workflow task renews its lease | 5 seconds |
| `MaxWorkflowTaskTime` | Renewal stops after this long, so a stuck replay can be handed over | 1 minute |
| `WorkflowTaskCompletionTimeout` | Maximum time for the final save after replay and staged uploads | 2 minutes |
| `Logger` | Where logs go | `slog.Default()` |

The worker starts 2 pollers for workflow tasks (only if it registered workflows) and 2 pollers for activities (only if it registered activities).

## Long polling

A poller asks the server for a task. The server waits up to `SUTRA_POLL_TIMEOUT` (60 seconds by default) for one to appear:
- If a task appears, the server returns it at once.
- If none appears in time, the server replies `204 No Content`. The poller asks again.
- A new task wakes waiting pollers at once. A background check every second catches anything missed.

Workers do not need an open port. They only make outgoing calls to the server.

## Leases and fencing

When a worker takes a task, Sutra gives it a lease:

| Task | Lease length |
|---|---|
| Workflow task | `SUTRA_WORKFLOW_TASK_LEASE` (30 seconds). Extended by workflow task heartbeats (see below). |
| Activity task | Until the next heartbeat is due (`HeartbeatTimeout`), or the end of the attempt (`StartToClose`), whichever is first. Each heartbeat extends it. |

Every call the worker makes for a task (complete, fail, heartbeat, release) carries the lease token. The server checks that the token still matches. If the lease has run out, or another worker now holds the task, the server answers **409 `LEASE_LOST`**.

Workflow heartbeats, and activity heartbeats or completions whose payloads stay inline, use the primary database pool only. Requests that write payloads to GCS still take the namespace lock and use the separate lock pool.

This stops a **zombie worker**. Imagine a worker that freezes, loses its lease, and wakes up later. Its late result is rejected. The journal does not change.

The SDK handles `LEASE_LOST` for you: it drops the late result and logs a message.

Freeze a worker and watch its late result being refused:

<!-- demo: lease -->

## The reaper

The **reaper** is a background loop in every server. It runs every `SUTRA_REAPER_INTERVAL` (1 second by default). It finds tasks whose lease has run out, which means the worker died or stalled:

- **Workflow task:** queued again for another worker. It counts as a failed attempt, so the next try waits with backoff.
- **Activity task:** counts as a failed attempt, with type `HeartbeatTimeout` or `StartToCloseTimeout`. The retry policy decides what happens next.

When many leases expire at once (for example, a crashed worker held 600 tasks), the reaper handles 8 runs at a time. Tasks of the same run are still handled one after another.

## Workflow task heartbeats

Workflow code runs on a worker. If it is slow, the 30-second lease could run out. So while the code runs, the worker sends a heartbeat every `WorkflowTaskHeartbeat` (5 seconds). Each heartbeat renews the lease.

```go
w := sutra.NewWorker(c, "orders", sutra.WorkerOptions{
    WorkflowTaskHeartbeat:          5 * time.Second,
    MaxWorkflowTaskTime:             time.Minute,
    WorkflowTaskCompletionTimeout: 2 * time.Minute,
})
```

- Slow workflow code keeps its task. No second worker takes it.
- One heartbeat covers replay, staging uploads, and the final save. If replay runs longer than `MaxWorkflowTaskTime`, renewal stops and the lease can expire. Workflow code that is still running holds its worker slot until it returns. The final save has its own `WorkflowTaskCompletionTimeout` bound.
- The heartbeat call is `POST /api/v1/namespaces/{ns}/workflow-tasks/{id}/heartbeat`. If the lease is already lost, the worker stops heartbeating.

## Graceful stop

`Worker.Stop()` (or `Run` after SIGTERM) does this, in order:

1. Stops asking for new tasks.
2. Waits up to `ShutdownGrace` for running tasks to finish.
3. When the grace time ends, cancels workflow-task network requests and remaining activities. Activities that return on cancellation are **released** and can be claimed immediately. An unfinished workflow task can be claimed again after its lease expires.

A released activity keeps its attempt number. A worker can resume it immediately during a rolling deploy.

Keep the grace time below your pod or process shutdown limit. In Docker or Kubernetes, the default kill timeout is often 30 seconds.

## On failure

| What happens | Result |
|---|---|
| Worker crashes | Its leases run out. The reaper hands the tasks to another worker. |
| Worker freezes, then wakes | Its late results get `LEASE_LOST` and are dropped. |
| No worker on a queue | Tasks wait in the queue. Nothing is lost. |
| Server replica dies | Other replicas serve the same queue. The SDK retries calls. |
| Server or database is down | The SDK retries the same call with backoff for up to 2 minutes (`RetryFor`). It does not keep results in memory for later. If the server is still down after 2 minutes, the call fails. |
| Shutdown takes longer than the grace time | Running activities are cancelled and released |

## Retries wake on time

A retry with backoff, or a failed workflow task, waits until its ready time. Sutra wakes it like this:

- When a task is put back with a delay, Sutra sends a notice that includes the ready time.
- Every server replica keeps the waiting tasks in order of ready time. It holds up to 100,000 of them. Wake-ups for the same queue within 5ms are merged.
- At the ready time, the replica wakes one waiting poller.
- The 1s recheck still runs. If the list is full or a notice is lost, the task starts late, but it is never lost.
- During a rolling deploy, old servers ignore the timed notice. Their 1s recheck still starts the task.

Example: a retry due at 10:00:05.000 starts at about 10:00:05.010 (wake-ups fire 10ms after the ready time, rounded up), not at the next 1s check.

## Limits

- Workflow replay can renew its lease for `MaxWorkflowTaskTime` (1 minute by default). Keep each replay quick.
- One worker listens to one queue. Run more workers to scale up. Use `MaxConcurrent...` to control how much each one does.
- Queue limits (max running tasks, max rate, pause) apply to activity tasks. Set them with `SetQueueLimits`. See [Concurrency and queue limits](concurrency-and-queue-limits.md).
- Concurrency groups limit how many **runs** of a group run at once. They are not per queue.

## See also

- [Activities](activities.md)
- [Concurrency and queue limits](concurrency-and-queue-limits.md)
- [Workflows and the step journal](workflows-and-journal.md)
- [Settings](../reference/settings.md): the server-side lease, poll and shutdown values
