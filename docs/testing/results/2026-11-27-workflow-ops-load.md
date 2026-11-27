
## Load run 2026-11-26 18:37

workers=4 processes, stack: 2 server replicas + nginx + Postgres 17 (Docker on a laptop)

### L11 signal-with-start storm (500 IDs x 20 concurrent callers) — PASS

- runs: 500 started, 500 completed, 0 failed, **0 stuck**, **0 lost**
- throughput: 46 workflows/s over 11s
- latency start→done: p50 9.89s, p95 10.19s, p99 10.30s
- activity steps re-run (attempt > 1): 0 of 0 attempts
- event history: 26968 events (53.9 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**

- 10000 calls in 10.5s (950 calls/s), errors 0; runs started 500 (want 500); IDs with more than one run **0**; runs with lost/repeated signals **0**

- event history: 10000 events (2.0 per run); runs with wrong start events **0**, wrong close events **0**; activity steps with wrong events **0**
### L12 5000 runs timing out together (run timeout 8s) — PASS

- started in 3.7s; TIMED_OUT 5000 of 5000
- closed after deadline: p50 0.13s, p99 0.44s, max 0.48s

### L13 backfill of 1000 fire times, 50 at a time — PASS

- finished in 11.0s (91 runs/s); runs 1000, distinct workflow IDs 1000, completed 1000; runs that processed the wrong time **0**; most open at once 50 (limit 50)

