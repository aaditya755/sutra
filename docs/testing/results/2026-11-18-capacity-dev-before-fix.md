# Capacity run: dev: 2 x 0.25 CPU / 256m, Postgres 4 CPU / 8g (2026-11-18)

## E2E on dev pods

- 38 passed, 0 failed (log: 2026-11-18-e2e-dev.log)

## Load run 2026-11-18 11:24

workers=6 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### L1 many short workflows — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 987/s
- throughput: 133 workflows/s (~932 tasks/s) over 38s
- latency start→done: p50 32.41s, p95 32.60s, p99 32.61s
- activity steps re-run (attempt > 1): 0 of 15000 attempts

### L2 20000 timers waking together

- timer lag (fired after due): p50 3.15s, p99 19.05s, max 19.11s
### L2 (then one activity each) — PASS

- runs: 20000 started, 20000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 151 workflows/s over 133s
- latency start→done: p50 110.08s, p95 116.93s, p99 117.23s
- activity steps re-run (attempt > 1): 0 of 20000 attempts

### L3 600 long activities (20s each, heartbeat timeout 3s, all at once)

- false lease expiries (attempt > 1): **0**
### L3 result — PASS

- runs: 600 started, 600 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 28 workflows/s over 22s
- latency start→done: p50 20.80s, p95 21.00s, p99 21.02s
- activity steps re-run (attempt > 1): 0 of 600 attempts

### L4 short workflows under chaos — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 1035/s
- throughput: 83 workflows/s (~579 tasks/s) over 60s
- latency start→done: p50 36.07s, p95 36.96s, p99 38.67s
- activity steps re-run (attempt > 1): 44 of 15044 attempts

- chaos: 10s kill -9 worker 0; 23s kill server sutra-1 (3s down); 30s kill -9 worker 5; 43s kill server sutra-2 (3s down); 50s kill -9 worker 1; 63s kill server sutra-1 (3s down)
### L5 signal storm (200 workflows x 25 signals = 5000)

- took 4.935s, 1013 signals/s end to end
- workflows with lost, repeated or out-of-order signals: **0**

### L6 concurrency group (1500 runs, limit 40)

- most RUNNING at once (sampled every 100ms): **40**
### L6 result — PASS

- runs: 1500 started, 1500 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 80 workflows/s (~561 tasks/s) over 19s
- latency start→done: p50 8.00s, p95 13.52s, p99 14.06s
- activity steps re-run (attempt > 1): 0 of 4500 attempts

### L7 rolling deploy under load (2 rounds, graceful SIGTERM) — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 104/s
- throughput: 105 workflows/s (~732 tasks/s) over 48s
- latency start→done: p50 14.59s, p95 19.64s, p99 19.74s
- activity steps re-run (attempt > 1): 0 of 15000 attempts

- duplicate runs per workflow ID: **0**
- restarts: 4s graceful stop sutra-1; 12s sutra-1 ready; 16s graceful stop sutra-2; 24s sutra-2 ready; 28s graceful stop sutra-1; 36s sutra-1 ready; 40s graceful stop sutra-2; 48s sutra-2 ready

### L8 Postgres restarts under load (2 restarts) — PASS

- runs: 2500 started, 2500 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 111/s
- throughput: 91 workflows/s (~634 tasks/s) over 28s
- latency start→done: p50 7.11s, p95 11.30s, p99 12.98s
- activity steps re-run (attempt > 1): 0 of 7500 attempts

- duplicate runs per workflow ID: **0**
- restarts: 6s postgres restarted; 13s postgres restarted


## Load run 2026-11-18 11:30

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### C step load (dev: 2 x 0.25 CPU / 256m, Postgres 4 CPU / 8g)

| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |
|---|---|---|---|---|---|---|---|---|
| 25 | 25 | 25 | 175 | 1 | 0.01s | 0.02s | 0.03s | OK |
| 50 | 50 | 50 | 350 | 5 | 0.11s | 0.21s | 0.31s | OK |
| 100 | 100 | 98 | 688 | 51 | 0.33s | 0.47s | 0.54s | OK |
| 150 | 149 | 127 | 889 | 789 | 3.52s | 5.30s | 5.41s | over capacity: completed only 127/s |
| 200 | 199 | 82 | 571 | 3539 | 18.30s | 22.64s | 22.90s | over capacity: completed only 82/s |

- **max sustainable: 100 workflows/s (~700 tasks/s)**
- after overload, all 15750 runs finished: lost 0, stuck 0, failed 0, duplicate runs 0

