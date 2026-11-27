
## Load run 2026-11-27 12:42

workers=4 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### L1 many short workflows — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 1044/s
- throughput: 308 workflows/s (~2153 tasks/s) over 16s
- latency start→done: p50 12.02s, p95 12.86s, p99 12.99s
- activity steps re-run (attempt > 1): 0 of 15000 attempts
- event history: 60000 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

### L2 20000 timers waking together

- timer lag (fired after due): p50 3.96s, p99 8.18s, max 8.18s
### L2 (then one activity each) — PASS

- runs: 20000 started, 20000 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 207 workflows/s over 97s
- latency start→done: p50 84.57s, p95 94.01s, p99 95.46s
- activity steps re-run (attempt > 1): 0 of 20000 attempts
- event history: 180000 events (9.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

### L3 600 long activities (20s each, heartbeat timeout 3s, all at once)

- false lease expiries (attempt > 1): **0**
### L3 result — PASS

- runs: 600 started, 600 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 29 workflows/s over 21s
- latency start→done: p50 20.28s, p95 20.40s, p99 20.41s
- activity steps re-run (attempt > 1): 0 of 600 attempts
- event history: 3600 events (6.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

### L4 short workflows under chaos — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 785/s
- throughput: 121 workflows/s (~847 tasks/s) over 41s
- latency start→done: p50 11.34s, p95 12.35s, p99 34.65s
- activity steps re-run (attempt > 1): 51 of 15051 attempts
- event history: 60057 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- chaos: 10s kill -9 worker 1; 23s kill server sutra-1 (3s down); 30s kill -9 worker 1; 43s kill server sutra-2 (3s down)
### L5 signal storm (200 workflows x 25 signals = 5000)

- took 3.631s, 1377 signals/s end to end
- workflows with lost, repeated or out-of-order signals: **0**

### L6 concurrency group (1500 runs, limit 40)

- most RUNNING at once (sampled every 100ms): **40**
### L6 result — PASS

- runs: 1500 started, 1500 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 207 workflows/s (~1446 tasks/s) over 7s
- latency start→done: p50 3.16s, p95 5.37s, p99 5.56s
- activity steps re-run (attempt > 1): 0 of 4500 attempts
- event history: 19460 events (13.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

### L7 rolling deploy under load (2 rounds, graceful SIGTERM) — PASS

- runs: 5000 started, 5000 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 106/s
- throughput: 288 workflows/s (~2013 tasks/s) over 17s
- latency start→done: p50 1.11s, p95 1.61s, p99 1.68s
- activity steps re-run (attempt > 1): 0 of 15000 attempts
- event history: 60000 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- duplicate runs per workflow ID: **0**
- restarts: 4s graceful stop sutra-1; 12s sutra-1 ready; 16s graceful stop sutra-2; 23s sutra-2 ready; 28s graceful stop sutra-1; 35s sutra-1 ready; 40s graceful stop sutra-2; 47s sutra-2 ready

### L8 Postgres restarts under load (2 restarts) — PASS

- runs: 2500 started, 2500 completed, 0 failed, **0 stuck**, **0 lost**
- start rate: 199/s
- throughput: 138 workflows/s (~969 tasks/s) over 18s
- latency start→done: p50 0.82s, p95 5.08s, p99 5.91s
- activity steps re-run (attempt > 1): 0 of 7500 attempts
- event history: 30014 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- duplicate runs per workflow ID: **0**
- restarts: 6s postgres restarted; 13s postgres restarted

- event history: 12000 events (12.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**
### L10 retry storm (1000 runs retrying forever for 47s) — PASS

- failed attempts handled: 91330 (1956/s), highest attempt 97
- ActivityAttemptFailed events kept: 5000 (cap 5 per step, then every 100th); steps breaking the cap: **0**
- usage: activity_attempts 93330 (want 93330), workflows_started 1000 (want 1000)
- slowest read during the storm: namespace pending list 15ms, run summary 19ms

### L11 signal-with-start storm (500 IDs x 20 concurrent callers) — PASS

- runs: 500 started, 500 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 76 workflows/s over 7s
- latency start→done: p50 6.34s, p95 6.42s, p99 6.47s
- activity steps re-run (attempt > 1): 0 of 0 attempts
- event history: 30598 events (61.2 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- 10000 calls in 6.5s (1536 calls/s), errors 0; runs started 500 (want 500); IDs with more than one run **0**; runs with lost/repeated signals **0**

- event history: 10000 events (2.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**
### L12 5000 runs timing out together (run timeout 8s) — PASS

- started in 1.3s; TIMED_OUT 5000 of 5000
- closed after deadline: p50 0.66s, p99 1.02s, max 1.03s

### L13 backfill of 1000 fire times, 50 at a time — PASS

- finished in 6.3s (159 runs/s); runs 1000, distinct workflow IDs 1000, completed 1000; runs that processed the wrong time **0**; most open at once 50 (limit 50)

### L14a bulk terminate 20000 open runs (rate limit 1000/s, sutra-1 killed at 1/3)

| check | value |
|---|---|
| preview count | 20000 |
| snapshot (create) took | 5.904s after start of seeding |
| operation | COMPLETED, 20000 succeeded / 0 skipped / 0 failed |
| processing time | 21.136s (**946 items/s** across 2 replicas, incl. the restart) |
| runs TERMINATED / still open | 20000 / 0 |
| runs acted on twice (>1 terminate event) | 0 |
| runs missed (0 terminate events) | 0 |
| result | PASS |

### L14b search latency on 200000 runs (HTTP, through nginx, 100 runs/page, 100 calls each)

| search | p50 | p99 | matches |
|---|---|---|---|
| newest 100 | 1.0 ms | 4.1 ms | 100 on page |
| status=FAILED | 1.0 ms | 5.0 ms | 100 on page |
| status=RUNNING,TERMINATED | 0.8 ms | 2.2 ms | 100 on page |
| type=Type9 & status=FAILED | 0.9 ms | 1.8 ms | 100 on page |
| queue=queue-3 oldest first | 0.8 ms | 2.0 ms | 100 on page |
| id_prefix=order-77- | 1.0 ms | 1.7 ms | 100 on page |
| tag org=org7 | 1.4 ms | 2.3 ms | 100 on page |
| closed in one day, closed_desc | 0.9 ms | 1.7 ms | 100 on page |
| status=BLOCKED | 0.3 ms | 0.7 ms | 0 on page |
| type=Type3 + count | 2.5 ms | 8.1 ms | count 10000 |
| page 50 deep (cursor) | 0.9 ms | 2.0 ms | 100 on page |

result: PASS (fails if any p99 is over 1s)

