# Sticky workers

## What it is

Each workflow task used to go to any free worker. That worker had to read the run's whole **journal** (the list of steps the run has already taken) before it could go on. For a long run, that cost more every time.

A **sticky worker** keeps the run with one worker. After each task, that worker keeps the run's state in memory. The next task sends open steps, newly closed steps, and signals the worker has yet to see. After each saved task, the worker releases the replay journal from the cache. It keeps the paused workflow, pending work, buffered signals, and values held by workflow code.

This is **off by default**.

A worker normally takes a task from its own cache first. Once a task has been available to everyone for a full sticky timeout, workers look for the oldest eligible task before checking their caches. For example, with a five-second timeout, a newly queued shared task gets priority after five seconds. A task reserved for another worker spends five seconds reserved and another five seconds in the shared queue before it gets priority. Workers skip locked rows, so the order can vary under load.

Two checks prove it is safe. A test runs 60 random histories and checks that every cached task gives the same result as a full replay. Database tests check the routing and the fallback timing, and that each task is claimed once when workers race.

## How to use it

Server settings (see [Settings](../reference/settings.md#scale-and-observability-settings)):

| Setting | Default | Meaning |
|---|---|---|
| `SUTRA_STICKY` | `off` | `on` turns sticky workers on |
| `SUTRA_STICKY_TIMEOUT` | `5s` (100ms to 1m) | How long other workers wait before they may take a run's task |

Worker setting (a Go option, see [Settings](../reference/settings.md#worker-settings-sdk-not-env-vars)):

```go
sutra.WorkerOptions{
    StickyCacheSize: 500, // how many runs this worker keeps in memory
}
```

The default is `0`, which means off. Each worker process gets its own random sticky ID.

How it works:

1. After a worker finishes a task, it keeps the run in memory. That includes the journal and the paused workflow code.
2. The completion tells the server the worker's sticky ID. The server saves it on the run.
3. The run's next task goes to that same worker. Other workers see it only after `SUTRA_STICKY_TIMEOUT`.
4. The task is **partial**. It contains open steps, newly closed steps, and signals the worker has yet to see. The worker uses its cached workflow state to resume.

Watch `sutra_sticky_tasks_total` by its `result` label (`hit`, `fallback`, `full`). Use `sutra_sticky_enabled` to see whether the setting is on. The alert `SutraStickyFallbackHigh` fires when fallbacks are high.

## On failure

| What happens | Result |
|---|---|
| The worker crashes, stops, or is gone | After the sticky timeout, any worker takes the task. It gets the full journal. |
| The cache drops a run (the least recently used runs go first), the worker restarts, or the cached state is not exactly the state after the last task | The worker asks the server for the full journal for the same lease (`POST .../workflow-tasks/{id}/full`), and replays it. |
| A task fails, the lease is lost, the task is requeued, or the code does not match the journal | The server clears the run's sticky owner. The worker drops its cached copy. |
| The run uses continue-as-new | A new run starts. It is not sticky until its first task. |

The owner gets an immediate notification. When several reservations on the same queue expire close together, the server groups the fallback checks. This can add up to 24 ms to a notification, capped at 5% of the configured timeout. The task itself becomes eligible as soon as its reservation expires. An active poll can take it then. If a notification is lost, each server still rechecks waiting queues once a second.

Archived runs have no tasks, so there is nothing to stick to.

## Limits

- **Off by default.** Turn it on for one namespace or one worker set first, and watch the metrics.
- **A dead worker costs time.** Each of its cached runs waits one sticky timeout on its next task.
- **Memory.** Cached workflows use memory for paused workflow code, pending work, buffered signals, and workflow values. A bigger `StickyCacheSize` can use more memory.
- **The journal is still the source of truth.** The cache is only a copy. Any doubt means a full replay.

## See also

- [Payload cleanup](payload-cleanup.md): a similar safety design for payload files
- [Workflows and the step journal](workflows-and-journal.md): what the journal is
- [Queues, workers and leases](queues-workers-leases.md): how tasks and leases work
- [Decision 0009: sticky workers](../decisions/0009-sticky-workers.md)
- [Settings](../reference/settings.md#scale-and-observability-settings)
- [Metrics](../reference/metrics.md)
