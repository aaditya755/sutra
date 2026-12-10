# Restore runbook (database and payload files)

This guide is for the person on call. Use it when you restore the Sutra database, and when you turn on payload cleanup.

Background: [Payload cleanup](../concepts/payload-cleanup.md). Short version: the cleanup deletes unused files in the GCS bucket, but only after a long grace period. A restore needs those files to still be there.

Replace `BUCKET`, `PREFIX`, `OBJECT` and `GENERATION` with your values.

## Before you start

**1. Check the bucket's soft delete.** Soft delete keeps deleted files for a while, so you can bring them back. Check how long it keeps them:

```bash
gcloud storage buckets describe gs://BUCKET --format="default(soft_delete_policy)"
```

**2. Make sure it covers the restore window.** `SUTRA_PITR_WINDOW` is the oldest point the database could be restored to. It is the larger of the Cloud SQL PITR window and the automated backup retention. The default is 168h (7 days). If the bucket's retention is shorter, set it to at least that:

```bash
gcloud storage buckets update gs://BUCKET --soft-delete-duration=7d
```

**2b. Check the backup retention too.** The restore window is the larger of two numbers, so check both on the Cloud SQL instance:

```bash
gcloud sql instances describe INSTANCE --format="value(settings.backupConfiguration.backupRetentionSettings.retainedBackups,settings.backupConfiguration.transactionLogRetentionDays)"
```

The first value is the number of retained automated backups. The second is the transaction log retention in days. If the backup retention reaches further back than the PITR window, set `SUTRA_PITR_WINDOW` to that longer period.

If the bucket retention is shorter than `SUTRA_PITR_WINDOW`, the server logs a warning and sets `sutra_payload_bucket_soft_delete_short` to `1`. Fix that alert first.

**3. Check the settings.** The grace period (`SUTRA_PAYLOAD_GC_GRACE`, default `216h`, 9 days) must be at least `SUTRA_PITR_WINDOW` plus one day. If `SUTRA_PAYLOAD_GC=on` and the grace is shorter, the job runs as `dry-run` anyway.

## During a database restore

Restore the database to a point in time inside the PITR window. Follow these steps in order.

**1. Turn the cleanup off.** Nothing should be deleted while you restore.

Set `SUTRA_PAYLOAD_GC=off` in the server settings and restart the server (or roll it out with Helm). Confirm the mode metric shows `off`:

```bash
# sutra_payload_gc_mode{mode="off"} should be 1
```

**2. Restore the database.** Restore to the point you need. Start the server after the restore.

**3. Check every payload reference.** Run:

```bash
sutra verify-payloads -json
```

For one namespace only, add `-ns NAME`. The command reads the source tables, checks that each big payload object exists in the bucket, and lists the missing ones by run. It exits with `1` if any object is missing, and `0` if none is.

Read the JSON output. Each missing object is listed with its run and the reference it belongs to.

**4. Restore missing objects from soft delete.** For each missing object, list its deleted copies:

```bash
gcloud storage objects list gs://BUCKET/PREFIX --soft-deleted
```

Then restore the copy you need, by its generation:

```bash
gcloud storage restore gs://BUCKET/OBJECT#GENERATION
```

Use the object name and generation shown by the list command. A copy that is past the soft-delete window cannot be restored. Note those runs. They cannot be fixed from the bucket.

**5. Check again.** Run `sutra verify-payloads -json` again. It should exit with `0`. If some objects are still missing, they are past soft delete. Decide what to do with those runs (for example, tell the owner of the workflow).

**6. Turn the cleanup back on.** Follow the [rollout steps](#rollout). Do not switch to `on` straight after a restore. Start with `dry-run`.

## Restore drill

A restore drill checks a restored database before you need it. It finds payload references that point to files missing from the bucket. The drill only reads. It does not change the bucket or the database.

### The script

The script is `scripts/restore-drill.sh`. Point it at the **restored** database, not at the live one:

```bash
export SUTRA_DATABASE_URL='postgres://<user>:<password>@<host>:5432/<restored-db>?sslmode=require'
export SUTRA_GCS_BUCKET=BUCKET
scripts/restore-drill.sh -ns billing -out drill-report.json
```

| Flag or variable | Meaning |
|---|---|
| `-ns NAME` | Check one namespace. Optional. |
| `-out FILE` | Where to write the JSON report |
| `SUTRA_DATABASE_URL` | The restored database (required) |
| `SUTRA_GCS_BUCKET` | The bucket to check against (required) |
| `SUTRA_BIN` | Path to the `sutra` binary. Optional. |
| `METRICS_URL` | Optional. If the server at this URL has payload cleanup set to `on`, the script refuses to run. |

The script runs `sutra verify-payloads -json` and writes the report to `-out`. The exit code tells you the result:

| Exit code | Meaning |
|---|---|
| `0` | Every reference resolves. |
| `1` | Some objects are missing. The report lists them by run. |
| `2` | The check could not run, or some objects could not be checked. |

### What was proven in Docker

End-to-end test `TestPR1` checked the drill like this:

1. A source Postgres with WAL archiving and a base backup. Runs had payloads in GCS.
2. Payload cleanup was on, with a 40 s grace period (longer than the time from the restore point to the drill).
3. After the target time T, 20 runs were deleted and 10 new runs were added.
4. A second Postgres was restored from the base backup and WAL, to T (about 0.7 s).
5. The drill reported 30 references and 0 missing.

Control test: with a 1 s grace, cleanup deleted the orphans from after T. The same drill then exited with `1` and reported exactly 20 missing objects.

### Dev drill (procedure, not yet run on dev)

This is the procedure for a drill on dev. **It has not been run on dev yet.** Record the results the first time you run it.

The drill restores into a **new** Cloud SQL instance, so the dev instance keeps running.

1. Clone dev to a point in time, into a new instance:

   ```bash
   gcloud sql instances clone SOURCE DRILL-INSTANCE --point-in-time=TIMESTAMP
   ```

2. Point a one-off `sutra` binary (not the server) at the clone. Set `SUTRA_DATABASE_URL` to the clone and `SUTRA_GCS_BUCKET` to the dev bucket.
3. Run `scripts/restore-drill.sh -out drill-report.json`.
4. Expect exit `0`. Write down the time, and the counts in the report. If it exits `1`, follow the steps in [During a database restore](#during-a-database-restore).
5. Delete the clone:

   ```bash
   gcloud sql instances delete DRILL-INSTANCE
   ```

**Safety:** never start a Sutra server on the clone. Its loops would write, archive, or run cleanup against the shared bucket. The drill only reads.

## Rollout

Turn on cleanup in two steps. Do not skip the first one.

**Step 1: dry-run.** Set `SUTRA_PAYLOAD_GC=dry-run` and roll it out.

The job scans the bucket and backfills the reference table. It logs what it would delete, and it does not delete anything. Watch it for a few days:

- Logs: look for the pass results and any errors.
- `sutra_payload_gc_last_pass_timestamp_seconds`: passes should keep running.
- `sutra_payload_gc_backfill_done`: should become `1`. Nothing is deleted before this.
- `sutra_payload_gc_objects_total{result}`: check the counts make sense for what you expect to be unused.
- `sutra_payload_gc_orphans{kind, unit}`: the number of orphans should not grow without limit.
- `SutraPayloadCleanupStuck` and `SutraPayloadCleanupDeleteFailures` alerts: should not fire.

Run `sutra verify-payloads -json` once during this time. It should exit with `0`.

**Step 2: on.** When dry-run looks right, set `SUTRA_PAYLOAD_GC=on` and roll it out. Check the same metrics again. Expect `sutra_payload_gc_objects_total{result="deleted"}` to go up, and `sutra_payload_gc_deleted_bytes_total` to grow.

To go back, set `SUTRA_PAYLOAD_GC=off` (or `dry-run`) and roll it out. Files already deleted stay deleted. Soft delete is the only way back for them, within its window.

## Quick reference

| Step | Command or setting |
|---|---|
| Check soft delete | `gcloud storage buckets describe gs://BUCKET --format="default(soft_delete_policy)"` |
| Set soft delete to 7 days (or your restore window) | `gcloud storage buckets update gs://BUCKET --soft-delete-duration=7d` |
| Turn cleanup off | `SUTRA_PAYLOAD_GC=off` |
| Check references | `sutra verify-payloads -json` (or `-ns NAME`) |
| List deleted copies | `gcloud storage objects list gs://BUCKET/PREFIX --soft-deleted` |
| Restore one copy | `gcloud storage restore gs://BUCKET/OBJECT#GENERATION` |
| Dry-run first | `SUTRA_PAYLOAD_GC=dry-run` |

## Not tested here

The fake bucket used in tests does not prove these. Check them on the real bucket before you rely on them: soft delete and restore of deleted objects, `403` behaviour when the server cannot read the bucket, and real GCS latency.

## See also

- [Payload cleanup](../concepts/payload-cleanup.md)
- [Payloads and GCS](../concepts/payloads-and-gcs.md)
- [Operating Sutra](operating.md)
- [Decision 0007: restore-safe payload cleanup](../decisions/0007-restore-safe-payload-cleanup.md)
- [Settings](../reference/settings.md#payload-cleanup-settings)
