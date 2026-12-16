# Durable workflows for Go, backed by PostgreSQL

Sutra is an open-source, self-hosted **durable workflow engine**. You write a workflow as ordinary Go code. Sutra saves each step in PostgreSQL, so the workflow continues from its last saved step after a crash, deploy or restart.

[Run your first workflow](../docs/guides/getting-started.md){ .md-button .md-button--primary } [Add it to a Go service](../docs/guides/service-integration.md){ .md-button }

```go
receipt, err := sutra.ExecuteActivity[string](../docs/ctx, "Charge", o, opts).Get(ctx)
if err != nil {
    return "", err
}
var approver string
sutra.GetSignalChannel(ctx, "approve").Receive(ctx, &approver) // Waits for hours or days.
sutra.Sleep(ctx, 2*time.Second)                                // Survives worker restarts.

tracking, err := sutra.ExecuteActivity[string](../docs/ctx, "Ship", o.ID, opts).Get(ctx)
```

## What you get

- **[Retries and timeouts](../docs/concepts/activities.md)** for calls to payment providers, APIs and other services.
- **[Durable timers](../docs/concepts/timers.md) and [cron schedules](../docs/concepts/schedules.md)** stored in PostgreSQL.
- **[Signals](../docs/concepts/signals.md)** for approvals and other events that arrive while a workflow waits.
- **[Child workflows](../docs/concepts/child-workflows.md), [versioning](../docs/concepts/versioning-and-blocked.md) and [replay tests](../docs/guides/replay-testing.md)** for workflows that grow and change.
- **A built-in web console** to search runs, follow each step and retry failures.

You run one Go binary and PostgreSQL. Cloud Storage is optional, for large payloads and archives.

![Sutra console timeline showing an order workflow: charge, approval, timer and shipping](../docs/console-timeline.png)

## Is Sutra right for you?

Sutra suits Go teams that want durable workflows on a PostgreSQL database they already know how to run. It is a **public beta** with a Go SDK and an HTTP API. If you need several languages or a managed cloud service, another tool will fit better. [Compare Sutra with Temporal, DBOS, Hatchet and River](../docs/guides/when-to-use-sutra.md).

