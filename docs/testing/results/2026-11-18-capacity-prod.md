# Capacity run: prod: 3 x 1 CPU / 512m, Postgres 4 CPU / 8g (2026-11-18)

## Load run 2026-11-18 12:11

workers=6 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### L1 many short workflows — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 1383/s
- throughput: 337 workflows/s (~2359 tasks/s) over 15s
- latency start→done: p50 11.80s, p95 12.52s, p99 12.58s
- activity steps re-run (attempt > 1): 0 of 15000 attempts

### L2 20000 timers waking together

- timer lag (fired after due): p50 4.21s, p99 8.47s, max 8.47s
### L2 (then one activity each) — PASS

- runs: 20000 started, 20000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 207 workflows/s over 97s
- latency start→done: p50 85.91s, p95 93.73s, p99 95.03s
- activity steps re-run (attempt > 1): 0 of 20000 attempts

### L3 600 long activities (20s each, heartbeat timeout 3s, all at once)

- false lease expiries (attempt > 1): **0**
### L3 result — PASS

- runs: 600 started, 600 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 29 workflows/s over 21s
- latency start→done: p50 20.31s, p95 20.39s, p99 20.40s
- activity steps re-run (attempt > 1): 0 of 600 attempts

### L4 short workflows under chaos — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 1610/s
- throughput: 119 workflows/s (~835 tasks/s) over 42s
- latency start→done: p50 11.59s, p95 12.09s, p99 37.68s
- activity steps re-run (attempt > 1): 58 of 15058 attempts

- chaos: 10s kill -9 worker 0; 23s kill server sutra-1 (3s down); 30s kill -9 worker 2; 43s kill server sutra-2 (3s down)
### L5 signal storm (200 workflows x 25 signals = 5000)

- took 3.644s, 1372 signals/s end to end
- workflows with lost, repeated or out-of-order signals: **0**

### L6 concurrency group (1500 runs, limit 40)

- most RUNNING at once (sampled every 100ms): **40**
### L6 result — PASS

- runs: 1500 started, 1500 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 213 workflows/s (~1488 tasks/s) over 7s
- latency start→done: p50 3.14s, p95 5.42s, p99 5.57s
- activity steps re-run (attempt > 1): 0 of 4500 attempts

### L7 rolling deploy under load (2 rounds, graceful SIGTERM) — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 108/s
- throughput: 238 workflows/s (~1665 tasks/s) over 21s
- latency start→done: p50 1.15s, p95 1.25s, p99 1.30s
- activity steps re-run (attempt > 1): 0 of 15000 attempts

- duplicate runs per workflow ID: **0**
- restarts: 4s graceful stop sutra-1; 12s sutra-1 ready; 16s graceful stop sutra-2; 23s sutra-2 ready; 27s graceful stop sutra-1; 34s sutra-1 ready; 39s graceful stop sutra-2; 46s sutra-2 ready

### L8 Postgres restarts under load (2 restarts) — PASS

- runs: 2500 started, 2500 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 141/s
- throughput: 136 workflows/s (~952 tasks/s) over 18s
- latency start→done: p50 0.90s, p95 5.58s, p99 6.03s
- activity steps re-run (attempt > 1): 0 of 7500 attempts

- duplicate runs per workflow ID: **0**
- restarts: 6s postgres restarted; 13s postgres restarted


## Load run 2026-11-18 12:15

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### C step load (prod: 3 x 1 CPU / 512m, Postgres 4 CPU / 8g)

| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |
|---|---|---|---|---|---|---|---|---|
| 25 | 25 | 25 | 175 | 1 | 0.01s | 0.02s | 0.02s | OK |
| 50 | 50 | 50 | 350 | 1 | 0.01s | 0.01s | 0.02s | OK |
| 100 | 100 | 100 | 700 | 2 | 0.01s | 0.01s | 0.02s | OK |
| 150 | 150 | 150 | 1050 | 3 | 0.01s | 0.02s | 0.02s | OK |
| 200 | 200 | 200 | 1401 | 5 | 0.02s | 0.03s | 0.04s | OK |
| 300 | 299 | 291 | 2035 | 2364 | 7.86s | 8.73s | 8.78s | over capacity: backlog grew to 2364 |
| 400 | 399 | 211 | 1474 | 5640 | 12.91s | 16.72s | 16.85s | over capacity: completed only 211/s |

- **max sustainable: 200 workflows/s (~1400 tasks/s)**
- after overload, all 36750 runs finished: lost 0, stuck 0, failed 0, duplicate runs 0

