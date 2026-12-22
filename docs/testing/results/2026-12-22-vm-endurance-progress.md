# VM endurance progress snapshot

This is an in-progress snapshot of a 48-hour run. **It is not the final result.** The final audit has not been done.

**Captured:** 2026-12-22 12:05 UTC, 37.8 hours into the run  
**VM:** 2-vCPU cloud VM with 8 GB of memory, shared by every container  
**Build:** trial build from before beta.4  
**Load:** 10 workflows per second with three 200 ms activities each

| Measurement | Value |
|---|---:|
| Completed workflows | 1,361,004 of 1,728,000 |
| Running workflows | 6 |
| Workflows in any other state | 0 |
| Accepted starts | 1,361,460 |
| Starts with an unknown outcome | 0 |
| Start latency, p50 / p99 | 8 ms / 81 ms |
| Database size | 7.1 GiB |

## Planned failures so far

At 24 hours the primary database was stopped. The standby was promoted in 1.3 seconds and new work completed within 9.3 seconds. Worker and server restarts at hours 1, 6, 12, 18, 30 and 36 left no lasting backlog.

## Limits and findings

- The rate of 10 per second was chosen for the test. It is not the maximum.
- The load balancer listed only two of the three servers. The restart of the third server at hour 18 did not test request handling.
- Database disk reads grew from about 1.6 GB to 40 GB per three hours while traffic stayed constant. The hourly storage measurement, which reads all retained history, is the likely cause. This is not confirmed yet.
- No bucket was configured, so finished runs stay in PostgreSQL.
- An [earlier 48-hour attempt](<../../../reports/Sutra VM endurance investigation.md>) on an older build failed its recovery check after 24 hours with 327,326 workflows waiting.

## Still needed for the final result

Compare every accepted start with the stored workflows and activity attempts. Report the mismatch count, retries, queue age over time, database waits, and final disk and memory use.
