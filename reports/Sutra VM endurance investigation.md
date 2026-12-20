# Sutra VM endurance investigation

19 December 2026 · Original server bb3dcf1 · Planned duration 48 hours

**The run failed the new-work recovery check after 24 hours.** The standby accepted writes and workers finished older workflows. The test could not demonstrate timely completion for fresh work. The run did not reach its final activity audit.

## What happened

The test submitted 10 workflows per second to one queue. Each workflow ran three 200 ms activities. Three servers, two workers and both PostgreSQL instances shared a two-vCPU VM and one 60 GB standard persistent disk.

| Elapsed | Pending | Completed in preceding hour, per second | VM CPU | Average disk latency |
|---|---:|---:|---:|---:|
| 6 h | 8 | 9.9 | 63% | 0.53 ms |
| 8 h | 11,292 | 7.1 | 90% | 0.73 ms |
| 12 h | 61,295 | 6.3 | 90% | 1.11 ms |
| 18 h | 160,168 | 5.1 | 90% | 1.92 ms |
| 24 h | 327,326 | 0.32 | 47% | 40.18 ms |

Rates use the nearest samples and rounded one-hour windows. CPU and latency are hourly Cloud Monitoring averages. The disk queue grew from 0.18 outstanding requests in hour six to 8.84 in hour 24. CPU pressure came first. Later the disk slowed sharply while CPU use fell. Free space was sufficient. The original run did not collect per-query timings, so the exact trigger around hour seven remains unknown.

At 00:50:51 IST on 19 December, the test killed the primary. The standby took over in 4.474 seconds. Between promotion and the stop, clients acknowledged 2,254 distinct starts initiated during that period. All 357 workflows that finished after promotion were created about nine hours earlier. The monitor checked for a completed run created after the interruption. None qualified within 90 seconds, so it stopped the containers. A single queue with this backlog cannot distinguish database recovery from waiting behind older work.

## Data check

Before replaying any traffic, we copied the stopped, promoted database and joined the client log to runs by workflow ID. The original volumes stayed stopped.

| Client evidence | Completed | Still running | Absent |
|---|---:|---:|---:|
| Acknowledged | 531,736 | 328,508 | 0 |
| Outcome unknown | 0 | 965 | 3,724 |
| No client record | 0 | 1 | 0 |

All 860,244 acknowledged run IDs matched. There were no duplicate workflow IDs. The 3,724 absent requests had no confirmed success. The final database held 861,210 runs. Its 329,474 unfinished runs are a shutdown snapshot. This check cannot establish exactly-once external activity effects.

## Changes tested

- The open-run metrics query previously read retained history every 15 seconds per replica. Use the existing transactional open counters, queued index and task-error index in one database snapshot. The independent counter drift check still compares against the table.
- The background storage job previously paused 20 ms even when a batch took hundreds of milliseconds. Give each batch a 20–500 ms break based on read duration and stop at the largest ID seen at the beginning. This delays some usage updates and can delay storage-limit enforcement.

## Short comparison on the VM

On the isolated database copy, compare local 128b81f against the same code plus the changes above. These builds include changes since the failed run. Each trial used one server, one worker and one PostgreSQL instance. We restarted the server and worker, let the background measurement start, reset statement statistics, and then sent 600 new starts at 10 per second. The database retained its backlog and cache between trials. We reversed the order for the second pair. No original container was restarted.

| Trial | Starts accepted | Start p50 | Start p95 | Start p99 | Open-run gauge blocks read | Storage batches |
|---|---:|---:|---:|---:|---:|---:|
| Before 1 | 600 | 69.8 ms | 793.7 ms | 1,085.1 ms | 88,675 | 236 |
| After 1 | 600 | 62.1 ms | 202.8 ms | 865.3 ms | 4 | 115 |
| After 2 | 600 | 59.3 ms | 123.0 ms | 154.8 ms | 4 | 119 |
| Before 2 | 600 | 310.3 ms | 3,289.2 ms | 4,374.3 ms | 90,088 | 272 |

These are HTTP start response times. Each row includes four gauge collections. PostgreSQL shared blocks read include reads served by the OS cache. The revised counts agreed with a full scan. The storage job measured fewer batches per minute by design. The two changes were tested together, so the comparison cannot attribute all start latency changes to a single query.

All 2,400 starts plus 300 initial diagnostic starts were present with distinct IDs. **None completed on the backlogged queue during this comparison.** Short trials on one database cannot establish sustained throughput on the original replicated setup.

## Queue control

With 322,852 workflow tasks already in the trial queue, alternate 50 starts there with 50 identical starts on an empty queue. Each queue had its own worker and both used the same revised server and database. All 100 starts succeeded. Every empty-queue workflow finished within 1.303 seconds of its creation. After 90 seconds all 50 new trial workflows still had zero workflow tasks completed. The trial queue finished 1,646 older workflows during the observation. This reproduces the effect of the backlog without taking a database offline.

The temporary copy and comparison containers were removed. Both original PostgreSQL containers remain stopped. The original disk remains attached.

## Requirements for the next endurance test

1. Keep the requirement for timely completion on the main queue. Track pending count, oldest ready task, accepted starts, completions and the rate of backlog growth. Alert if completions consistently trail arrivals.
2. Measure database promotion, durable acceptance, progress on old work and completion of a fresh workflow separately. Use a dedicated low-volume queue as an additional health check. A healthy control must never override a failing main queue.
3. Collect PostgreSQL statement timings, wait events, disk latency and container CPU before the seventh hour. Repeat with the original replica count and synchronous replication. A short single-database test cannot prove sustained capacity.
4. At shutdown, compare all client receipts against committed workflows and activity attempts. A failed recovery check should still produce this audit.

## Local verification

The monitoring change passed 128 top-level Docker tests. Five isolated tests were skipped by that suite. After adding the storage changes, the combined build passed 14 focused Docker tests, 22 recovery checks, mixed replay, three outage cases and a backup restore. The three optional replay profiling and load tests were not repeated. A separate batch completed 2,000 workflows with 6,000 activity attempts, 24,000 expected events, no retries and no lost or stuck workflows. The server and SDK passed race checks and vet. The three new tests passed three times against disposable PostgreSQL 17. The site check covered 67 pages and compiled 10 recipes and the tutorial.

This investigation does not replace a fresh 48-hour run on the revised code.
