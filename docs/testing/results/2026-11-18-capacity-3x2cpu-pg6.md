# Capacity: 3 x 2 CPU / 4g, Postgres 6 CPU / 8g (2026-11-18)

## Load run 2026-11-18 12:38

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### C step load (3 x 2 CPU / 4g, Postgres 6 CPU / 8g)

| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |
|---|---|---|---|---|---|---|---|---|
| 50 | 50 | 50 | 350 | 1 | 0.01s | 0.02s | 0.04s | OK |
| 100 | 100 | 100 | 700 | 2 | 0.01s | 0.02s | 0.02s | OK |
| 150 | 150 | 150 | 1050 | 3 | 0.01s | 0.02s | 0.03s | OK |
| 200 | 200 | 200 | 1400 | 4 | 0.02s | 0.02s | 0.03s | OK |
| 250 | 250 | 250 | 1750 | 5 | 0.02s | 0.14s | 0.45s | OK |
| 300 | 299 | 295 | 2062 | 182 | 0.41s | 0.61s | 0.67s | OK |
| 350 | 349 | 283 | 1980 | 2878 | 6.61s | 8.29s | 8.36s | over capacity: completed only 283/s |
| 400 | 399 | 250 | 1753 | 4437 | 8.51s | 12.75s | 12.80s | over capacity: completed only 250/s |

- **max sustainable: 300 workflows/s (~2100 tasks/s)**
- after overload, all 54000 runs finished: lost 0, stuck 0, failed 0, duplicate runs 0

