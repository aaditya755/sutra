# Search and bulk operations

## What it is

- **Search** finds runs. You filter by status, type, queue, tags, times and more. You get the newest runs first, one page at a time.
- **Bulk operations** cancel, terminate or signal many runs at once. For example, stop every run of a broken type.

Search is read-only. A bulk operation changes runs, so only admin keys can start one.

Use search to find runs. Use a bulk operation to act on them.

## Search

### Filters

Every filter is optional. Filters combine with AND, so a run must match all of them.

| Filter | Example | Meaning |
|---|---|---|
| `status` | `status=FAILED,TIMED_OUT` | Any of these statuses. Can also be repeated. |
| `type` | `type=Charge,Refund` | Any of these workflow types |
| `queue`, `id_prefix`, `run_id` | `id_prefix=order-42-` | Queue, workflow ID starts with, or one run |
| `tag.<key>` | `tag.customer=acme` | A tag has this value. Keys can have dots: `tag.sutra.backfill=<id>`. |
| `created_after`, `created_before` | `created_after=2026-11-27T09:00:00Z` | Times in RFC 3339 format |
| `closed_after`, `closed_before` | `closed_before=2026-11-01T00:00:00Z` | Close time. Open runs never match. |
| `schedule_id`, `parent_run_id`, `concurrency_key` | `schedule_id=daily-invoices` | Runs from a schedule, children of one run, or one concurrency group |
| `has_task_error` | `has_task_error=true` | Runs whose last workflow task failed |

### Order and paging

- `order=created_desc` (default): newest first.
- `order=created_asc`: oldest first.
- `order=closed_desc`: most recently closed first. Closed runs only.
- `limit`: 1 to 1000. Default 100.
- `next` in the reply is the cursor for the next page. Send it back as `cursor=`. The next page starts right after the last run you got, so no run is skipped or shown twice, even while runs are being created or closed.

Use the same `order` and filters with the cursor. A cursor from another order gives `400`.

`count=true` also returns the number of matching runs. The count stops at 100,000. When it stops there, `count_capped` is `true`, and you should show it as `100000+`.

Example: failed runs of two types in the last hour, with a total.

```text
GET /api/v1/namespaces/billing/workflows?status=FAILED&type=Charge,Refund&created_after=2026-11-27T09:00:00Z&count=true
```

### Go example

```go
// One page: the 100 newest FAILED runs of type Charge.
res, err := c.SearchWorkflows(ctx, sutra.ListOptions{
    Status:       api.StatusFailed,
    WorkflowType: "Charge",
    Limit:        100,
})
if err != nil {
    return err
}
for _, run := range res.Runs {
    fmt.Println(run.WorkflowID, run.Status)
}
```

To read every page, use the iterator. It asks for the next page for you.

```go
for run, err := range c.Workflows(ctx, sutra.ListOptions{
    Tags: map[string]string{"customer": "acme"},
}) {
    if err != nil {
        return err // stops the loop
    }
    fmt.Println(run.WorkflowID)
}
```

### Search failure cases

| Case | What happens |
|---|---|
| Unknown status, bad time, or `limit` out of range | `400 BAD_REQUEST`. Nothing is returned. |
| Cursor from another `order`, or a broken cursor | `400 BAD_REQUEST`. Start again without `cursor`. |
| Runs change while you page | Each run comes back once. Runs created after you started are only in `created_asc`. |

## Bulk operations

A bulk operation works in four steps.

1. **Preview.** Send the filter. You get the count and the first 20 runs. Nothing is written.
2. **Create.** Send the same filter and the count you saw in the preview, as `expected_count`. The server copies the matching **open** runs into a list (a snapshot). If the live count is now different, nothing is created and you get `409`.
3. **Work.** Every replica works through the list in the background. The total speed is limited by `rate`.
4. **Done.** Each run ends as `SUCCEEDED`, `SKIPPED` or `FAILED`. The operation is `COMPLETED` when no run is still pending.

### Safety rules

- **Admin key only.** Client and worker keys get `403`.
- **Preview first.** The create call needs `expected_count`. This stops you from acting on runs you did not check.
- **Limits.** `max_runs` defaults to 10,000 and can be at most 100,000. If more runs match, you get `409`. `rate` defaults to 50 runs per second for all replicas together, and can be at most 1000.
- **Snapshot.** Runs that start after the create call are not touched.
- **Exact run.** Each item acts on one run ID. A newer run with the same workflow ID is never hit.
- **Exactly once.** Each item is claimed and finished in one database transaction. If a server dies in the middle, the item is not done twice and not missed.
- **Skipped and failed items.** A `SKIPPED` item was already closed, was not found, or the operation was canceled. A `FAILED` item had another error three times in a row.
- **Cancel.** Canceling the operation makes every item not yet done `SKIPPED` with the error `operation canceled`. Items being worked on at that moment finish first.
- **Same request ID, same operation.** Sending the same `request_id` again returns the existing operation with `created: false`. It does not start a second one. The server also checks this before it uploads a signal payload, so a retry does not upload the payload again and leave an unused copy in GCS.
- **Busy run.** If another transaction is holding a run (for example a slow API call on that run), the item is put back and tried again after 200 ms. That wait is not counted as a failed try. The loop never waits on a busy run, so other items keep moving.
- **Audit trail.** The run's history shows who did it. The close or cancel reason reads `bulk op <id> by <key>: <reason>`.

### Examples

Terminate all RUNNING runs of type `Charge` created before 09:00 UTC.

```go
before := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
filter := api.RunFilter{
    Statuses:      []string{api.StatusRunning},
    Types:         []string{"Charge"},
    CreatedBefore: &before,
}

// 1. Preview: how many runs match?
prev, err := c.PreviewBulkOperation(ctx, api.BulkPreviewRequest{
    Action: "terminate", Filter: &filter,
})
if err != nil {
    return err
}

// 2. Create with the count you checked.
op, err := c.StartBulkOperation(ctx, api.CreateBulkOperationRequest{
    Action:        "terminate",
    Filter:        &filter,
    Reason:        "incident 4411: bad deploy",
    RequestID:     "incident-4411-terminate-charge", // same ID = same operation on retry
    ExpectedCount: &prev.Count,
})
if err != nil {
    return err // 409 means the count changed: preview again
}
fmt.Println("operation", op.Operation.ID, "items:", op.Operation.Total)
```

Signal all runs with the tag `customer=acme`.

```go
expected := prev.Count // from a preview with the same filter
op, err := c.StartBulkOperation(ctx, api.CreateBulkOperationRequest{
    Action:        "signal",
    Filter:        &api.RunFilter{Tags: map[string]string{"customer": "acme"}},
    Reason:        "acme asked for a pause",
    RequestID:     "acme-pause-2026-11-27",
    ExpectedCount: &expected,
    Signal: &api.BulkSignal{
        Name:    "pause",
        Payload: json.RawMessage(`{"until":"monday"}`),
    },
})
```

Find the runs of one backfill, to check or cancel them. Use search, not a bulk operation.

```text
GET /api/v1/namespaces/billing/workflows?tag.sutra.backfill=b3c1f0a2&status=RUNNING&count=true
```

### Bulk API routes

| Route | Role | What it does |
|---|---|---|
| `POST .../bulk-operations/preview` | admin | Count and first 20 runs. Writes nothing. |
| `POST .../bulk-operations` | admin | Create the operation |
| `GET .../bulk-operations/{id}` | read | Progress |
| `GET .../bulk-operations/{id}/items?status=SKIPPED` | read | One line per run, with its result and error |
| `POST .../bulk-operations/{id}/cancel` | admin | Stop the operation |

Full request and response fields are in [HTTP API: Bulk operations](../reference/http-api.md#bulk-operations).

### Bulk failure cases

| Case | What happens |
|---|---|
| `expected_count` is missing with a filter | `400 BAD_REQUEST` |
| The live count differs from `expected_count` | `409 CONFLICT`. Nothing is created. Preview again. |
| More runs match than `max_runs` | `409 CONFLICT`. Nothing is created. |
| Both `filter` and `run_ids`, or neither | `400 BAD_REQUEST` |
| `run_ids` has more than 1000 IDs | `400 BAD_REQUEST` |
| A run closed after the snapshot | That item is `SKIPPED` ("run already closed") |
| A run ID that does not exist | That item is `SKIPPED` ("run not found") |
| Another error, three times in a row | That item is `FAILED`. The `error` field says why. |
| A server replica is killed in the middle | Other replicas finish the work. Nothing is done twice. |

## Test results

Tested with Docker and a load test (L14).

- **Bulk terminate of 20,000 runs**, with one server killed in the middle: about 903 items per second. 0 runs done twice, 0 runs missed.
- **Search on 200,000 runs**: p50 about 1 ms, p99 under 15 ms.
- **Search on 3 million runs** (store test): page median about 3 ms or less for most filters. Counting can take longer, for example about 1.8 s for a tag filter that matches 60,000 runs.

Full results: [search and bulk test run](../testing/results/2026-11-27-search-bulk.md).

## Limits

| Limit | Value |
|---|---|
| Page size (`limit`) | 1 to 1000, default 100 |
| Counted runs (`count`) | up to 100,000, then `100000+` |
| Bulk `max_runs` | default 10,000, at most 100,000 |
| Bulk `rate` | default 50 per second, at most 1000 per second for all replicas |
| Bulk `run_ids` | up to 1000 IDs |
| Bulk `reason` | up to 1000 characters |
| Tries per item | 3 for a failing item, then `FAILED` |

## See also

- [Tags, search and live state](tags-search-state.md): how to add tags to runs
- [Schedules: backfill](schedules.md#backfill): backfill runs carry the tag `sutra.backfill`
- [HTTP API](../reference/http-api.md): full search and bulk routes
- [Metrics](../reference/metrics.md): `sutra_bulk_items_total` counts finished items
