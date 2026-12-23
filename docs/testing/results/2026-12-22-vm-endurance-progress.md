# VM endurance run, 20 to 22 December 2026

**Result: failed.** The run was healthy for about 43.5 hours, then stopped keeping up with new work. It ended after 46.2 of 48 hours. No acknowledged workflow was lost.

**VM:** 2 vCPUs, 8 GB of memory, a 60 GB `pd-standard` disk, shared by every container  
**Build:** trial build from before beta.4  
**Load:** 10 workflows per second with three 200 ms activities each

| Measurement | Last count, 2026-12-22 20:27 UTC |
|---|---:|
| Completed workflows | 1,612,885 of 1,728,000 |
| Unfinished workflows | 48,905 |
| Workflows in any other state | 0 |
| Start requests with an unknown outcome, whole run | 780 |
| Database size | 8.6 GiB |

## Were any workflows lost?

No. After the run, every start in the client log was compared with a copy of the database.

| Check | Result |
|---|---:|
| Acknowledged starts | 1,662,050 |
| Acknowledged starts missing from the database | 0 |
| Completed workflows with exactly three completed activities | 1,612,959 of 1,612,959 |
| Activities in completed workflows that needed a second attempt | 9 of 4,838,877 |
| Unfinished workflows left in the queue at shutdown | 49,370 |

For the 780 start requests with an unknown outcome, the database holds 174 completed and 103 unfinished workflows. The other 503 were not stored. The client never got an answer for these, so a real client should retry with the same request ID.

## What happened

| Time (UTC, 22 December) | Event |
|---|---|
| Until 17:46 | 10 workflows per second started and completed, with fewer than 130 running at each one-minute sample |
| 17:48 | Disk latency rose from about 2 ms to 30 ms during a storage measurement, and work began to queue |
| 18:29 | The queue had nearly drained, then grew again |
| 20:29 | A row count took more than 40 seconds, so the test supervisor stopped the run |

## Likely cause

The storage measurement reads all retained history, including finished runs. Each server keeps its own timer, so three servers measured about three times per interval instead of once. The disk shows matching read bursts of up to 32 MB/s, each series repeating about every 64 minutes. [Google's formula](https://docs.cloud.google.com/compute/docs/disks/performance) gives a disk of this type and size about 7 MB/s.

This explanation fits the timing. It is not proven until a run with the measurement fixed stays healthy.

The test supervisor also added load. It counted all rows of the `runs` table every minute.

## The fix, measured on this database

The [new storage measurement](../../concepts/usage.md#storage) reads each finished run once and shares one schedule between servers. It is not in beta.5. Both versions ran on a copy of the final database, on the same VM and disk, with no other load on that database.

| Measurement | Time | Read by PostgreSQL |
|---|---:|---:|
| Beta.5 code, every measurement | 2 min 49 s | 11,149 MB |
| New code, first measurement after the upgrade | 8 min 4 s | 11,248 MB |
| New code, repeated | 10.5 s | 173 MB |
| New code, after 10,000 finished runs were deleted | 13.2 s | 128 MB |

Both versions reported the same totals. The new code still reads open runs every time, and this copy has 49,370 of them left from the failure. The first measurement is slower than beta.5 because it saves its position and rests between batches.

**Beta.5 has the same measurement code.** On a large database, set `SUTRA_STORAGE_INTERVAL=24h`. See [Usage](../../concepts/usage.md#storage) for what this changes.

## Planned failures

At 24 hours the primary database was stopped. The standby was promoted in 1.3 seconds and new work completed within 9.3 seconds. Worker and server restarts up to hour 42 left no lasting backlog. None of them happened near the slowdown.

## Limits

- The rate of 10 per second was chosen for the test. It is not the maximum.
- The load balancer listed only two of the three servers, so restarting the third did not test request handling.
- No bucket was configured, so finished runs stayed in PostgreSQL.
- An [earlier attempt](<../../../reports/Sutra VM endurance investigation.md>) on an older build failed after 24 hours with 327,326 workflows waiting. Its queue began to grow after 7 hours while disk latency was still low, so it is a different failure.
