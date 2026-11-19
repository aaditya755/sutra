# Capacity: 3 x 2 CPU / 4g, Postgres 2 CPU / 8g (2026-11-18)

## Load run 2026-11-18 12:35

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### C step load (3 x 2 CPU / 4g, Postgres 2 CPU / 8g)

| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |
|---|---|---|---|---|---|---|---|---|
| 50 | 50 | 50 | 350 | 1 | 0.01s | 0.98s | 1.84s | OK |
| 100 | 100 | 100 | 700 | 2 | 0.01s | 0.82s | 1.13s | OK |
| 150 | 149 | 106 | 739 | 879 | 2.11s | 6.31s | 6.47s | over capacity: completed only 106/s |
| 200 | 198 | 38 | 268 | 4605 | 28.31s | 32.61s | 32.89s | over capacity: completed only 38/s |

- **max sustainable: 100 workflows/s (~700 tasks/s)**
- after overload, all 15000 runs finished: lost 0, stuck 0, failed 0, duplicate runs 0

