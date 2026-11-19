# Capacity: 3 x 1 CPU / 512m, Postgres 4 CPU / 8g (2026-11-18)

## Load run 2026-11-18 12:43

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### C step load (3 x 1 CPU / 512m, Postgres 4 CPU / 8g)

| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |
|---|---|---|---|---|---|---|---|---|
| 50 | 50 | 50 | 350 | 1 | 0.01s | 0.01s | 0.03s | OK |
| 100 | 100 | 100 | 700 | 2 | 0.01s | 0.02s | 0.03s | OK |
| 150 | 150 | 150 | 1050 | 3 | 0.02s | 0.71s | 1.31s | OK |
| 200 | 199 | 124 | 871 | 1263 | 0.85s | 7.32s | 7.60s | over capacity: completed only 124/s |
| 250 | 250 | 286 | 2005 | 5 | 1.81s | 4.91s | 5.07s | OK |
| 300 | 299 | 278 | 1944 | 422 | 0.81s | 1.38s | 1.56s | OK |
| 350 | 349 | 223 | 1562 | 3107 | 5.88s | 9.33s | 9.50s | over capacity: completed only 223/s |
| 400 | 399 | 185 | 1298 | 6082 | 14.08s | 17.59s | 17.74s | over capacity: completed only 185/s |

- **max sustainable: 300 workflows/s (~2100 tasks/s)**
- after overload, all 54000 runs finished: lost 0, stuck 0, failed 0, duplicate runs 0

