# Payloads and GCS

## What it is

A **payload** is the data passed in and out of Sutra. That means workflow input, activity input and output, signal payloads, heartbeat details, and workflow results.

Small payloads are stored in Postgres. Big ones go to a **Google Cloud Storage** bucket (GCS, a file store in the cloud). Postgres keeps only a short reference to the file. You do not change your code. Sutra does this for you.

## How to use it

Nothing changes in the code. Pass the data as normal. Sutra decides where it goes:

```go
func ReportWorkflow(ctx sutra.Context, in string) (string, error) {
    // The result can be hundreds of KB. Sutra stores it in GCS and returns it intact.
    return sutra.ExecuteActivity[string](ctx, "BuildReport", in,
        sutra.ActivityOptions{StartToClose: 5 * time.Minute}).Get(ctx)
}
```

Settings:

| Setting | Default | Meaning |
|---|---|---|
| `SUTRA_PAYLOAD_INLINE_MAX` | 65536 (64 KB) | Payloads up to this size stay in Postgres. Bigger ones go to GCS. |
| `SUTRA_GCS_BUCKET` | empty | The bucket for big payloads. Empty means keep everything in Postgres (dev only). |
| `SUTRA_PAYLOAD_MAX` | 10485760 (10 MB) | Hard limit for any one payload. Bigger requests get `413 PAYLOAD_TOO_LARGE`. |

How a big payload is saved:
1. The server uploads the bytes to `payloads/<namespace>/<date>/<uuid>` in the bucket.
2. The upload finishes before the database change.
3. Postgres stores a short reference that starts with a zero byte. Real JSON never starts with a zero byte, so a reference cannot be mistaken for data.
4. On read, the server downloads the file and returns the real bytes.

Auth: the server uses Workload Identity or Application Default Credentials (ADC) to reach the bucket. No key file is needed on GKE.

Local testing: the Docker setup runs `fake-gcs-server`. Tests set `STORAGE_EMULATOR_HOST` to point at it.

## On failure

| What happens | Result |
|---|---|
| Upload to GCS fails | The request fails with an error. Nothing is saved, so the call can be retried. |
| Transaction fails after the upload | The file is left in the bucket. It is an orphan. Keep it until a reference-aware cleanup can account for live data and restorable backups. |
| Payload is over `SUTRA_PAYLOAD_MAX` | `413 PAYLOAD_TOO_LARGE`. Nothing is saved. |
| A reference is found but no bucket is set | Reading fails with an error. Set `SUTRA_GCS_BUCKET` to the same bucket. |
| The file is deleted by hand | Reading that payload fails. Do not delete files the database still points to. |

## Limits

- The hard limit is 10 MB per payload (`SUTRA_PAYLOAD_MAX`).
- Payloads are still JSON. Big binary data should go to GCS yourself, with only the path in the workflow.
- Every big payload is one GCS write and one read. Many big payloads are slower than a few small ones.
- The end-to-end tests set `SUTRA_PAYLOAD_INLINE_MAX` to 1 KB, so every test uses GCS. See [Testing](../testing/README.md).

## Big fan-outs

A **fan-out** is one workflow task that starts many activities at once. Its result is sent in one HTTP request. That request is limited to `SUTRA_PAYLOAD_MAX` plus 64 KB. So without help, one task could schedule only about 160 activities with 64 KB inputs.

Sutra handles this in three parts.

**Staging.** When the result would be bigger than `StagePayloadsOver` (default 4 MiB), the worker uploads the big payloads first. Each payload of at least `StageMinPayload` (default 16 KiB) is sent to `POST /api/v1/namespaces/{ns}/workflow-tasks/{id}/payloads`. The server stores each one and replies with a `ref` for it. Smaller payloads stay inline. Then the completion sends the refs (`input_ref`, `output_ref`, with `input_size`/`output_size`) instead of the data, to `POST .../workflow-tasks/{id}/complete-staged`.

- Each upload request holds up to `StageBatchBytes` (default 4 MiB).
- Up to `StageConcurrency` requests run at once (default 4).
- The worker's single heartbeat renews the task lease while it uploads. `StageTimeout` (default 5m) is the time limit for all staging uploads.
- If the server does not have the staging endpoint, or does not have `/complete-staged` (an older server during a rolling deploy or after a rollback: it replies 404), the worker puts the payloads back inline and sends the completion to `/complete` the old way. Refs are never sent to `/complete`: an old server would ignore them and commit empty payloads. A new server refuses refs on `/complete` (400), and `/complete-staged` refuses unknown fields.
- One task lease may stage at most `SUTRA_STAGE_MAX_BYTES` (default 1 GiB). More is refused with 413.
- Offloaded bytes are counted in usage when the completion commits, not at upload.

**Parallel transfers.** The server runs the GCS uploads for one completion's big payloads in parallel. It also reads a task's payloads in parallel. At most `SUTRA_PAYLOAD_CONCURRENCY` (default 16, from 1 to 256) run at once. If one transfer fails, the rest are canceled and the whole request fails. Nothing is written.

The same heartbeat covers replay, staging, and the completion response. Replay is bounded by `MaxWorkflowTaskTime` (default 1m), staging by `StageTimeout` (default 5m), and the final save by `WorkflowTaskCompletionTimeout` (default 2m). A lease loss or timeout stops the work. The server rejects an already-stale claim before GCS uploads and checks the lease again when saving, so only a current lease can commit.

**Crash safety.** Staging writes no database rows. If a worker crashes after an upload, nothing points to that file. The [payload cleanup](payload-cleanup.md) deletes it after its grace period. The completion is still one transaction with a lease check. So it applies fully or not at all.

The server also checks each staged ref. A ref is accepted only if:

- it is a payload file of this namespace (`payloads/<ns>/<date>/<uuid>`),
- its date is today or yesterday (UTC), and
- the same command does not also carry the inline form.

Otherwise the server replies 400. A ref can be up to 48 hours old, so payload cleanup in `on` mode needs a grace of at least 72 hours (it runs as `dry-run` otherwise). So a ref can never point to a file that is old enough for cleanup to delete. A staging error fails the whole task before the completion is sent. Nothing changes, and the task is retried after its lease runs out.

Tested: 2,000 activities of 20 KB each in one task (40 MB, end-to-end test SC1). 2,000 activities of 70 KB each (140 MB, load test L19).

## See also

- [Settings](../reference/settings.md): all the settings above
- [Activities](activities.md): input and output
- [Payload cleanup](payload-cleanup.md): how unused payload files are deleted safely, and the reference map
- [Workflows and the step journal](workflows-and-journal.md)
