# Make a shipping activity safe to retry

The [order worker](../../examples/orders/workflow.go) simulates a carrier. A real provider can create a shipping label and then time out before the worker receives the tracking ID. The next attempt must identify the same shipment.

<!-- demo: shipping -->

## Decide what counts as one shipment

For a single activity, use `sutra.GetActivityInfo(ctx).IdempotencyKey` across attempts. If the same shipment can also be requested by a different workflow run, persist a business key such as the tenant, order and parcel ID. A replacement parcel needs its own key.

## Send the key with the request

Inside `Ship`, replace the simulated return with a call to your carrier. This excerpt assumes a provider that accepts an `Idempotency-Key` header and a JSON body. Keep the endpoint and credentials in the worker configuration.

```go
body, err := json.Marshal(map[string]string{"order_id": id})
if err != nil {
    return "", err
}
req, err := http.NewRequestWithContext(ctx, http.MethodPost,
    carrierURL, bytes.NewReader(body))
if err != nil {
    return "", err
}
req.Header.Set("Content-Type", "application/json")
req.Header.Set("Idempotency-Key", sutra.GetActivityInfo(ctx).IdempotencyKey)
resp, err := client.Do(req)
if err != nil {
    return "", err
}
defer resp.Body.Close()
```

Import `bytes`, `encoding/json` and `net/http`. Use a shared, authenticated HTTP client with a timeout shorter than the activity attempt. Check the response status before decoding a tracking ID. Only return success when the carrier has confirmed the shipment.

## Test the failure window

Use a fake carrier with a persistent map keyed by the request header. Have it save a tracking ID on the first request, then close the connection before sending the response.

| Observation | Expected behaviour |
| --- | --- |
| First request | The carrier creates one label. The activity reports an error. |
| Retry | The same key and body arrive. The carrier returns the saved tracking ID. |
| Workflow history | Multiple attempts can appear. The final result contains one tracking ID. |
| Invalid address | Route the order for correction. Repeating the same invalid payload cannot repair it. |

The demo allows three attempts with a five-second attempt timeout and a one-minute overall activity deadline. Check the carrier's key retention period against the full retry and manual recovery window. If it cannot deduplicate, reconcile by order reference before sending another request.

Read [activity semantics](../concepts/activities.md) and [timeouts](../concepts/timeouts-and-deadlines.md) before adjusting retries.
