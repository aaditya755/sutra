# Queue dispatch and recovery in Docker

21 December 2026

The queue change fixes a reproducible case where a busy sticky worker kept
passing over older tasks. It also cuts a cache miss from two database calls
to one. The [previous VM run](Sutra%20VM%20endurance%20investigation.md)
didn't capture statement timings when the backlog began. We still don't know
whether this was a cause of that incident.

## Which tasks got a turn?

I compared f4a0960 with the claim query in 7e56fcc using PostgreSQL 17.
The mixed queue held 5,000 shared tasks ready for two minutes and 5,000
tasks reserved for the polling worker. With a one-minute sticky timeout,
the old worker took 1,000 of its own tasks first every time. The new worker
took 1,000 overdue tasks first every time.

| Queue | Pool acquisitions before / after | Median ms before / after |
|---|---:|---:|
| Empty | 2,000 / 1,000 | 527 / 397 |
| Fresh shared | 2,000 / 1,000 | 1,931 / 1,860 |
| Overdue shared | 2,000 / 1,000 | 2,144 / 1,838 |
| Cached only | 1,000 / 1,000 | 1,776 / 1,837 |
| Mixed | 1,000 / 1,000 | 1,673 / 1,993 |

Each sample covers 1,000 sequential polls. Times are medians of three
samples per queue on a shared development host. The mixed samples claimed
different work. The cache-only case shows the extra cost of looking for
overdue work. The acquisition counts were stable across repetitions.

PostgreSQL's [SKIP LOCKED behavior](https://www.postgresql.org/docs/17/sql-select.html#SQL-FOR-UPDATE-SHARE)
lets workers pass over rows another transaction holds. Priority applies to
eligible, unlocked tasks. A separate test put 12 pollers on 200 tasks and
checked for missing and duplicate claims.

## One server and two servers

I ran the same four worker processes and 2,000 three-step workflows on
fresh Compose stacks, one after the other. Both used the queue change and
the SDK cache change in 3b06e40. Batch notifications were on, storage
measurements ran every three seconds and synchronous commit stayed on.

| Measure | One server | Two servers |
|---|---:|---:|
| Starts/s | 158 | 184 |
| Completions/s | 119 | 124 |
| End-to-end p50 / p95 / p99, seconds | 3.78 / 6.07 / 6.20 | 5.65 / 7.87 / 8.33 |
| HTTP requests by server | 30,016 | 15,008 / 15,008 |
| Task claims by server | 14,000 | 7,880 / 6,120 |
| Workflow claim statements | 9,040 | 8,891 |
| Total workflow claim execution time, seconds | 4.39 | 9.03 |
| Workflow claim shared buffer hits / reads | 522,453 / 0 | 543,565 / 0 |

Each run completed all 2,000 workflows with 6,000 activity attempts and
24,000 events. Neither run had a repeated activity, lost run, stuck run,
event mismatch or database deadlock. The workflow claim statements include
empty polls and exclude activity claims. The [pg_stat_statements](https://www.postgresql.org/docs/17/pgstatstatements.html)
execution times are summed across concurrent sessions.

The faster start burst on two servers coincided with longer waits. At the
ten-second sample the shared queue had 394 ready workflow tasks against
275 with one server. One burst per configuration can't establish scaling.
Repeat with a fixed arrival rate and the VM's CPU and storage constraints
before changing replica counts. Zero shared reads for the claim statements
in this short test tells us little about a database that has grown for hours.

## Worker memory

The SDK race run started and stopped 1,000 workers against a local HTTP
server. Each worker cycled 12 paused workflows through four cache slots.
All 12,000 runs released their replay state. Ten post-GC samples ranged
from 543 to 640 kB of live heap and three to nine goroutines. Reusing an
entry reduced the isolated eviction benchmark from 56 bytes and one
allocation per operation to zero for both.

| Activity history | Median full replay | Bytes allocated per replay |
|---:|---:|---:|
| 32 | 83 us | 31,315 |
| 256 | 644 us | 237,492 |
| 1,024 | 2.02 ms | 948,052 |
| 4,096 | 8.56 ms | 3,794,258 |

The replay benchmark used one CPU and three 300 ms samples per size.
Allocations during replay are different from memory still in use after GC.

## Recovery

All 24 selected checks passed, including scoped roles and activity queues.
Both mixed replay workloads passed. The three fault tests verified all 60
existing workflows and 15 fresh starts. After restore, the verifier checked
4,786 references to 4,395 objects with no missing objects or errors.

The driver restarts PostgreSQL, disconnects the worker and client from the
network, and kills one server in separate tests. Each starts 20 workflows
before the fault and five on the same queue afterward. It checks each
result, event sequence, workflow close and all three activity completions.
The surviving server handles the entire replica-loss check on its own.
The logical database restore checks references against the original test
bucket. The VM still needs to demonstrate fresh completions after standby
promotion and reconcile client receipts with stored activity attempts.

## Reproduce

Build the local image, then run the two commands separately from the root.
See the [test guide](../test/replayperf/README.md#focused-regression-checks)
for the queue and SDK checks. For the replay timings above add
`-benchtime=300ms`.

```sh
docker build -f deploy/docker/Dockerfile -t sutra:local .
python test/replayperf/stack.py --image sutra:local --load-only --workflows 2000 --batch-notify --single
python test/replayperf/stack.py --image sutra:local --load-only --workflows 2000 --batch-notify --validate --outages
```
