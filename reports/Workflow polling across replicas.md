# Empty workflow polls with one and two servers

[Issue #12](https://github.com/debrajrout/sutra/issues/12) followed the
[workflow claim measurements](PostgreSQL%20workflow%20claims.md). On 21
December 2026 we repeated the same paced load on both builds. Empty
workflow polls fell 13.0% with one server and 13.4% with two.

## What woke the extra pollers?

A waiter registers before trying to claim a task. If a notification
arrives during that claim, the waiter has a signal to pass on when it
leaves. A successful claim also wakes the next poller in case there is a
burst. When both referred to the same queue, two workers could end up
looking for the next task. The matcher now wakes one successor and
preserves a separate signal for a particular cache owner.

There was also a cost after a cached task completed. Every replica still
had a timer for the end of its reservation. Each timer could trigger an
empty claim. We now group nearby expiration times for the same queue.
The owner's notification is immediate and the database eligibility time
stays the same. Rounding the fallback signal up adds at most 24 ms,
capped at 5% of the sticky timeout. This is separate from the existing
10 ms clock margin. Retry deadlines and the one-second safety check
are unchanged.

## Paced comparison

Each configuration used four workers and two rounds of 2,000 three-step
workflows. The client achieved 80 starts/s in every round. We used
PostgreSQL 17 with synchronous commit, a two-second reservation and
batched notifications. Each configuration started with a fresh database.
The second round reused that database. The original image was built
from 36f158a.

| Servers | Build | Round | Empty workflow polls | DB ms/lease | End-to-end p95 |
|---:|---|---:|---:|---:|---:|
| 1 | Before | 1 | 16,911 | 0.9081 | 0.61 s |
| 1 | Before | 2 | 17,712 | 0.9779 | 0.35 s |
| 1 | After | 1 | 15,026 | 0.7445 | 0.34 s |
| 1 | After | 2 | 15,092 | 0.8671 | 0.22 s |
| 2 | Before | 1 | 15,328 | 1.3004 | 0.58 s |
| 2 | Before | 2 | 20,379 | 0.9080 | 0.27 s |
| 2 | After | 1 | 13,854 | 0.9731 | 0.64 s |
| 2 | After | 2 | 17,057 | 0.8414 | 0.25 s |

Empty polls are claim statements minus rows leased. Each round handed
out 8,000 workflow leases. DB ms/lease includes all workflow claim
statement execution time, including empty attempts, divided by 8,000.
Activity claims are excluded.

| Servers | Empty polls before | After | Fewer calls |
|---:|---:|---:|---:|
| 1 | 34,623 | 30,118 | 4,505 |
| 2 | 35,707 | 30,911 | 4,796 |

The extra empty polls on two servers varied between runs. The gap in
this baseline was 1,084 across two rounds. The earlier experiment found
3,745 in one round. The change reduced empty polls in all four paired
comparisons. Two-server p95 rose in one round and fell in the other.
The measurements don't establish a throughput or latency improvement.

## Load and recovery

With batching off, the original build completed a 5,000-workflow burst
at 51 workflows/s with a p95 of 42.71 s. The new build completed it at
50 workflows/s with a p95 of 42.53 s. Empty workflow polls fell from
1,136 to 1,089. Both builds showed notification lock contention. The
highest sampled waiter counts were 28 before and 31 after.

With batching on, the new build completed 10,000 workflows at 133/s
with a p95 of 31.53 s. Only 114 of 40,114 workflow polls were empty.
None of the six samples caught notification lock waiters. The workload
sizes differ, so these results alone cannot quantify the effect of
batching. It stays off by default.

Across both images, 36,000 workflows completed with 108,000 activity
attempts and 432,000 events. No load run reported a lost workflow,
repeated activity, event mismatch or database deadlock.

All 24 recovery and access checks and both mixed replay cases passed.
The owner crash test completed 2.267 s after the signal with a 2 s
reservation. A database restart, network interruption and server kill
each left 20 existing and five fresh workflows with correct histories.
Restore verification found no missing objects or errors across 4,786
references and 4,395 objects.

The matcher, engine and store passed the race detector. A simulated
two-server test delivered 100 copies of the same fallback notification
to each server. Sixteen pollers drained ten tasks without waking the
other namespace. That test passed 20 times under the race detector.

## Matcher allocations

The matcher used to allocate a new slice when removing the oldest waiter
from a queue. It now reuses the slice and clears the vacated slot. With
128 pollers waiting on both the shared and owner keys, waking and
registering one waiter went from 6,336 bytes and seven allocations to
192 bytes and three allocations. These are per-operation figures from
three single-CPU runs of `BenchmarkWakeAndRegister`, including registration.
They don't measure whole-server memory.

## Beta.4 release-candidate check

On 21 December 2026, the release-candidate image was tested with the same
single-server Docker workload in both modes. Each run used four workers, two
rounds of 2,000 three-step workflows, and an 80 starts/s target.

| Notification mode | Workflows | Notification statements | Deadlocks | Lost or stuck | p99 completion |
|---|---:|---:|---:|---:|---:|
| Transactional, off | 4,000 | 28,000 | 0 | 0 | 0.03 s |
| Batched, opt-in | 4,000 | 16,104 | 0 | 0 | 0.06 s |

Both modes completed all workflows with zero activity retries, wrong events, or
failed runs. Batching reduced notification statements by 42.5% in this run. The
result supports keeping `SUTRA_BATCH_NOTIFY` opt-in until a production workload
confirms its latency trade-off.

Commands used:

```sh
python3 test/replayperf/stack.py --image sutra:beta4-rc --load-only --workflows 2000 --start-rate 80 --rounds 2 --single
python3 test/replayperf/stack.py --image sutra:beta4-rc --load-only --workflows 2000 --start-rate 80 --rounds 2 --single --batch-notify
```

## Reproduce

Build the server image from the revision to test and run each command
from the repository root. Use a separate image tag for each build. The
[load driver](../test/replayperf/README.md) saves the per-round SQL and
replica counters in the directory it prints on startup.

```sh
docker build -f deploy/docker/Dockerfile -t sutra:polls .
python test/replayperf/stack.py --image sutra:polls --load-only --workflows 2000 --start-rate 80 --rounds 2 --batch-notify --single
python test/replayperf/stack.py --image sutra:polls --load-only --workflows 2000 --start-rate 80 --rounds 2 --batch-notify
python test/replayperf/stack.py --image sutra:polls --load-only --workflows 5000
python test/replayperf/stack.py --image sutra:polls --load-only --workflows 10000 --batch-notify --validate --outages
go test -race ./internal/matcher
go test -run '^$' -bench BenchmarkWakeAndRegister -benchmem -cpu 1 -count 3 -benchtime 500ms ./internal/matcher
```
