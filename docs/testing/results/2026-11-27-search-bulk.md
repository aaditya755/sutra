# Search + bulk operations — 2026-11-27

All tests passed: unit tests, the Docker end-to-end tests, and load scenario L14.

## Unit tests

Run with `make test`. All pass.

- `internal/store`: cursor encode/decode, filter SQL, branch split, prefix bound
- `internal/api`: search parameter parsing
- `internal/engine`: bulk request checks
- `sdk`: ListOptions query

## End-to-end (Docker, `test/e2e/search_bulk_test.go`)

| table test | what it proves | result |
|---|---|---|
| SB1 | Paging returns each run exactly once in `created_desc`, `created_asc`, and `closed_desc`, even while runs are being created and closed | PASS |
| SB2 | Every filter works, the count is right, bad parameters return 400, and `RUNNING,BLOCKED` gives no duplicates | PASS |
| SB3 | Preview writes nothing. A wrong `expected_count` gives 409, too many runs gives 409 (`max_runs`), bad requests give 400. The same `request_id` gives the same operation. The reason reads `bulk op <id> by <key>: <reason>`, and the terminate event has `bulk_operation_id` | PASS |
| SB4 | Runs started after the snapshot are not touched. A newer run of the same workflow ID is not touched. Already-closed runs are `SKIPPED`. An unknown run ID is `SKIPPED` with "run not found". Duplicate IDs in `run_ids` are removed. Cancel is requested once | PASS |
| SB5 | A bulk signal is delivered exactly once (one signals row per run, each run gets payload 7). A bulk cancel of QUEUED runs makes them `CANCELED` | PASS |
| SB6 | Cancel in the middle of an operation: the rest are `SKIPPED` with "operation canceled". Skipped runs stay `RUNNING`. Cancelling again does nothing | PASS |
| SB7 | Kill sutra-1 in the middle of an operation (600 runs, 100/s). The operation is `COMPLETED`, 600 succeeded, and each run has exactly one close event | PASS |
| SB8 | Client and worker keys get 403 for preview, create, and cancel. No key gets 401. A client key can read. Another namespace gets 404 | PASS |

Full `make e2e`: 63 of 63 PASS.

Note: a first full run had 1 failure in `TestU1_UsageCountsExact` (usage events 161 vs stored 180). It is not related to search or bulk. It passed when run alone twice, and it passed in the second full run.

## Load (`test/load`, scenario L14: `go run ./test/load -scenario L14`)

Run on 2026-11-26 21:12. Setup: workers=4 processes, stack of 2 server replicas + nginx + Postgres 17 (Docker on a laptop).

### L14a bulk terminate 20000 open runs (rate limit 1000/s, sutra-1 killed at 1/3)

| check | value |
|---|---|
| preview count | 20000 |
| snapshot (create) took | 10.556s after start of seeding |
| operation | COMPLETED, 20000 succeeded / 0 skipped / 0 failed |
| processing time | 22.141s (**903 items/s** across 2 replicas, incl. the restart) |
| runs TERMINATED / still open | 20000 / 0 |
| runs acted on twice (>1 terminate event) | 0 |
| runs missed (0 terminate events) | 0 |
| result | PASS |

### L14b search latency on 200000 runs (HTTP, through nginx, 100 runs/page, 100 calls each)

| search | p50 | p99 | matches |
|---|---|---|---|
| newest 100 | 1.2 ms | 9.6 ms | 100 on page |
| status=FAILED | 0.9 ms | 5.7 ms | 100 on page |
| status=RUNNING,TERMINATED | 1.0 ms | 5.6 ms | 100 on page |
| type=Type9 & status=FAILED | 1.0 ms | 2.3 ms | 100 on page |
| queue=queue-3 oldest first | 0.9 ms | 2.6 ms | 100 on page |
| id_prefix=order-77- | 1.2 ms | 3.2 ms | 100 on page |
| tag org=org7 | 1.5 ms | 14.6 ms | 100 on page |
| closed in one day, closed_desc | 1.1 ms | 4.2 ms | 100 on page |
| status=BLOCKED | 0.5 ms | 2.5 ms | 0 on page |
| type=Type3 + count | 4.3 ms | 14.2 ms | count 10000 |
| page 50 deep (cursor) | 1.3 ms | 2.6 ms | 100 on page |

Result: PASS (fails if any p99 is over 1s).

## Search speed on 3M runs

This is a store-level test on a 3,000,000-row `runs` table. 2.4M rows are in namespace `big`. Each case runs 9 pages (including pgx generic plans).

How to run it again:

1. Create a database named `sutra_explain`.
2. Apply the migrations in order: `migrations/0*.sql`.
3. Run the seed script below (for example with `psql`).
4. Run the test:

```sh
SUTRA_SEARCH_DB="host=localhost port=5433 user=sutra password=sutra dbname=sutra_explain sslmode=disable" go test ./internal/store -run SearchSpeed -v
```

Results:

```text
=== RUN   TestSearchSpeedOnBigTable
newest                               page p50    0.7ms max   15.3ms | count 100000+ in   38.7ms
oldest                               page p50    0.5ms max    1.4ms | count 100000+ in   59.5ms
recently closed                      page p50    0.6ms max    1.1ms | count 100000+ in  122.7ms
status=FAILED                        page p50    3.2ms max    3.4ms | count  60000  in  101.3ms
status=RUNNING,QUEUED                page p50    1.5ms max    2.2ms | count 100000+ in  137.0ms
status=CANCELED,TIMED_OUT (none)     page p50    0.4ms max    0.7ms | count      0  in    0.2ms
status=BLOCKED                       page p50    0.4ms max   54.7ms | count      0  in    0.6ms
type=Type3                           page p50    1.3ms max    1.8ms | count 100000+ in   25.7ms
type=Type3,Type4                     page p50    0.7ms max    1.4ms | count 100000+ in   33.1ms
type=Type3 status=FAILED (none)      page p50    0.2ms max    0.5ms | count      0  in    0.4ms
type=Type9 status=FAILED             page p50    0.2ms max    0.7ms | count      0  in    0.2ms
queue=queue-3 oldest                 page p50    0.5ms max    0.8ms | count 100000+ in   58.8ms
id_prefix=order-77-                  page p50    1.8ms max  369.5ms | count   3000  in    0.7ms
tag org=org7                         page p50    3.1ms max    4.7ms | count  60000  in 1790.9ms
created in one day                   page p50    0.7ms max    1.5ms | count  81317  in   62.2ms
closed in one hour                   page p50    0.6ms max    1.6ms | count   3134  in    2.1ms
schedule_id                          page p50    1.3ms max    1.8ms | count  14286  in    6.8ms
concurrency_key                      page p50    1.2ms max    6.6ms | count   2728  in    1.5ms
has_task_error                       page p50    1.1ms max    1.3ms | count    600  in    0.7ms
--- PASS: TestSearchSpeedOnBigTable (3.09s)
PASS
ok  	github.com/debrajrout/sutra/internal/store	3.716s
```

Seed script:

```sql
\timing on
INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, created_at, closed_at, tags, task_error, schedule_id, concurrency_key, parent_run_id)
SELECT gen_random_uuid(),
  CASE WHEN g % 10 < 8 THEN 'big' ELSE 'other' || (g % 3) END,
  'order-' || (g % 1000) || '-' || g,
  'Type' || (g % 20),
  'queue-' || (g % 10),
  CASE WHEN g % 100 < 88 THEN 'COMPLETED' WHEN g % 100 < 92 THEN 'FAILED' WHEN g % 100 < 97 THEN 'RUNNING' WHEN g % 100 < 98 THEN 'QUEUED' ELSE 'TERMINATED' END,
  now() - ((3000000 - g) * interval '850 milliseconds'),
  CASE WHEN g % 100 < 92 OR g % 100 >= 98 THEN now() - ((3000000 - g) * interval '850 milliseconds') + (g % 600) * interval '1 second' END,
  jsonb_build_object('org', 'org' || (g % 50)),
  CASE WHEN g % 5000 = 0 THEN '{"type":"NonDeterminism","message":"x"}'::jsonb END,
  CASE WHEN g % 7 = 0 THEN 'sched-' || (g % 30) END,
  CASE WHEN g % 11 = 0 THEN 'ck-' || (g % 100) END,
  NULL
FROM generate_series(1, 3000000) g;
VACUUM ANALYZE runs;
SELECT ns, count(*) FROM runs GROUP BY ns;
```

## Notes

- Multi-value status and type filters are split into one index scan per value, and the results are merged with `UNION ALL`. This keeps rare statuses fast.
- The `tag` count is the slowest (~0.4 s on 2.4M runs), because tags use the GIN index without order.
