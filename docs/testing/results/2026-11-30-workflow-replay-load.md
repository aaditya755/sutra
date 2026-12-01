# Concurrent workflow replay load · 2026-11-30

Compared the SDK at `26af281` with the replay signal lookup change. Each before-and-after comparison used the same benchmark code, server binary, and PostgreSQL configuration. Each invocation started with a fresh database. To rebuild the baseline, copy `replay_concurrent_test.go`, `replay_load_test.go`, and `harness_test.go` to the baseline checkout before compiling the end-to-end tests. [Reproduction commands](../README.md#workflow-replay-benchmarks)

## Workloads

- **Deep runs.** 24 concurrent runs, 512 signals of prefill and 192 measured wake-ups per run. Each signal included 128 bytes of padding. Each driver waited for the previous task to commit before sending the next signal to that run. The 4,608 measured commits exclude prefill and replacement samples.
- **Very deep runs.** 12 concurrent runs, 2,048 signals of prefill and 128 measured wake-ups per run. Signal padding was 64 bytes. The 1,536 measured commits use the same protocol as the deep runs.
- **Queued burst.** 32 runs shared a queue. Each run received 512 signals with 1 KiB of padding, grouped by signal name before the workers started. Four workers drained the queue. Each workflow consumed the 16 channels in rotation, verifying FIFO within a channel, and left an extra unhandled signal untouched. Drain time starts when workers start and ends on the last successful workflow-task completion response. It excludes enqueuing and result retrieval.

The deep workloads also submitted a final signal with the original workers stopped and measured the time from starting a replacement to committing the final workflow task. The SDK workers ran in the same benchmark process and reused HTTP transport. SQL checks validated the exact received and consumed signal counts and successful task counts for each run.

Throughput is completed workflow tasks per second for deep runs and consumed signals per second for the queued burst. Wake-up latency runs from signal submission through the worker receiving the commit response. CPU is user plus system CPU of the driver and SDK process. Allocations are cumulative Go heap allocations in that process divided by completed tasks. Poll size is uncompressed workflow-task response body bytes.

## Docker results

Linux ARM64 containers on the Apple M5. PostgreSQL 17.12, two identical Sutra server replicas behind the repository’s Nginx configuration, and the test driver and SDK workers in a separate Alpine 3.22 container. Each replica had a 2-CPU, 1 GiB limit. The database had a 2-CPU, 2 GiB limit with `synchronous_commit=on`. The driver and SDK container had a 4-CPU, 3 GiB limit, and Nginx had a 1-CPU, 128 MiB limit. Both runs used Go 1.27.4 and inline payloads. The Docker VM shared ten CPUs among the containers. Each workload ran once per SDK variant.

| Metric | Baseline | Updated |
|---|---:|---:|
| 24 runs, 512–703 prior signals · commits/s | 560.7 | 690.5 |
| 24 runs · p95 wake-up | 63.6 ms | 51.5 ms |
| 24 runs · p99 wake-up | 80.5 ms | 61.9 ms |
| 24 runs · driver + SDK CPU per commit | 6.08 ms | 3.33 ms |
| 24 runs · replacement wake-up median | 43.6 ms | 30.4 ms |
| 12 runs, 2,048–2,175 prior signals · commits/s | 91.5 | 218.0 |
| 12 runs · p95 wake-up | 183.9 ms | 83.5 ms |
| 12 runs · p99 wake-up | 223.7 ms | 100.9 ms |
| 12 runs · driver + SDK CPU per commit | 42.60 ms | 12.05 ms |
| 12 runs · replacement wake-up median | 130.5 ms | 50.8 ms |
| 32-run queued burst · drain time | 1.083 s | 1.028 s |
| 32-run queued burst · consumed signals/s | 15,135 | 15,939 |

The two full Docker runs each verified 59,428 consumed signals across 68 completed workflows. The 32 unhandled signals stayed unconsumed. Deep-run poll payloads stayed about 391 kB and 1.10 MB per task, respectively. The driver and SDK allocated about 0.4–0.5% more per task in each deep workload. These allocation figures count cumulative allocations and do not measure peak memory.

The largest improvement came from frequently waking workflows with long histories. The prequeued burst showed a small improvement in Docker and took longer in the native runs, which gives mixed evidence for burst throughput. A prequeued burst completes each workflow in one task. The measured throughput and latency apply to this local topology and workload mix.

The updated SDK also passed 13 targeted end-to-end tests in Docker. They covered a worker killed during a leased workflow task, an activity worker killed after heartbeating, a stale worker attempting to report a late result, lease expiry before reaping, duplicate signal requests, a 50-caller signal-with-start race, signal order, parallel replay, timer and signal races, cancellation, continue-as-new, and workflow version changes. The unit suite passed with Go’s race detector.

## Native macOS results

Apple M5, Go 1.27.4, PostgreSQL 15.18, one Sutra replica, local HTTP, and inline payloads. The server and worker process each used `GOMAXPROCS=4`. The deep and burst cases ran twice per variant in baseline–updated–updated–baseline order. The very deep case ran once per variant. Every full invocation verified 59,428 consumed signals across 68 workflows.

| Metric | Baseline | Updated |
|---|---:|---:|
| 24 runs, 512–703 prior signals · commits/s | 634–662 | 882–983 |
| 24 runs · p95 wake-up | 57.6–60.7 ms | 34.2–39.0 ms |
| 24 runs · p99 wake-up | 73.6–77.3 ms | 41.0–54.3 ms |
| 24 runs · driver + SDK CPU per commit | 5.39–5.76 ms | 3.14–3.15 ms |
| 24 runs · replacement wake-up median | 35.8–36.8 ms | 25.7–28.8 ms |
| 12 runs, 2,048–2,175 prior signals · commits/s | 95.3 | 304.4 |
| 12 runs · p95 wake-up | 183.5 ms | 63.1 ms |
| 12 runs · p99 wake-up | 215.2 ms | 117.4 ms |
| 12 runs · driver + SDK CPU per commit | 41.33 ms | 9.05 ms |
| 12 runs · replacement wake-up median | 130.0 ms | 74.0 ms |
| 32-run queued burst · drain time | 525–538 ms | 588–593 ms |

Poll bodies averaged about 400 kB for the 24-run case and 1.13 MB for the 12-run case on both SDKs. Driver and SDK allocations per commit rose from about 2.166 MB to 2.176 MB for the 24-run case and from 6.792 MB to 6.818 MB for the 12-run case.
