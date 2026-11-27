# Dev GKE load and chaos tests, 2026-11-27

Stack: Sutra 95baa45 on dev GKE. 2 pods, each limited to 0.5 CPU (autoscaler can go up to 3). Istio sidecar on each pod. Cloud SQL PG18 (db-perf-optimized-N-8, regional HA). The load tool and 4 test workers ran in one pod in namespace `test`.

These numbers are for this small size (2 pods). They are not the maximum the system can handle.

Raw run logs: `2026-11-27-dev-gke-load-raw.md` (same folder).

## Phase A: load runs

| Scenario | What it tests | Result | Key numbers |
|---|---|---|---|
| L1 warm-up | Small first run, to check the setup | PASS | 500 started, 500 completed, 0 lost, 0 stuck |
| L1 | 5,000 short workflows, 3 steps each | PASS | 84 workflows/s. p99 start to done 49.7s. 0 lost, 0 stuck, 0 steps re-run |
| L2 timers | 20,000 sleeping workflows wake at the same time | FAIL | p99 timer lag 36.4s (limit 30s). p50 4.9s |
| L2 then one activity | Same 20,000 runs, then one activity each | PASS | 20,000 completed, 0 lost, 0 stuck. 130 workflows/s |
| L3 | 600 long activities (20s each, heartbeat timeout 3s), all at once | PASS | 0 false lease expiries. p99 20.9s |
| L5 | Signal storm: 200 workflows x 25 signals | PASS | 5,000 signals, 451 signals/s. 0 lost, repeated or out of order |
| L6 | 1,500 runs in a group with limit 40 | PASS | Never more than 40 running at once. 0 lost, 0 stuck |
| L10 | Retry storm: 1,000 runs retry one failing step for 48s | PASS | 26,951 failed tries (567/s), highest try 33. Event cap held on every step. Slowest read 89ms |
| L11 | Signal-with-start: 500 IDs, 20 callers each | PASS | 500 runs, 0 lost, 0 stuck. 10,000 calls, 0 errors, 0 IDs with two runs |
| L12 | 5,000 runs time out together (8s timeout) | FAIL | Closed late: p99 12.3s (limit 1s). Start was fine (4.8s) |
| L13 | Backfill of 1,000 fire times, 50 at a time | PASS | 68 runs/s. 1,000 done, 0 wrong times, max 50 open at once |
| L14a | Bulk stop of 20,000 open runs, one server killed in the middle | PASS | 20,000 stopped, 0 done twice, 0 missed. 952 items/s |
| L14b | Search on 200,000 runs (through nginx) | PASS | p99 under 36ms on every search (limit 1s) |

### L12 rerun

L12 failed in phase A (p99 12.3s) while it overlapped the previous scenario's load. Run again on dev GKE on its own, it passed: 5,000 of 5,000 timed out, p99 close time 3.3s after the deadline.

### L2 rerun

L2 was run again on dev GKE on its own and failed the same way: p99 timer lag 33.6s. During the burst each Sutra container was at its 0.5 CPU limit and the Istio sidecar used about as much again. This led to the batching fix below.

## Phase B: chaos

| Scenario | What it tests | Result | Key numbers |
|---|---|---|---|
| L4 | 20,000 short workflows while things break | PASS | 20,000 completed, 0 failed, 0 stuck, 0 lost. 268 steps re-run (expected after kills). History matches on every run. p99 199s |

Chaos steps during the run:

| Time (UTC) | Step | What happened |
|---|---|---|
| 10:35 | Worker killed with `kill -9` (12 times in total) | Load continued |
| 10:35 | Sutra pod force-killed | Pod removed with no grace period |
| 10:36 | `kubectl rollout restart deploy/sutra` | Sutra restarted. Load continued |
| 10:37:17 to 10:37:41 | Cloud SQL failover | Took 24s. One new pod started during the failover exited at start, because the database was not accepting connections yet. Kubernetes restarted it |

Result of the chaos run: 20,000 completed, 0 lost, 0 stuck, 0 failed. 268 steps were run again, which is expected after kills. The history was consistent.

## Fixes made from these results

**(a) Timer wake-ups are batched.** When many timers are due at once, the server now writes them in one INSERT and sends one NOTIFY per queue for the whole batch. Before, it used two statements for each run.

- Local laptop L2 timer lag p99: 8.18s before, 2.56s after.

**(b) Startup database retry.** If the database is not ready when the server starts, it now keeps retrying. The setting is `SUTRA_STARTUP_DB_WAIT`, default `2m`. Without this, the pod started during the failover exited at once.

## Re-checked after the deploy (see the end of this page)

- L2 timers on dev GKE, with the same 2 pods of 0.5 CPU. The laptop numbers are better, but the dev numbers have not been measured since the batching fix.

## Re-check after deploying 304167c (same day)

| Check | Before the fix | After the fix (dev GKE, same 0.5 CPU pods) |
|---|---|---|
| L2: 20,000 timers due in the same second, lag p50 | 4.86s | **0.54s** |
| L2: lag p99 | 36.41s | **2.42s** |
| L2: runs | 20,000 completed | 20,000 completed, 0 lost, 0 stuck |
| Pod starting during a Cloud SQL failover (rolling restart + failover started together) | exited once, restarted by Kubernetes | 0 restarts on every pod |
