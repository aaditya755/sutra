# Schema hardening test results (migrations 0026–0029)

This change makes run, bulk and backfill IDs UUIDv7 (IDs that sort by time). It adds timestamps to receipts and usage. It adds five status and kind checks. It drops the unused index `tasks_leased`. For the design, see [Schema hardening (migrations 0026–0029)](../../reference/database.md#schema-hardening-migrations-00260029).

## Setup

| Item | Value |
|---|---|
| Machine | Laptop, Docker |
| Stack | 2 server replicas, nginx, Postgres 17 |
| Workers | 4 worker processes |
| Branch | `feat/schema-hardening` |
| Base commit | `38f43a6` |
| Unit and real-database tests | Separate Postgres 17 container |

## Automated tests

| Test | Result |
|---|---|
| `go test -race ./internal/...` | All packages pass |
| SDK `go test -race ./...` | All packages pass |
| `TestNewIDIsTimeOrdered` | Pass |
| `TestSchemaHardeningUpgradeDB` | Pass |
| `TestValueChecksRejectUnknownValuesDB` | Pass |
| `TestValueChecksValidationDB` | Pass |

The four new tests are in `internal/store/schema_hardening_db_test.go`.

**Mutation check:** With migrations 0026–0029 removed, the three database tests fail. So the tests catch a missing migration.

**Docker end-to-end suite** (`go test -tags e2e ./test/e2e/...`):

| Result | Count |
|---|---|
| Passed | 121 |
| Skipped | 6 |
| Failed | 0 |

The 6 skipped tests need setups this run did not have:

- TestIsolatedOutage
- TestReplayProfile
- TestMixedReplay
- TestReplayConcurrentLoad
- TestReplayWakeupLoad
- TestSV10_DatabaseFrozenLivenessStaysUp

**Note on the supervision tests:** TestSV1 to TestSV9 look for a hardcoded container name, `sutra-sutra-fault-1`. So they only pass when the Compose project is named `sutra`. In an isolated project named `sutraschema`, 7 of them reported "gone". When re-run under the project name `sutra`, all 9 passed.

## Rolling upgrade on a populated database

The database already held 26,700 runs and 275,519 events. The test ran an L1 load of 20,000 workflows.

| Time | Step |
|---|---|
| 11:12:48 | Replica 1 replaced with the new build |
| 11:12:54 | Replica 1 healthy. It applied migrations 0026, 0027, 0028 and 0029. Old replica 2 kept serving. |
| 11:13:09 | Replica 2 replaced with the new build |
| 11:13:15 | Replica 2 healthy |

**Results:**

| Measure | Result |
|---|---|
| Workflows started | 20,000 |
| Workflows completed | 20,000 |
| Failed | 0 |
| Stuck | 0 |
| Lost | 0 |
| Activity attempts re-run | 0 of 60,000 |
| Events | 240,000 |
| Wrong start, close or activity events | 0 |
| Throughput | 208 workflows/s |

**Throughput comparison:** Old code alone, same test: 244 workflows/s. The dip is from restarting both replicas in the middle of the test.

**Checks after the upgrade:**

- All five checks validated against the existing rows.
- New runs had version 7 IDs.
- New receipts had `created_at`.
- `tasks_leased` was gone.

## Before and after

Each scenario ran on a fresh stack.

| Scenario | Before (`38f43a6`) | After |
|---|---|---|
| L1: 5,000 short workflows | 261/s, p99 4.71s | 247/s, p99 4.87s |
| L2: 20,000 timers waking together | 186/s, timer lag p99 4.65s | 161/s, timer lag p99 4.64s |
| L5: 5,000 signals | 895 signals/s | 1,338 signals/s |
| L6: concurrency group, limit 40 | 181/s, max running 40 | 191/s, max running 40 |

All scenarios: 0 lost, 0 stuck, 0 failed.

### L2 re-run

L2 looked 13% slower, so it was repeated on fresh stacks. Old and new builds were run in turns.

| Round | Build | Throughput | Timer lag p99 |
|---|---|---|---|
| 1 | New | 200/s | 4.00s |
| 1 | Old | 199/s | 4.08s |
| 2 | New | 192/s | 4.29s |
| 2 | Old | 201/s | 4.35s |

**Averages:** New 196/s, old 200/s. That is a 2% difference, which is within run-to-run noise. Timer lag was slightly better on the new build.

**Conclusion:** No measurable throughput change on a laptop. The single 161/s run was an outlier.

### Table sizes after the same scenarios

| Table | Before | After |
|---|---|---|
| `runs` indexes | 34 MB | 33 MB |
| `tasks` total | 37 MB | 28 MB |
| `steps` | 28 MB | 26 MB |

At this size, the indexes fit in memory. So the UUIDv7 gain shows mainly at large scale.

## Micro-benchmarks

All run on Postgres 17.

### UUID primary key

2,000,000 IDs, one ID per 5 ms of simulated time.

| Index | Size | Leaf pages full |
|---|---|---|
| UUIDv4 | 75 MB | 72.4% |
| UUIDv7 | 60 MB | 90.0% |

When IDs were made at about 500 per millisecond, v7 showed no gain. IDs within one millisecond are random. Real traffic is far below one run per millisecond.

### lz4 vs pglz compression

5,000 JSON payloads of about 13 KB each.

| Measure | pglz (default) | lz4 |
|---|---|---|
| Write | 637 ms | 209 ms |
| Stored size per value | 3.2 KB | 4.6 KB (44% larger) |
| Read | 127 ms | 115 ms |

**Decision:** Not adopted.

### Query plans with tasks_leased dropped

200,000 leased tasks, `tasks_leased` dropped.

| Query | Plan result |
|---|---|
| Lease reaper | Uses `tasks_next_expiry`. 0.04 ms for 100 rows. |
| Active-workers view | Reads every leased row with a parallel scan. 19 ms. `tasks_leased` could not have avoided this. |

## Not covered

- No run on Cloud SQL.
- No run on a large database (multi-million runs).
- Partitioning `run_events` was not built.
- `namespace_id` in `runs` and `tasks` was not built.

Both of these are to be decided after a large-data test.
