# Connection pools and task reliability · 2026-12-10

These checks cover the separate namespace-lock pool and the workflow-task lease changes. They ran locally. The Docker load used a separate Compose project with two Sutra replicas, nginx, PostgreSQL 17 and fake GCS. Each replica used a primary pool cap of 40, a 5-second workflow-task lease, and sticky workers and tracing off.

## Summary

| Check | Result |
|---|---|
| `go vet` (root and SDK modules) | pass |
| Full root race suite | 147 pass, 1 opt-in skip (counts include subtests) |
| Full SDK race suite | 136 pass, 0 skips (counts include subtests) |
| Focused SDK lease and cancellation tests with race detection | passed all 3 repetitions |
| Docker E2E, sticky workers and tracing off, full suite plus focused reruns | 111 pass, 7 skips |
| Docker E2E, sticky workers and tracing on, focused suite | 11 pass |

The focused SDK check also confirms the earlier SDK version fails the new slow-staging lease regression, as expected.

The full Docker run passed 108 cases and skipped 7. The dry-run cleanup check timed out before scanning the reused test bucket and passed on a disposable stack with a fresh bucket. A new stale-lease test supplied the wrong workflow input type for its recovery step. The corrected test passed and verified both that the expired request uploaded nothing and that a fresh worker completed all three activities.

The new Docker tests also held the namespace lock open while checking workflow heartbeats and inline activity updates. Those calls succeeded while an activity heartbeat that needed GCS waited for the lock. A separate case delayed staging by 2s and the final save by 7s, longer than the 5s lease. It finished with one staging call and one save in each feature mode.

## Connection-pool load

### L1: mixed namespace-lock pool caps

Each run started 3,000 workflows. The lock-pool cap alternated between 40 and 8: `40, 8, 40, 8`. All 3,000 workflows completed on every run. There were no stuck or lost runs and no activity retries.

| Lock-pool cap | Start rate | End-to-end throughput |
|---:|---:|---:|
| 40 | 545/s | 116 workflows/s |
| 8 | 174/s | 148 workflows/s |
| 40 | 197/s | 63 workflows/s |
| 8 | 174/s | 97 workflows/s |

This is a limited local comparison. Integration tests also ran against a separate stack.

### L18: many payload references

With a namespace-lock cap of 8:

| References | Commit time | Total time | Reference check |
|---:|---:|---:|---|
| 2,000 | 13.44s | 20.3s | 2,000 / 2,000 matched |
| 10,000 | 20.91s | 54.2s | 10,000 / 10,000 matched |

### L19: staged fan-out

On a fresh stack, staging off correctly left zero steps. Both staged runs completed 2,000 activities:

| Upload concurrency | Commit time |
|---:|---:|
| 1 | 15.76s |
| 4 | 10.69s |

## Limits

These numbers describe local Docker runs. Cloud SQL connection capacity, production traffic, and real GCS latency still need verification on dev.
