# Sutra load and recovery on Mac and Windows

14–15 December 2026 · India Standard Time (UTC+05:30)

**10,605,650 workflows completed across 1,161 phases.** The two machines ran independent trials with different workloads, builds and database resets. The total measures work completed across those trials. It cannot establish simultaneous capacity, uptime or a production failure rate.

## What happened when processes stopped?

| Trial | Observed result |
|---|---|
| Mac · stop all four workers after 600 activities have sent heartbeats | **36 of 36 drills passed.** All 600 activities reached a second attempt in a median of 3.5 seconds per drill. The slowest drill took 4.7 seconds. |
| Windows · restart Sutra while workers are also replaced | **4,000 of 4,000 workflows completed**, with 34 activity retries. |
| Windows · restart PostgreSQL while workers are also replaced | **4,000 of 4,000 workflows completed**, with 29 activity retries. |

The Mac timer includes heartbeat expiry and worker startup. It ends when work resumes. The Windows checks followed workflows through completion. The driver reported zero failed, stuck or lost workflows in those two restart trials. The retries matter because an external action such as a payment can run twice if a worker stops before saving the result. [See how to use idempotency keys](../../../docs/guides/service-integration.md).

## What we counted

| Source | Included phases | Completed workflows | Phases reporting events | Recorded history events |
|---|---:|---:|---:|---:|
| [Mac](mac.csv) | 482 | 5,253,000 | 482 | 67,553,746 |
| [Windows](../v0.1.0-beta.2/phases.csv) | 679 | 5,352,650 | 510 | 49,697,418 |
| **Combined** | **1,161** | **10,605,650** | **992** | **117,251,164** |

**117,251,164 is a lower bound.** The Windows reports lack explicit event counts for 169 included phases. The Mac event count includes 300,000 events from 150,000 planned timeouts. Those timeouts contribute zero completed workflows.

| Phase finish date | Mac | Windows | Combined |
|---|---:|---:|---:|
| 14 December | 5,253,000 | 3,796,450 | 9,049,450 |
| 15 December | 0 | 1,556,200 | 1,556,200 |

Each phase belongs to the day it finished, including any work it did before midnight.

## Mac trials

The Mac had an Apple M5 with 10 cores and 16 GiB of memory. The six reports identify source revision `c24a80c`. One native trial ran one server with PostgreSQL 15. Five Docker trials ran two servers behind nginx with PostgreSQL 17. CPU allocations varied. Each round used a fresh database with synchronous commits.

| Report start on 14 December | Mode | Phases | Completed | Steady-load checks missed |
|---|---|---:|---:|---:|
| 02:25 | Native | 20 | 344,780 | 1 |
| 02:45 | Docker | 96 | 987,700 | 2 |
| 09:47 | Docker | 51 | 518,860 | 2 |
| 11:38 | Docker | 18 | 153,300 | 0 |
| 12:54 | Docker | 276 | 2,974,060 | 4 |
| 22:10 | Docker | 21 | 274,300 | 0 |

The audit found the expected run count and distinct ID count in all 482 phases. No runs remained unfinished at audit. **Nine of 30 steady-load phases missed their checks.** All 564,000 workflows in those nine phases finished and count toward volume. The totals exclude interrupted phases without a final audit and nested summaries of the same trials.

The [Mac CSV](mac.csv) contains one row per audited phase from the six original result files. Each row includes the finish time, workload, expected and observed runs, completion and timeout counts, audit counters and check outcome. The recovery time comes from the worker logs. The private launcher and raw logs are outside this snapshot.

- `B1` measures worker recovery and `B2` tests parallel activities. `C` increases the offered rate and `steady` tests a fixed target for five minutes.
- `L1` runs short workflows, `L2` tests timers, `L4` interrupts workers and servers, `L5` checks ordered signals, `L6` limits concurrency and `L8` restarts the database.
- `L11` tests webhook starts, `L12` expects timeouts, `L20` checks replay and `orders` runs business scenarios.

## Windows trials

The [Windows beta.2 report](../v0.1.0-beta.2/report.md) covers a Ryzen 5 5600H laptop with 16 GB of RAM and 5.79 GiB available to Docker Desktop. Two 30-minute windows sustained 24 three-activity workflows per second. In a shorter pilot, increasing the target from 30 to 40 per second raised the 99th percentile completion time from 86 ms to 3.07 seconds and missed the target.

The planned 48-hour test ended early. We counted the 679 rows marked `included=True` out of 682 recorded phases. This excludes three parking probes, including their 12,000 completions. Unfinished batches without final records are also excluded. Paced trials can contribute completions even when they missed their target. Only five included Windows rows explicitly report the accepted-but-missing counter, so we do not claim a loss rate across the combined total.

## Verify the published counts

From the repository root, run the following with Python 3.9 or newer. No Docker stack is needed.

```sh
python3 benchmarks/combined.py
python3 benchmarks/tally.py
```

[The combined check](../../combined.py) reads both phase CSVs, checks for duplicate phase keys, verifies audit counts and recalculates the headline numbers. [The Windows tally](../../tally.py) independently reads the original JSON reports. See the [Windows benchmark instructions](../../README.md) for the test setup.
