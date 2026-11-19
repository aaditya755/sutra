# Capacity run: dev: 2 x 0.25 CPU / 256m, Postgres 4 CPU / 8g (2026-11-18)

## E2E on dev pods

- 38 passed, 0 failed (log: 2026-11-18-e2e-dev.log)

## Load run 2026-11-18 12:01

workers=6 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### L1 many short workflows — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 1149/s
- throughput: 139 workflows/s (~971 tasks/s) over 36s
- latency start→done: p50 31.69s, p95 31.80s, p99 31.86s
- activity steps re-run (attempt > 1): 0 of 15000 attempts

### L2 20000 timers waking together

- timer lag (fired after due): p50 3.45s, p99 13.07s, max 13.68s
### L2 (then one activity each) — PASS

- runs: 20000 started, 20000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 157 workflows/s over 127s
- latency start→done: p50 111.29s, p95 113.70s, p99 113.91s
- activity steps re-run (attempt > 1): 0 of 20000 attempts

### L3 600 long activities (20s each, heartbeat timeout 3s, all at once)

- false lease expiries (attempt > 1): **0**
### L3 result — PASS

- runs: 600 started, 600 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 28 workflows/s over 22s
- latency start→done: p50 20.76s, p95 21.10s, p99 21.15s
- activity steps re-run (attempt > 1): 0 of 600 attempts

### L4 short workflows under chaos — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 1173/s
- throughput: 82 workflows/s (~572 tasks/s) over 61s
- latency start→done: p50 34.99s, p95 35.12s, p99 37.21s
- activity steps re-run (attempt > 1): 48 of 15048 attempts

- chaos: 10s kill -9 worker 2; 24s kill server sutra-1 (3s down); 30s kill -9 worker 1; 44s kill server sutra-2 (3s down); 50s kill -9 worker 3; 63s kill server sutra-1 (3s down)
### L5 signal storm (200 workflows x 25 signals = 5000)

- took 4.692s, 1066 signals/s end to end
- workflows with lost, repeated or out-of-order signals: **0**

### L6 concurrency group (1500 runs, limit 40)

- most RUNNING at once (sampled every 100ms): **40**
### L6 result — PASS

- runs: 1500 started, 1500 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 93 workflows/s (~654 tasks/s) over 16s
- latency start→done: p50 6.79s, p95 11.50s, p99 11.93s
- activity steps re-run (attempt > 1): 0 of 4500 attempts

### L7 rolling deploy under load (2 rounds, graceful SIGTERM) — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 104/s
- throughput: 104 workflows/s (~726 tasks/s) over 48s
- latency start→done: p50 15.23s, p95 20.09s, p99 20.40s
- activity steps re-run (attempt > 1): 0 of 15000 attempts

- duplicate runs per workflow ID: **0**
- restarts: 4s graceful stop sutra-1; 12s sutra-1 ready; 16s graceful stop sutra-2; 24s sutra-2 ready; 28s graceful stop sutra-1; 36s sutra-1 ready; 40s graceful stop sutra-2; 48s sutra-2 ready

### L8 Postgres restarts under load (2 restarts) — PASS

- runs: 2500 started, 2500 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 115/s
- throughput: 97 workflows/s (~681 tasks/s) over 26s
- latency start→done: p50 7.09s, p95 10.01s, p99 10.51s
- activity steps re-run (attempt > 1): 0 of 7500 attempts

- duplicate runs per workflow ID: **0**
- restarts: 6s postgres restarted; 13s postgres restarted


## Load run 2026-11-18 12:08

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### C step load (dev: 2 x 0.25 CPU / 256m, Postgres 4 CPU / 8g)

| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |
|---|---|---|---|---|---|---|---|---|
| 25 | 25 | 25 | 175 | 1 | 0.01s | 0.02s | 0.05s | OK |
| 50 | 50 | 50 | 350 | 1 | 0.01s | 0.01s | 0.02s | OK |
| 100 | 100 | 100 | 698 | 31 | 0.30s | 0.40s | 0.47s | OK |
| 150 | 149 | 112 | 786 | 1196 | 5.51s | 8.30s | 8.41s | over capacity: completed only 112/s |
| 200 | 199 | 83 | 584 | 3586 | 18.51s | 22.71s | 22.90s | over capacity: completed only 83/s |

- **max sustainable: 100 workflows/s (~700 tasks/s)**
- after overload, all 15750 runs finished: lost 0, stuck 0, failed 0, duplicate runs 0

