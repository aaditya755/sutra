# Schedules

## What it is

A **schedule** starts a workflow for you, again and again, on a timetable. Think of it as cron for workflows. You say *when* (a cron expression or a fixed interval) and *what* (a workflow type, a queue and an input). Sutra starts one run at each time.

Schedules live in Postgres, like everything else in Sutra. They keep working when servers restart or deploy. Every server replica runs the schedule loop, and they never start the same fire twice.

Two kinds of timing:

- **Cron**: a time pattern, such as `0 2 * * *` (every day at 02:00).
- **Interval**: a fixed gap, such as `15m` (every 15 minutes). The gap is counted from the schedule's start time, or from when it was created.

## How to use it

### With the Go SDK

```go
import (
    "os"
    "time"

    sutra "github.com/debrajrout/sutra/sdk"
    "github.com/debrajrout/sutra/sdk/api"
)

c, err := sutra.NewClient(sutra.ClientOptions{
    URL:       "http://localhost:7233",
    Namespace: "billing",
    APIKey:    os.Getenv("SUTRA_API_KEY"), // a client key or admin key for "billing"
})
if err != nil {
    return err
}

s, err := c.CreateSchedule(ctx, api.Schedule{
    ID: "daily-invoices",
    Spec: api.ScheduleSpec{
        Cron:     "0 2 * * *",
        Timezone: "Asia/Kolkata",           // 02:00 in India, not UTC
        Jitter:   api.Duration(5 * time.Minute), // each fire starts up to 5 min late
    },
    Overlap:       api.OverlapSkip,         // if last night's run is still going, skip
    CatchupWindow: api.Duration(6 * time.Hour),
    Action: api.ScheduleAction{
        WorkflowType: "InvoiceRun",
        Queue:        "billing",
        Input:        []byte(`{"region":"in"}`),
    },
})
```

Pause it, resume it, or start a run now:

```go
c.PauseSchedule(ctx, "daily-invoices", true, "vendor outage")  // stop fires
c.PauseSchedule(ctx, "daily-invoices", false, "")              // start again
wid, err := c.TriggerSchedule(ctx, "daily-invoices")           // run now, once
```

### With curl

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/billing/schedules \
  -H "Authorization: Bearer $SUTRA_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"id":"every-5-min","spec":{"cron":"*/5 * * * *"},
       "action":{"workflow_type":"Sync","queue":"sync"}}'
```

Other routes: `GET .../schedules` (list), `GET .../schedules/{id}` (details, next fire times, last 10 runs), `PUT .../schedules/{id}` (replace settings), `DELETE .../schedules/{id}`, `POST .../schedules/{id}/pause` with `{"paused": true}`, and `POST .../schedules/{id}/trigger`. The full list is in [HTTP API](../reference/http-api.md).

### Timing rules

| Field | What it does |
|---|---|
| `cron` | Five fields: minute, hour, day of month, month, day of week. Also `@hourly`, `@daily`, `@every 10s`. |
| `interval` | A gap of at least `1s`. Use either `cron` or `interval`, not both. |
| `timezone` | IANA name such as `Asia/Kolkata`. Only cron uses it. Default is UTC. |
| `jitter` | A random delay up to this long, per fire. It is stable: the same fire gets the same delay on every replica. Sutra caps it at the gap to the next occurrence so fires stay in order. Use it to spread out schedules that fire at the same moment. |
| `start_at` | No fires before this time. For an interval, the gap is counted from here. |
| `end_at` | No fires after this time. |

Examples of cron:

- `*/5 * * * *`: every 5 minutes
- `0 9 * * MON-FRI`: 09:00 on weekdays
- `@hourly`: at the top of every hour

### Overlap: what happens when a fire comes and the last run is still open

Set this with `overlap`. The default is `SKIP`.

| Policy | What Sutra does |
|---|---|
| `SKIP` (default) | Do not start. Count it in `skipped_total`. |
| `BUFFER_ONE` | Wait. Start one run as soon as the open run finishes. Extra fires while one is waiting are not kept. |
| `ALLOW_ALL` | Start the new run anyway. Many runs can be open at once. |
| `CANCEL_OTHER` | Ask the open run to cancel (it cleans up), then start the new one. |
| `TERMINATE_OTHER` | Stop the open run at once, then start the new one. |

In this example each run takes two and a half hours and the schedule fires every hour. Choose a policy:

<!-- demo: overlap -->

Use `SKIP` for jobs that must not pile up. Use `ALLOW_ALL` only when each run is independent.

### Trigger now

`trigger` starts one run right away. It ignores the overlap policy. Its workflow ID is `<schedule id>-manual-<8 random characters>`. It counts in `fires_total`.

### Pause and resume

A paused schedule starts no runs. When you resume it, Sutra looks at the time *now* and works out the next fire. It does **not** make up fires missed while paused.

### Update

`PUT` sends the whole schedule. Send every field you want to keep, including `paused`. A `PUT` with no `paused` field un-pauses the schedule. The counters (`fires_total`, `skipped_total`) and `created_at` are kept.

## What happens

### Each fire gets one workflow ID

The workflow ID of a scheduled run is:

```
<schedule id>-<nominal fire time in UTC>
```

For example, `daily-invoices-2026-11-17T02:00:00Z`. The request ID is the same string.

Because the ID is based on the fire time, two replicas that race for the same fire cannot both start it. The second one finds the first run and does nothing. A fire never starts twice, even when you run many servers.

A run started by a schedule has `schedule_id` set. Use it to find the runs of one schedule.

### The schedule loop

Every server replica checks for due schedules every `SUTRA_SCHEDULER_INTERVAL` (default 1 second). Each schedule is locked while it is handled, so replicas do not work on it at the same time.

### Catch-up after downtime

Say every server is down for 3 hours. A schedule runs every hour and its `catchup_window` is 1 hour.

- Fires inside the last hour (the window) are caught up.
- Older fires are skipped and counted in `skipped_total`.

With `SKIP`, the caught-up fires still follow the overlap rule. If the first caught-up run is still open, the next ones are skipped. Use `ALLOW_ALL` if every missed fire must run.

The default window is 1 hour. Set it when you create the schedule.

### Bad settings

Sutra checks the spec when you create or change a schedule. Bad input gets `400 BAD_REQUEST`: a bad cron, an unknown timezone, both `cron` and `interval`, neither, an unknown overlap, or an `action.input` bigger than 64 KB.

If a spec is still bad when a fire is due (for example after a version change), Sutra pauses the schedule. The note says `paused by Sutra: ...`. Fix the spec, then resume it.

## Which time is this run for? (ScheduledFor)

A scheduled run is for one **fire time**, not for "now". If the run starts late, the clock is wrong. So Sutra stores the fire time on the run as `scheduled_for`.

In Go, read it with `WorkflowInfo.ScheduledFor`:

```go
func DailyReport(ctx sutra.Context, in ReportIn) error {
    info := sutra.GetWorkflowInfo(ctx)
    day := info.ScheduledFor // the day this run is for, even if it started late
    if day == nil {
        return errors.New("not a scheduled run") // started by hand, not by a schedule
    }
    // process the day *day, not time.Now()
    return nil
}
```

- `ScheduledFor` is set on every scheduled run, and on manual fires and backfill runs too.
- It is `nil` for runs that were not started by a schedule.
- It is kept when a run uses continue-as-new.

## Backfill

A **backfill** starts a schedule's workflow for **past** fire times. Use it when a run was missed or a job must be run again for old days. For example, a daily report that failed for three days.

A backfill does not change the schedule itself. Its runs are made as if the schedule had fired at those times.

### How to use it

Step 1: preview what would happen. Nothing is started.

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/billing/schedules/daily-invoices/backfill-preview \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' \
  -d '{"start_at":"2026-11-20T02:00:00Z","end_at":"2026-11-23T02:00:00Z"}'
```

The reply lists each fire time with `START` or `SKIP`, and has `will_start` and `will_skip` counts.

If a backfill that is still `RUNNING` already covers part of your range, the reply also has `overlapping_backfill` with its ID. You cannot create a new backfill for that range until the other one finishes or is canceled.

Step 2: create the backfill, with the count from the preview:

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/billing/schedules/daily-invoices/backfills \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' \
  -d '{"start_at":"2026-11-20T02:00:00Z","end_at":"2026-11-23T02:00:00Z",
       "max_concurrent":5,"expected_count":4,"request_id":"fix-inv-nov20",
       "note":"vendor outage, rerun"}'
```

In Go, the same steps are `c.PreviewBackfill` and `c.Backfill`. There are also `c.GetBackfill`, `c.ListBackfills` and `c.CancelBackfill`.

Other routes: `GET .../schedules/{id}/backfills` (list), `GET .../schedules/{id}/backfills/{bid}` (one), and `POST .../schedules/{id}/backfills/{bid}/cancel`. See [HTTP API](../reference/http-api.md).

### The rules

| Field | Meaning |
|---|---|
| `start_at`, `end_at` | The range. Both ends are included. `end_at` must not be in the future. |
| `max_concurrent` | How many backfill runs may be open at once, 1 to 100. Default 1, so they run one after another. |
| `skip_existing` | Default `true`. A fire time that already has a run (open, closed or archived) is skipped. |
| `expected_count` | Optional. Must equal the preview's `will_start`. If it differs (for example, runs were added since), the call fails with `409 CONFLICT`. Preview again. |
| `request_id` | Makes the create call safe to retry. The same ID returns the same backfill. |
| `note` | A short note, up to 500 characters. |

Other facts:
- The schedule's own `start_at` and `end_at` do **not** apply. The range you give is the only limit.
- A paused schedule can still be backfilled.
- A backfill covers at most **1000 fire times**. Split bigger ranges into several backfills.
- Each run gets the same workflow ID a normal fire would get: `<schedule id>-<fire time UTC>`. So two runs for the same fire time can never be open at once.
- A run from a backfill has `backfill_id` set, and the tag `sutra.backfill` set to the backfill ID. Use the tag to find them.
- `scheduled_for` on each run is the fire time it stands for.
- A backfill **never cancels or stops** other runs. The schedule's overlap policy is not used. An open run for the same fire time is always skipped.
- Two backfills of the same schedule cannot overlap while both are `RUNNING`. A new backfill whose range covers part of a running one is refused with `409 CONFLICT`. Wait for the first to finish, or cancel it, then create the new one.

### What happens

The scheduler loop on every server replica starts the runs, in time order, a few at a time. Each start is safe to repeat: it uses the request ID `backfill:<backfill id>:<fire time>`. So a server restart does not start a fire twice.

The backfill is `COMPLETED` when every fire time is handled and its runs have closed.

### Cancel

`cancel` stops new runs from starting. Runs that already started keep going. To stop them too, find them by the tag `sutra.backfill` and cancel them one by one.

### Failure cases

| Case | What happens |
|---|---|
| `end_at` in the future | `400 BAD_REQUEST` |
| More than 1000 fire times | `400 BAD_REQUEST` |
| `max_concurrent` outside 1 to 100 | `400 BAD_REQUEST` |
| `expected_count` differs from the preview | `409 CONFLICT`. Nothing is created. |
| A `RUNNING` backfill of the same schedule overlaps the range | `409 CONFLICT`. Nothing is created. The preview shows `overlapping_backfill`. |
| The schedule was deleted while the backfill runs | The backfill is `CANCELED`, with the note "schedule was deleted". Runs already started keep going. |
| Servers restart in the middle | The backfill continues from where it stopped |

Load test L13 backfilled 1000 fire times, 50 at a time. It took 11 seconds. Every fire time ran exactly once, and each run saw the right fire time. See [Testing](../testing/README.md).

## Limits

- Interval must be at least 1 second. Cron has a resolution of 1 minute.
- `action.input` is at most 64 KB. For more data, pass an ID and load the data inside the workflow.
- Schedule ID: up to 200 characters.
- Timers and schedules fire within about `SUTRA_SCHEDULER_INTERVAL` after they are due, plus any jitter. A late fire is shown in the `sutra_schedule_lag_seconds` metric.
- The schedule loop skips fires that are far behind. It does not make up a long backlog one fire at a time.
- The schedule's upcoming fires and recent runs show in `GET .../schedules/{id}`. Only the last 10 runs are shown there.

## See also

- [Concurrency groups and queue limits](concurrency-and-queue-limits.md): limit how many runs of a schedule run at once across the system.
- [Retention and archive](retention-and-archive.md): what happens to old scheduled runs.
- [Operating Sutra](../guides/operating.md): what to do when schedules fire late.
