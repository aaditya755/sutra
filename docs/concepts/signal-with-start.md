# Signal-with-start

## What it is

**Signal-with-start** means: send a signal to a workflow, and start the workflow first if it is not running yet. Both steps happen in one database transaction. So the signal is never lost between "start" and "signal".

Two words to know:
- **Run**: one execution of a workflow. A workflow ID can have many runs over time, but only one open run at a time.
- **Transaction**: a group of database writes that all happen together, or none do.

Use it when you do not know whether the workflow exists yet. For example, a "new order" event may arrive before the order workflow has started.

## How to use it

With the Go SDK:

```go
run, err := c.SignalWithStart(ctx,
    sutra.StartOptions{
        ID:    "order-42",     // your workflow ID
        Queue: "orders",       // queue whose workers run the workflow
    },
    "OrderWorkflow",           // workflow type, used only if a run starts
    Order{ID: "42"},           // input, used only if a run starts
    "approve",                 // signal name
    "debaraj",                 // signal payload
)
if err != nil {
    return err
}
fmt.Println(run.RunID, run.Started) // Started is true when this call started the run
```

With curl (route 33 in [HTTP API](../reference/http-api.md#33-signal-with-start)):

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/default/workflows/order-42/signal-with-start \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' \
  -d '{"workflow_type":"OrderWorkflow","queue":"orders",
       "input":{"ID":"42"},"signal_name":"approve","signal_payload":"debaraj",
       "request_id":"approve-42-1"}'
```

What the call does, in order:
1. If a run with this workflow ID is open, deliver the signal to it.
2. If no run is open, check the reuse policy, start a new run, then deliver the signal to it.

The reply is `{"run_id": "...", "started": true|false}`.

### Retries: use a request ID

Set `RequestID` (or `request_id` in curl) when you might retry the call. The same request ID always gives the same result:
- A retry finds the signal that the first call stored.
- It returns the same run, even if that run has closed since.
- The signal is never delivered twice.

If you leave it empty, the SDK makes one for its own retries inside a single call. If your own code retries later, pass the same ID yourself.

### Concurrent callers

Many callers can send to the same workflow ID at the same time:
- At most one run starts. A unique index on open runs blocks the others. The losing caller tries once more, and then it signals the run that was started.
- Every signal is delivered once.

Example: 50 callers hit `order-42` together. One run starts. All 50 signals reach it.

### Queued runs

If the run is `QUEUED` (it waits for a concurrency slot), the signal is kept. It is delivered when the run starts.

## Failure cases

| Case | What happens |
|---|---|
| Name is `sutra.cancel` | `400 BAD_REQUEST`. That name is reserved for cancel. |
| Missing `workflow_type`, `queue` or `signal_name` | `400 BAD_REQUEST` |
| Reuse policy is `REJECT_DUPLICATE` and an old run exists | Start is refused, and no signal is sent |
| Two callers race to start | One run starts, the other signals it. No error. |
| The call times out on your side and you retry | Safe if you use the same request ID |
| Negative `execution_timeout` or `run_timeout` | `400 BAD_REQUEST` (see [Timeouts and deadlines](timeouts-and-deadlines.md)) |

## Limits

- The signal payload and input follow the normal payload rules (inline up to 64 KB, bigger values go to GCS). See [Payloads and GCS](payloads-and-gcs.md).
- The reserved name `sutra.cancel` cannot be used.
- Tested: 50 concurrent callers in the end-to-end suite. Load test L11 ran 10,000 calls on 500 workflow IDs at 950 calls per second. It made exactly 500 runs, with 0 lost and 0 repeated signals. See [Testing](../testing/README.md).

## See also

- [Signals](signals.md): how the workflow receives signals.
- [Cancel, terminate, continue-as-new](cancel-terminate-continue-as-new.md)
- [Timeouts and deadlines](timeouts-and-deadlines.md)
