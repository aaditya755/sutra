# Capacity run: prod: 3 x 1 CPU / 512m, Postgres 4 CPU / 8g (2026-11-18)

## Load run 2026-11-18 11:33

workers=6 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### L1 many short workflows — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 1354/s
- throughput: 335 workflows/s (~2346 tasks/s) over 15s
- latency start→done: p50 11.75s, p95 12.44s, p99 12.50s
- activity steps re-run (attempt > 1): 0 of 15000 attempts

### L2 20000 timers waking together

- timer lag (fired after due): p50 4.54s, p99 9.04s, max 9.04s
### L2 (then one activity each) — PASS

- runs: 20000 started, 20000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 205 workflows/s over 98s
- latency start→done: p50 86.01s, p95 94.17s, p99 96.40s
- activity steps re-run (attempt > 1): 0 of 20000 attempts

### L3 600 long activities (20s each, heartbeat timeout 3s, all at once)

- false lease expiries (attempt > 1): **0**
### L3 result — PASS

- runs: 600 started, 600 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 29 workflows/s over 21s
- latency start→done: p50 20.48s, p95 20.58s, p99 20.61s
- activity steps re-run (attempt > 1): 0 of 600 attempts

### L4 short workflows under chaos — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 1501/s
- throughput: 123 workflows/s (~860 tasks/s) over 41s
- latency start→done: p50 12.09s, p95 12.60s, p99 37.79s
- activity steps re-run (attempt > 1): 53 of 15053 attempts

- chaos: 10s kill -9 worker 1; 23s kill server sutra-1 (3s down); 30s kill -9 worker 5; 43s kill server sutra-2 (3s down)
### L5 signal storm (200 workflows x 25 signals = 5000)

- took 3.638s, 1374 signals/s end to end
- workflows with lost, repeated or out-of-order signals: **0**

### L6 concurrency group (1500 runs, limit 40)

- most RUNNING at once (sampled every 100ms): **40**
### L6 result — PASS

- runs: 1500 started, 1500 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 199 workflows/s (~1394 tasks/s) over 8s
- latency start→done: p50 3.25s, p95 5.61s, p99 5.79s
- activity steps re-run (attempt > 1): 0 of 4500 attempts

### L7 rolling deploy under load (2 rounds, graceful SIGTERM) — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 106/s
- throughput: 190 workflows/s (~1328 tasks/s) over 26s
- latency start→done: p50 1.20s, p95 1.27s, p99 1.29s
- activity steps re-run (attempt > 1): 0 of 15000 attempts

- duplicate runs per workflow ID: **0**
- restarts: 4s graceful stop sutra-1; 12s sutra-1 ready; 16s graceful stop sutra-2; 23s sutra-2 ready; 27s graceful stop sutra-1; 35s sutra-1 ready; 39s graceful stop sutra-2; 47s sutra-2 ready

### L8 Postgres restarts under load (2 restarts) — PASS

- runs: 2500 started, 2500 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 115/s
- throughput: 111 workflows/s (~780 tasks/s) over 22s
- latency start→done: p50 1.00s, p95 5.23s, p99 6.11s
- activity steps re-run (attempt > 1): 0 of 7500 attempts

- duplicate runs per workflow ID: **0**
- restarts: 6s postgres restarted; 13s postgres restarted


## Load run 2026-11-18 11:38

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### C step load (prod: 3 x 1 CPU / 512m, Postgres 4 CPU / 8g)

| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |
|---|---|---|---|---|---|---|---|---|
| 25 | 25 | 25 | 175 | 1 | 0.01s | 0.02s | 0.02s | OK |
| 50 | 50 | 50 | 350 | 1 | 0.01s | 0.02s | 0.06s | OK |
| 100 | 100 | 99 | 692 | 18 | 0.02s | 0.33s | 0.38s | OK |
| 150 | 149 | 148 | 1039 | 108 | 0.74s | 0.85s | 1.04s | OK |
| 200 | 199 | 83 | 578 | 3263 | 15.88s | 22.33s | 22.71s | over capacity: completed only 83/s |
| 300 | 299 | 230 | 1609 | 1468 | 1.61s | 5.09s | 5.28s | over capacity: completed only 230/s |

- **max sustainable: 150 workflows/s (~1050 tasks/s)**
- after overload, all 24750 runs finished: lost 0, stuck 0, failed 0, duplicate runs 0


## Load run 2026-11-18 11:41

workers=8 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### L9 200000 open runs (prod: 3 x 1 CPU / 512m, Postgres 4 CPU / 8g)

- parked 200000 sleeping workflows at 1063 starts/s
- database: 8 MB before, 228 MB with them (~1.1 KB per open run)
- probe at 100 workflows/s: p99 0.05s on an empty DB → 0.05s with 200000 open runs; done/s 100 → 100

