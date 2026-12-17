# Sutra documentation

Start with a [local order](guides/getting-started.md). For an existing app, follow [Integrate Sutra into a Go service](guides/service-integration.md). Jump to the [feature guide](guides/service-integration.md#feature-guide) or open the [runnable API and worker](../examples/orders/).

## Choose a path

| I want to… | Read in order |
| --- | --- |
| Integrate an application | [Service walkthrough](guides/service-integration.md) → [SDK installation](../sdk/README.md) → [Workflow patterns](guides/writing-workflows.md) |
| Evaluate the engine | [Architecture](ARCHITECTURE.md) → [Design decisions](decisions/) → [When to use Sutra](guides/when-to-use-sutra.md) → [Differences from Temporal](guides/moving-from-temporal.md) |
| Build a worker | [Hello example](../examples/hello/main.go) → [Queues and leases](concepts/queues-workers-leases.md) → [Activities](concepts/activities.md) → [Timeouts](concepts/timeouts-and-deadlines.md) |
| Change a live workflow | [Step journal](concepts/workflows-and-journal.md) → [Version markers](concepts/versioning-and-blocked.md) → [Replay tests](guides/replay-testing.md) → [Upgrade procedure](guides/upgrades.md) |
| Run a service | [Installation](guides/self-hosting.md) → [Helm](../deploy/helm/sutra/README.md) → [Operations](guides/operating.md) → [Restore drill](guides/restore-runbook.md) |
| Investigate a failure | [Troubleshooting](guides/troubleshooting.md) → [Health](concepts/health-and-supervision.md) → [Event history](concepts/event-history.md) → [Tracing](concepts/tracing.md) |

[Test recovery after a worker restart](guides/recovery.md) using the sample order service.

[Approval webhooks](guides/webhooks.md) · [Shipping retries](guides/shipping.md) · [Performance and recovery](performance.md)

## Workflow patterns

- Wait for [timers](concepts/timers.md) or [signals](concepts/signals.md), [start with a signal](concepts/signal-with-start.md), and [select between events](concepts/select-and-cancel.md).
- Coordinate [child workflows](concepts/child-workflows.md), [schedules](concepts/schedules.md) and [cancellation or continuation](concepts/cancel-terminate-continue-as-new.md).
- Control [concurrency](concepts/concurrency-and-queue-limits.md), enable [sticky workers](concepts/sticky-workers.md) and inspect [usage](concepts/usage.md).
- Organize runs with [tags and state](concepts/tags-search-state.md) and [search or bulk operations](concepts/search-and-bulk-operations.md).

## Data and access

- [Keys and namespaces](concepts/auth-and-namespaces.md) · [Namespace limits](concepts/namespace-limits.md)
- [Payload storage](concepts/payloads-and-gcs.md) · [Retention](concepts/retention-and-archive.md) · [Safe cleanup](concepts/payload-cleanup.md)

## Reference

[HTTP API](reference/http-api.md) · [Settings](reference/settings.md) · [Metrics](reference/metrics.md) · [Database](reference/database.md) · [Source layout](reference/folder-structure.md)

## Project

[Contributing](../CONTRIBUTING.md) · [Testing](testing/README.md) · [Changelog](CHANGELOG.md) · [Support](../SUPPORT.md) · [Security](../SECURITY.md)
