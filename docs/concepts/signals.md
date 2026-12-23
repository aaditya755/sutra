# Signals

## What it is

A **signal** is a message you send to a running workflow. For example, "approved" or "pause". The workflow waits for the signal and then continues.

Each run has its own **mailbox**. Sutra keeps every signal until the workflow receives it. A signal is received **exactly once**.

Send a few messages while the workflow is busy:

<!-- demo: signal -->

## How to use it

Send a signal from any service:

```go
err := c.SignalWorkflow(ctx, "order-42", "approve", "debaraj")
```

The payload can be any value that can be turned into JSON. Pass `nil` for no payload.

Receive it in the workflow:

```go
func OrderWorkflow(ctx sutra.Context, o Order) (string, error) {
    receipt, err := sutra.ExecuteActivity[string](ctx, "Charge", o,
        sutra.ActivityOptions{StartToClose: 30 * time.Second}).Get(ctx)
    if err != nil {
        return "", err
    }

    var approver string
    sutra.GetSignalChannel(ctx, "approve").Receive(ctx, &approver) // waits here

    return receipt + " approved by " + approver, nil
}
```

- `GetSignalChannel(ctx, name)` gives the channel for one signal name.
- `Receive(ctx, &out)` waits for the next signal on that channel and decodes the payload into `out`. Pass `nil` for `out` if you do not need the payload.
- Signal names are plain strings. Nothing needs to be registered first.

### ReceiveAsync

`ReceiveAsync(&out)` takes a signal only if one is waiting. It never blocks. It returns `true` if it took one. Use it to drain a batch of signals:

```go
var v int
for sutra.GetSignalChannel(ctx, "add").ReceiveAsync(&v) {
    total += v
}
```

### Select

Wait for a signal **or** something else, such as an activity or a timer, with `Select`:

```go
sutra.NewSelector(ctx).
    AddFuture(timer, func() { out = "timer" }).
    AddReceive(sutra.GetSignalChannel(ctx, "go"), func(ch sutra.SignalChannel) {
        ch.Receive(ctx, nil) // take the signal
        out = "signal"
    }).
    Select(ctx)
```

The first ready case wins. See [Select and cancel scopes](select-and-cancel.md).

### When a signal gets its place in the journal

A signal does not get a seq when it is sent. It gets a seq when the workflow **receives** it. Then it becomes a `signal` step in the journal. So the order of your `Receive` calls is what is recorded. Signals stay in the mailbox until then.

### Order

Signals with the same name are received **in the order they were sent**. Sutra gives each signal an increasing ID. `Receive` always takes the oldest one that has not been received yet.

Example: the client sends `item` with 1, then 2, then 3. Three `Receive` calls get 1, 2, 3, in that order.

### Reserved name

`sutra.cancel` is reserved. It is how a workflow cancel is delivered (see [Cancel, terminate and continue-as-new](cancel-terminate-continue-as-new.md)). Sending it yourself returns `BAD_REQUEST`.

### Exactly once

When the workflow receives a signal, Sutra marks it as used in the same database transaction that saves the journal step. So:
- A signal is never given to two receivers.
- A replay does not receive the same signal again. The journal already has its value.

### Duplicate sends (request ID)

Each signal request can carry a `request_id`. If the same run gets the same `request_id` again, Sutra stores it only once.

The Go client does this for you. Each `SignalWorkflow` call gets its own request ID, and the retries of that call use the same ID. So a network retry does **not** send the signal twice. Two separate `SignalWorkflow` calls are two signals.

If you call the HTTP API yourself and you want safe retries, send the same `request_id` on each retry. See [HTTP API](../reference/http-api.md).

## On failure

| What happens | Result |
|---|---|
| Signal sent before the workflow waits for it | Kept in the mailbox until `Receive` takes it |
| Signal sent to a run that is not open (done, failed, or never started) | `NOT_FOUND` error (HTTP 404). Nothing is stored. |
| Signal with an empty name | `BAD_REQUEST` error (HTTP 400) |
| Retried signal call with the same `request_id` | Stored once. The retry gets a success reply. |
| Run finishes with signals never received | The signals stay in the database. They never go to another run. |
| Server or database down during a send | The Go client retries for up to 2 minutes. A signal is stored in one transaction, so it is either stored or not. |

## Limits

- A workflow that only waits for a signal uses no memory while it waits.
- The request body is limited to about 10 MB (`SUTRA_PAYLOAD_MAX`). Keep payloads small, and send an ID if the data is large.
- You can list every signal a run received, oldest first, with `GET .../workflows/{wid}/signals` (route 24 in the [HTTP API](../reference/http-api.md)).
- If the workflow might not exist yet, use [signal-with-start](signal-with-start.md) to start the run and send the signal in one step.
- A signal sent to a `QUEUED` run waits in the mailbox until the run starts.

## Send and start in one step

If the workflow might not exist yet, use signal-with-start. It starts the run if needed and sends the signal, in one step. See [Signal-with-start](signal-with-start.md).

## See also

- [Workflows and the step journal](workflows-and-journal.md)
- [Timers](timers.md)
- [Select and cancel scopes](select-and-cancel.md)
- [HTTP API](../reference/http-api.md): the `signals` route
