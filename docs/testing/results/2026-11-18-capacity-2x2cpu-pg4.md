# Capacity: 2 x 2 CPU / 2g, Postgres 4 CPU / 8g (2026-11-18)

## Load run 2026-11-18 12:25

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### C step load (2 x 2 CPU / 2g, Postgres 4 CPU / 8g)

| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |
|---|---|---|---|---|---|---|---|---|
| 50 | 50 | 50 | 350 | 1 | 0.01s | 0.01s | 0.02s | OK |
| 100 | 100 | 100 | 700 | 2 | 0.01s | 0.01s | 0.02s | OK |
| 150 | 150 | 150 | 1050 | 3 | 0.01s | 0.02s | 0.03s | OK |
| 200 | 200 | 178 | 1245 | 405 | 0.40s | 1.95s | 2.17s | over capacity: completed only 178/s |
| 250 | 250 | 250 | 1749 | 5 | 0.03s | 5.13s | 5.25s | OK |
| 300 | 300 | 251 | 1760 | 2426 | 6.48s | 8.51s | 8.60s | over capacity: completed only 251/s |
| 350 | 350 | 355 | 2488 | 618 | 1.86s | 2.06s | 2.11s | OK |
| 400 | 400 | 278 | 1943 | 3527 | 6.01s | 9.57s | 9.67s | over capacity: completed only 278/s |
| 450 | 449 | 262 | 1837 | 5541 | 10.40s | 14.34s | 14.49s | over capacity: completed only 262/s |

- **max sustainable: 350 workflows/s (~2450 tasks/s)**
- after overload, all 67500 runs finished: lost 0, stuck 0, failed 0, duplicate runs 0

