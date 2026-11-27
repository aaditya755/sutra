# Burst handling: before/after (2026-11-27)

## Dev GKE before the fixes (304167c)

## Load run 2026-11-27 12:36

workers=4 processes, stack: dev GKE 304167c (before burst fixes): Sutra pods 0.5 CPU (HPA 2-3), Cloud SQL N-8 HA

### B1 worker crash with 600 leases (all workers killed at once) — PASS

- runs: 20 started, 20 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 1 workflows/s over 31s
- latency start→done: p50 29.66s, p95 30.68s, p99 30.70s
- activity steps re-run (attempt > 1): 600 of 1200 attempts
- event history: 2209 events (110.5 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- all 600 activities back on a worker 9.2s after the crash (heartbeat timeout 3s); recovered=true
- expired lease handled after the crash: p50 5.66s, p99 8.97s, max 9.04s (floor = 3s heartbeat timeout); activities retried more than once **0**

### B2 fan-out: 20 workflows x 1000 activities scheduled in one workflow task — PASS

- runs: 20 started, 20 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 0 workflows/s (~116 tasks/s) over 172s
- latency start→done: p50 92.67s, p95 164.95s, p99 170.90s
- activity steps re-run (attempt > 1): 0 of 20000 attempts
- event history: 40263 events (2013.2 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- fan-out workflow task (start → commit of 1000 commands): p50 3.93s, max 7.09s; runs with a wrong result **0**

### B3 schedule storm: 300 schedules firing in the same minute — PASS

- runs for that minute 300 (want 300, one per schedule: 300 distinct)
- run started after its fire time: p50 0.27s, p99 0.68s, max 0.68s

### B4 concurrency release: 3000 QUEUED runs, limit 0 → 3000 — PASS

- runs: 3000 started, 3000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 47 workflows/s (~187 tasks/s) over 64s
- latency start→done: p50 46.02s, p95 47.66s, p99 48.31s
- activity steps re-run (attempt > 1): 0 of 3000 attempts
- event history: 30000 events (10.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- the limit change call took 14.156s; all runs left QUEUED within 14.168s (still queued: 0)


## Laptop before the fixes

## Load run 2026-11-27 17:55

workers=4 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### B1 worker crash with 2000 leases — FAIL

- activities never all started

### B2 fan-out: 20 workflows x 1000 activities scheduled in one workflow task — PASS

- runs: 20 started, 20 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 1 workflows/s (~981 tasks/s) over 20s
- latency start→done: p50 14.43s, p95 20.25s, p99 20.38s
- activity steps re-run (attempt > 1): 0 of 20000 attempts
- event history: 40256 events (2012.8 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- fan-out workflow task (start → commit of 1000 commands): p50 0.63s, max 0.72s; runs with a wrong result **0**

### B3 schedule storm: 300 schedules firing in the same minute — PASS

- runs for that minute 300 (want 300, one per schedule: 300 distinct)
- run started after its fire time: p50 0.13s, p99 0.13s, max 0.13s

### B4 concurrency release: 3000 QUEUED runs, limit 0 → 3000 — PASS

- runs: 3000 started, 3000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 312 workflows/s (~1247 tasks/s) over 10s
- latency start→done: p50 7.28s, p95 7.93s, p99 8.03s
- activity steps re-run (attempt > 1): 0 of 3000 attempts
- event history: 30000 events (10.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- the limit change call took 602ms; all runs left QUEUED within 605ms (still queued: 0)


## Load run 2026-11-27 18:05

workers=4 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### B1 worker crash with 600 leases (all workers killed at once) — PASS

- runs: 20 started, 20 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 1 workflows/s over 25s
- latency start→done: p50 24.34s, p95 24.79s, p99 24.79s
- activity steps re-run (attempt > 1): 600 of 1200 attempts
- event history: 2062 events (103.1 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- all 600 activities back on a worker 4.3s after the crash (heartbeat timeout 3s); recovered=true
- expired lease handled after the crash: p50 3.33s, p99 4.09s, max 4.09s (floor = 3s heartbeat timeout); activities retried more than once **0**


## Laptop after the fixes (with regression scenarios)

## Load run 2026-11-27 18:25

workers=4 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### L1 many short workflows — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 567/s
- throughput: 249 workflows/s (~1746 tasks/s) over 20s
- latency start→done: p50 12.92s, p95 13.99s, p99 14.11s
- activity steps re-run (attempt > 1): 0 of 15000 attempts
- event history: 60000 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

### L2 20000 timers waking together

- timer lag (fired after due): p50 1.60s, p99 2.98s, max 3.01s
### L2 (then one activity each) — PASS

- runs: 20000 started, 20000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 195 workflows/s over 102s
- latency start→done: p50 87.68s, p95 96.49s, p99 99.42s
- activity steps re-run (attempt > 1): 0 of 20000 attempts
- event history: 180000 events (9.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

### L4 short workflows under chaos — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 679/s
- throughput: 122 workflows/s (~852 tasks/s) over 41s
- latency start→done: p50 14.37s, p95 15.44s, p99 15.53s
- activity steps re-run (attempt > 1): 32 of 15032 attempts
- event history: 60036 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- chaos: 10s kill -9 worker 3; 24s kill server sutra-1 (3s down); 30s kill -9 worker 2; 44s kill server sutra-2 (3s down)
### L6 concurrency group (1500 runs, limit 40)

- most RUNNING at once (sampled every 100ms): **40**
### L6 result — PASS

- runs: 1500 started, 1500 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 180 workflows/s (~1262 tasks/s) over 8s
- latency start→done: p50 3.39s, p95 5.71s, p99 5.91s
- activity steps re-run (attempt > 1): 0 of 4500 attempts
- event history: 19460 events (13.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- event history: 12003 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**
### L10 retry storm (1000 runs retrying forever for 47s) — PASS

- failed attempts handled: 81169 (1735/s), highest attempt 86
- ActivityAttemptFailed events kept: 5000 (cap 5 per step, then every 100th); steps breaking the cap: **0**
- usage: activity_attempts 83169 (want 83169), workflows_started 1000 (want 1000)
- slowest read during the storm: namespace pending list 22ms, run summary 29ms

- event history: 10000 events (2.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**
### L12 5000 runs timing out together (run timeout 8s) — PASS

- started in 1.6s; TIMED_OUT 5000 of 5000
- closed after deadline: p50 0.88s, p99 1.44s, max 1.46s

### B1 worker crash with 600 leases (all workers killed at once) — PASS

- runs: 20 started, 20 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 1 workflows/s over 24s
- latency start→done: p50 24.33s, p95 24.37s, p99 24.37s
- activity steps re-run (attempt > 1): 600 of 1200 attempts
- event history: 1979 events (99.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- all 600 activities back on a worker 3.8s after the crash (heartbeat timeout 3s); recovered=true
- expired lease handled after the crash: p50 3.20s, p99 3.57s, max 3.58s (floor = 3s heartbeat timeout); activities retried more than once **0**

### B2 fan-out: 20 workflows x 1000 activities scheduled in one workflow task — PASS

- runs: 20 started, 20 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 1 workflows/s (~1369 tasks/s) over 15s
- latency start→done: p50 9.47s, p95 14.59s, p99 14.63s
- activity steps re-run (attempt > 1): 0 of 20000 attempts
- event history: 40187 events (2009.3 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- fan-out workflow task (start → commit of 1000 commands): p50 0.28s, max 0.34s; runs with a wrong result **0**

### B3 schedule storm: 300 schedules firing in the same minute — PASS

- runs for that minute 300 (want 300, one per schedule: 300 distinct)
- run started after its fire time: p50 0.11s, p99 0.19s, max 0.19s

### B4 concurrency release: 3000 QUEUED runs, limit 0 → 3000 — PASS

- runs: 3000 started, 3000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 332 workflows/s (~1327 tasks/s) over 9s
- latency start→done: p50 6.60s, p95 8.28s, p99 8.71s
- activity steps re-run (attempt > 1): 0 of 3000 attempts
- event history: 30000 events (10.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- the limit change call took 191ms; all runs left QUEUED within 193ms (still queued: 0)


## Dev GKE after the fixes (c522d15)

## Load run 2026-11-27 13:06

workers=4 processes, stack: dev GKE c522d15 (after burst fixes): Sutra pods 0.5 CPU (HPA 2-3), Cloud SQL N-8 HA

### B1 worker crash with 600 leases (all workers killed at once) — PASS

- runs: 20 started, 20 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 1 workflows/s over 31s
- latency start→done: p50 30.17s, p95 31.03s, p99 31.22s
- activity steps re-run (attempt > 1): 600 of 1305 attempts
- event history: 2301 events (115.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- all 600 activities back on a worker 5.9s after the crash (heartbeat timeout 3s); recovered=true
- expired lease handled after the crash: p50 3.30s, p99 5.70s, max 5.73s (floor = 3s heartbeat timeout); activities retried more than once **105**

### B2 fan-out: 20 workflows x 1000 activities scheduled in one workflow task — PASS

- runs: 20 started, 20 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 0 workflows/s (~116 tasks/s) over 172s
- latency start→done: p50 91.30s, p95 164.38s, p99 170.69s
- activity steps re-run (attempt > 1): 0 of 20000 attempts
- event history: 40257 events (2012.8 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- fan-out workflow task (start → commit of 1000 commands): p50 0.23s, max 0.34s; runs with a wrong result **0**

### B3 schedule storm: 300 schedules firing in the same minute — PASS

- runs for that minute 300 (want 300, one per schedule: 300 distinct)
- run started after its fire time: p50 0.76s, p99 0.81s, max 0.81s

### B4 concurrency release: 3000 QUEUED runs, limit 0 → 3000 — PASS

- runs: 3000 started, 3000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 62 workflows/s (~246 tasks/s) over 49s
- latency start→done: p50 30.31s, p95 43.19s, p99 46.63s
- activity steps re-run (attempt > 1): 0 of 3000 attempts
- event history: 30000 events (10.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- the limit change call took 315ms; all runs left QUEUED within 323ms (still queued: 0)


## Dev GKE, B1 again with the SDK heartbeat fix in the test worker only (server c522d15)

## Load run 2026-11-27 13:13

workers=4 processes, stack: dev GKE c522d15 + SDK heartbeat fix (worker only)

### B1 worker crash with 600 leases (all workers killed at once) — PASS

- runs: 20 started, 20 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 1 workflows/s over 25s
- latency start→done: p50 24.97s, p95 25.22s, p99 25.23s
- activity steps re-run (attempt > 1): 600 of 1200 attempts
- event history: 2086 events (104.3 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- all 600 activities back on a worker 3.9s after the crash (heartbeat timeout 3s); recovered=true
- expired lease handled after the crash: p50 2.94s, p99 3.68s, max 3.71s (floor = 3s heartbeat timeout); activities retried more than once **0**


## Load run 2026-11-27 13:14

workers=4 processes, stack: dev GKE c522d15 + SDK heartbeat fix (worker only)

### B1 worker crash with 600 leases (all workers killed at once) — PASS

- runs: 20 started, 20 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 1 workflows/s over 26s
- latency start→done: p50 24.83s, p95 25.52s, p99 25.53s
- activity steps re-run (attempt > 1): 600 of 1200 attempts
- event history: 2076 events (103.8 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- all 600 activities back on a worker 4.5s after the crash (heartbeat timeout 3s); recovered=true
- expired lease handled after the crash: p50 3.23s, p99 4.20s, max 4.21s (floor = 3s heartbeat timeout); activities retried more than once **0**

