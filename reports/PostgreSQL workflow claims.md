# What a workflow poll costs in PostgreSQL

21 December 2026

[Issue #10](https://github.com/debrajrout/sutra/issues/10) started with
a [two-server run](Queue%20dispatch%20and%20recovery.md) that spent twice
as much cumulative database time on claims as a single server. Both
configurations leased the same number of tasks. Time summed across
concurrent sessions can exceed elapsed time.

## What changed

The queue indexes were finding the right candidate. PostgreSQL then
looked up that same row through `tasks_pkey` to set its lease. The new
statement uses [the locked row's physical location](https://www.postgresql.org/docs/17/sql-update.html)
until the update finishes. The location never leaves the statement. A
later poll finds the row again, and workers still use a task ID and token.

The query also tells PostgreSQL that at most one candidate can win.
Explicit eligibility checks preserve priority even if the planner visits
the branches in a different order. Workers without a role filter reuse
one SQL string. Scoped workers still apply their filter in every branch.

## Plans and buffer use

On PostgreSQL 17, I ran `ANALYZE tasks` after seeding each queue, then
checked the prepared claim with `EXPLAIN (ANALYZE, BUFFERS)` inside a
transaction that rolled back. Both forced generic and forced custom plans
used a TID scan in place of the second index lookup. The estimated number
of rows to update fell from three to one. Empty polls skipped the update.

| Queue | Shared buffer hits for 100 polls before | After |
|---|---:|---:|
| Empty | 602 | 602 |
| Fresh shared | 2,520 | 2,319 |
| Overdue | 2,174 | 1,974 |
| Cached | 2,297 | 2,100 |
| Overdue and cached | 2,082 | 1,884 |

Each populated group had 5,000 tasks. The mixed queue had both groups.
The checks used the [dispatch load fixture](../internal/store/dispatch_load_test.go)
with 100 sequential polls per queue for the plan samples. The regular
1,000-poll regression also ran three times for each of the five cases.

## Two servers under burst load

Each row used a fresh Docker Compose project with PostgreSQL 17,
synchronous commit, batch notifications, the three-second storage
measurement interval and four worker processes. The baseline server
came from 223c6a8 and the new claim implementation is in de99246. Each workflow needs four workflow leases and three
activity leases. Only the workflow claim statements are included below.

| Build | Runs | Starts/s | Done/s | p95 s | Polls | ms/poll | ms/lease | Buffers/lease | Oldest s |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Before | 2000 | 161 | 115 | 8.78 | 8977 | 0.9566 | 1.0734 | 69.76 | 2.05 |
| After | 2000 | 171 | 121 | 7.82 | 9045 | 0.8829 | 0.9982 | 60.05 | 1.98 |
| Before | 5000 | 172 | 124 | 17.73 | 20598 | 1.1662 | 1.2011 | 132.26 | 2.53 |
| After | 5000 | 170 | 122 | 17.83 | 20300 | 1.1279 | 1.1449 | 127.11 | 3.05 |
| Before | 10000 | 174 | 111 | 42.13 | 40047 | 1.5187 | 1.5205 | 170.51 | 12.05 |
| After, busy host | 10000 | 163 | 82 | 62.78 | 40047 | 1.3959 | 1.3975 | 163.04 | 21.44 |
| After, repeat | 10000 | 182 | 130 | 30.73 | 40141 | 1.3487 | 1.3534 | 200.09 | 6.86 |
| Before, repeat | 10000 | 185 | 129 | 32.95 | 40235 | 1.4191 | 1.4274 | 197.71 | 8.03 |
| After, recovery run | 10000 | 192 | 135 | 30.63 | 40138 | 1.3492 | 1.3539 | 211.78 | 7.34 |

The poll and lease columns divide cumulative PostgreSQL execution time
by statement calls and leased workflow tasks respectively. The latter
includes work spent on empty polls. Buffer accesses count shared hits
and reads. Oldest is the greatest ready workflow task age seen in
periodic samples. A dash means no ready workflow was observed at sample
time. The samples can miss a peak.

The first 10,000-run comparison overlapped other host activity. CPU
reached 100% with a separate compiler workload during the slower run.
The baseline also overlapped local development work. I kept those rows
and repeated both builds in reverse order. The tests share a development
machine, so small timing differences shouldn't drive capacity decisions.

## Controlling arrivals

| Build | Runs | Starts/s | Done/s | p95 s | Polls | ms/poll | ms/lease | Buffers/lease | Oldest s |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| After, one server | 2000 | 131 | 100 | 6.68 | 9172 | 0.3574 | 0.4098 | 58.27 | 1.81 |
| Before, one server | 2000 | 142 | 112 | 7.17 | 8950 | 0.5226 | 0.5846 | 63.67 | 2.0 |
| After, one at 80/s | 2000 | 80 | 80 | 0.17 | 26533 | 0.3068 | 1.0175 | 189.25 | - |
| After, two at 80/s | 2000 | 80 | 80 | 0.22 | 30278 | 0.1906 | 0.7216 | 116.87 | - |

The reverse-order 10,000-workflow pair put claim time per lease at
1.3534 ms with the change and 1.4274 ms before it, about 5% lower.
Throughput was nearly flat at 130 versus 129 completions/s. The repeat
used slightly more buffer accesses per lease overall, even though the
focused plan test saved work on the final lookup. Queue scans, contention
and empty polls vary across bursts.

At 80 starts/s both stacks kept up. The two servers split the 14,000
workflow and activity claims 6,999 to 7,001. With one server, 18,533
workflow polls returned no lease. With two, 22,278 returned no lease.
The latter still spent less database execution time per lease. The
earlier two-server cost increase didn't recur at this controlled rate.
Extra polls alone don't explain that increase.

The next useful measurement is how many workers each notification wakes
for a single available task. Record empty polls, successful claims and
wake-to-claim latency at fixed arrival rates before tuning notifications.
Keep the periodic fallback poll so a missed notification can't stall work.

## Verification and limits

Across 13 bursts and paced runs, all 72,000 workflows completed with
216,000 activity attempts and 864,000 events. None of the loads recorded
a repeated activity, lost run, event mismatch or database deadlock.

The first recovery pass after 10,000 workflows failed one check. The
activity reached its expected schedule-to-close timeout, but no heartbeat
was recorded. The failure occurred during the busy-host run. A fresh
10,000-workflow run passed that check with the same 1.2-second budget
and 800 ms heartbeat timeout. The cause of the missed heartbeat remains
unconfirmed.

The store and engine passed the race detector. The new locking test held
the overdue task open while a second worker claimed both fallback tasks.
After rollback, a non-sticky worker reclaimed the original task ID with
a different token. The test passed five times.

All 24 checks and both mixed replay cases passed on the fresh stack.
Five more isolated heartbeat repeats passed on a separate stack without
changing the deadlines. A database restart, a network interruption and a
server kill each left 20 existing and five fresh workflows with correct
results and histories. Restore verification found 4,786 references to
4,395 objects with no missing objects or errors.

The larger bursts showed [WALWrite waits](https://www.postgresql.org/docs/17/monitoring-stats.html)
in database-wide snapshots. Those snapshots can't tell us which statement
was responsible or how long the waits lasted. The VM's sustained arrival
rate, storage latency and standby promotion still need separate evidence
in [issue #8](https://github.com/debrajrout/sutra/issues/8).

## Reproduce

Use the same checkout of the load driver for both server images. Build
the baseline from 223c6a8 and the new image from this revision. Run one
stack at a time and save the output directory printed by each command.

```sh
docker build -f deploy/docker/Dockerfile -t sutra:dispatch .
python test/replayperf/stack.py --image sutra:dispatch --load-only --batch-notify --workflows 2000 --single
python test/replayperf/stack.py --image sutra:dispatch --load-only --batch-notify --workflows 2000 --start-rate 80 --single
python test/replayperf/stack.py --image sutra:dispatch --load-only --batch-notify --workflows 2000 --start-rate 80
python test/replayperf/stack.py --image sutra:dispatch --load-only --batch-notify --workflows 2000
python test/replayperf/stack.py --image sutra:dispatch --load-only --batch-notify --workflows 5000
python test/replayperf/stack.py --image sutra:dispatch --load-only --batch-notify --workflows 10000 --validate --outages
```
