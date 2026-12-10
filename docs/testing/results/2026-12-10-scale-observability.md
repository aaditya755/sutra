# Scale and observability: test results (2026-12-10)

Branch `feat/scale-and-observability`. Laptop, Docker stack: 2 server replicas + nginx + Postgres 17 + fake GCS. All numbers are from this laptop; real GCS and Cloud SQL were not used.

What was built (details in the linked docs):

| Item | Default | Doc |
|---|---|---|
| Big fan-outs: staged payloads, parallel GCS transfers | on (SDK stages only completions over 4 MiB) | [payloads-and-gcs.md](../../concepts/payloads-and-gcs.md#big-fan-outs), [0008](../../decisions/0008-staged-payloads-for-big-fan-outs.md) |
| Sticky workers | **off** (`SUTRA_STICKY=off`, `StickyCacheSize=0`) | [sticky-workers.md](../../concepts/sticky-workers.md), [0009](../../decisions/0009-sticky-workers.md) |
| Autovacuum settings (migration 0019) | on (migration) | [database.md](../../reference/database.md#autovacuum-migration-0019) |
| OpenTelemetry tracing | **off** (`SUTRA_TRACING=off`) | [tracing.md](../../concepts/tracing.md), [0010](../../decisions/0010-opentelemetry-tracing-off-by-default.md) |
| Replay checker compares inputs | on in the Replayer only (`IgnoreInputs` turns it off); never in live workers | [replay-testing.md](../../guides/replay-testing.md#inputs), [0011](../../decisions/0011-replay-checker-compares-inputs.md) |
| Restore drill | script, run by hand | [restore-runbook.md](../../guides/restore-runbook.md#restore-drill) |

## Test counts

| Suite | Result |
|---|---|
| Root unit + real-Postgres tests, `-race`, packages in parallel, one shared DB, run 1 | 133 PASS, 0 FAIL, 1 SKIP (`TestSearchSpeedOnBigTable`, opt-in) |
| Same, run 2 | 133 PASS, 0 FAIL, 1 SKIP |
| SDK tests, `-race`, run 1 / run 2 | 125 PASS, 0 FAIL, 0 SKIP (both runs) |
| Docker e2e, sticky **on**, tracing **on** (the e2e default now) | **112 PASS, 0 FAIL, 3 SKIP** (before: 102 / 0 / 3) |
| Docker e2e, sticky **off**, tracing **off** (`E2E_STICKY=off E2E_TRACING=off`, the production default) | 108 PASS, 0 FAIL, 7 SKIP (the 3 old skips + SK1–SK3 and TR1, which need the features on) |
| promtool `check rules` / `test rules` (deployment) | 29 rules OK; 9 rule tests pass |

Counts include subtests (`--- PASS` lines in `-v` output).

New tests:

- **SDK:** `TestStickyCachedRunMatchesFullReplay` (60 random histories with parallel branches, selector, cancel, versions, tags, state, child, signals: every cached task's completion must equal a full replay), `TestStickyTakeForRules`, `TestStickyEvictionClosesCoroutines`, staging tests (bounded concurrency, first error changes nothing, small completions untouched, old server fallback), JSON diff and input-check tests, `TestTraceparentHeader`, `BenchmarkTracingOff`.
- **Real Postgres:** `TestStickyRoutingDB` (owner first, others after the timeout, requeue/task error clears it, rerun routed to the new owner), `TestStickyClaimRaceDB` (12 workers, 200 tasks, each claimed exactly once), `TestAutovacuumMigrationDoesNotBlockWritesDB`, `internal/payload` parallel tests and `BenchmarkPutAllLatency`.
- **e2e:** SC1 (2,000 x 20 KB in one task), SC2 (staged-ref edge cases: wrong lease 409, over limit 413, other namespace / old date / not a payload / `..` path / both forms 400, refused completion writes nothing, staging after completion 409), SC3 (staged then crashed: retried once, crashed attempt's objects unreferenced), SK1 (cache used), SK2 (owner killed: fallback after ~2s), SK3 (two workers, cache of 3, continue-as-new, signals, 30 runs), SK4 (worker without cache on a sticky server), TR1 (one connected trace over client, server and worker), RI1 (export with inputs, diff, `-no-inputs`, CLI), PR1 (real point-in-time restore drill).

Mutation checks (each made the named test fail, then was reverted):

| Mutation | Caught by |
|---|---|
| sticky: drop new signals in `applyPartial` | `TestStickyCachedRunMatchesFullReplay` |
| sticky: do not merge new steps into the cached journal | `TestStickyCachedRunMatchesFullReplay` |
| store: sticky task ready at once (no timeout) | `TestStickyRoutingDB` ("another worker took a sticky task before the timeout") |
| store: sticky claim without row locking (`FOR UPDATE SKIP LOCKED` removed) | `TestStickyClaimRaceDB` (211 claims of 200, 106–110 twice) |
| migration 0019 taking `SHARE ROW EXCLUSIVE` | `TestAutovacuumMigrationDoesNotBlockWritesDB` (lock timeout x3) |
| store: `RequeueTask` not clearing sticky columns | not caught: equivalent mutation (claiming already clears them); kept as defence in depth |

## Load tests

### L19 (new): 2,000 activities with 70 KB inputs in one workflow task (about 140 MB)

| Case | Result |
|---|---|
| before: staging off (old SDK behaviour) | the completion is refused as too large; run stuck, 0 steps after 40s |
| staging, 1 upload request at a time | PASS: 2,000 steps, task start → commit 6.19s, run 14.1s |
| staging, 4 at a time (default) | PASS: task start → commit 5.90s, run 14.2s |

e2e SC1: 2,000 x 20 KB scheduled in one task in ~4s, done in 9.4s, 2,000 refs registered in `payload_refs`.

### Parallel GCS uploads (server, `SUTRA_PAYLOAD_CONCURRENCY`)

- **L18 re-run** (5,000 activities, 1.1 KB inputs, every input a GCS ref, lease 60s). Fresh fake GCS each time: concurrency 16 → task start → commit **8.27s** (main before this work: 8.24s); concurrency 1 → 12.82s. Repeated runs on a filling bucket gave 13–16s for both settings: the fake GCS in Docker handles writes one at a time and slows as the bucket grows, so it cannot show the parallel gain.
- **Latency model** (`BenchmarkPutAllLatency`, 500 uploads, 15 ms per upload like real GCS): concurrency 1 = 7.96s, 4 = 1.99s, 16 = **0.51s** (15.5x faster).
- Real GCS was not measured (pending a dev run).

### L20 (new): replay cost, 20 runs x 300 sequential activities (6,020 workflow tasks)

| | wall | worker replay time | per task | task start → commit p50 / p99 |
|---|---|---|---|---|
| sticky off | 12.2s | 2.32s | 0.385 ms | 5.5 / 16.7 ms |
| sticky on | **8.1s** | **0.10s** | **0.017 ms** | 4.5 / 17.0 ms |

With the cache, 6,000 of 6,020 tasks ran from the cache (20 full replays: each run's first task). Replay time per task no longer grows with history length.

### L1 re-runs (3,000 short workflows, 4 workers)

| Setting | throughput | p50 / p99 start → done |
|---|---|---|
| main before this work | 245 wf/s | 5.93 / 7.06s |
| this branch, sticky off, tracing off (3 runs) | 212, 272, 260 wf/s | 7.90 / 8.98, 7.21 / 8.06, 6.90 / 7.97s |
| sticky on vs off, alternating (4 runs) | on 211, 197; off 207, 231 | on 4.95 / 7.00, 5.91 / 8.86; off 8.69 / 9.81, 7.90 / 9.04s |
| sticky on: hits / fallbacks | 9,000 hits, 0 fallbacks, 0 full fetches | |

No measurable throughput change from this work; laptop noise between runs is about ±15%. Short workflows gain little from sticky workers (3 short tasks each).

### L22 (new): tracing overhead (L1, servers restarted between)

| Servers | throughput | p50 / p99 |
|---|---|---|
| `SUTRA_TRACING=off` | 200 wf/s | 6.09 / 10.07s |
| `SUTRA_TRACING=on`, every span sampled, sent to jaeger on the same laptop | 161 wf/s (-20%) | 8.52 / 11.77s |

Off costs nothing measurable (L1 above). The SDK with no tracer provider: ~100 ns and 3 allocations per span (`BenchmarkTracingOff`). With tracing on, sample in production (`OTEL_TRACES_SAMPLER=parentbased_traceidratio`, `OTEL_TRACES_SAMPLER_ARG=0.05`); 100% sampling on a laptop is the worst case.

### L21 (new): autovacuum under churn (5,000 short workflows per phase, 70s after for one autovacuum round)

| Table | defaults: dead peak → after, autovacuum runs | 0019: dead peak → after, autovacuum runs |
|---|---|---|
| tasks | 70,000 → 0, 1 | **46,548** → 0, 2 |
| runs | 7,388 → 7,388, 0 | 8,426 → **0**, 1 |
| steps | 10,122 → 10,122, 0 | 10,627 → 10,627, 0 (below 5% of 312k) |
| namespace_open_runs | 1,718 → 0, 1 | 1,513 → 0, 2 |
| usage_daily | 227 → 147, 1 | 230 → 115, 1 |

The `tasks` table size did not change (28 MB for ~1,800 live rows; plain vacuum does not shrink a file). The tables are small on a laptop, so the effect is modest here; the server-wide `autovacuum_naptime` (60s) limits how often any table is visited. That is a Cloud SQL flag, not changed in this work.

Migration 0019 with 16 writers and a long open writing transaction: applied in **16 ms**, slowest write 56 ms, 3,291 writes during the test.

### L16, L17 re-runs

- L16 (limit check on the start path): sequential p50 1.27 / 1.31 / 1.25 ms (main: 1.22 / 1.29 / 1.21), 64 callers 2,060–2,438 starts/s (main: 2,056–2,784). Same within noise.
- L17 (mixed load with both servers killed): PASS, 0 counter drift, 0 errors.

## Restore drill in Docker (e2e PR1)

Source Postgres with WAL archiving and a base backup. Runs with GCS refs; payload cleanup in `on` mode (grace 40s) before and after the target time T. After T: 20 runs deleted, 10 added, cleanup kept passing. A second Postgres restored from base backup + WAL to T in 0.7s. `scripts/restore-drill.sh`: **30 references, 30 objects, 0 missing**. Control: with a 1s grace, the cleanup deleted the after-T orphans and the same drill exited 1 with exactly the 20 deleted runs' objects missing.

## Review fixes (second commit, same day)

An independent review of the first commit found one high and two medium problems, plus five low ones. All are fixed:

| Finding | Fix | Test (fails before the fix) |
|---|---|---|
| HIGH: in a mixed-version deploy or after a rollback, an old server ignores `input_ref`/`output_ref` on `/complete` and commits empty inputs/results | refs go only to the new `.../complete-staged` route; on 404 the SDK puts payloads back inline and uses `/complete`; `/complete` refuses refs (400); `/complete-staged` refuses unknown fields | `TestCompleteStagedFallsBackOnOldServer` (fake old server decoding only the fields it knows); mutation checks: sending staged completions to `/complete`, and skipping the inline restore, both fail it. `TestStagedRefsOnlyOnStagedRoute`, e2e SC2 |
| MEDIUM: staging unbounded; usage charged at upload | per-lease cap `SUTRA_STAGE_MAX_BYTES` (default 1 GiB, migration 0020, reserved before upload, reset on claim); usage counted in the completion's transaction | `TestReserveStagedBytesDB` (it also caught a bug in the first version of the cap query) |
| MEDIUM: refs up to 48h old vs a grace as low as 24h | cleanup `on` needs grace >= 72h, else `dry-run` | `TestEffectiveModeNeedsGraceForStaging` (old table case "24h grace, no window = on" changed on purpose) |
| LOW: sticky ID unbounded | must be a UUID (poll and completion) | `TestValidStickyID`, e2e SC2 (9,000-byte ID refused) |
| LOW: cache put after `Stop` | cache closed on stop; put releases the run | `TestStickyPutAfterStopReleases` |
| LOW: state event size was the ref length | `max(OutputSize, len(Output))` | covered by code review |
| LOW: full error text on spans | cut to 256 bytes (server and SDK) | `TestSetErrorTruncates` |
| LOW: callers could force 100% sampling | server sampler decides by trace ID with ratio `OTEL_TRACES_SAMPLER_ARG`, ignoring the remote sampled flag | `TestSamplerIgnoresRemoteSampledFlag` |

Counts after the fixes:

| Suite | PASS / FAIL / SKIP |
|---|---|
| Root, `-race`, parallel packages, shared DB, run 1 / run 2 | 139 / 0 / 1 each |
| SDK, `-race`, run 1 / run 2 | 129 / 0 / 0 each |
| e2e, sticky + tracing on | 112 / 0 / 3 |
| e2e, sticky + tracing off | 108 / 0 / 7 |

Load after the fixes (fresh fake GCS, **with an extra override that set `SUTRA_WORKFLOW_TASK_LEASE: 60s`**, not the plain e2e stack; see the next section): L18 1,000 → commit 1.64–3.57s, 5,000 → 9.5–19.7s over three runs (the laptop and the filling fake GCS make this noisy; the L18 path only gained one usage row). L19: staging off still refused (0 steps); staging 1 at a time 5.96s, 4 at a time 8.84s to commit; both runs complete with 2,000 steps.

## Lease renewal during slow fan-out completion

- **What happened.** On the plain e2e stack (lease 5s), the 5,000 fan-out never committed. The server uploads the 5,000 inline inputs over the inline limit (1,024 bytes) to GCS inside the completion request, which took longer than the lease. The SDK stopped renewing the lease *before* sending the completion, so the lease ran out, another worker claimed the task and sent its own completion, and each completion redid every upload. Worker log: "complete workflow task failed … timeout awaiting response headers".
- **Old, not new.** The same run on 11905d7 (before this branch) fails the same way: the 1,000 case passes, the 5,000 case keeps logging "timeout awaiting response headers". The 9.5–19.7s numbers above came from the lease-60s override, which hid it.
- **SDK fix.** The worker renews the lease while it waits for the completion response, within `MaxWorkflowTaskTime`. The server still checks the lease token before it commits.
- **Test.** `sdk/complete_lease_test.go` `TestLeaseRenewedWhileCompleting`: a fake server takes 4x the lease to answer `/complete` and refuses it if the lease lapsed. Fails on the old order (mutation check: restoring `stopHB()` before `completeTask` makes it fail), passes with the fix.
- **Numbers after the fix, plain e2e stack (lease 5s), fresh fake GCS each run:**

| Run | L18 1,000: start → commit | L18 5,000: start → commit | 5,000 run wall |
|---|---|---|---|
| 1 | 8.74s (first run on a cold stack) | 17.84s | 36.0s |
| 2 | 3.05s | 15.32s | 34.0s |
| 3 | 3.07s | 12.99s | 28.0s |

  No "complete workflow task failed" lines in any run. L19 after the fix: staging off still refused (0 steps); staging 1 at a time 10.29s, 4 at a time 7.38s to commit; both complete with 2,000 steps.
- A slow completion holds a worker slot while the uploads run. The worker stops renewing at `MaxWorkflowTaskTime` (1 minute by default), and the HTTP client times out if it waits 90 seconds for response headers. A later attempt can repeat uploads if the first attempt fails to commit. Staging reduces the upload work inside completion for larger payloads.

### Independent rerun

Build and vet passed for both Go modules. With race detection, 139 root tests passed and 1 opt-in test skipped, and all 130 SDK tests passed. The lease regression passed 10 times and failed when run with the old worker code.

Prometheus checked all 29 alert rules and passed the rule tests in `deployment`. The development, UAT, and production configs all have sticky workers, tracing, and payload cleanup turned off.

Each L18 rerun used a fresh Docker stack with the 5s lease. All 5,000 activities completed and all 10,000 input and output references were registered on each run. No worker logged a failed workflow task completion.

| Run | 1,000: start to commit | 5,000: start to commit | 5,000: total run time |
|---|---:|---:|---:|
| 1 | 3.99s | 15.25s | 40.0s |
| 2 | 4.82s | 16.69s | 44.1s |
| 3 | 2.67s | 12.27s | 42.1s |

L19 also passed. Both staging settings completed all 2,000 activities. The task committed in 12.73s with one upload at a time and 8.10s with four. With staging off, the oversized request left zero steps, as expected.

One features-off run reported overlapping schedule runs. The Postgres transaction log confirmed that each previous run closed before the next one started. The assertion had used run timestamps set when transactions began, before they waited for locks. The schedule tests now measure overlap from the recorded workflow start and completion events. The full features-off rerun passed with 108 passes, 0 failures, and 7 skips.

With sticky workers and tracing on, 111 cases passed and 3 skipped before the suite reached Go's 10-minute limit in `TestW3_ScheduleBackfill`, the final case. That case and all five of its subtests passed in a separate run with the same flags. The two runs cover all 112 passes and 3 skips from the earlier full features-on run.

## Known limits

- **Sticky:** when a worker dies, each of its cached runs waits one sticky timeout (default 5s) on its next task. A cached run holds its paused goroutines in the worker's memory (bounded by `StickyCacheSize`).
- **Staging:** the completion carries the size of each staged payload as the worker reports it; usage trusts that number (bounded by `SUTRA_PAYLOAD_MAX` per payload). Staging is not counted against namespace storage limits until committed.
- **Staging:** objects staged by a crashed attempt stay in the bucket until the payload cleanup deletes them (only when cleanup is on).
- **Parallel uploads:** speed-up proven only with a latency model; the fake GCS serializes writes. Measure on real GCS (dev) before relying on numbers.
- **Tracing:** spans are per HTTP request; long polls have no span; there are no spans for background loops (timers, reaper, archiver).
- **Autovacuum:** `autovacuum_naptime` is server-wide; per-table settings cannot make a table be visited more often than that.
- **Restore drill:** proven in Docker only. Dev drill steps are in the runbook; not run on dev.

## How to run

```bash
sutra_e2e_compose() {
  docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.e2e.yml "$@"
}
E2E_STICKY=off E2E_TRACING=off sutra_e2e_compose up -d --build --wait
E2E_STICKY=off E2E_TRACING=off go test -timeout 15m -tags e2e -count=1 -v ./test/e2e/
E2E_STICKY=on E2E_TRACING=on sutra_e2e_compose --profile tracing up -d --wait
E2E_STICKY=on E2E_TRACING=on go test -timeout 15m -tags e2e -count=1 -v ./test/e2e/
go run ./test/load -scenario L18,L19,L20,L21 && go run ./test/load -scenario L22
```
