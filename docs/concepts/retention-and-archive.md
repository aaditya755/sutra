# Retention and archive

## What it is

Closed runs pile up. Sutra keeps them in Postgres for a while, then moves them out. This is **retention**.

Each namespace has its own **retention**: how many days a closed run stays in Postgres. The default is **30 days**.

When a run is older than that, the **archiver** does three things:

1. Writes the run to Google Cloud Storage (GCS) as a gzip JSON file. It contains the run, its steps and its signals. Big payloads are included in full.
2. Records where the file went in a table called `archived_runs`.
3. Deletes the run from Postgres in the same transaction as the index insert. After that commit, Sutra publishes a queryable Parquet copy from the JSON archive.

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

### Query closed workflows using SQL

New archives include a Snappy-compressed Parquet file per run under
`analytics/v1/closed_date=YYYY-MM-DD/<run-id>.parquet`. The date is UTC.
The archive API returns its path in `parquet_object`. Older JSON-only archives
remain readable and have no Parquet path.

For example, download one day's files and run this query with DuckDB:

```sh
mkdir -p archived-day
gcloud storage cp 'gs://YOUR_BUCKET/analytics/v1/closed_date=2026-11-23/*.parquet' archived-day/
duckdb -c "SELECT workflow_type, run_status, count(*) AS runs
  FROM read_parquet('archived-day/*.parquet')
  WHERE record_type = 'run'
  GROUP BY workflow_type, run_status ORDER BY runs DESC"
```

Each file has one `run` row, one `step` row per journal step, and one
`signal` row per signal. Filter on `namespace`, `workflow_id`, `run_id`,
or `record_type`. Use `step_seq` to order steps and `signal_id` to order
signals. The `record_json` column contains the full corresponding API record,
including resolved payloads. To query directly in GCS, create a BigQuery external table in a dataset
compatible with the bucket location. Substitute your project, dataset, and bucket:

```sql
CREATE EXTERNAL TABLE `PROJECT.DATASET.sutra_history`
WITH PARTITION COLUMNS (closed_date DATE)
OPTIONS (
  format = 'PARQUET',
  uris = ['gs://YOUR_BUCKET/analytics/v1/*'],
  hive_partition_uri_prefix = 'gs://YOUR_BUCKET/analytics/v1/',
  require_hive_partition_filter = TRUE
);

SELECT workflow_id, run_id, run_closed_at
FROM `PROJECT.DATASET.sutra_history`
WHERE closed_date = DATE '2026-11-23'
  AND namespace = 'billing' AND record_type = 'run' AND run_status = 'FAILED';
```

The Parquet files contain full workflow payloads. Give direct access only to readers authorized for all data in the selected files. A SQL filter on `namespace` is not an access control. For reporting users, use a separate restricted dataset with only the allowed columns and rows.

At high run volumes, compact
files into a separate analytics dataset for frequent cross-day queries.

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

1. Uploads the gzip JSON file.
2. Records the JSON path and pending Parquet publication in `archived_runs`, then deletes the live run in the same transaction. Steps and signals go with it.
3. Reads the committed JSON file, uploads Parquet to the SQL query prefix, and records its path. If publishing fails, later passes retry from the JSON file using the same Parquet path.

If the JSON upload fails, the run stays in Postgres. Sutra logs the run ID, continues with later runs, and retries the failed run on the next pass.

### Dev without a bucket

If `SUTRA_GCS_BUCKET` is empty (dev only), there is nowhere to write. Closed runs stay in Postgres until a bucket is configured.

### Bucket retention

Big payloads go to GCS under `payloads/` (see [Payloads and GCS](payloads-and-gcs.md)). Keep these objects while any live database or restorable backup may reference them. Sutra does not currently collect orphaned objects. Archives hold resolved copies of every payload, so they do not depend on those files.

Apply the same archive retention to `analytics/v1/` and `archive/`. For example, delete both after about 365 days, or keep it longer if your rules need it.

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
