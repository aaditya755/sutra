# 0007: Restore-safe payload cleanup with a grace period and a fence

**Status:** accepted · 2026-12-08

## Context

Big payloads are stored as files in a GCS bucket, and Postgres keeps a reference to each file. When a run is archived or deleted, its files are no longer needed. But nothing deleted them, so the bucket grew forever.

Deleting files is risky. A database restore can bring back rows that point to files already deleted. Then the restored run cannot read its input or result. Also, a write can add a reference to a file at the same moment the cleanup deletes it.

## Decision

- Triggers keep a table `payload_refs` with one row per payload reference. The row changes in the same transaction as the reference. So the table cannot miss a reference that was saved.
- A cleanup job lists the bucket. It keeps any object that is referenced. For each other object, it records a **candidate** in `payload_orphans`.
- The job then waits for a **transaction barrier**: every transaction older than the scan must end first (at most 30 seconds). After that, it confirms the candidates that still have no reference. Only confirmed orphans can be deleted.
- An orphan is deleted only when both are true:
  - it has had no reference for at least `SUTRA_PAYLOAD_GC_GRACE` (default `216h`, 9 days), and
  - the object itself is older than that grace.
- Before the delete, the job sets a **fence** (`deleting_at`). While the fence is set, a new reference to that object fails with SQLSTATE `SU001`: the write is refused (it is not retried, because after the delete the object is gone). No normal code path can hit this: an orphan has no reference anywhere to copy.
- The delete is conditional on the GCS generation. If the object was changed since it was seen, the delete is skipped.
- `on` mode runs as `dry-run` unless `SUTRA_PAYLOAD_GC_GRACE` is at least `SUTRA_PITR_WINDOW` plus one day.
- `SUTRA_PITR_WINDOW` is the oldest point the database could be restored to: the larger of the Cloud SQL PITR window and the automated backup retention.
- The bucket's soft delete is a second safety net. A startup check reads its retention and warns if it is shorter than the PITR window.
- The job is off by default (`SUTRA_PAYLOAD_GC=off`).

## Alternatives rejected

- **Delete the file when the run is archived or deleted.** Simple, but a restore to a point before the archive would find missing files.
- **Delete at once when no reference is seen.** A reference may be written a moment later (the upload happens before the transaction commits). A short delay alone cannot prove the object is safe.
- **Delete on a timer without checking references.** Nothing stops a race with a new write.
- **Keep every file forever.** Safe, but the bucket keeps growing and costs money.
- **Use GCS object lifecycle rules (delete after N days).** These do not know which files are still referenced. A file still in use could be deleted.
- **Use a separate lock service for the fence.** More moving parts. A row in Postgres and the same transaction are enough.
- **Per-object advisory locks in the reference trigger.** Each reference would take a lock, so a workflow task that schedules thousands of activities would fill the server-wide lock table (`max_locks_per_transaction` times `max_connections`). The trigger now locks only the orphan row of an object that is already recorded as an orphan (rare). The barrier covers the rest.

## Why

- **The grace period is at least the restore window plus a day.** If a database can be restored to any point in the last 7 days (or the backup retention, if longer), the files it needs were still there for that whole time.
- **The fence stops the race.** A writer and the cleanup cannot both win. The other one waits, then backs off.
- **The generation check stops a wrong delete.** If the object changed, it is kept.
- **Triggers cannot be skipped.** A reference written by any code path goes through the same trigger.

## Consequences

- Storage is freed after at least 9 days (grace), not at once.
- The first pass must backfill references that were written before migration 0016. Nothing is deleted until that backfill is done.
- Each new payload write does a small extra check on the reference table.
- Restores need a runbook step: turn the job off first, restore, check with `sutra verify-payloads`. See [Restore runbook](../guides/restore-runbook.md).
- Some things cannot be tested with the fake GCS used in tests: soft delete and restore, IAM denials, versioning and retention policies, real GCS latency and rate limits. These need a test on the real bucket. See [Payload cleanup](../concepts/payload-cleanup.md#what-the-tests-cannot-prove).

## See also

- [Payload cleanup](../concepts/payload-cleanup.md)
- [Payloads and GCS](../concepts/payloads-and-gcs.md)
- [Restore runbook](../guides/restore-runbook.md)
- [Settings](../reference/settings.md#payload-cleanup-settings)
