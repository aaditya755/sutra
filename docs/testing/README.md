# Test plan

Sutra is a reliability engine, so tests are about proving **no run is lost, done twice by mistake, or stuck**, even when things break.

## Release candidate validation

The [Docker verification driver](../../test/replayperf/README.md#release-checks)
compares database settings, tests the previous schema and checks recovery from
a lost worker connection, a replica failure and a database restart. Run it in
addition to the full end-to-end suite before publishing a beta.

## Trace collection during failure tests

The end-to-end target starts the tracing profile before the server replicas. This keeps both exporters connected during the suite. Starting the collector only when the trace assertion runs can lose server spans while an exporter retries earlier batches. The test still requires an unbroken parent chain across the client, server and worker, including workflow-task completion. The test collector retains up to 20,000 traces in memory. The quickstart has no collector.

## Three levels

| Level | Where | Runs with | What it proves |
|---|---|---|---|
| Unit | `*_test.go` next to code | `make test` | Logic is right (retry math, cron parsing, replay matching) |
| End-to-end | `test/e2e/` | `make e2e` | The real server + Postgres + workers in Docker behave right, including when things fail |
| Load | `test/load/` | `make load` | It stays correct and fast under heavy load, and while things fail |

## Access controls across replicas

Use the disposable two-server end-to-end stack. The default tests go through nginx. For a second pass, run the Linux test driver inside the Compose network and set `SUTRA_E2E_DIRECT_ACCESS=1`. This sends the concurrent changes and cache checks to `sutra-1` and `sutra-2` directly. Use only the local test credentials.

For the default project, run this from the repository root after starting the end-to-end stack.

```sh
docker run --rm --network sutra_default -v "$PWD:/src:ro" -w /src \
  -e SUTRA_URL=http://lb:7233 -e SUTRA_E2E_DIRECT_ACCESS=1 \
  -e LEDGER_DB='host=postgres port=5432 user=sutra password=sutra dbname=sutra sslmode=disable' \
  -e GOFLAGS=-buildvcs=false golang:1.26-bookworm \
  go test -race -tags=e2e -count=5 -v ./test/e2e \
  -run '^Test(AccessPolicy.*|ConcurrentKeyRotation|ConcurrentRoleRetirement|ConcurrentDeletionRecovery|Scoped.*|SecurityEventPages)$'
```

Check that rotation issues one replacement, retirement revokes all committed grants, and only one cancellation restores a namespace. Old keys must stay revoked. The monitor must filter before taking the latest 500 runs, and workers sharing an activity queue must also have access to the parent queue.

The optional Chromium test signs in with viewer, custom and admin keys. It checks the count display, refresh after retirement, role creation and the audit panel. Run it on the same disposable stack with the local demo key. The test creates a namespace and leaves audit records in the test database.

```sh
docker build -t sutra:access-console-test test/access
docker run --rm --network sutra_default sutra:access-console-test
```

## End-to-end: the failure cases every feature is checked against

| # | Case | Expected |
|---|---|---|
| F1 | Kill a worker in the middle of an activity | Activity retried on another worker; run completes |
| F2 | Kill a worker in the middle of a workflow task | Task re-delivered after lease; no step repeated wrongly |
| F3 | Pause a worker (zombie), then let it send a late result | Late result rejected; newer result kept |
| F4 | Kill a server replica while workers poll | Workers move to the other replica; nothing lost |
| F5 | Stop all server replicas for 1 minute | Runs resume after; nothing lost |
| F6 | Restart Postgres | Short errors, then everything resumes; nothing lost |
| F7 | Same start / signal / API call sent twice | Only one effect |
| F8 | Activity times out (start-to-close, heartbeat) | Retried per policy; fails cleanly when attempts run out |
| F9 | Non-retryable error | Fails at once, no retries |
| F10 | Timer due while all servers were down | Fires right after they come back |
| F11 | Rolling restart of workers during long activities | Handover in seconds (lease release), not minutes |
| F12 | Code change that breaks replay | Run goes BLOCKED, not FAILED; resumes after fix |

## Load scenarios

| # | Scenario | Pass rule |
|---|---|---|
| L1 | Many short workflows (3 activities each), steady rate | Target throughput reached; p99 task pickup under 1s |
| L2 | 100k+ sleeping runs (timers) waking together | All wake; timer lag under 5s |
| L3 | Long activities with heartbeats at scale | No false lease expiries |
| L4 | L1 while killing workers and a server replica every 30s | 0 lost, 0 stuck, duplicates only where at-least-once allows |
| L5 | Signal storm to the same runs | All signals consumed once, in order |

Every run checks a **ledger**: each workflow writes what it did to a side table. After the test, a checker compares the ledger with what was started. Any lost, stuck or wrongly duplicated run fails the test.

## Workflow replay benchmarks

For the isolated Docker comparison, CPU and allocation profiles, SQL statistics and worker recovery checks, see the [replay performance guide](../../test/replayperf/README.md).

The SDK benchmark measures replay and JSON decoding separately for runs driven by activities, timers, or signals. The opt-in stack tests measure signal-to-commit latency, poll sizes, concurrent throughput, and wake-ups on replacement workers. The concurrent test also drains a prequeued burst across 16 signal channels and checks exact task and signal counts in PostgreSQL.

```sh
(cd sdk && go test -run '^$' -bench '^BenchmarkWorkflowReplay$' -benchmem -benchtime=250ms -count=3 -cpu=1)
docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.e2e.yml up -d --build --wait
SUTRA_REPLAY_LOAD=1 go test -tags e2e -run '^(TestReplay(Wakeup|Concurrent)Load|TestCompactSignalPoll)$' -count=1 -timeout=25m -v ./test/e2e
```


## Phase 2 cases

Phase 2 adds these end-to-end cases. Each one is a test in `test/e2e/phase2_test.go`.

| # | Case | Expected |
|---|---|---|
| P1 | Two parallel branches finish in the opposite order to how they started | Replay follows the first order. No `NonDeterminism`, ever. |
| P2 | Select with a cancel scope (pause and resume) | Pause cancels the running activity. It learns on a heartbeat and stops. Resume starts a new one. |
| P3 | A timer raced against a signal | The signal wins. The timer is canceled. |
| P4 | Child workflows: result, failure, parent-close policies | Each policy does what it says. |
| P5 | Cancel a workflow from outside | Its activity is canceled, it runs cleanup, and it closes `CANCELED`. |
| P6 | Continue-as-new | One workflow ID, many runs. `Get` follows the chain. |
| P7 | `GetVersion` | Old in-flight runs keep the old path. New runs take the new one. |
| P8 | Incompatible code | The run goes BLOCKED, not FAILED. `RetryWorkflowTask` resumes it at once after the fix. |
| P9 | Tags (search) and live state | Search finds the run. State is readable with no worker running. |
| P10 | Concurrency groups | Never more than the limit running. The rest wait as `QUEUED`. |
| P11 | Queue limits | Max running activities, pause and unpause, and max rate are all enforced. |
| P12 | Slow workflow code | Code slower than the task lease keeps its lease through heartbeats. No second worker takes it. |
| P13 | Big payloads | Over the 1 KB inline limit in e2e, they go to GCS and come back intact (input, activity result, signal, workflow result). |

Phase 2 load scenarios:

| # | Scenario | Pass rule |
|---|---|---|
| L3 | 600 long activities (20s each, heartbeat timeout 3s) all at once | No false lease expiries (no retries from a lease that should have held). |
| L6 | 1,500 runs in a concurrency group with a limit of 40 | Never more than 40 `RUNNING` at once. All runs finish. |

## Phase 3 cases

Phase 3 adds these end-to-end cases. Each one is a test in `test/e2e/phase3_test.go`.

| # | Case | Expected |
|---|---|---|
| A1 | Auth and roles | Missing or bad key gets 401. Each role does only its part. A key works only in its namespace. A revoked key stops working. |
| S1 | Schedule with SKIP overlap | An interval schedule never overlaps its runs, and counts the skipped fires. |
| S2 | BUFFER_ONE overlap | The next run starts right after the current one finishes. |
| S3 | Pause, trigger, resume | Pause stops fires. Trigger starts a run now. Resume fires again. |
| S4 | Exactly once per fire, 2 replicas | Every fire starts exactly one run (1 per second, not 2). |
| S5 | Catch-up window after a full outage | Fires missed while every server was down are caught up only inside the window. Older ones are skipped. |
| R1 | Retention archive to GCS | Closed runs past retention are written to GCS, recorded, and deleted from Postgres. |
| M1 | Metrics and console | `/metrics` exports the Sutra metrics. The console is served at `/sutra-con/`. |
| M2 | Console and API under `/sutra-con` | Through nginx with 2 replicas: deep links load, assets come from every replica with long cache, a missing asset gets 404, API auth, write and delete work under the prefix, internal endpoints are not exposed, old `/ui` links redirect, and other methods get 405. |

More load scenarios:

| # | Scenario | Pass rule |
|---|---|---|
| L7 | Rolling deploy under load: each replica gets a graceful SIGTERM (stop signal) one at a time, 2 rounds, while starts continue | No lost, stuck or duplicate runs |
| L8 | Postgres restarts twice under load (like a Cloud SQL failover, a switch to a standby copy) | No lost or stuck runs; no duplicate runs |
| L10 | Retry storm: 1,000 runs retry one failing activity forever | The event cap holds on every step, usage counts match the expected numbers, and reads stay fast during the storm |
| L11 | Signal-with-start storm: 500 workflow IDs, 20 concurrent callers each (10,000 calls) | Exactly one run per ID (500 runs); 0 lost or repeated signals; 0 errors. See [signal-with-start](../concepts/signal-with-start.md). |
| L12 | 5,000 runs time out together (run timeout 8s) | Every run closes as `TIMED_OUT`; closing lag stays small (p99 under 1s after the deadline). See [timeouts](../concepts/timeouts-and-deadlines.md). |
| L13 | Backfill of 1,000 fire times, 50 at a time | Every fire time runs exactly once, each run sees its own fire time, and at most 50 runs are open at once. See [schedules: backfill](../concepts/schedules.md#backfill). |
| L14 | Bulk terminate of 20,000 open runs, one server killed mid-way; then search latency on 200,000 runs | Every run terminated once: 0 acted on twice, 0 missed. Search p99 under 1s (measured under 15 ms). See [search and bulk operations](../concepts/search-and-bulk-operations.md). |

| B1 | Worker crash: 600 leases expire together (all workers killed at once) | 0 lost, 0 stuck; all work back on a worker within a few seconds |
| B2 | Fan-out: 20 runs x 1,000 activities scheduled in one workflow task | 0 lost, 0 stuck; each fan-out task commits quickly |
| B3 | Schedule storm: 300 schedules fire in the same minute | One run per schedule, started close to its fire time |
| B4 | Concurrency release: 3,000 queued runs, limit raised from 0 to 3,000 | 0 lost, 0 stuck; the limit call returns quickly |

B1 to B4 run only when named, for example `-scenario B1,B2,B3,B4`.

Burst end-to-end cases (`test/e2e/bursts_test.go`):

| # | Case | Expected |
|---|---|---|
| BU1 | Fan-out of 300 activities over two queues, plus a timer, in one workflow task | Each activity runs once on its own queue (200 + 100) and returns its own result; the first task has 301 commands |
| BU2 | Fan-out with a duplicate step number in one batch | The batch is rejected as a whole; nothing written |
| BU3 | Three leases of one run expire together (worker killed) | Each activity retried exactly once (attempt 2); 3 ActivityAttemptFailed events; run completes |
| BU4 | Concurrency release with a limit and priorities | Runs start in priority order, within the limit |

Every load scenario also checks each run's event history: 0 runs with wrong start or close events, and 0 activity steps with wrong events.

## Health and supervision cases

These are in `test/e2e/supervision_test.go`. They run against a separate server, `sutra-fault` on port 7239. Start it with `docker compose --profile fault`, with `SUTRA_TEST_FAULTS=on`, so the faults never touch the two replicas the other tests use.

| # | Case | Expected |
|---|---|---|
| SV1 | Health reports every loop | `/healthz` lists every loop, and the `sutra_loop_healthy` gauges are 1. |
| SV2 | A loop panics once | It is restarted after a pause and stays healthy. |
| SV3 | A loop crashes every time | Unhealthy after `SUTRA_LOOP_DOWN_AFTER` (8s in the test), then the process exits after `SUTRA_LOOP_FATAL_AFTER` (8s more) so it is restarted. |
| SV4 | A loop hangs (no heartbeat) | Reported as stuck. With `SUTRA_LOOP_FATAL_EXIT=false` the process keeps running and keeps reporting it. |
| SV5 | A side goroutine panics | Logged and counted in `sutra_panics_total`. The server keeps serving. |
| SV6 | Start while the database is down | Alive (`/healthz` 200 "starting"), not ready (`/readyz` and the API 503), then ready once the database is back. |
| SV7 | SDK worker health endpoint | Healthy while polling. Degraded but still healthy while no Sutra server answers. Recovers after. |
| SV8 | A loop hangs and fatal exit is on | Stuck is reported, then the process still exits. |
| SV9 | SIGTERM while a loop hangs | Shuts down in about 10 seconds, not killed. |
| SV10 | Database frozen with `docker compose pause postgres` for 4 minutes | `/healthz` stays 200 on every server. Needs `SV_LONG=1` (about 6 minutes). |

SV8 and SV9 use the new fault kind `hang` in `SUTRA_TEST_FAULT` (never beats and ignores shutdown).

Unit tests for these edge cases: `TestCrashBurstThenHealthyRunStaysHealthy`, `TestStallsExcusedWhileDependencyDown`, `TestWaitLoopsGivesUpOnAHungLoop`, `TestWatchLoopsExcusesStallsWhileDatabaseDown`, and in the SDK `TestWorkerHealthAfterLongTaskIsNotStuck`, `TestWorkerHealthStallFloor`, `TestWorkerHealthSlotsHeldPastDeadline`.

SDK unit tests are in `sdk/health_test.go`. They cover:

- normal health and the HTTP handler (`TestWorkerHealthNormalAndHandler`)
- server down means Degraded, not unhealthy (`TestWorkerHealthServerDown`)
- a poll loop that panics over and over (`TestWorkerHealthPollPanics`)
- a stuck poll loop versus a busy one (`TestWorkerHealthStuckVersusBusy`)
- a recovered SDK panic is reported (`TestRecoverTaskReportsPanic`)

## Capacity tests

Run with `test/capacity/run.sh dev` or `test/capacity/run.sh prod` (pod values, then e2e, L1 to L8, step load C and L9). Compare setups with `test/capacity/sweep.sh` (a list of `replicas:cpus:mem[:pgcpus]`).

| # | Scenario | Pass rule |
|---|---|---|
| C | Step load: fixed start rate per 30s step, rising until it falls behind twice | Safe = all starts accepted, completions >= 90% of rate, backlog small, p99 < 10s. Afterwards every run must finish with 0 lost, stuck or duplicate runs. |
| L9 | 200,000 sleeping workflows parked, then the same probe | Pass = same latency as without the parked runs |

## Results

Store sanitized local output under `docs/testing/results/`. Exclude raw logs from source distributions.

## Temporal comparison

`make compare-temporal` runs the same workflows on a real Temporal dev server (Docker, port 17233) and on the running Sutra e2e stack, and compares pending activities, event history and action counts. It fails on any difference not in its fixed list of expected differences.
Start the Sutra e2e stack first, and stop Temporal with `make compare-temporal-down`.
