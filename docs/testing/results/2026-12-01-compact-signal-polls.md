# Compact signal payloads in workflow polls · 2026-12-01

The baseline includes the SDK signal lookup optimization from the [November 30 load test](2026-11-30-workflow-replay-load.md). The change tested here lets an SDK request a compact workflow poll. PostgreSQL returns the complete signal sequence and visibility metadata. When `consumed_seq` is set, the response carries the payload once as the journal step’s `output`. Unconsumed signals still carry their mailbox payload. Polls without the option, diagnostics, and archives retain the full mailbox representation. The existing tables and stored payloads support both formats.

## Docker setup

Both builds used the same Linux ARM64 topology on an Apple M5 with Go 1.27.4, a fresh PostgreSQL 17.12 database, two Sutra replicas behind Nginx, and a separate container for the driver and SDK. PostgreSQL and each Sutra replica had a two-CPU limit. The driver and SDK shared a four-CPU limit. The load workloads used inline payloads. The GCS correctness test used the emulator with a 1 KiB inline limit.

The benchmark uses one signal per task in the deep-run cases, validates payload and sequence in the workflow, and checks exact task and signal totals in PostgreSQL after each run. The 4 KiB case uses eight concurrent runs with 128 signals of prefill and 64 measured wake-ups per run. The queued burst is a control with 16,384 signals prequeued before workers start. Those signals are unconsumed at the time of the first poll. [Reproduction commands](../README.md#workflow-replay-benchmarks)

## Matched load runs

| Workload | Poll body before → after | Commits/s before → after | Signal-to-commit p99 before → after | Driver + SDK CPU per commit before → after |
|---|---:|---:|---:|---:|
| 24 runs, 512–703 prior signals, 128-byte padding | 391,347 → 289,409 B (−26%) | 713.5 → 734.7 | 59.0 → 61.1 ms | 3.30 → 2.93 ms |
| 12 runs, 2,048–2,175 prior signals, 64-byte padding | 1,099,734 → 879,107 B (−20%) | 273.2 → 293.6 | 70.7 → 64.9 ms | 10.31 → 9.63 ms |
| 8 runs, 128–191 prior signals, 4 KiB padding | 1,372,787 → 713,201 B (−48%) | 501.6 → 664.9 | 24.4 → 17.4 ms | 4.40 → 3.06 ms |

Both builds verified **60,972 consumed signals across 76 completed workflows** in the full suite. Poll sizes are decoded HTTP response-body bytes. CPU includes the driver and SDK and excludes the server and database. Go allocations per commit in the 4 KiB workload fell from 5.64 MB to 3.40 MB.

Across 44,664 calls per build, `pg_stat_statements` recorded mean signal-query executor time of **0.7066 ms → 0.6100 ms** (−14%). The measurement covers all four workloads and excludes client-side transfer and decoding.

The focused 4 KiB repeat ran in the opposite build order. It measured 480.9 → 689.3 commits/s, 27.7 → 18.7 ms p99, and 1,372,189 → 712,606 bytes per poll. The signal-query mean was 0.3157 → 0.0704 ms over 1,552 calls per build in this repeat.

The queued-burst control drained in 0.928 → 1.106 s during the full suite and 1.027 → 1.009 s in a focused reverse-order repeat. Timing was mixed. The burst issued one workflow task per run and had zero consumed payloads to omit at dispatch. Compact responses still grow with the journal.

## Correctness and compatibility

The compact-poll test passed with PostgreSQL-inline payloads and with offloaded payloads in the GCS emulator. It checked the legacy and compact response shapes, previously seen but unconsumed signals, JSON `null`, duplicate requests, complete diagnostics payloads, and replay on a replacement worker. PostgreSQL verified the final signal and task counts. The updated worker also passed the ordered-signal test against the older server. The updated stack passed the targeted worker-crash, parallel replay, timer race, cancellation, continue-as-new, and versioning tests.
