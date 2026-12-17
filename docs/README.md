# All pages

New here? Read [How Sutra works](guides/how-sutra-works.md), then [run it in five minutes](guides/getting-started.md).

## Learn it

- [How Sutra works](guides/how-sutra-works.md): the idea, with demos you can break
- [Run Sutra in five minutes](guides/getting-started.md): only Docker needed
- [Tutorial](guides/tutorial.md): build an order app, then kill the worker
- [When to use Sutra](guides/when-to-use-sutra.md): compared with Temporal, DBOS, Hatchet and River
- [Benchmarks and recovery](performance.md) with measured load limits and restart times
- [Common questions](guides/faq.md) and the [glossary](glossary.md)

## Build with it

| I want to… | Read |
| --- | --- |
| Copy a working pattern | [Recipes](guides/recipes.md) |
| Know the rules of workflow code | [Writing workflows](guides/writing-workflows.md) |
| Connect my own API and worker | [Add Sutra to a Go service](guides/service-integration.md) |
| Recover an order after stopping the worker | [Recovery walkthrough](guides/recovery.md) |
| Handle duplicate approvals | [Approval webhooks](guides/webhooks.md) |
| Retry a lost carrier response | [Safe shipping retries](guides/shipping.md) |
| Call an outside service and retry it | [Activities](concepts/activities.md) |
| Wait minutes, days or months | [Timers](concepts/timers.md) |
| Wait for a person or an event | [Signals](concepts/signals.md), [signal-with-start](concepts/signal-with-start.md) |
| Take whichever comes first | [Select and cancel](concepts/select-and-cancel.md) |
| Run work on a timetable | [Schedules](concepts/schedules.md) |
| Split a big workflow | [Child workflows](concepts/child-workflows.md) |
| Stop, clean up or start fresh | [Cancel, terminate and continue-as-new](concepts/cancel-terminate-continue-as-new.md) |
| Limit how long things may take | [Timeouts and deadlines](concepts/timeouts-and-deadlines.md) |
| Change code while runs are open | [Versioning](concepts/versioning-and-blocked.md), [replay testing](guides/replay-testing.md) |
| Move from Temporal | [Moving from Temporal](guides/moving-from-temporal.md) |

## Watch it

- [Troubleshooting](guides/troubleshooting.md): start here when something is stuck
- [Event history](concepts/event-history.md): everything that happened to one run
- [Tags, search and live state](concepts/tags-search-state.md), [search and bulk operations](concepts/search-and-bulk-operations.md)
- [Health and supervision](concepts/health-and-supervision.md), [tracing](concepts/tracing.md), [usage](concepts/usage.md)

## Run it in production

- [Production checklist](guides/production-checklist.md)
- [Self-hosting](guides/self-hosting.md) and the [Helm chart](../deploy/helm/sutra/README.md)
- [Operating](guides/operating.md), [upgrades](guides/upgrades.md), [restore runbook](guides/restore-runbook.md)
- [Keys and namespaces](concepts/auth-and-namespaces.md), [namespace limits](concepts/namespace-limits.md)
- [Queues, workers and leases](concepts/queues-workers-leases.md), [concurrency limits](concepts/concurrency-and-queue-limits.md), [sticky workers](concepts/sticky-workers.md)
- [Payloads](concepts/payloads-and-gcs.md), [retention and archive](concepts/retention-and-archive.md), [payload cleanup](concepts/payload-cleanup.md)

## Look it up

- [Go SDK](reference/go-sdk.md), [HTTP API](reference/http-api.md), [settings](reference/settings.md)
- [Metrics and alerts](reference/metrics.md), [database](reference/database.md), [changelog](CHANGELOG.md)

## Understand the design

- [Workflows and the journal](concepts/workflows-and-journal.md), [architecture](ARCHITECTURE.md), [source layout](reference/folder-structure.md)
- [Design decisions](decisions): why Sutra uses only PostgreSQL, plain HTTP and replay
