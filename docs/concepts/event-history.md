# Event history

## What it is

The **event history** is a list of what happened to one run, in order. Each row is one **event**: a short fact, such as "activity `Charge` failed on attempt 3" or "the run completed".

Use it to answer "what happened, and when?" for a run. It is stored in the table `run_events`.

Two promises make it safe to trust:

- Each event is written in the **same database transaction** as the state change it describes. A transaction is a group of database writes that either all happen or none do. So the history and the run state never disagree, even after a crash.
- Events hold **small facts only**: ids, sizes, the worker name, the attempt number, and errors (cut to 2 KB). They never hold your payloads (the input and output data of your workflow).

Unlike Temporal, Sutra writes an event for **every failed activity attempt**. You can see each retry. The number of these is capped (see "Keeping the history small" below).

## How to use it

Read a run's events with the HTTP API:

```bash
curl -s "http://localhost:7233/api/v1/namespaces/default/workflows/order-42/events?limit=2" \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

```json
{
  "events": [
    {"id": 101, "number": 1, "at": "2026-11-26T10:00:00Z", "type": "WorkflowStarted",
     "details": {"workflow_type": "OrderWorkflow", "queue": "orders", "input_bytes": 212}},
    {"id": 102, "number": 2, "at": "2026-11-26T10:00:00Z", "type": "ActivityScheduled",
     "seq": 1, "details": {"name": "Charge"}}
  ],
  "total": 9,
  "next": "102"
}
```

- `id` is a global number. It only goes up, so use it to sort events across runs.
- `number` counts from 1 inside one run. It is the "event 1, event 2, ..." number.
- `total` is the count of all events in the run. Filters do not change it.
- `next` is the cursor for the next page. Send it back as `cursor=102`. It appears only when the page was full.
- `attempt_event_cap` is the cap on per-attempt events in use (see below). `0` means all attempts are kept.

Useful options:

| Option | What it does |
|---|---|
| `run_id` | Pick one run. Without it, the newest run is used. |
| `limit` | 1 to 1000. Default 100. |
| `order=desc` | Newest first. |
| `type=A,B` | Only these event types, for example `type=ActivityAttemptFailed,ActivityFailed`. |
| `seq=<step>` | Only the events of one step, for example `seq=3`. A bad value returns `400`. |

From Go, use the SDK:

```go
page, err := client.Events(ctx, "order-42", sutra.EventsOptions{
    Limit: 50,
    Types: []string{"ActivityAttemptFailed"},
})
all, err := client.AllEvents(ctx, "order-42", runID) // every event, in order
```

## Event list

Names come from `sdk/api/diagnostics.go`.

| Event | When it happens | Key details |
|---|---|---|
| `WorkflowStarted` | A run starts (by a client, a schedule or a parent) | `workflow_type`, `queue`, `input_bytes`, `parent_run_id`, `schedule_id`, `continued_from`, `request_id` |
| `WorkflowDequeued` | A `QUEUED` run gets a free concurrency slot | `concurrency_key` |
| `WorkflowCancelRequested` | Someone asked the run to cancel | `reason` |
| `WorkflowCompleted` | The run finished with a result | `result_bytes` |
| `WorkflowFailed` | The run failed | `error` |
| `WorkflowCanceled` | The run was canceled | `was_queued`, `abandoned_activities`, `abandoned_timers` |
| `WorkflowTerminated` | The run was forced to stop | `error`, `abandoned_activities`, `abandoned_timers` |
| `WorkflowContinuedAsNew` | The run ended and a new run took over | `result_bytes`. The new run's `WorkflowStarted` has `continued_from`. |
| `WorkflowTaskCompleted` | Your workflow code ran and sent its next steps | `task` (task number), `commands`, `scheduled_at`, `started_at`, `worker` |
| `WorkflowTaskFailed` | Your workflow code raised an error or panicked. A retry is scheduled. | `error`, `retry_in_ms`, `task`, `started_at` |
| `WorkflowTaskTimedOut` | A worker held the workflow task too long and the lease ran out | `started_at` |
| `WorkflowTaskReleased` | A worker gave the task back while it shut down | |
| `WorkflowTaskRetryRequested` | An admin pressed "Retry now" for a blocked run | |
| `ActivityScheduled` | The workflow asked for an activity | `name`, `queue`, `input_bytes`, and the timeouts set |
| `ActivityAttemptFailed` | One attempt failed or timed out. Another attempt will run. | `worker`, `error`, `retry_in_ms`, `next_attempt_at`, `started_at` |
| `ActivityCompleted` | An attempt succeeded | `output_bytes`, `worker`, `started_at` |
| `ActivityFailed` | The last attempt failed. No more retries. | `error` |
| `ActivityTimedOut` | The final failure was a timeout | `error` |
| `ActivityCancelRequested` | The workflow asked a running activity to stop | |
| `ActivityCanceled` | The activity was canceled | `before_start` (true if it never ran), `error` |
| `ActivityReleased` | A worker gave an attempt back while it shut down. This is not a failed attempt. | `worker` |
| `TimerStarted` | A timer was set | `name`, `duration` |
| `TimerFired` | A timer went off | |
| `TimerCanceled` | A timer was canceled before it fired | |
| `SignalReceived` | A signal arrived | `name`, `payload_bytes`, `request_id` (if sent) |
| `SignalConsumed` | The workflow read the signal | `name`, `signal_id` |
| `LocalStepRecorded` | A local step (a small piece of code whose result is saved) finished | |
| `ChildWorkflowStarted` | A child workflow started | `child_workflow_id`, `child_run_id`, `workflow_type`, `queue` |
| `ChildWorkflowStartFailed` | A child workflow could not start (for example, its workflow ID is already running) | `child_workflow_id`, `workflow_type`, `error` |
| `ChildWorkflowCompleted` | A child workflow finished with a result | `child_workflow_id`, `child_run_id`, `status` |
| `ChildWorkflowFailed` | A child workflow failed | `child_workflow_id`, `child_run_id`, `status`, `error` |
| `ChildWorkflowCancelRequested` | The parent asked a child to cancel | |
| `VersionRecorded` | A code version choice was saved (`GetVersion`) | `change_id`, `version` |
| `TagsUpdated` | The run's tags changed | `keys` |
| `StateUpdated` | The run's saved state changed | `bytes` |

Notes:
- There is **no** "activity started" event. A start is not written, to keep the history short. The current attempt is shown in the pending activities view instead (see [Activities](activities.md#seeing-a-stuck-activity)).
- Heartbeats are **not** events. They are counted in usage instead (see [Usage](usage.md)).
- Events marked "Key details" may have more fields. The list shows the most useful ones.

## Keeping the history small

A retry-forever activity could write thousands of failure events. To stop that, Sutra caps the per-attempt events for each step:

- Attempts 1 to 50 (the default) are all recorded.
- After that, only every 100th attempt is recorded (attempt 100, 200, 300, ...).
- The cap applies to `ActivityAttemptFailed`, `WorkflowTaskFailed` and `WorkflowTaskTimedOut`.
- The cap is set by `SUTRA_HISTORY_MAX_ATTEMPT_EVENTS`. See [Settings](../reference/settings.md#history-and-usage-settings).
- The events response and the run summary return the cap in use as `attempt_event_cap`.

The **pending activities** view always shows the current attempt, even when its event is not recorded. So a stuck activity is never hidden by the cap.

Example: an activity retries 214 times with the default cap. The history has 50 attempt events, plus the events at attempts 100 and 200. Attempt 214 is still visible in the pending activities view.

When a run closes while work is still open, the close event lists it. For example, `WorkflowCanceled` can include `"abandoned_activities": 2`, which means two activities were still open.

## Turning history off

`SUTRA_HISTORY=off` stops writing events. Runs, steps, timers and workflow behavior are not affected. Only the event list is empty for new runs.

Use this only if you do not need the history. It is a setting for the whole server, not per run.

## On failure

| What happens | Result |
|---|---|
| The state change fails | No event is written either. The history and the state stay in step. |
| Postgres is down | The request fails. Nothing is half-written. |
| The server crashes mid-change | The database rolls back the transaction. No event, no state change. |
| `SUTRA_HISTORY=off` | No events are written. The events endpoint returns an empty list. |
| A run's events are deleted by retention | The events go with the run. They are kept in the archive file (`events` field) for archived runs. |

## Limits

- The history is for **small facts**. Payloads are never stored in it.
- Errors are cut to 2 KB. Longer messages end with "(N more bytes)".
- Per-attempt events are capped (see above). Other events are not capped, so a workflow that sends millions of signals grows its history.
- Events are kept only as long as the run is kept in Postgres. See [Retention and archive](retention-and-archive.md).
- Reading a long history needs paging. Use `limit`, `cursor` and `next`. Do not ask for everything at once.

## See also

- [Activities: seeing a stuck activity](activities.md#seeing-a-stuck-activity)
- [Usage](usage.md)
- [Workflows and the step journal](workflows-and-journal.md)
- [Retention and archive](retention-and-archive.md)
- [Decision 0005: event history in the state transaction](../decisions/0005-event-history-in-the-state-transaction.md)
- [HTTP API: diagnostics routes](../reference/http-api.md#diagnostics-routes)
