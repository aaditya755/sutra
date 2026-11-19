# Capacity summary (2026-11-18, after the wake-one fix)

Local Docker on a 10-core laptop. Each setup started on a fresh database. "Every step up to" = no misses at or below it; "Highest" = best step passed; everyday = 70% of "every step up to".

| Setup | Every step up to (wf/s) | Highest (wf/s) | Everyday (wf/s) | Ran out first |
|---|---|---|---|---|
| 2 x 0.25 CPU, DB 4 CPU (dev values) | 100 | 100 | 70 | Sutra pod CPU |
| 2 x 1 CPU, DB 4 CPU | 350 | 350 | 245 | Sutra pod CPU |
| 2 x 2 CPU, DB 4 CPU | 150 | 350 | 105 | noisy (laptop) |
| 3 x 1 CPU, DB 4 CPU (prod values) | 150 | 300 | 105 | noisy (laptop) |
| 3 x 2 CPU, DB 2 CPU | 100 | 100 | 70 | Database CPU |
| 3 x 2 CPU, DB 4 CPU | 300 | 300 | 210 | Test laptop |
| 3 x 2 CPU, DB 6 CPU | 300 | 300 | 210 | Test laptop |

- One workflow = 3 activities = 7 tasks.
- 0 lost, stuck, failed or duplicated runs in every setup (about 420,000 capacity-test runs).
- Memory is not a limit (pods used well under 256 MB).
- Database CPU is the main lever; above ~300/s the laptop itself ran out of CPU, so confirm higher numbers on GKE + Cloud SQL (Phase 4).
- 200,000 open (sleeping) runs did not slow a 100/s probe (p99 0.05s both); ~1.1 KB per open run.
- Open recommendations: per-table autovacuum for `tasks` (up to ~136,000 dead rows between runs); push back with HTTP 429 when overloaded.
