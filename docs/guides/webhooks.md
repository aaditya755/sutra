# Turn an approval webhook into a Go workflow

An approval can arrive before your order consumer has started its workflow. When a trusted approval is allowed to create a run, use [signal-with-start](../concepts/signal-with-start.md). PostgreSQL commits the start and the signal together. If only an existing order may be approved, use the ordinary approval endpoint in the [service example](service-integration.md).

## Run the receiver locally

Follow [steps 1 and 2](service-integration.md#run-the-example) to start Sutra and the sample worker. Leave the worker running on `orders-demo`. The request below goes directly to Sutra, so the sample API is optional. In a separate Bash terminal, set the local demo credentials.

```sh
export SUTRA_API_KEY=sutra_local_dev_admin_key
root=http://localhost:7233/api/v1/namespaces/default/workflows
id="hook-$(date +%s)"
approve() {
  curl -fsS -X POST "$root/order-$id/signal-with-start" \
    -H "Authorization: Bearer $SUTRA_API_KEY" \
    -H 'Content-Type: application/json' \
    -d "{\"workflow_type\":\"FulfillOrder\",\"queue\":\"orders-demo\",\"input\":\"$id\",\"signal_name\":\"approve\",\"signal_payload\":true,\"request_id\":\"approval-$id\"}"
}
approve
```

The [worker](../../examples/orders/workflow.go) takes a string order ID and consumes a Boolean approval. Sending the string `"true"` instead of the JSON Boolean `true` changes the payload type.

## Simulate a duplicate delivery

Run the next commands in the **same shell** so the request ID stays fixed.

```sh
approve
curl -fsS "$root/order-$id" -H "Authorization: Bearer $SUTRA_API_KEY"
```

Compare the run IDs from both POSTs. They should match. Check the console for one approval and one completed shipment with tracking ID `TRK-` followed by the order ID. If the order is still running, repeat the GET. A missing worker can leave the signal waiting in PostgreSQL.

## Connect a real provider

1. Verify the webhook signature against the original request bytes and check the provider timestamp before accepting a delivery.
2. Resolve the tenant and order on your server. Never take the namespace, queue or workflow type directly from the webhook.
3. Derive the request ID from the provider and immutable event ID. Reuse it on redelivery. Use a new ID for a distinct event.
4. Acknowledge the provider after Sutra accepts the request. On an ambiguous timeout, retry with the same ID. Keep the [client key](../concepts/auth-and-namespaces.md) on your server.
5. Store the business decision separately if you must reject a second, distinct approval. Request deduplication only covers repeats of the same delivery.

For orders with an existing run, see [how to retry shipping safely](shipping.md).
