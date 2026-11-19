# Capacity: 3 x 2 CPU / 4g, Postgres 4 CPU / 8g (2026-11-18)

## Load run 2026-11-18 12:30

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### C step load (3 x 2 CPU / 4g, Postgres 4 CPU / 8g)

| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |
|---|---|---|---|---|---|---|---|---|
| 50 | 50 | 50 | 350 | 1 | 0.01s | 0.02s | 0.02s | OK |
| 100 | 100 | 100 | 700 | 2 | 0.01s | 0.01s | 0.02s | OK |
| 150 | 150 | 150 | 1050 | 3 | 0.01s | 0.02s | 0.03s | OK |
| 200 | 200 | 200 | 1400 | 4 | 0.02s | 0.02s | 0.03s | OK |
| 250 | 250 | 250 | 1750 | 5 | 0.02s | 0.03s | 0.05s | OK |
| 300 | 300 | 305 | 2136 | 12 | 0.33s | 0.70s | 0.75s | OK |
| 350 | 347 | 267 | 1872 | 2015 | 2.87s | 6.63s | 6.77s | over capacity: completed only 267/s |
| 400 | 399 | 241 | 1684 | 5103 | 10.54s | 14.34s | 14.44s | over capacity: completed only 241/s |

- **max sustainable: 300 workflows/s (~2100 tasks/s)**
- after overload, all 54000 runs finished: lost 0, stuck 0, failed 0, duplicate runs 0

