# Workflow engine performance and recovery tests

## Release checks

Use Linux containers, Python 3.10+ and Compose 2.24.4 or newer. Run these from
the repository root. The driver uses a fresh Compose project per invocation
and never mounts the Docker socket into the test container.

```sh
docker compose --profile demo build
python test/replayperf/stack.py --image sutra:0.1.0-beta.4 --load-only --workflows 2000 --rounds 5 --batch-notify --validate --outages
previous=ghcr.io/debrajrout/sutra@sha256:11b5a8036aebf29101ad3316470d18fe1e397d5ade51aaff083e211b76eb7d02
docker pull "$previous"
python test/replayperf/stack.py --image sutra:0.1.0-beta.4 --load-only --workflows 500 --upgrade-from "$previous" --batch-notify --validate --outages
```

The upgrade check uses the published Linux amd64 beta.2 digest to avoid testing a locally rebuilt tag. It runs the current
load driver against the previous server, fingerprints completed event rows,
replaces both replicas and checks the same rows before starting new work.
This covers a stopped-server upgrade. It does not certify mixed-version
replicas or custom workflow compatibility.

- `--rounds` repeats the short workflow burst on the same servers and database.
  Each round starts new workers. Check per-round SQL, deadlocks, WAL deltas and
  server memory in the printed output directory. WAL statistics update
  asynchronously. The samples cannot exclude slow leaks.
- `--start-rate 80` targets 80 L1 starts per second across the 64 producers.
  Use the same value on both stacks and compare the achieved start rates
  in the logs. Busy clients can miss ticks. Omit this option for a burst.
- `--single` stops the second replica during the load. The load report
  includes the selected replica count. Each round writes per-server HTTP request
  and task claim deltas to `load*.replicas.json`. The three-step workload needs
  at least seven claims per completed workflow. Requests include empty polls.
  Equal request counts can still mean different amounts of work.
- The load samples include ready task counts and age in seconds by kind,
  PostgreSQL waits, CPU, memory and block I/O. A short run can finish between
  samples. In `load*.sql.txt`, the `dispatch_io` row gives workflow claim
  calls, shared buffer hits, reads, dirtied blocks, WAL bytes and temporary
  blocks written, in that order. The `dispatch_cost` row gives poll count,
  rows leased, execution ms per poll, execution ms per lease and shared
  buffer accesses per lease. The last two include work spent on empty polls.
  These are statement totals from PostgreSQL, summed across sessions.
- `--standard-storage` restores the server's hourly measurement interval. By
  default, this E2E stack measures retained storage every three seconds and
  refreshes API keys every second. These accelerated settings increase database
  work as history grows. The hourly mode still measures shortly after startup.
  Compare runs with equal database sizes. The `storage_chunks` SQL summary
  reports statement count and cumulative execution time in milliseconds.
- With two replicas and `--batch-notify`, load checks read each server's
  notification counters before fault injection. An overflow, failed send or
  missing successful notification fails the run. The `key_touches` SQL count
  tracks last-used timestamp updates across both replicas.
- `--wal-compression` enables pglz compression of full-page images only in the
  test database. Synchronous commit stays enabled in both configurations.
- With `--load-only`, `--validate` runs 24 selected checks and a mixed replay
  test with simultaneous cold and sticky workflows. `--outages` starts 20
  workflows for each PostgreSQL restart, worker network disconnect and replica
  kill. After the interruption it submits five more on the same queue and
  checks all 25 results and event histories. The killed replica stays down
  through these checks. Combining both options adds a logical database restore and verification
  of payload references against the original fake bucket. It does not restore
  the bucket or simulate point-in-time recovery.

## Focused regression checks

Use a **disposable PostgreSQL instance** for `SUTRA_TEST_DB`. The store tests
drop and recreate `sutra_test_store`. Run the dispatch test by itself so no
other test borrows a connection during measurement.

```sh
SUTRA_DISPATCH_LOAD=1 go test ./internal/store -run '^TestDispatchLoadDB$' -count=3 -v
SUTRA_WORKER_CHURN=1 go -C sdk test -race -run '^TestStickyWorkerChurn$' -count=1 -v
go -C sdk test -run '^$' -bench 'Benchmark(StickyEviction|WorkflowReplay|FanoutReplay)' -benchmem -cpu 1 -count=3
```

The first test checks which tasks win and counts pool acquisitions over
1,000 polls per queue shape. The second cycles 1,000 workers against a local
HTTP server and checks that eviction and shutdown release paused workflows.
Heap samples include the test process and can vary between runs.

## Interpreting repeated load

Run these commands sequentially on an idle host with the same local server build.
Each starts with a fresh database and issues 2,500 workflows per round.

```sh
python test/replayperf/stack.py --image sutra:0.1.0-beta.4 --load-only --batch-notify --workflows 2500 --rounds 3
python test/replayperf/stack.py --image sutra:0.1.0-beta.4 --load-only --batch-notify --workflows 2500 --rounds 3 --standard-storage
```

At commit `42a011b`, all 12 rounds completed with 30,000 closed workflows and
zero database deadlocks. Rates ranged from 60 to 124 workflows/s with a median
of 83. Individual server memory samples ranged from 31.32 to 44.09 MiB.
The second round had 46 WAL write waiters in one sample and 227 last-used
updates on the shared API key. Storage scans used 29.36 seconds of aggregate
SQL time in round 11 as retained history grew. Sampled waits and aggregate SQL
time cannot apportion wall-clock latency among causes.

After coalescing authentication lookups, the first three rounds recorded 52,
60 and 62 last-used updates respectively across two replicas. All 7,500
workflows completed. No notification batches failed or overflowed during
load. Second-round p99 was still 14.35 seconds. The change reduces duplicate
work without establishing a consistent end-to-end throughput gain.

With the same updated server and the normal hourly storage interval,
the three rounds reached 108, 103 and 112 workflows/s with p99 completion
times of 7.26, 9.03 and 7.53 seconds. Round two had no storage queries,
compared with 87 chunks and 9.04 seconds of aggregate SQL time at the
accelerated interval. Both configurations completed 7,500 workflows without
deadlocks. These are sequential samples on Docker Desktop. Host I/O and
checkpoint timing can also affect throughput. Use the hourly interval to
estimate default behavior and the accelerated interval to stress accounting.

## Beta.2 candidate observations

Five batches of 2,000 L1 workflows on the same database with two servers and
notification batching enabled completed at 121, 81, 95, 120 and 101 workflows/s.
There were no lost or stuck runs, repeated activity attempts, reported history
mismatches or recorded database deadlocks. Eight snapshots showed 31.58 to
43.81 MiB per server and no notification lock waiters. These short runs do
not establish a capacity target or long-term memory stability.

Two 1,000-workflow comparisons used the same SDK and batched notifications
on both sides. The control had the earlier event and lease SQL. The candidate
removed one database round trip per successful activity claim and reduced
aggregate event insert time from 4.13 to 3.29 seconds and from 5.79 to 4.61
seconds. Overall throughput was lower in these pairs, 99 versus 105 and 66
versus 73 workflows/s. The host varied substantially across runs. There is no
demonstrated end-to-end speedup from these two SQL changes.

A single-replica run reached 100 workflows/s. One pglz run reached 69 workflows/s
and showed no WAL volume improvement over the two-replica control. Keep
PostgreSQL durability and compression defaults. Repeat under representative
network latency and storage before tuning.

## Workflow poll decoding experiment

Run from the repository root with Docker in Linux mode and Python 3 on the host.

```sh
docker build -f test/replayperf/Dockerfile -t sutra-replayperf:local .
docker run --rm --cpus=2 --memory=1g --network=none -e GOMAXPROCS=2 sutra-replayperf:local > poll.txt
python test/replayperf/summary.py < poll.txt
```

In PowerShell, use `Get-Content poll.txt | python test/replayperf/summary.py` for the last command.

The image builds the benchmark inside a disposable copy of the SDK. Only the benchmark links Rust. Each case uses the same JSON bytes from the SDK replay fixtures. Before timing, it checks the decoded task and resulting replay commands against the standard decoder.

- Baseline uses Go's encoding/json directly.
- Go uses an experimental step count hint in candidate.go.in. Nested fields may inflate the estimate. Formatting may cause it to miss entries. The decoder still reads every step.
- Rust counts the same compact JSON markers in one native call. Timing includes cgo and Go decoding. This measures the value of offloading the scan alone. The 32-step controls skip the scan in both variants.

The default run collects five 300 ms samples per case in fixed order. Compare median time and Go heap bytes allocated per operation. These exclude HTTP, database work and workflow execution. Allocated bytes do not measure peak resident memory. Repeat on an idle machine before treating small differences as meaningful.

## PostgreSQL and worker measurements

Run from the root with Python 3.10+, Docker Compose 2.24.4+ and Linux containers. Build a local server first. The driver uses the current SDK and a fixed server image. Run one command at a time on an idle host.

```sh
docker build -t sutra:dev -f deploy/docker/Dockerfile .
python test/replayperf/stack.py
python test/replayperf/stack.py --buffers --validate --workflows 1000
python test/replayperf/stack.py --load-only --workflows 5000
```

Each invocation creates a unique Compose project with no published ports, Postgres 17 with pg_stat_statements, fake GCS, two servers and nginx. It removes that project on exit. The Go build and module cache volumes persist. The printed temporary directory contains test binaries, logs, profiles and SQL summaries. Treat profiles as local diagnostics.

The default experiment compares plain io.ReadAll with the count hint using Go overlays. The --buffers experiment compares plain io.ReadAll with the SDK's reusable poll buffers. Both run baseline, candidate, candidate, baseline. Eight independent queues each receive 256 initial signals, 128 timed signals and one recovery signal. Half the workers restart before measurement. A separate profiled run covers setup, measured work and replacement. The default experiment also varies sticky caching, worker count and connection pool size.

Use `go tool pprof -top original cpu` and `go tool pprof -alloc_space -top original mem` from the results directory. Substitute candidate for original with --buffers. Profiles include the driver and workers. SQL rows contain calls, cumulative execution ms, shared blocks read and dirtied, WAL bytes, read ms and a query excerpt. The last row summarizes deadlocks, temporary bytes and database read/write ms. SQL totals include prefill and recovery.

With --buffers --validate the driver also runs 24 recovery checks, followed by L1 with four worker processes. It samples database waits and container memory during load. A short run cannot establish long-term memory stability.

## Poll buffer measurements on 2026-12-13

The current SDK reuses up to eight idle buffers of at most 512 KiB each across workers in a process. This limits idle storage to 4 MiB. In-flight responses can be larger. The decoder still accepts the same JSON. The count hint and Rust scanner remain experiments only.

Linux amd64, Go 1.27.5, Docker Desktop, two sutra:dev replicas (8046b86041dc), PostgreSQL 17 with statement statistics and tracing disabled on Sutra. Each row measures 1,024 commits at depths 256 through 383. The driver and SDK share a process. Excluded a separate run that overlapped another load generator.

| Reader in run order | Commits/s | p99 ms | Allocated bytes/commit | GC cycles | CPU ms/commit |
|---|---:|---:|---:|---:|---:|
| Original | 251.0 | 48.2 | 1,050,824 | 335 | 6.84 |
| Reuse | 259.1 | 41.8 | 669,508 | 188 | 5.81 |
| Reuse | 233.2 | 56.2 | 668,574 | 186 | 6.33 |
| Original | 246.3 | 50.2 | 1,052,998 | 341 | 6.99 |

Across the two pairs, reuse cut allocated bytes by 36% and GC cycles by 45%. The throughput and p99 ranges overlap. Do not assume a speedup or extrapolate to workflow starts per second. The four runs verified 12,352 replay observations with zero failures, including replacement workers.

In a separate comparison using the original reader, eight sticky workers served 3,068 of 3,088 tasks from cache. Average measured poll size fell from about 159 KB to 1.1 KB. Replacement p99 reached 2.045 seconds with a two-second sticky timeout. With 16 non-sticky workers, pools of 40 and 10 connections per replica yielded 216 and 226 commits/s respectively, but p99 rose from 105 to 165 ms with the smaller pool. These single samples do not justify changing defaults.

The highest cumulative SQL time in the first reuse run was the step journal read (3,088 calls, 2.35 seconds total, no shared blocks read from storage). Event insertion and signal reads followed. PostgreSQL reported no deadlocks in this run. Investigate commit waits under bursts before changing notification or durability semantics.

### Burst and recovery checks

With reusable buffers the 16 focused recovery tests passed, including failed workers, stale completions, sticky eviction, timeouts, incompatible replay and retries. A separate L1 burst with four worker processes completed 5,000 workflows in 116 seconds (43 workflows/s). There were no stuck, lost or failed runs, no repeated activities in 15,000 attempts and no history discrepancies in 60,000 events. Start-to-finish p50 was 14.47 seconds and p99 was 41.94 seconds. These are burst completion times, not task pickup latency. The earlier baseline load overlapped other tests, so its throughput is unsuitable for comparison.

During the burst, two manual pg_locks snapshots showed 16 and 27 waiters on the shared database object lock (class 1262, object 0, subobject 0). [PostgreSQL 17 notification code](https://github.com/postgres/postgres/blob/REL_17_STABLE/src/backend/commands/async.c#L867) takes that lock at commit. Samples also showed WAL and transaction waits. These observations identify contention, but do not quantify how much time each source added. Keep transactional wake-ups and synchronous commits until equivalent durability and bounded recovery are demonstrated. Two minutes of load cannot rule out leaks.

## PostgreSQL notification burst on 2026-12-21

Two fresh Docker Desktop stacks ran L1 with 5,000 unpaced starts each,
PostgreSQL 17, two Sutra replicas, sticky routing and four worker processes.
Both used the same local server image (`760f52726b58`) and the c749008 worker.
To repeat the comparison, use the two load commands below with
`--workflows 5000`.

| Delivery | Completed | Time | Completion p99 | Notification SQL calls | Highest sampled waiters | Samples |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Transactional | 5,000 | 111 s | 50.74 s | 35,000 | 29 | 9 |
| Batched | 5,000 | 40 s | 17.73 s | 17,093 | 0 | 3 |

Each run recorded 60,000 events and 15,000 activity attempts with no retries,
history mismatches, deadlocks, failed, lost or stuck workflows. Neither
replica reported dropped hints or failed batches during the batched run.

The monitor samples PostgreSQL locks roughly every ten seconds. The load
summary records the sample count and highest observed waiter count in
`load.sql.txt`. A short run with no samples reports `n/a`. Three clear
samples can miss brief waits. This was one pair of bursts, with transactional
delivery first. Compare both modes at your normal arrival rate before
enabling `SUTRA_BATCH_NOTIFY=on`. Transactional delivery remains the default.

## PostgreSQL notification comparison on 2026-12-13

Build the current server once. Run the two commands in order, then reverse
their order for the second pair. Each creates a fresh isolated Compose stack.
Add `--validate` to the batched command for recovery tests after the load.

```sh
docker build -f deploy/docker/Dockerfile -t sutra-notify:local .
python test/replayperf/stack.py --image sutra-notify:local --load-only --workflows 1000
python test/replayperf/stack.py --image sutra-notify:local --load-only --workflows 1000 --batch-notify
```

Docker Desktop, PostgreSQL 17, two replicas with 40 primary connections each,
four worker processes, sticky routing enabled, tracing disabled, L1 short
workflows. The only server setting changed was `SUTRA_BATCH_NOTIFY`.
The script prints a temporary directory containing `load.log`, query totals
in `load.sql.txt` and periodic samples in `load-stats.txt`.

| Batch | Workflows/s | Completion p50 | Completion p99 | Notification SQL calls |
| --- | ---: | ---: | ---: | ---: |
| off | 57 | 5.10 s | 6.12 s | 7,000 |
| on | 117 | 2.67 s | 3.94 s | 3,541 |
| on | 121 | 2.43 s | 3.43 s | 3,547 |
| off | 58 | 5.31 s | 6.48 s | 7,000 |

All 4,000 workflows completed with 48,000 events, no reported history mismatches,
no activity re-runs and zero recorded database deadlocks. A statement can carry
several hints. The short runs captured only one lock sample each, sometimes
after the burst. Use longer tests to evaluate lock waits. All 16 selected
recovery checks passed with batching on, including sticky owner replacement
2.278 seconds after the signal.

A further 5,000-workflow burst with batching enabled completed in 48 seconds
at 104 workflows/s. Completion p50 was 9.89 s and p99 was 13.41 s. The driver
checked 60,000 events and 15,000 activity attempts with no reported errors or
re-runs. PostgreSQL recorded 17,251 notification statements and zero deadlocks.
All four samples showed zero notification lock waiters and 3?9 WAL write
waiters. Event inserts led the SQL profile with 40,000 calls and 18.83 seconds
of aggregate execution time across concurrent sessions. This does not
establish how much wall time a faster insert would save.

These local burst results do not predict isolated task latency or sustained
capacity. Keep the setting off unless local measurements justify the extra
delay and best-effort wakeups. See [operational trade-offs](../../docs/reference/settings.md#notification-batching).

## Earlier journal capacity hint comparison on 2026-12-13

Hold the SDK optimization for further measurement. One sequential pair on Docker Desktop used Go 1.27.5 Linux amd64, CGO disabled, two local sutra:dev replicas (image 8046b86041dc), nginx, PostgreSQL 17 and fake GCS. Tracing was off. The same isolated stack served both runs. The first used sdk/transport.go from 2da6b92 and the second used the bounded capacity hint.

| Workload and SDK | Commits/s | Signal-to-commit p99 | Driver + SDK bytes allocated/commit | Replacement p99 |
|---|---:|---:|---:|---:|
| Deep baseline | 226.3 | 184 ms | 1,880,067 | 100 ms |
| Deep candidate | 202.4 | 243 ms | 1,581,664 | 97 ms |
| Heavy payload baseline | 26.9 | 353 ms | 3,445,390 | 309 ms |
| Heavy payload candidate | 26.6 | 390 ms | 3,373,715 | 320 ms |

TestReplayConcurrentLoad measured 4,608 deep commits and 512 heavy payload commits per variant. Each variant observed 18,496 replays with no failures. Replacement samples were limited to 24 and 8 respectively. Repeat in alternating order on an idle machine before attributing latency differences to the change.

The candidate passed TestCompactSignalPoll and SK1 through SK4. Sticky owner crash recovery completed in 2.274 seconds. Set SUTRA_E2E_DIRECT_METRICS=1 only when the test driver runs on the Compose network and can resolve sutra-1 and sutra-2.

## Rollout plan

1. Compare large journals and short controls and run SDK tests with cgo disabled.
2. Before release, measure mixed workloads including large nested user payloads, sticky hits, eviction and replacement workers against PostgreSQL. Compare signal-to-commit p99, worker memory and replay mismatches with the previous SDK.
3. Keep Rust experimental unless a broader prototype beats optimized Go on representative end-to-end workloads and passes the same recovery and compatibility checks.


## Worker shutdown check

From the repository root, run

```sh
go -C sdk test -race -tags=soak -run '^TestWorkerLifecycleSoak$' -count=3 -timeout=2m -v
```

Each run starts and stops 5,000 workers against a local HTTP test server.
Each worker must start two activity polls, cancel both and stop within the
test deadlines. Every 500 cycles the test logs the number of goroutines and
the allocated heap after garbage collection. These process-wide samples help
spot trends. They do not measure the memory of a running Sutra server.
