# Replay checker, namespace limits, restore-safe payload cleanup · 2026-12-08

Branch `feat/reliability-limits` (from `main` 1da29b6). Everything ran on a laptop: Docker stack of 2 Sutra replicas + nginx + Postgres 17 + fake GCS. Docs: [namespace limits](../../concepts/namespace-limits.md), [payload cleanup](../../concepts/payload-cleanup.md), [replay testing](../../guides/replay-testing.md), [restore runbook](../../guides/restore-runbook.md).

## Summary

| Check | Result |
|---|---|
| `go build`, `go vet` (root, sdk, e2e tag) | pass |
| `go test -race ./...` root (real Postgres via `SUTRA_TEST_DB`) | pass (124 tests and subtests, after the review fixes) |
| `go test -race ./...` sdk | pass (52 tests and subtests) |
| Docker e2e `go test -tags e2e ./test/e2e/...` (fresh stack, after the review fixes) | 102 pass, 0 fail, 3 skipped (opt-in load tests and SV10, as before) |
| Console `tsc -b` + `npm test` (Node 22) | pass, 25/25 |
| Alert rules `promtool check rules` | pass, 22 rules |
| Browser check (Settings + Usage, 1440 and 1920, light and dark) | no console errors, no overflow; screenshots in `web/screenshots/namespace-limits/` |

The first full e2e run had one failure: `TestSV1_HealthReportsEveryLoop` lists every background loop by name and did not know the new `payload-gc` loop. The list was updated; the SV suite then passed 9/9 (SV10 skipped as before).

## New tests

**Unit (real Postgres):**
- `internal/store/limits_db_test.go`: open-run counter exact under concurrent start/close/delete, recount, token bucket never grants more than rate × time + burst under concurrency (219 granted, max 221).
- `internal/limits/limits_test.go`: 13 tests with a fake store and clock: caching, batching, single flight (1 bucket call for 200 concurrent starts), refund, open-run and storage caps, bounded state.
- `internal/store/payload_gc_db_test.go`: reference registry for every source column, backfill, the delete fence, and a claim-vs-new-reference race. Mutation check: with the trigger's advisory lock removed, the race test fails.
- `internal/payloadgc/payloadgc_test.go`: dry run, deletes only orphans, reference added before delete, generation changed / object gone, delete failure retried, one leader, slice and resume, name filter, effective mode, soft-delete check.
- `sdk/replayer_test.go`, `sdk/history_test.go`, `sdk/limits_test.go`.

**Docker e2e (new, all pass):**
- `TestRP1`–`RP4` replay: export open/closed/continued/archived runs; same code passes; changed code fails with the step number; `DownloadHistories` + `ReplayHistoryDir`.
- `TestNL1`–`NL8` limits: 429 + `Retry-After` + typed SDK error; exempt starts (child, continue-as-new, schedule) still counted; request-ID retries not refused; signal-with-start limited only when it starts a run; rate across both replicas (69 accepted vs max 72); storage cap; auth (403 for namespace admin and client keys, 400 for bad values); bulk terminate and namespace deletion clean up; no counter drift.
- `TestPG1`–`PG3` payload cleanup: dry-run then on with two replicas (one leader, 2 deleted, every kind of reference kept); the compose `sutra-gc` service in dry-run with metrics; simulated restore (`pg_dump | pg_restore` snapshot, cleanup runs on live, `verify-payloads` on the snapshot finds the 4 missing objects by run, CLI exits 1).

## Load

| Scenario | Result |
|---|---|
| L16 cost of the limit check | sequential start p50 1.2 ms → 1.43 ms with every limit set (p99 2.58 → 6.17 ms; a second no-limit round gave 1.3 / 2.74 ms). With 64 callers p50 ≈ 20 ms either way; 2315 / 2414 / 2910 starts/s. 6 bucket row writes per 5000 starts. |
| L15 noisy neighbour (B 30/s, A floods 300/s) | B quiet: e2e p99 353 ms. A unlimited: B start p99 172 ms, e2e p99 806 ms. A limited to 30/s: B start p99 18 ms, e2e p99 272 ms; A accepted 629 (max 634), refused 5371. |
| L17 no drift, mixed load, both servers `kill -9` | see below |

L17 (first run, 1m52s): short 6191, continue-as-new 2048, parent+child 2093, signal-with-start 5341, long 4211, terminate 2638, bulk 1; 11526 refused by limits; 0 other errors; 0 namespaces with drift; recount changed nothing. PASS.

L17 was then shortened to a fixed 60 s with 48 callers and rerun. Two reruns failed because of **test harness bugs**, not server bugs, and both were fixed in `test/load/limits.go`:
- The cleanup's bulk terminate was refused (409) because a parent started one more child between preview and start. The server was right. The cleanup now previews again and retries.
- One start used the fast client (500 ms retry budget, meant for limit refusals) and hit the moment a server was killed (504 from nginx). Starts now retry other errors with the client that retries through kills, using the same request ID.

Final rerun: short 5977, continue-as-new 2034, parent+child 2082, signal-with-start 5027, long 3993, terminate 2560, bulk 1; 9952 refused by limits; **0 other errors**; sutra-1 killed at 24 s, sutra-2 at 44 s; all runs closed; **0 namespaces with drift**; recount changed nothing. PASS. In none of the four runs did the counter drift.

## Review fixes (same day)

An independent review found four issues. All are fixed, with tests that fail when the fix is removed (mutation-checked).

1. **Object names with non-ASCII namespaces (high).** The trigger, backfill and verify read the object name with `encode(..., 'escape')`, which rewrites bytes ≥ 0x80 and backslashes (`payloads/été/...` became `payloads/\303\251t\303\251/...`). The cleanup would then see the real object as unreferenced and delete live payloads of such namespaces. Namespaces are created on first use and may hold any UTF-8. Now `convert_from(..., 'UTF8')` everywhere. Migration 0016 was edited in place: it is on this uncommitted branch only (not on `main`, not in any commit, not deployed).
   - `TestPayloadRefNonASCIINamesDB` (`été`, `a\b`, emoji, CJK, quotes): trigger, backfill and verify all read the exact Go name. Putting `encode(..., 'escape')` back reproduces the bug and fails the test.
   - e2e `TestPG4_NonASCIINamespaces`: runs and signals with big payloads started through the servers in 4 such namespaces; cleanup in "on" mode deletes only the true orphans; verify finds nothing missing.
2. **Migrations could hold all run writes (medium).** Each transactional migration now runs with `SET LOCAL lock_timeout = 5s` and is retried (20 attempts, backoff 1 s doubling to 30 s, plus jitter) on lock timeout or deadlock. 0015 and 0016 take their locks first, runs first.
   - `TestMigrationLockTimeoutRetriesDB`: a long transaction holds a write lock on a table; a migration needing a conflicting lock queues behind it. **48 writes during the 2 s wait, slowest 203 ms (lock timeout 200 ms)**; the migration retried 5 times and applied once the long transaction ended. Without the lock timeout, the writers blocked until the long transaction ended (the test failed on a 10 s writer timeout).
   - `TestMigrationLockGivesUpAfterAttemptsDB`: after the attempts it fails with `55P03` and leaves nothing behind.
3. **One advisory lock per payload reference (medium).** Confirmed: the lock table is shared by the whole server (`max_locks_per_transaction` × connections). One transaction with 60,000 advisory locks failed with `out of shared memory`. Redesigned without advisory locks (see [payload cleanup](../../concepts/payload-cleanup.md)): the trigger row-locks only an existing orphan row, and the job confirms orphans after a transaction barrier.

   | One transaction inserting N steps rows with GCS references (real trigger) | old design | new design |
   |---|---|---|
   | N = 1,000: advisory locks / all locks held / insert time | 1,000 / 1,032 / 76 ms | **0 / 32 / 37 ms** |
   | N = 5,000 | 5,000 / 5,032 / 320 ms | **0 / 32 / 200 ms** |
   | N = 60,000 | `out of shared memory` (lock table full) | **0 / 32 / 2.1 s** |

   Load test L18 (new), one workflow task scheduling N activities with 1,106-byte inputs (all GCS references), new design: **N = 1,000 PASS** (2,000 references, all registered; task commit 33.9 s while the unit suite ran alongside); **N = 5,000 PASS** (10,000 references, all registered; task commit 45.9 s). Peak advisory locks in the whole cluster during either run: 81 (other activity: leader and workflow-start locks), the same for both sizes.

   Two limits found on the way, both existing behaviour and not changed here:
   - The task completion request is limited to `SUTRA_PAYLOAD_MAX` + 64 KiB (10 MiB by default). With the production inline limit (64 KiB), one workflow task can carry at most about 160 inputs big enough to become GCS references; more gets `413 PAYLOAD_TOO_LARGE`. So "1,000+ activities with inputs over 64 KB in one task" is refused before any lock is taken. L18 uses 1.1 KB inputs on the e2e stack (inline limit 1 KiB) to put 5,000 references in one transaction.
   - The server uploads a task's payloads one after another. 5,000 uploads did not finish inside the e2e stack's 5 s workflow-task lease, so L18 ran with a 60 s lease (production default 30 s). In production the 413 limit above keeps this to about 160 uploads per task.
Also fixed while re-running: `TestNL6` faked an over-limit storage measurement, which the e2e stack's 3 s storage loop could overwrite (a flaky test, not a server bug); it now sets a 1-byte limit and waits for the real measurement (5/5 passes). After all fixes, L17 (drift with both servers killed) passed again: 0 other errors, 0 drift, recount changed nothing.

4. **Smaller items (low).**
   - Default grace is now 9 days (216h), and "on" deletes only if grace ≥ `SUTRA_PITR_WINDOW` + 1 day. `SUTRA_PITR_WINDOW` now means the oldest possible restore point: the larger of the PITR window and the automated backup retention.
   - A claim skips rows fenced by a live delete (`deleting_at IS NULL`, or a fence older than slice + 10 min left by a job that stopped). Tested in `TestPayloadOrphanFenceDB`.
   - `Refund` could add a token that was never taken (for example when only an open-runs limit applied). `CheckStart` now returns a permit; `Refund` gives back only that token, only into the same live batch. `TestRefundNeverAddsUntakenToken` fails with the old `Refund`.

## What Docker cannot show

- Real GCS soft delete and restoring soft-deleted objects (fake GCS has no soft delete; the check's "unreadable" path was tested, the 403 path by simulation).
- IAM permission errors, object versioning and retention policies, real GCS rate limits and latency, real object `Created` times.
- Cloud SQL point-in-time restore (simulated with `pg_dump`/`pg_restore`).
- Load numbers are from one laptop; production latency will differ.
