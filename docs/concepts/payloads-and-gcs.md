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

## See also

- [Settings](../reference/settings.md): all the settings above
- [Activities](activities.md): input and output
- [Payload cleanup](payload-cleanup.md): how unused payload files are deleted safely, and the reference map
- [Workflows and the step journal](workflows-and-journal.md)
