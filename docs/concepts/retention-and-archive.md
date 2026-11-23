# Retention and archive

## What it is

Closed runs pile up. Sutra keeps them in Postgres for a while, then moves them out. This is **retention**.

Each namespace has its own **retention**: how many days a closed run stays in Postgres. The default is **30 days**.

When a run is older than that, the **archiver** does three things:

1. Writes the run to Google Cloud Storage (GCS) as one compressed JSON file. The file has the run, its steps and its signals. Big payloads are included in full.
2. Records where the file went in a table called `archived_runs`.
3. Deletes the run from Postgres.

So Postgres stays small, and nothing is lost. The old runs are still in GCS.

Open runs are never archived. Only **closed** runs (`COMPLETED`, `FAILED`, `CANCELED`, `TERMINATED`, `CONTINUED_AS_NEW`) are moved.

## How to use it

### Set retention

```bash
curl -s -X PUT http://localhost:7233/api/v1/namespaces/billing \
  -H "Authorization: Bearer $ADMIN_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"retention_days": 90}'
```

- Must be between 1 and 3650 days.
- Needs an **admin** key for that namespace.
- Takes effect at the next archiver pass. Nothing is deleted at once.

### Find an archived run

The API lists archived runs for a workflow ID. It does not return their content:

```bash
curl -s http://localhost:7233/api/v1/namespaces/billing/workflows/invoice-2026-08-01/archived \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

```json
{"runs": [{
  "workflow_id": "invoice-2026-08-01",
  "run_id": "6f1d...",
  "workflow_type": "InvoiceRun",
  "status": "COMPLETED",
  "created_at": "2026-08-01T02:00:00Z",
  "closed_at": "2026-08-01T02:04:11Z",
  "object": "archive/billing/2026-08-01/invoice-2026-08-01/6f1d....json.gz"
}]}
```

### Read the archive

Download the file from GCS, then unzip it. The file is gzip JSON:

```bash
gcloud storage cat gs://YOUR_BUCKET/archive/billing/2026-08-01/invoice-2026-08-01/6f1d....json.gz \
  | gunzip | jq '{status: .run.status, result: .run.result, steps: (.steps | length)}'
```

The JSON has three keys:

- `run`: the same fields as a run in the API (status, input, result, error, tags).
- `steps`: every step, with payloads already resolved (no GCS links).
- `signals`: every signal, with its payload.

### Object names

```
archive/<namespace>/<closed date, UTC>/<workflow id>/<run id>.json.gz
```

The date is when the run closed, so you can find a day's runs by folder.

## What happens

### The archiver loop

- Runs every `SUTRA_ARCHIVE_INTERVAL` (default 10 minutes).
- Every replica tries to take a Postgres advisory lock. Only one gets it. That replica does the work, so no run is archived twice.
- It handles up to 200 runs per batch, and keeps going while batches are full.

### Order of steps for each run

For each run, Sutra:

1. Writes the GCS file.
2. Saves the row in `archived_runs`, and deletes the run from `runs` in one transaction. Steps and signals go with it.

If the GCS write fails, the run stays in Postgres. Sutra logs the run ID, continues with later runs, and retries the failed run on the next pass.

### Dev without a bucket

If `SUTRA_GCS_BUCKET` is empty (dev only), there is nowhere to write. Closed runs stay in Postgres until a bucket is configured.

### Bucket retention

Big payloads go to GCS under `payloads/` (see [Payloads and GCS](payloads-and-gcs.md)). Keep these objects while any live database or restorable backup may reference them. Sutra does not currently collect orphaned objects. Archives hold resolved copies of every payload, so they do not depend on those files.

Set a separate rule to delete `archive/` after about 365 days, or keep it longer if your rules need it.

## Limits

- The default is 30 days. The maximum is 3650 days.
- A run is archived only after it closes. A long-running run stays in Postgres until it finishes and its retention passes.
- The archive is a file per run. There is no index in GCS. Use `archived_runs` (through the API) to find a run.
- Archives are read by downloading the file. The console does not open archives yet.
- Runs in the archive cannot be signalled, retried or restarted. Start a new run if you need to do that.

## See also

- [Auth and namespaces](auth-and-namespaces.md): who may change retention.
- [Decision 0004](../decisions/0004-retention-by-archive-and-delete.md): why archive and delete, not partitions.
- [Operating Sutra](../guides/operating.md): what to check when the archiver stops.
