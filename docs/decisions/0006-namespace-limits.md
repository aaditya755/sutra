# 0006: Namespace limits enforced in the database, rejected with 429

**Status:** accepted · 2026-12-08

## Context

One busy namespace could fill the whole server. It could start runs faster than workers finish them, or keep too many runs open, or grow until the shared database ran out of space. The other namespaces then felt it too.

Operators had no way to cap one namespace. They could only watch the usage numbers after the damage was done.

## Decision

- Each namespace can have up to four limits: start rate, start burst, open runs, and storage. A missing limit means no limit.
- Limits are stored on the `namespaces` table, in four new columns.
- The open-run count is kept by triggers on `runs`, in the same transaction as each change. It is split into 16 shard rows per namespace, so concurrent starts do not wait on one row.
- The start rate uses a token bucket row in Postgres (`namespace_start_buckets`). All replicas share it. Each replica takes tokens in small batches, so the database is touched rarely.
- Storage uses the hourly storage measurement. It is a soft limit.
- Over a limit, the API returns `429` with one of three codes: `NAMESPACE_START_RATE_LIMITED`, `NAMESPACE_OPEN_RUNS_LIMIT`, or `NAMESPACE_STORAGE_LIMIT`. The SDK waits and retries for `ClientOptions.RetryFor`, then returns `*NamespaceLimitError`.
- Only external starts are limited. Child workflows, continue-as-new, schedule fires and backfills are not refused, but they are counted.

## Alternatives rejected

- **Count open runs with `SELECT count(*)`.** Simple, but it scans more rows as the namespace grows. It would be slow on the start path.
- **One counter row per namespace.** Exact, but every start and close would queue on that one row. Under load, workers would wait for each other.
- **Keep the counter in memory on each replica.** Fast, but each replica would count only its own starts. With several replicas, the limit would be wrong. It would also drift after a crash.
- **Queue the starts instead of refusing them.** Starts would wait in a line with no end. Callers would not know the start was delayed, and the queue itself would need limits. A `429` with `Retry-After` tells the caller what to do.
- **Limit with a separate service (Redis or similar).** That adds a new service to run. Postgres already holds the state, so the limit lives with it.

## Why

- **Exact count without a hot row.** Sharding and a deferred trigger keep the count right. It runs at commit, so the row lock is held only for the last moment of the transaction.
- **Shared rate across replicas.** The bucket is in Postgres, so two replicas cannot both spend the same tokens.
- **Clear answer for callers.** A `429` with a code and `retry_after_ms` says what happened and when to try again.

## Consequences

- Each transaction that changes a run does one extra shard update at commit. The cost is small, but it is not zero.
- Each replica takes tokens in small batches, and a token it holds lives for 1 second. So the rate is shared in batches, not one token at a time (see [Namespace limits](../concepts/namespace-limits.md)).
- Storage is only as current as the last measurement, so the storage limit can be exceeded for up to `SUTRA_STORAGE_INTERVAL`.
- Migration 0015 takes a `SHARE ROW EXCLUSIVE` lock on `runs` while it counts the open runs once. If a long transaction holds `runs`, the migration retries instead of queueing writers behind it. Plan a quiet time anyway.
- A recount endpoint repairs the counter if it ever drifts. The metric `sutra_namespace_open_runs_drift` shows drift at each storage measurement.

## See also

- [Namespace limits](../concepts/namespace-limits.md)
- [Settings](../reference/settings.md#namespace-limits-settings)
- [Decision 0005: event history in the state transaction](0005-event-history-in-the-state-transaction.md)
