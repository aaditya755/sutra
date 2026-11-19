
## Load run 2026-11-17 19:52

workers=4 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### L1 many short workflows — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 2801/s
- throughput: 235 workflows/s (~1647 tasks/s) over 21s
- latency start→done: p50 19.31s, p95 19.51s, p99 19.51s
- activity steps re-run (attempt > 1): 0 of 15000 attempts

### L2 20000 timers waking together

- timer lag (fired after due): p50 2.60s, p99 5.38s, max 5.40s
### L2 (then one activity each) — PASS

- runs: 20000 started, 20000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 199 workflows/s over 101s
- latency start→done: p50 93.16s, p95 94.84s, p99 95.00s
- activity steps re-run (attempt > 1): 0 of 20000 attempts

### L3 600 long activities (20s each, heartbeat timeout 3s, all at once)

- false lease expiries (attempt > 1): **0**
### L3 result — PASS

- runs: 600 started, 600 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 29 workflows/s over 21s
- latency start→done: p50 20.48s, p95 20.56s, p99 20.57s
- activity steps re-run (attempt > 1): 0 of 600 attempts

### L4 short workflows under chaos — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 3338/s
- throughput: 122 workflows/s (~853 tasks/s) over 41s
- latency start→done: p50 14.33s, p95 14.63s, p99 39.58s
- activity steps re-run (attempt > 1): 59 of 15059 attempts

- chaos: 10s kill -9 worker 2; 23s kill server sutra-1 (3s down); 30s kill -9 worker 0; 43s kill server sutra-2 (3s down)
### L5 signal storm (200 workflows x 25 signals = 5000)

- took 2.019s, 2476 signals/s end to end
- workflows with lost, repeated or out-of-order signals: **0**

### L6 concurrency group (1500 runs, limit 40)

- most RUNNING at once (sampled every 100ms): **40**
### L6 result — PASS

- runs: 1500 started, 1500 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 205 workflows/s (~1437 tasks/s) over 7s
- latency start→done: p50 3.65s, p95 6.44s, p99 6.65s
- activity steps re-run (attempt > 1): 0 of 4500 attempts

### L7 rolling deploy under load (2 rounds, graceful SIGTERM) — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 105/s
- throughput: 215 workflows/s (~1502 tasks/s) over 23s
- latency start→done: p50 4.31s, p95 6.38s, p99 6.95s
- activity steps re-run (attempt > 1): 0 of 15000 attempts

- duplicate runs per workflow ID: **0**
- restarts: 4s graceful stop sutra-1; 12s sutra-1 ready; 16s graceful stop sutra-2; 24s sutra-2 ready; 28s graceful stop sutra-1; 35s sutra-1 ready; 40s graceful stop sutra-2; 47s sutra-2 ready

### L8 Postgres restarts under load (2 restarts) — PASS

- runs: 2500 started, 2500 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 198/s
- throughput: 138 workflows/s (~968 tasks/s) over 18s
- latency start→done: p50 2.46s, p95 6.23s, p99 7.35s
- activity steps re-run (attempt > 1): 0 of 7500 attempts

- duplicate runs per workflow ID: **0**
- restarts: 6s postgres restarted; 13s postgres restarted

