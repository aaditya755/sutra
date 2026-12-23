# Usage

## What it is

**Usage** is a count of what a namespace did, per day. For example: how many workflows started today, how many activity attempts ran, how many signals arrived.

Use it to answer "how busy was this namespace?" and "what will this cost, in actions?". An **action** is one billable-style unit of work, the same idea as Temporal Cloud actions.

Usage is also measured for **storage**: how many bytes of Postgres space the namespace uses. Storage is measured now and then, not every time something changes.

The counts are stored in the table `usage_daily`. Storage numbers are stored in `namespace_storage`. Days are in **UTC**.

## How to use it

Ask for usage over a date range:

```bash
curl -s "http://localhost:7233/api/v1/namespaces/billing/usage?from=2026-11-20&to=2026-11-26" \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

```json
{
  "from": "2026-11-20",
  "to": "2026-11-26",
  "days": [
    {"day": "2026-11-26", "metrics": {"workflows_started": 1200, "activity_attempts": 5400,
     "activity_heartbeats": 900, "signals": 40, "events": 31000}, "actions": 7540}
  ],
  "totals": {"workflows_started": 8100, "activity_attempts": 36000},
  "actions": 51000,
  "previous_from": "2026-11-13",
  "previous_to": "2026-11-19",
  "previous_actions": 47200,
  "storage": {"measured_at": "2026-11-26T09:00:00Z", "open_runs": 1200, "closed_runs": 88000,
   "active_bytes": 48000000, "retained_bytes": 1900000000, "events": 2100000},
  "flush_interval_ms": 10000
}
```

- `days` has one entry per day in the range, even days with no usage (their counts are 0).
- `actions` is the total of the action metrics (see the table below).
- `previous_*` is the same number of days just before `from`. Use it to compare two periods.
- `storage` is the last measurement. It is missing until the first one runs.
- `flush_interval_ms` tells you how late the newest counts can be (see "How counts are saved").

Rules for the dates:
- `from` and `to` are `YYYY-MM-DD`. Both are included.
- The default is this month so far.
- The range can be at most 366 days.

From Go, use the SDK: `client.Usage(ctx, "2026-11-20", "2026-11-26")`.

## Actions and other metrics

| Metric | Counts as an action? | What it counts |
|---|---|---|
| `workflows_started` | Yes | Runs started by a client or a schedule |
| `child_workflows_started` | Yes, 2 each | Child workflows started by a parent. Each start counts as 2 actions (recording the intent, then starting it), like Temporal Cloud. |
| `continue_as_new` | Yes | Continue-as-new restarts |
| `activity_attempts` | Yes | Every attempt handed to a worker. This includes retries, and attempts handed out again after a worker gave one back during shutdown. |
| `activity_heartbeats` | Yes | Heartbeat calls from activities |
| `signals` | Yes | Signals sent to runs |
| `timers` | Yes | Timers started |
| `local_steps` | Yes | Local steps finished |
| `workflow_tasks` | No | Workflow-code runs. This is engine work, not an action. |
| `events` | No | History events written (see [Event history](event-history.md)) |
| `payload_bytes_offloaded` | No | Bytes of big payloads sent to GCS |
| `storage_active_byte_hours` | No | Storage used by open runs, over time (see Storage below). Shown as MB-h. |
| `storage_retained_byte_hours` | No | Storage used by closed runs still in Postgres, over time. Shown as MB-h. |

Example: a run with 2 retries of one activity, and 1 signal, adds `activity_attempts` 3 and `signals` 1. That is 4 actions, plus the 1 action for its start (`workflows_started`).

Retried requests are not counted twice. A counted action is only added after its database change is saved (committed).

## How counts are saved

Writing a row to the database for every action would slow down busy namespaces. So Sutra saves counts in batches:

1. When a database change is saved, its counts are added to a small in-memory tally on that server.
2. Every `SUTRA_USAGE_FLUSH_INTERVAL` (default `10s`), the server writes its tally to `usage_daily` in one step.
3. On a clean shutdown, the server writes the tally once more.

Each server keeps its own tally. Several servers can write to the same day, and the totals add up.

## Crash loss

Counts that are still in memory are lost if the server is killed hard (for example `kill -9`, or a crash). At most one flush interval of counts is lost. With the default, that is about 10 seconds of counts on that server.

Counts are not lost when:
- the server shuts down cleanly (it flushes first), or
- a flush fails (the counts are kept and tried again on the next flush).

If a flush fails, the metric `sutra_usage_flush_errors_total` goes up. See [Metrics](../reference/metrics.md).

## Storage

Storage is measured by a background job, every `SUTRA_STORAGE_INTERVAL` (default `1h`). Set it to `0` to turn this off.

- Only one server measures at a time (a lock in Postgres makes sure of this).
- The first measurement runs about 30 seconds after start, so a new install shows numbers quickly.
- `active_bytes` is the space used by open runs. It includes the run row, its steps, signals and events.
- `retained_bytes` is the space used by closed runs that are still in Postgres. They leave Postgres when they are archived (see [Retention and archive](retention-and-archive.md)).
- `events` is the number of history events for the namespace.

The measurement reads up to 1,000 runs at a time. Between batches the server waits as long as the last batch took, with a minimum of 20 ms and a maximum of 500 ms. Runs that start or close during a measurement wait for the next one.

**Changed in beta.6.** Finished runs are read once.

- **Finished runs:** each one is added to a saved total. Later measurements read only runs that finished since. When a run is archived, its size is subtracted. If a measurement is interrupted, the next one continues where it stopped.
- **Open runs:** read every time, because they still change.
- **One schedule for all servers:** a new measurement starts when the last one, by any server, is `SUTRA_STORAGE_INTERVAL` old. Restarting a server does not start an extra measurement.

The first measurement after the upgrade reads all finished runs once to build the total. It took 8 minutes for 1.6 million runs on a slow disk. On a big database, upgrade when the database is not busy.

Example: 1,000,000 finished runs and 600 new ones since the last hour. Beta.5 reads all 1,000,600 runs. Beta.6 reads about 600.

**Storage over time.** Each measurement also adds to usage for the day:
- `storage_active_byte_hours` and `storage_retained_byte_hours` are the storage over time. Each one is the average of the last measurement and this one, times the hours between them. A gap longer than two intervals counts as two intervals, and never less than 2 hours.
- These are not actions. To get MB-hours, divide by 1,048,576 (1 MB). The Console Usage table shows them as MB-h.

Example: 100 MB of open runs for 2 hours gives 200 MB-h of `storage_active_byte_hours`.

**Large databases on beta.5 or earlier.** Every measurement reads all runs still in Postgres, and each server keeps its own timer. Three servers with a `1h` interval measure about three times an hour. On a slow disk this can hold up workflows. Set `SUTRA_STORAGE_INTERVAL=24h` on every server. The effects are:

- storage numbers and storage limits update only when a measurement runs
- storage over time is counted too low, because beta.5 counts a gap as at most 2 hours

`0` turns measurement off. Storage limits then keep using the last measured value.

When a namespace is deleted, its usage and storage rows are deleted too. Counts still waiting in memory for a deleted namespace are dropped.

## On failure

| What happens | Result |
|---|---|
| A database change fails | Its counts are not added. Nothing is counted for an action that did not happen. |
| A flush to Postgres fails | The counts are kept in memory and tried again on the next flush. `sutra_usage_flush_errors_total` goes up. |
| The server is killed hard | Up to one flush interval of counts is lost. |
| Storage measurement fails | The old numbers stay. The error is logged and it runs again at the next interval. |
| Another server is measuring storage | This server skips the measurement. The other server does it. |
| `from` or `to` is bad, or the range is over 366 days | `400 BAD_REQUEST` |

## Limits

- Counts are per UTC day. A busy hour near midnight UTC is split across two days.
- The newest counts can be up to one flush interval (default 10 seconds) behind.
- Crash loss is at most one flush interval. Usage is not a billing record you can audit to the event.
- Storage numbers are only as new as the last measurement, which can be an hour old by default.
- The usage endpoint returns at most 366 days per call.

## See also

- [Event history](event-history.md)
- [Retention and archive](retention-and-archive.md)
- [Settings: history and usage](../reference/settings.md#history-and-usage-settings)
- [Metrics and alerts](../reference/metrics.md)
- [Decision 0005: event history in the state transaction](../decisions/0005-event-history-in-the-state-transaction.md)
- [HTTP API: diagnostics routes](../reference/http-api.md#diagnostics-routes)
