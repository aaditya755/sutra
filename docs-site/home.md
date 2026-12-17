<div class="sutra-home" markdown="1">
<div class="sutra-hero" markdown="1">
<div markdown="1">
<span class="sutra-label">SUTRA &nbsp; / &nbsp; GO + POSTGRESQL</span>

# Durable workflows for Go { #durable-workflows-for-go-backed-by-postgresql }

Sutra is an open-source workflow engine you host yourself. Write each step in Go. PostgreSQL keeps the history so work can resume after a crash or deploy.

[Run your first workflow](../docs/guides/getting-started.md){ .md-button .md-button--primary }
[Explore the Go example](../docs/guides/service-integration.md){ .md-button }

</div>
<div class="sutra-trace">
<div><span>Order #1050</span><strong>Completed</strong></div>
<ol>
<li>Charge customer<small>Receipt saved</small></li>
<li>Wait for approval<small>Signal received</small></li>
<li>Pause for two seconds<small>Timer fired</small></li>
<li>Ship order<small>Tracking ID returned</small></li>
</ol>
</div>
</div>

<span id="what-you-get"></span>
<span id="is-sutra-right-for-you"></span>

## Choose a path

<div class="sutra-paths" markdown="1">

- **[Build a workflow](../docs/guides/writing-workflows.md)**
  Put API calls in activities, handle retries and wait for signals.
- **[Test recovery](../docs/guides/recovery.md)**
  Stop a worker mid-order and check exactly what ran after it restarted.
- **[Self-host Sutra](../docs/guides/self-hosting.md)**
  Plan PostgreSQL availability, deploy the server and test failover.
- **[Evaluate the trade-offs](../docs/guides/when-to-use-sutra.md)**
  Compare Sutra with Temporal, DBOS, Hatchet and River.
- **[Debug a run](../docs/guides/troubleshooting.md)**
  Trace a delayed job through its queue, worker and event history.
- **[Explore the HTTP API](../docs/reference/http-api.md)**
  Start a workflow, send an approval and query the result.

</div>

[Performance and recovery](../docs/performance.md) · [System architecture](../docs/ARCHITECTURE.md) · [Approval webhooks](../docs/guides/webhooks.md) · [Shipping retries](../docs/guides/shipping.md)

## What happens if the worker stops?

<div class="sutra-lab" data-sutra-lab hidden>
<label for="scenario">Try a failure in this browser simulation</label>
<select id="scenario">
<option value="approval">Worker stops before approval</option>
<option value="retry">Carrier response goes missing</option>
</select>
<div role="status" aria-atomic="true"></div>
<button type="button" class="md-button md-button--primary">Start</button>
</div>

Suppose an order is waiting for approval. The charge receipt is already in the journal. A replacement worker replays the Go function, reads the saved receipt and resumes the wait. Approval can arrive while the worker is offline.

~~~go
// Inside a workflow, wait for an approval and a durable timer.
var approver string
sutra.GetSignalChannel(ctx, "approve").Receive(ctx, &approver)
if err := sutra.Sleep(ctx, 2*time.Second); err != nil {
    return "", err
}
~~~

[Read the complete order example](../examples/hello/main.go) or [learn how replay works](../docs/concepts/workflows-and-journal.md).

!!! warning "Protect external calls"
    A provider can accept a charge before the worker saves its receipt. Use an [idempotency key](../docs/concepts/activities.md) so retries cannot charge the customer twice.

## Follow an order in the console

Open a run to see which step finished, how long it took and what it returned. In the demo below, order #1050 moved from charge to shipment in four seconds.

![Sutra console showing the charge, approval, two-second timer and shipment for order 1050](../docs/console-timeline.png){ loading=lazy }

## Before going live

Sutra is a **public beta**. Match the server and Go SDK versions, [test replay](../docs/guides/replay-testing.md) and [practice restoring PostgreSQL](../docs/guides/restore-runbook.md). The [Mac and Windows benchmark report](../benchmarks/results/2026-12-14-15/report.md) covers recovery drills, load limits and missed targets.

</div>
