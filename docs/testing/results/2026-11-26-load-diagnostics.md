
## Summary (2026-11-26)

- Full Docker e2e: 52/52 passed in 221s.
- Load: L1 to L8 and the new L10 all passed. 0 lost, 0 stuck, 0 duplicate runs.
- New history check, every scenario: 0 runs with wrong start or close events, and 0 activity steps with wrong events. This includes chaos L4 (server and worker kills), L7 (rolling deploy) and L8 (Postgres restarts).
- L10 retry storm: 1,000 runs retried one failing activity forever for 47s. That made 77,800 failed attempts (1,665/s). The event cap held on every step. Usage showed 79,800 activity attempts (expected 79,800) and 1,000 workflows started (expected 1,000). The slowest reads during the storm were 16ms (namespace pending list) and 24ms (run summary).
- History on/off, same build, L1 workflows/s: off 150 and 188, on 208, 214 and 219. Timer lag p50 was 4.4 to 4.9s off and 4.7 to 5.2s on. Signals/s were 1,084 to 1,125 off and 997 to 1,148 on. The difference is within run-to-run noise on this laptop, so the overhead cannot be measured here.
- Events per run: about 12 for a 3-activity workflow, and 9 for timer plus activity.

## Load run 2026-11-26 16:59

workers=4 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### L1 many short workflows — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 798/s
- throughput: 219 workflows/s (~1530 tasks/s) over 23s
- latency start→done: p50 17.79s, p95 18.82s, p99 19.03s
- activity steps re-run (attempt > 1): 0 of 15000 attempts
- event history: 60000 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

### L2 20000 timers waking together

- timer lag (fired after due): p50 5.40s, p99 9.88s, max 9.89s
### L2 (then one activity each) — PASS

- runs: 20000 started, 20000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 194 workflows/s over 103s
- latency start→done: p50 87.79s, p95 100.09s, p99 101.85s
- activity steps re-run (attempt > 1): 0 of 20000 attempts
- event history: 180000 events (9.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

### L3 600 long activities (20s each, heartbeat timeout 3s, all at once)

- false lease expiries (attempt > 1): **0**
### L3 result — PASS

- runs: 600 started, 600 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 29 workflows/s over 21s
- latency start→done: p50 20.61s, p95 20.72s, p99 20.75s
- activity steps re-run (attempt > 1): 0 of 600 attempts
- event history: 3600 events (6.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

### L4 short workflows under chaos — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 886/s
- throughput: 122 workflows/s (~854 tasks/s) over 41s
- latency start→done: p50 13.63s, p95 14.88s, p99 35.26s
- activity steps re-run (attempt > 1): 56 of 15056 attempts
- event history: 60066 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- chaos: 10s kill -9 worker 1; 24s kill server sutra-1 (3s down); 30s kill -9 worker 1; 43s kill server sutra-2 (3s down)
### L5 signal storm (200 workflows x 25 signals = 5000)

- took 4.282s, 1168 signals/s end to end
- workflows with lost, repeated or out-of-order signals: **0**

### L6 concurrency group (1500 runs, limit 40)

- most RUNNING at once (sampled every 100ms): **40**
### L6 result — PASS

- runs: 1500 started, 1500 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 185 workflows/s (~1294 tasks/s) over 8s
- latency start→done: p50 3.58s, p95 5.98s, p99 6.22s
- activity steps re-run (attempt > 1): 0 of 4500 attempts
- event history: 19460 events (13.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

### L7 rolling deploy under load (2 rounds, graceful SIGTERM) — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 105/s
- throughput: 217 workflows/s (~1521 tasks/s) over 23s
- latency start→done: p50 1.61s, p95 2.78s, p99 2.91s
- activity steps re-run (attempt > 1): 0 of 15000 attempts
- event history: 60000 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- duplicate runs per workflow ID: **0**
- restarts: 4s graceful stop sutra-1; 12s sutra-1 ready; 16s graceful stop sutra-2; 24s sutra-2 ready; 28s graceful stop sutra-1; 36s sutra-1 ready; 40s graceful stop sutra-2; 48s sutra-2 ready

### L8 Postgres restarts under load (2 restarts) — PASS

- runs: 2500 started, 2500 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 130/s
- throughput: 124 workflows/s (~870 tasks/s) over 20s
- latency start→done: p50 0.87s, p95 11.44s, p99 13.57s
- activity steps re-run (attempt > 1): 0 of 7500 attempts
- event history: 30037 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- duplicate runs per workflow ID: **0**
- restarts: 6s postgres restarted; 13s postgres restarted

- event history: 12000 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**
### L10 retry storm (1000 runs retrying forever for 47s) — PASS

- failed attempts handled: 77800 (1665/s), highest attempt 82
- ActivityAttemptFailed events kept: 5000 (cap 5 per step, then every 100th); steps breaking the cap: **0**
- usage: activity_attempts 79800 (want 79800), workflows_started 1000 (want 1000)
- slowest read during the storm: namespace pending list 16ms, run summary 24ms

