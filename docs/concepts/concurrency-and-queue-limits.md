# Concurrency groups and queue limits

These are two ways to slow work down on purpose:

- A **concurrency group** limits how many **runs** of a group can be `RUNNING` at once. For example, "at most 40 runs of this batch type."
- A **queue limit** limits **activity tasks** on a queue. For example, "at most 10 downloads at once" or "at most 5 starts per second."

## Concurrency groups

### How to use it

Set the limit for a group key:

```go
err := c.SetConcurrencyLimit(ctx, "import:acme", 40)
```

Start runs in the group. Give each run a `ConcurrencyKey`, and an optional `Priority` (higher starts first):

```go
run, err := c.StartWorkflow(ctx, sutra.StartOptions{
    ID:             "import-1001",
    Queue:          "imports",
    ConcurrencyKey: "import:acme",
    Priority:       10,
}, "ImportFile", in)
```

Check the group:

```go
groups, err := c.ListConcurrencyGroups(ctx)
// each group shows max_running, running and queued
```

How it works:
- If the group has a free slot, the run starts (`RUNNING`).
- If the group is full, the run is created as `QUEUED`. It is not running yet.
- When a run closes, its slot goes to the next `QUEUED` run. The highest priority goes first. Ties go to the oldest run. This happens in the same transaction as the close.
- Raising the limit starts all runs that now fit, in one batch, highest priority first.
- A group with **no** limit set has no limit.

### On failure

| What happens | Result |
|---|---|
| Group is full | Run is `QUEUED`. Nothing is lost. It starts when a slot frees. |
| Signal sent to a `QUEUED` run | Kept. The run gets it when it starts. |
| Cancel a `QUEUED` run | Canceled at once. It never starts. |
| Terminate a `RUNNING` run | Its slot goes to the next queued run. |
| Worker or server down | No change. Queued runs wait in the database. |

## Queue limits

### How to use it

Set the limits for an activity queue:

```go
import "github.com/debrajrout/sutra/sdk/api"

maxRunning := 10
maxRate := 5.0

err := c.SetQueueLimits(ctx, api.QueueSettings{
    Name:       "download",
    MaxRunning: &maxRunning, // at most 10 activities at once
    MaxRate:    &maxRate,    // at most 5 activity starts per second
    Burst:      5,           // a short burst of up to 5 is allowed
})
```

Pause a queue. No new activity on it starts until you unpause it. Each call replaces **all** the settings, so send the limits again with `Paused: true`:

```go
err := c.SetQueueLimits(ctx, api.QueueSettings{
    Name:       "download",
    MaxRunning: &maxRunning,
    MaxRate:    &maxRate,
    Burst:      5,
    Paused:     true, // leave out the limits and they are cleared
})
```

Fields left as `nil` mean "no limit". Send `Paused: false` to unpause.

Rules:
- Limits apply to **activity tasks**. They do not limit workflow tasks.
- `MaxRate` is a token bucket. Tokens refill at `MaxRate` per second, up to `Burst`.
- `Paused` stops new starts. Activities already running finish normally.

### On failure

| What happens | Result |
|---|---|
| Queue is full or over its rate | The task waits in the queue. Nothing is lost. |
| Queue is paused | Tasks wait. Workers do not get them until unpause. |
| Limits change while work runs | New limits apply to the next starts. Running tasks finish. |

## Limits

- Concurrency groups count only runs of that group. Runs with no key are not counted.
- Every `SetQueueLimits` call replaces all settings. Read the current ones first with `GET /api/v1/namespaces/{ns}/queues/{queue}` if you only want to change one.

## See also

- [Cancel, terminate and continue-as-new](cancel-terminate-continue-as-new.md)
- [Task queues, workers and leases](queues-workers-leases.md)
- [HTTP API](../reference/http-api.md): the concurrency-groups and queues routes
