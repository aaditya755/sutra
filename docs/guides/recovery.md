# Test workflow recovery after a worker restart

Use the runnable order service to answer two questions. Can the API accept an approval while the worker is offline? When the worker returns, does it finish the original order?

## Prepare a local order

Follow [steps 1 through 3 of the service walkthrough](service-integration.md#run-the-example). Keep the API, worker and client in separate terminals. Use the same client shell throughout so the variables `base` and `id` still refer to the order.

In terminal C, check the order and save its run ID.

```sh
curl -fsS "$base/$id"
```

Wait for `awaiting approval` before stopping the worker. The demo has a ten-minute approval deadline. If it expires, start the exercise with a new ID.

## Stop the worker and send approval

Press Ctrl+C in terminal B. Leave the API, Sutra server and PostgreSQL running. In terminal C, send the signal once.

```sh
curl -i -X POST "$base/$id/approve"
curl -fsS "$base/$id"
```

HTTP 202 means the service accepted the approval. The order still needs a worker to ship it. Open the [local console](http://localhost:7233/sutra-con/console) and find `order-<id>` in the default namespace. Check the [event history](../concepts/event-history.md) for the signal.

## Restart and verify

In terminal B, from the repository root with the same environment, run the worker again.

```sh
go run ./examples/orders worker
```

Repeat the GET in terminal C. Compare the result with your original run.

| Check | Expected result | If it differs |
| --- | --- | --- |
| Run ID | Same as before shutdown | Confirm the API and console use the same namespace and order ID. |
| Status | `COMPLETED` | If still running, check the worker queue and [pending tasks](troubleshooting.md). |
| Result | `TRK-` followed by the order ID | An expired or declined result means the workflow ended without shipping. Check the approval deadline. |

The last published state can still say `shipping`. Use the final status and result to confirm completion.

## How replay works in the charge example

The [hello workflow](../../examples/hello/main.go) adds a simulated charge before approval. This diagram follows that variant. The order service you just exercised only waits for approval and ships.

![After a worker stops, the server saves the approval. The next worker replays the recorded charge and proceeds to shipping.](../replay.svg)

<!-- demo: recovery -->

## What this exercise proves

The signal survived a worker outage. The example uses a simulated carrier, so it cannot establish how a real carrier handles duplicate requests.

If a carrier accepts a shipment and the worker crashes before recording the result, the activity can run again. Pass a stable idempotency key to a carrier that honours it. Try the [lost response simulation](shipping.md) or see [activity retries](../concepts/activities.md) and the [example implementation](../../examples/orders/workflow.go).

A database outage is a separate failure mode. Before deployment, review the [production database guidance](self-hosting.md#production-database) and run a [restore drill](restore-runbook.md).
