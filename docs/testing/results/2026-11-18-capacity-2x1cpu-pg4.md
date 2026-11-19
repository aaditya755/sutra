# Capacity: 2 x 1 CPU / 1g, Postgres 4 CPU / 8g (2026-11-18)

## Load run 2026-11-18 12:20

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### C step load (2 x 1 CPU / 1g, Postgres 4 CPU / 8g)

| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |
|---|---|---|---|---|---|---|---|---|
| 50 | 50 | 50 | 350 | 1 | 0.01s | 0.01s | 0.02s | OK |
| 100 | 100 | 100 | 700 | 2 | 0.01s | 0.01s | 0.02s | OK |
| 150 | 150 | 150 | 1050 | 3 | 0.01s | 0.02s | 0.02s | OK |
| 200 | 200 | 200 | 1400 | 4 | 0.02s | 0.02s | 0.03s | OK |
| 250 | 250 | 250 | 1750 | 5 | 0.02s | 0.05s | 0.31s | OK |
| 300 | 300 | 291 | 2037 | 133 | 0.02s | 0.38s | 0.46s | OK |
| 350 | 350 | 368 | 2576 | 74 | 0.74s | 1.40s | 1.43s | OK |
| 400 | 400 | 316 | 2214 | 2608 | 4.25s | 6.62s | 6.74s | over capacity: completed only 316/s |
| 450 | 449 | 276 | 1930 | 5272 | 9.21s | 12.99s | 13.04s | over capacity: completed only 276/s |

- **max sustainable: 350 workflows/s (~2450 tasks/s)**
- after overload, all 67500 runs finished: lost 0, stuck 0, failed 0, duplicate runs 0

