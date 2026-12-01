# PostgreSQL schema fixes · 2026-12-01

This implements the reproducible correctness and query-path findings from the [schema audit](2026-12-01-postgresql-schema-audit.md). The schema uses the same core types. Migrations `0012`–`0014` add concurrent indexes and permanent workflow request receipts, scoped to the namespace’s lifetime. The upgraded database preserves request IDs from live runs as they archive. Existing archive catalog rows are usable for workflow ID reuse checks. Start request IDs absent from archives made before the migration cannot be recovered from the catalog. [Database reference](../../reference/database.md#workflow_request_receipts) · [API contract](../../reference/http-api.md#1-start-a-workflow)

## Query comparison

The baseline was the pre-fix Sutra schema with migrations `0001`–`0011`. The candidate was the same database after applying migrations `0012`–`0014`. PostgreSQL 18.7 ran in Docker on an Apple M5 with a four-CPU cap. The database held 300,000 runs, 305,000 tasks, 300,000 steps, 150,000 signals, 700,000 events, and 50,001 schedules. The rows below are individual local `EXPLAIN (ANALYZE, BUFFERS, TIMING OFF)` executions. Delete probes ran in transactions that rolled back. These measurements isolate SQL execution, with query projections representative of the store paths.

| SQL operation | Before | After | Observed change |
|---|---:|---:|---|
| Close one run, deleting seven tasks | 21.379 ms | 0.043 ms | A full scan became a targeted lookup on `tasks_run_id`. |
| Cascade-delete one archived run | 8.658 ms | 0.587 ms | PostgreSQL can find task references with the same index. |
| Select 200 archive candidates | 275.149 ms | 1.119 ms | Namespace-local index ranges apply retention before the merge. |
| Fetch 100 events with exact ordinals and total from a 100,002-event history | 51.169 ms | 9.850 ms | The server loads page payloads first. Exact totals still read the run’s event IDs. |
| Claim due or buffered schedules with 25,000 historical runs for one schedule | 7.226 ms | 0.045 ms | The buffered lookup uses the partial open-runs index. |
| Look up an absent start request on an ID with 2,000 retained runs | 0.248 ms | 0.063 ms | Indexed receipt lookup and indexed legacy fallback replace the historical scan. |

The updated archive query took **0.094 ms** in a separate no-expired-runs case. It matched the old query’s row IDs and order across three cursor pages and an empty page, with mixed namespace retention, equal timestamps, and a namespace missing its settings row. Applying the migration command twice on the seeded database applied three files on the first pass and zero on the second. [Archive and scheduling queries](../../../internal/store/admin.go) · [Event query](../../../internal/store/events.go) · [Workflow identity lookup](../../../internal/store/runs.go)

## End-to-end load and regression tests

The existing replay load suite ran against both builds with fresh PostgreSQL 18 databases, two Sutra replicas, Nginx, and a containerized worker and driver. Each build verified **60,972 consumed signals, 76 completed workflows, and 44,664 SDK replay observations**. This test spends most of its time advancing workflow journals. Its timed portions include very few archive, close, or schedule lookups. The candidate run also overlapped a separate regression suite on the host.

| Replay workload | Workflow task commits/s before → after | Signal-to-commit p99 before → after |
|---|---:|---:|
| 24 runs, 512–703 prior signals | 692.6 → 662.3 | 63.0 → 66.7 ms |
| 12 runs, 2,048–2,175 prior signals | 269.0 → 274.4 | 71.1 → 66.3 ms |
| 8 runs, 128–191 prior 4 KiB signals | 621.5 → 603.8 | 21.5 → 21.5 ms |

The full run measured **1.099 → 1.384 s** to drain a prequeued 16,384-signal burst. This slowdown did not reproduce in four isolated repeats. In updated–baseline–baseline–updated order, the baseline ran in **1.086–1.098 s** and the updated build ran in **1.090–1.103 s**.

Eighteen targeted Docker tests passed with the GCS emulator, including archived start and signal-with-start retries, concurrent starts, all closed statuses for failed-only reuse, namespace receipt deletion, UTF-8 identifier limits, exact filtered history, schedule overlap, compact polling, and worker crash recovery. A pre-upgrade server binary could start a workflow against the migrated database, and its write produced one receipt through the new trigger. The race-enabled unit suite and `go test ./...` passed. [Regression tests](../../../test/e2e/schema_audit_test.go) · [Replay load fixture](../../../test/e2e/replay_concurrent_test.go)

## Rollout scope

Apply the migrations before deploying the updated servers. The insert and archive triggers protect start request IDs written by older servers during a rolling deployment. Use upgraded servers for archive-aware API responses. The event endpoint preserves exact numbering, totals, filters, and cursors. Namespace deletion clears its receipts. PostgreSQL and GCS production restore, WAL and vacuum budgets, and Cloud SQL failover remain deployment-level checks. The audit’s conditional suggestions about partitioning, autovacuum overrides, and bulk progress counters depend on that evidence. [Schema audit](2026-12-01-postgresql-schema-audit.md)
