# Sutra v0.1.0-beta.2 performance and recovery

14-15 December 2026 | All times IST | Last completed phase at 06:36:16 on 15 December

**5,352,650 completed workflows** across 679 included phases. Explicit event checks reported **49,697,418 history events** across 510 phases. These cumulative counts span independent trials and fresh databases. They do not measure simultaneous capacity.

[Methodology](../../README.md) / [All 682 phase records](phases.csv) / [Baseline details](README.md)

## What to use for planning

Two 30-minute windows at **24 three-activity workflows/s** completed 43,200 workflows each. Workers restarted between windows. Their p99 completion times were 827 ms and 145 ms. In the shorter pilot, raising the target from 30/s to 40/s increased p99 from 86 ms to 3.07 seconds. The higher target failed.

Larger batches completed more work per cycle but reduced throughput. On 12 logical CPUs, the last standard batches reached a median 53 three-activity workflows/s and 104 timer workflows/s. The larger batches reached 39/s and 89/s. Start with the standard sizes when comparing future releases.

![Median workflows per second for standard and large batches](throughput.svg)

## Results by suite

| Suite | Included phases | Completed | Events reported | Last result |
|---|---:|---:|---:|---|
| [v0.1.0-beta.2](runs.json) | 11 | 113,150 | 240,358 | 2026-12-14T03:23:36 |
| [endurance](endurance/runs.json) | 7 | 79,900 | 233,060 | 2026-12-14T09:54:41 |
| [burst-3-f0577a9abb](burst-3-f0577a9abb/runs.json) | 27 | 168,200 | 1,614,000 | 2026-12-14T10:37:54 |
| [burst-12-61444858c9](burst-12-61444858c9/runs.json) | 477 | 3,013,600 | 28,710,000 | 2026-12-14T22:10:44 |
| [large-12-710a8cec0a](large-12-710a8cec0a/runs.json) | 157 | 1,977,800 | 18,900,000 | 2026-12-15T06:36:16 |

## Workloads

| Scenario | Completed workflows |
|---|---:|
| L2 - timer followed by one activity | 4,110,000 |
| L1 - three activities per workflow | 1,049,000 |
| C - paced load | 150,750 |
| L5 - 25 signals per workflow | 32,800 |
| L4 - restart and worker recovery | 8,000 |
| L6 - concurrency group | 1,500 |
| L3 - long activities with heartbeats | 600 |

## Batch comparison

Median and peak rates use driver-reported workflows/s. The last column is the median of per-batch p99 completion times, including queueing and timer waits.

| Profile | Test | Batches | Median/s | Peak/s | Median p99 (s) |
|---|---|---:|---:|---:|---:|
| Standard, 12 CPUs (0-40) | L1 | 41 | 53 | 54 | 40.26 |
| Standard, 12 CPUs (0-40) | L2 | 82 | 103 | 105 | 93.96 |
| Standard, 10 CPUs (42-104) | L1 | 63 | 54 | 55 | 39.73 |
| Standard, 10 CPUs (42-104) | L2 | 125 | 103 | 105 | 94.05 |
| Standard, 12 CPUs (106-120) | L1 | 14 | 53 | 53 | 40.78 |
| Standard, 12 CPUs (106-120) | L2 | 28 | 104 | 105 | 93.06 |
| Large batches, 12 CPUs (0-39) | L1 | 39 | 39 | 39 | 102.20 |
| Large batches, 12 CPUs (0-39) | L2 | 79 | 89 | 90 | 220.75 |

L1 runs three activities with four workers. L2 runs a timer and one activity. Standard batches use 5,000 L1 and 10,000 L2 workflows with four workers. Large batches double both sizes and use six L2 workers. Timer wake times also change. Transition cycles 41 and 105 are excluded from this comparison only. Connection pools varied. These observations cannot isolate the effect of CPU count.

## Paced trials

| Phase | Offered/s | Second-half completed/s | p99 (ms) | Passed rate criteria |
|---|---:|---:|---:|---|
| pilot | 10 | 10.00 | 85 | True |
| pilot | 20 | 20.00 | 77 | True |
| pilot | 30 | 30.04 | 86 | True |
| pilot | 40 | 32.26 | 3071 | False |
| pilot | 50 | 33.62 | 3571 | False |
| soak01 | 24 | 24.00 | 827 | True |
| soak02 | 24 | 24.00 | 145 | True |
| round000-5-c | 25 | 24.98 | 111 | True |
| round000-5-c | 35 | 30.86 | 2607 | False |
| round000-5-c | 45 | 30.63 | 3318 | False |
| round000-6-c | 25 | 23.52 | 6530 | True |

The pilot used 45-second steps. The two 24/s periods ran 30 minutes each with separate workers. The mixed sweep used 120-second steps. The 25/s half-hour trial overlapped other local stress tests and is unsuitable for isolated capacity claims.

## What survived a restart?

The load driver killed and replaced workers during each trial. About 18 seconds into the run, the supervisor also restarted one service. Each trial began with a fresh database.

| Service restarted | Completed / started | Failed | Stuck | Lost | Activity retries | p99 completion |
|---|---:|---:|---:|---:|---:|---:|
| Sutra server | 4,000 / 4,000 | 0 | 0 | 0 | 34 | 59.0 s |
| PostgreSQL | 4,000 / 4,000 | 0 | 0 | 0 | 29 | 45.1 s |

Both [restart records](runs.json) show zero duplicate workflow IDs and zero mismatches in the start, close and activity event checks. The p99 values measure workflow lifetimes, including queueing. They do not measure service downtime.

**Workflow completion and external side effects are different guarantees.** Across these two trials, the workers made 24,063 activity attempts for 24,000 steps. If a worker crashes after calling a provider but before recording the result, a retry can repeat the call. Use a stable idempotency key with the provider. [Try the order recovery demo](../../../docs/guides/service-integration.md).

## Limitations and exclusions

- Parking tests reached 10,000, 50,000 and 100,000 open timers. All three missed the 100/s probe criteria. The 12,000 probe completions and all parked runs are excluded.
- Included rows have a zero driver exit code and no recorded open, other, duplicate or known missing runs. Paced rate misses count toward completed work only. Interrupted batches without a final report are omitted.
- The first overnight run stopped during a third window at the Windows memory reserve. Concurrent stacks encountered write contention. Report writes also experienced Windows access errors.
- The final recorded phase completed 20,000 timer workflows at 88/s. The following 10,000-workflow L1 batch has no final record. Docker was unavailable after Windows booted at 08:45 on 15 December. The planned 48 hours were not completed.

## Environment and data

Ryzen 5 5600H, 16 GB RAM, Docker Desktop Linux containers with 5.79 GiB available. The server, driver and PostgreSQL 17 shared the host. Synchronous commits were enabled. Adaptive trials used 768 MiB shared buffers and tested 12, 20, 32 and 44 database connections.

Run `python benchmarks/tally.py` from the repository root to recompute the included totals using the archived JSON. The accompanying [CSV](phases.csv) contains all recorded phases. Latencies are seconds, db and wal are MiB. Zero events means no explicit count was found. Source files are under benchmarks/results/v0.1.0-beta.2 in Sutra.
