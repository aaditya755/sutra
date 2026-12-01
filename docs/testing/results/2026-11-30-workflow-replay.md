# Workflow replay scaling · 2026-11-30

Baseline `26af281` compared with the SDK signal lookup change. The benchmarks ran locally on an Apple M5 with Go 1.27.4. See the [reproduction commands](../README.md#workflow-replay-benchmarks).

## SDK replay and task decode

Each result, timer, or signal became visible on its own workflow task. Each measurement reconstructs the run from its final poll payload. Times below are medians of three benchmark runs with `-cpu=1`. Replay excludes JSON decoding, network, server, and database time. Payloads are small integers and the size column is uncompressed JSON.

| Workload | Wake-ups | Poll JSON | Replay before | Replay after | Decode after |
|---|---:|---:|---:|---:|---:|
| Signals | 32 | 8.5 kB | 0.042 ms | 0.030 ms | 0.030 ms |
| Signals | 256 | 69 kB | 1.06 ms | 0.22 ms | 0.25 ms |
| Signals | 1,024 | 279 kB | 15.06 ms | 0.77 ms | 1.11 ms |
| Signals | 4,096 | 1.14 MB | 265.74 ms | 3.29 ms | 4.09 ms |
| Activity completions | 4,096 | 890 kB | 3.23 ms | 3.25 ms | 3.06 ms |
| Timers | 4,096 | 813 kB | 2.92 ms | 2.95 ms | 2.80 ms |

A separate three-second CPU profile for 4,096 signals measured **250.17 ms → 3.27 ms** elapsed per replay. `SignalChannel.available` accounted for 83% of sampled CPU time before the change. It scanned the signal list on every availability check, including consumed signals and signals from future workflow tasks. Replay now activates signals when they first become visible and selects the oldest visible signal from the channel’s queue. At this size, the replay benchmark allocated roughly 2.91 MB before and 2.95 MB after. These are allocations per task. The worker releases replay state at the end of each task.

## End-to-end signal wake-ups

One local Sutra server, PostgreSQL 15.18, one SDK worker with one workflow slot, and no load balancer. The driver sent one signal and awaited the workflow-task completion response before sending the next. Latency includes signal submission, poll, replay, and the server commit. Each steady p99 uses 100 sequential samples, followed by 10 samples with a new SDK worker before each wake-up. Replacement timings exclude shutdown and process startup, reuse the HTTP client, and do not include lease expiry. Both baseline and updated SDK consumed all 2,158 signals in sequence and completed the workflow.

| Prior signals at start of steady sample | Poll JSON across steady sample | Steady p99 before → after | Replacement p50 before → after | Replacement max before → after |
|---:|---:|---:|---:|---:|
| 32 | 11–45 kB | 2.03 → 1.62 ms | 6.15 → 3.12 ms | 9.17 → 8.12 ms |
| 256 | 88–122 kB | 5.63 → 3.20 ms | 9.58 → 3.74 ms | 12.59 → 9.70 ms |
| 1,024 | 353–388 kB | 29.56 → 6.51 ms | 29.77 → 6.32 ms | 37.98 → 13.59 ms |
| 2,048 | 714–749 kB | 103.64 → 10.30 ms | 98.42 → 16.96 ms | 106.80 → 18.79 ms |

## What to test before adding sticky execution

Full poll responses still grow with the journal. At 4,096 signals, the synthetic poll response reaches 1.14 MB and decoding alone takes about 4 ms. Live measurements here cover one local signal stream. To decide whether worker affinity and incremental delivery are worth adding, measure concurrent runs on the target deployment with representative payloads and worker churn. Track p99 wake-up latency, poll bandwidth, database cost, and how frequently a worker would still have the run cached. This fix addresses the dominant SDK replay cost observed in the baseline without requiring worker affinity or a cross-task cache.
