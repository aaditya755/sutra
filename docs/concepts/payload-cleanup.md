# Payload cleanup (restore-safe)

## What it is

Big payloads are stored as files in the GCS bucket (see [Payloads and GCS](payloads-and-gcs.md)). When nothing points to a file any more, it is an **orphan**. Orphans waste money. This job deletes them.

The hard part is restores. If the database is restored to an old point, its rows may point to files that were already deleted. So the job never deletes a file the moment it looks unused. It waits, and it checks again before it deletes.

The job is **off by default**. Turn it on with `SUTRA_PAYLOAD_GC`.

## How to use it

Settings (see [Settings](../reference/settings.md#payload-cleanup-settings)):

| Setting | Default | Meaning |
|---|---|---|
| `SUTRA_PAYLOAD_GC` | `off` | `off`, `dry-run` (report only) or `on` (delete) |
| `SUTRA_PAYLOAD_GC_GRACE` | `216h` (9 days) | How long an object must be unreferenced, and how old it must be, before it can be deleted |
| `SUTRA_PAYLOAD_GC_INTERVAL` | `1h` | Time between passes |
| `SUTRA_PAYLOAD_GC_SLICE` | `5m` | Most time one pass may take. The next pass continues where this one stopped. |
| `SUTRA_PAYLOAD_GC_PAGE` | `500` | Objects or rows per step (1 to 10000) |
| `SUTRA_PITR_WINDOW` | `168h` | The oldest point the database could be restored to: the larger of the Cloud SQL PITR window and the automated backup retention |

Start with `dry-run`. Read the logs and metrics for a few days, then switch to `on`. The steps are in the [Restore runbook](../guides/restore-runbook.md#rollout).

Check the bucket against the database at any time:

```bash
sutra verify-payloads -ns billing -json
```

This scans the source tables directly. For each big payload it checks that the object exists. It lists missing references by run. It exits with `1` if any object is missing, so you can use it in a script or a health check. `-concurrency` (default `16`) sets how many checks run at once.

## How it works

Four pieces:

1. **Reference table (`payload_refs`).** A trigger on each table that can hold a payload keeps one row per reference: which row, and which object. The trigger runs in the same transaction as the change. So a reference that was saved is always in the table.
2. **Backfill.** Rows written before migration `0016` have no reference rows yet. The first pass adds them. **Nothing is deleted until the backfill is done.** Its progress is in `payload_gc_state`.
3. **Scan and mark.** The job lists the bucket under `payloads/`. It only handles names in the form `payloads/<ns>/<YYYY-MM-DD>/<uuid>`. Names it does not recognise are kept. Objects younger than the grace period are skipped. Referenced objects are skipped. Any other object becomes a **candidate** in `payload_orphans` (`unreferenced_since` is empty, and `marked_at` is set).
4. **Barrier and confirm.** A candidate is not trusted yet. A reference can be written in a transaction that started before the scan saw it. So the job takes a transaction ID and waits until every transaction older than that moment has ended (at most 30 seconds). If the wait times out, the candidates wait for the next pass (`result="barrier_timeout"`). The wait covers every transaction on the Postgres server, not only Sutra's database: a session left "idle in transaction", a long report, or a long transaction in another database on the same Cloud SQL instance delays cleanup until it ends. It never makes cleanup unsafe, only later; the `SutraPayloadCleanupBlockedByLongTransaction` alert fires after 3 timeouts in 6 hours (find the session with `SELECT pid, datname, state, xact_start FROM pg_stat_activity WHERE backend_xid IS NOT NULL ORDER BY xact_start`). After the barrier, the job checks the candidates again:
   - a candidate that now has a reference is dropped (`result="candidate_referenced"`),
   - a candidate with no reference is **confirmed** (`unreferenced_since` = `marked_at`, `result="orphan_confirmed"`). Only confirmed rows can be deleted.
5. **Sweep.** A confirmed orphan that has had no reference for at least the grace period is deleted. Before it deletes:
   - it checks that no live delete has fenced the row (`deleting_at` is empty, or older than the slice plus 10 minutes, which means a job stopped mid-delete) and checks the references again,
   - it sets `deleting_at` (a **fence**). While the fence is set, a new reference to that object fails with SQLSTATE `SU001`: the write is refused (it is not retried, because after the delete the object is gone). No normal code path can hit this: an orphan has no reference anywhere to copy.
   - it deletes the object only if the GCS generation is still the one it saw.

Results are counted as `deleted`, `gone` (already missing) or `changed` (the generation was different, so the object was kept). If a delete fails, the fence is released and the next pass tries again.

Only one replica runs the job at a time (a Postgres advisory lock).

**Why no per-object locks.** The reference trigger does not lock every object it writes. A workflow task that schedules thousands of activities writes thousands of references in one transaction. One lock per object would fill the server's lock table. So the trigger only locks an object's `payload_orphans` row when that row exists (rare), and it deletes the row or fails with `SU001` if the object is fenced. The barrier in step 4 covers the rest.

**Object names.** The name is read from the reference bytes as UTF-8, so it matches byte for byte the name Sutra wrote. Namespaces can hold any UTF-8 text (they are created on first use), for example `été`, `a\b` or emoji. Names like these are handled the same way as plain ones.

**Why it is safe for restores.** An object is deleted only when both are true: it has been unreferenced for at least `SUTRA_PAYLOAD_GC_GRACE`, and it is older than that. The grace period must be at least `SUTRA_PITR_WINDOW` plus one day (`MinGraceMargin`). So any restore point inside the window still finds its objects. It must also be at least 72 hours (`MinGraceForStaging`), because a staged payload reference ([big fan-outs](payloads-and-gcs.md#big-fan-outs)) may name an object up to 48 hours old. If `on` is set with a shorter grace, the job runs as `dry-run` and logs why.

**The bucket's soft delete is the second safety net.** At startup, the server reads the bucket's soft-delete retention. If it is shorter than the PITR window, or the server cannot read it (for example, a `403`), it logs a warning and sets `sutra_payload_bucket_soft_delete_short` to `1`. See the [runbook](../guides/restore-runbook.md#before-you-start).

## Payload reference map

Every place that writes, reads or deletes a big payload. Use it to check a change: if you add a new payload column, add it here and in the reference table trigger.

**Reference columns.** The `src` number is the value stored in `payload_refs.src`. `key` is the row the reference belongs to.

| `src` | Table and column | `key` |
|---|---|---|
| 1 | `runs.input` | run ID |
| 2 | `runs.result` | run ID |
| 3 | `runs.state` | run ID |
| 4 | `steps.input` | `<run ID>/<seq>` |
| 5 | `steps.output` | `<run ID>/<seq>` |
| 6 | `steps.heartbeat` | `<run ID>/<seq>` |
| 7 | `signals.payload` | signal ID |
| 8 | `bulk_operations.signal_payload` | bulk operation ID |

**Writers** (they call `e.put` or `Payloads.Put`, so a big value is uploaded and a reference is stored):

| Code | Writes |
|---|---|
| `internal/engine/engine.go` `StartWorkflow` | `runs.input` |
| `internal/engine/engine.go` `Signal` | `signals.payload` |
| `internal/engine/signal_with_start.go` `SignalWithStart` | `runs.input`, `signals.payload` |
| `internal/engine/tasks.go` `CompleteWorkflowTask` | `steps.input`, `steps.output` (from the commands the workflow sends) |
| `internal/engine/tasks.go` `Heartbeat` | `steps.heartbeat` |
| `internal/engine/tasks.go` `CompleteActivity` | `steps.output` |
| `internal/engine/bulk.go` `CreateBulk` | `bulk_operations.signal_payload` |

**Readers** (they call `e.get` or `Payloads.Get`, or open the object):

| Code | Reads |
|---|---|
| `internal/engine/tasks.go` `TryClaimWorkflowTask` | `runs.input`, `steps.output` of the run's steps, and `signals.payload` |
| `internal/engine/history_export.go` | every payload in the replay history export |
| `internal/engine/archive.go` | payloads copied into the archive file, and archive objects (`OpenObject`) |
| `internal/payload/payload.go` `Get` | the shared resolver used by the readers above |

**Deleters:**

| Code | Deletes |
|---|---|
| `internal/payload/deletion.go` `DeleteNamespace` (called by `internal/engine/namespace_deletion.go`) | every object of a deleted namespace, and its archive objects |
| `internal/payloadgc` sweep (`payload.Store.DeleteIfGeneration`) | orphan objects, only after the grace period, fence and generation check |

**Helpers:** `internal/payload/objects.go` (`ListPayloads`, `DeleteIfGeneration`, `Exists`, `SoftDeleteRetention`), `internal/store/payload_gc.go` (the SQL for the job), `internal/payloadgc/` (the job and `verify`).

**Tables:** `payload_refs`, `payload_orphans`, `payload_gc_state`. See [Database tables](../reference/database.md#payload-cleanup).

## Modes

| Mode | What happens |
|---|---|
| `off` (default) | Nothing is scanned or deleted. References are still recorded by the triggers. |
| `dry-run` | The job scans, backfills and marks orphans. It logs and counts what it would delete. Nothing is deleted. |
| `on` | The job deletes orphans after the grace period. If the grace is less than `SUTRA_PITR_WINDOW` plus one day, or less than 72 hours, it runs as `dry-run`. |

## Metrics and alerts

| Metric | What it shows |
|---|---|
| `sutra_payload_gc_objects_total{result}` | Objects handled, by result (`deleted`, `gone`, `changed`, `orphan_confirmed`, `candidate_referenced`, `barrier_timeout`) |
| `sutra_payload_gc_deleted_bytes_total` | Bytes deleted |
| `sutra_payload_gc_orphans{kind, unit}` | Orphans waiting, by kind and unit |
| `sutra_payload_gc_last_pass_timestamp_seconds` | When the last pass finished |
| `sutra_payload_gc_backfill_done` | `1` when the backfill is done |
| `sutra_payload_gc_mode{mode}` | The mode in use |
| `sutra_payload_bucket_soft_delete_retention_seconds` | The bucket's soft-delete retention, read at startup (`-1` = could not be read) |
| `sutra_payload_bucket_soft_delete_short` | `1` if the retention is shorter than the PITR window, or unknown |

Alerts in `deployment/sutra/prometheus/sutra-alerts.yml`: `SutraPayloadCleanupStuck`, `SutraPayloadCleanupDeleteFailures`, `SutraPayloadSoftDeleteShort`, `SutraPayloadCleanupBlockedByLongTransaction` (3 or more barrier timeouts in 6 hours: a transaction has been open a long time). See [Metrics](../reference/metrics.md#payload-cleanup).

## What the tests cannot prove

The tests use a fake GCS. These things are **not** proven by the fake, so check them on a real bucket before you rely on them:

- Soft delete and restore of deleted objects (the fake only simulates the retention check).
- IAM `403` behaviour (only simulated).
- Object versioning and retention policies.
- Real GCS rate limits and latency.
- Real object `Created` times.

## Limits

- The job deletes only what it can see in the bucket under `payloads/`. Files outside that prefix are never touched by it.
- Storage is freed after the grace period, not at once.
- The grace period is the main safety setting. Do not shorten it below your PITR window plus one day.

## See also

- [Payloads and GCS](payloads-and-gcs.md)
- [Restore runbook](../guides/restore-runbook.md)
- [Decision 0007: restore-safe payload cleanup](../decisions/0007-restore-safe-payload-cleanup.md)
- [Settings](../reference/settings.md#payload-cleanup-settings)
- [Metrics](../reference/metrics.md#payload-cleanup)
