# Workflow evolution test results

## December 12, 2026

- **Docker end-to-end.** All 29 selected Go tests passed with `-race` in 92.6 seconds against two server replicas and Postgres 17. The tests covered mixed workers, build queues, retry metadata, missing-step recovery, child cancellation, history export and replay, worker loss, expired leases, and sticky cache fallback.
- **Go tests.** The SDK suite passed with `go test -race -count=3 ./...` from `sdk/`. In a root test run during the build, the existing migration 0019 timing test failed when a writer waited 411 ms against a 300 ms limit. The root suite passed on rerun with the same limits.
- **Upgrade.** The server at `780c87e` saved four runs in an isolated database. After the old workers exited and the old server was killed, the new server applied migration 0021 to that database. New workers with the cache disabled resumed all four runs, and all completed without blocking. The version choice was `-1` when replaying code before a wait and `2` for a call first reached after the wait. A saved choice of `1` stayed in use, and the journaled activity result was preserved.
- **Load.** Four worker processes ran L1 against the two-replica Docker stack. All 1,000 workflows completed at 82 workflows/s, with p95 end-to-end latency of 4.16 s. The run recorded zero failures, stuck or lost runs, activity retries, or event count errors.
- **Replay benchmark.** With 4,096 steps, full replay took 10.53 ms for activities, 8.33 ms for timers, and 7.69 ms for signals on the local machine.

## Follow-up audit on December 12

- Both Go modules passed vet and race testing. The SDK ran three times. The server suite used isolated PostgreSQL. The four-run upgrade drill passed again with both 0021 and 0022. The wake-up test delivered 2,158 signals with worker replacements through depth 2,048.
- Docker stopped during the broader regression run. After restarting Docker, all 11 tests selected by `^Test(SK[1234]_|RI1_|P10_|Evolution)` passed under the race detector in 27.3 seconds. They covered sticky owner loss, eviction, export, cancellation, retry and mixed workers. Of 30 interrupted V1 runs, V1 finished 13 and V2 finished 17. All retained the old branch. A fresh V2 run chose version 1.
- The concurrency test now checks priority using WorkflowDequeued event IDs. Two admitted workers can schedule their activities in reverse order.
- The final L1 run completed 1,000 of 1,000 runs with four workers and two replicas. It recorded 293 workflows/s, p95 latency of 1.19 seconds, no lost, stuck or failed workflows, no repeated activities and no event count errors. Local load results vary between runs.
- In BenchmarkFanoutReplay with 4,096 activities and one completion per task, median replay fell from 578.35 ms to 11.57 ms over three samples of five iterations. Allocation increased from about 3.59 MB to 4.01 MB per replay. This is a wide parallel workload, separate from the sequential measurements above.
