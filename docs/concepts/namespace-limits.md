# Namespace limits

## What it is

**Namespace limits** cap how much one namespace can use, so it cannot slow down the others. There are four limits:

| Limit | Field | What it caps |
|---|---|---|
| Start rate | `max_start_rate`, `start_burst` | How many starts per second (and how many at once after a quiet period) |
| Open runs | `max_open_runs` | Runs that are `QUEUED` or `RUNNING` (`BLOCKED` runs count as `RUNNING`) |
| Storage | `max_storage_bytes` | Postgres bytes used by the namespace (soft, see below) |

A limit that is not set means no limit. Existing namespaces have no limits until someone sets them.

A **start** here means an external start: a client calling start. A signal-with-start is limited only when it would start a new run. Child workflows, continue-as-new, schedule fires and backfills are never refused. They are still counted in the open runs.

## How to use it

Only the **global admin key** can change limits. A namespace admin key gets `403 PERMISSION_DENIED`. Any key for the namespace can read them.

Set limits:

```bash
curl -s -X PUT http://localhost:7233/api/v1/namespaces/billing/limits \
  -H "Authorization: Bearer $ADMIN_KEY" -H 'Content-Type: application/json' \
  -d '{"max_start_rate": 50, "start_burst": 100, "max_open_runs": 20000, "max_storage_bytes": 50000000000}'
```

Read limits and current use:

```bash
curl -s http://localhost:7233/api/v1/namespaces/billing/limits \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

```json
{
  "namespace": "billing",
  "limits": {"max_start_rate": 50, "start_burst": 100, "max_open_runs": 20000, "max_storage_bytes": 50000000000},
  "open_runs": 1834,
  "storage_bytes": 2100000000,
  "storage_measured_at": "2026-12-08T09:00:00Z",
  "starts_rejected_today": {"NAMESPACE_START_RATE_LIMITED": 12}
}
```

- A field you leave out, or set to `null`, has no limit.
- Bad values (for example a negative number, or `start_burst` with no `max_start_rate`) get `400`.
- `open_runs` is exact right now.
- `storage_bytes` is the last measurement. It is missing until the first one runs.
- `starts_rejected_today` counts `429`s for today (UTC) by code. It can be up to `SUTRA_USAGE_FLUSH_INTERVAL` late.

Check the open-run count against the runs table (useful after an incident):

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/billing/limits/recount \
  -H "Authorization: Bearer $ADMIN_KEY"
```

The response is `{"before": 1834, "after": 1834}`. Recount needs the global admin key. It sets the count to the real number of open runs, so use it only when the count is wrong.

From Go, use the SDK: `client.NamespaceLimits(ctx)`, `client.SetNamespaceLimits(ctx, limits)`, and `client.RecountOpenRuns(ctx)`.

## What a rejected start looks like

A start over a limit gets `429 Too Many Requests` with a code, a `Retry-After` header (in whole seconds), and `retry_after_ms` in the body:

```json
{"code": "NAMESPACE_START_RATE_LIMITED", "message": "...", "retry_after_ms": 240}
```

| Code | Meaning |
|---|---|
| `NAMESPACE_START_RATE_LIMITED` | Too many starts per second. Wait `retry_after_ms` and try again. |
| `NAMESPACE_OPEN_RUNS_LIMIT` | Too many runs are open. Wait until some finish, or raise the limit. |
| `NAMESPACE_STORAGE_LIMIT` | Storage is over the limit. Wait for cleanup or raise the limit. |

**The SDK does the waiting for you.** A start that gets a `429` waits and tries again, for up to `ClientOptions.RetryFor`. If it is still refused after that, the SDK returns a `*NamespaceLimitError`. Check it with `sutra.IsNamespaceLimited(err)`.

**Refunds.** A start that does not create a run gives back its token. Only the token that was really taken goes back, into the same local batch.

**Retries are safe.** A retry with the same request ID is not refused again.

## How it works

**Open runs.** Each namespace has 16 counter rows (`namespace_open_runs`). A transaction picks one row, using `txid_current() % 16`, and uses it for all its changes. Triggers on `runs` update that row when the transaction commits. The count is the sum of the 16 rows. One row can go below zero. Only the sum means something. Because the update runs at commit, the row is locked only for the last moment of the transaction.

**Start rate.** One token bucket row per limited namespace (`namespace_start_buckets`) is shared by all replicas. Tokens refill using the database clock. Each replica takes tokens in small batches (a 50 ms window, and a token it holds lives 1 second). So the database is touched rarely. In a measured run, 5,000 starts caused 6 bucket writes.

**Storage.** The storage limit uses the hourly measurement from [Usage](usage.md#storage). A namespace can go over the limit for up to `SUTRA_STORAGE_INTERVAL` before a start is refused.

**Settings cache.** Each replica caches a namespace's limits for `SUTRA_LIMITS_CACHE_TTL` (default `2s`). A change can take that long to reach every replica.

## Choosing values

- Start with `max_open_runs` near the highest number you expect, times a safety factor.
- Set `max_start_rate` above your normal peak, so only a runaway client is refused.
- Leave `start_burst` out to use one second of the rate (at least 1).
- Watch `sutra_namespace_limit_rejections_total` first. Raise a limit only when real traffic is being refused.

## Migration

Migration `0015_namespace_limits.sql` adds the four columns and creates the two new tables. It counts the open runs once. While it counts, it takes a `SHARE ROW EXCLUSIVE` lock on `runs`. If a long transaction holds `runs`, the migration retries instead of queueing writers behind it (see [How migrations take locks](../reference/database.md#how-migrations-take-locks)). Run it in a quiet period anyway.

## Limits

- Limits apply per replica cache, so a change is not instant (see the settings cache above).
- Storage is soft. It can go over by up to one measurement interval.
- Only external starts are refused. Child, continue-as-new, schedule and backfill starts are counted but never refused.

## Metrics and alerts

| Metric | What it shows |
|---|---|
| `sutra_namespace_limit_rejections_total{ns, reason}` | Starts refused with `429`, by reason |
| `sutra_namespace_limit{ns, kind}` | The limit that is set |
| `sutra_namespace_usage{ns, kind}` | Current use |
| `sutra_namespace_open_runs_drift{ns}` | Counted open runs minus real open runs, at the last measurement. Should be `0`. |

Alerts in `deployment/sutra/prometheus/sutra-alerts.yml`: `SutraNamespaceLimitRejections`, `SutraNamespaceNearOpenRunsLimit`, `SutraNamespaceNearStorageLimit`, `SutraOpenRunsCounterDrift`. See [Metrics](../reference/metrics.md#namespace-limits).

## In the console

- **Settings** has a **Limits** card. Editing needs the global admin key. It has a **Recount** button.
- **Usage** has a limits panel that shows the current use next to each limit.

## See also

- [Decision 0006: namespace limits](../decisions/0006-namespace-limits.md)
- [Usage](usage.md)
- [Concurrency and queue limits](concurrency-and-queue-limits.md): limits on queues and groups, not namespaces
- [HTTP API: namespace limits](../reference/http-api.md#namespace-limits)
- [Settings](../reference/settings.md#namespace-limits-settings)
- [Database tables](../reference/database.md#namespace-limits)
