# Sutra docs

Start here. Every page is in simple English. If something is unclear, fix the doc in the same change as the code.

Start with the [Docker quickstart](../README.md), [Go SDK](../sdk/README.md), or [deployment guide](guides/self-hosting.md).

## Design
- [Architecture](ARCHITECTURE.md): the full design and why
- [Decisions](decisions/): short records of the important choices, for example [0004 retention by archive and delete](decisions/0004-retention-by-archive-and-delete.md), and [0005 event history in the state transaction](decisions/0005-event-history-in-the-state-transaction.md)
- [0006 namespace limits](decisions/0006-namespace-limits.md) and [0007 restore-safe payload cleanup](decisions/0007-restore-safe-payload-cleanup.md)
- [Changelog](CHANGELOG.md)

## Concepts (how it works)
Written as each feature is built. Status shows the build phase.

| Page | Status |
|---|---|
| [Workflows and the step journal](concepts/workflows-and-journal.md) | Done (Phase 1) |
| [Activities: retries, timeouts, heartbeats](concepts/activities.md) | Done (Phase 1) |
| [Task queues, workers and leases](concepts/queues-workers-leases.md) | Done (Phase 1) |
| [Timers](concepts/timers.md) | Done (Phase 1) |
| [Signals](concepts/signals.md) | Done (Phase 1) |
| [Select and cancel scopes](concepts/select-and-cancel.md) | Done (Phase 2) |
| [Child workflows](concepts/child-workflows.md) | Done (Phase 2) |
| [Cancel, terminate, continue-as-new](concepts/cancel-terminate-continue-as-new.md) | Done (Phase 2) |
| [Versioning and BLOCKED runs](concepts/versioning-and-blocked.md) | Done (Phase 2) |
| [Tags, search and live state](concepts/tags-search-state.md) | Done (Phase 2) |
| [Concurrency groups and queue limits](concepts/concurrency-and-queue-limits.md) | Done (Phase 2) |
| [Payloads and GCS](concepts/payloads-and-gcs.md) | Done (Phase 2) |
| [Schedules](concepts/schedules.md) | Done (Phase 3) |
| [Auth and namespaces](concepts/auth-and-namespaces.md) | Done (Phase 3) |
| [Retention and archive](concepts/retention-and-archive.md) | Done (Phase 3) |
| [Event history](concepts/event-history.md) | Done |
| [Usage](concepts/usage.md) | Done |
| [Signal-with-start](concepts/signal-with-start.md) | Done |
| [Timeouts and deadlines](concepts/timeouts-and-deadlines.md) | Done |
| [Search and bulk operations](concepts/search-and-bulk-operations.md) | Done |
| [Health and supervision](concepts/health-and-supervision.md) | Done |
| [Namespace limits](concepts/namespace-limits.md) | Done |
| [Payload cleanup (restore-safe)](concepts/payload-cleanup.md) | Done |

## Guides (how to do things)
| Page | Status |
|---|---|
| [Getting started (run locally, first workflow)](guides/getting-started.md) | Done (Phase 1) |
| [Writing workflows (rules and patterns)](guides/writing-workflows.md) | Done (Phase 1) |
| [Moving from Temporal](guides/moving-from-temporal.md) | Done (Phase 2) |
| Deploying on GKE | Phase 3 (in progress) |
| [Operating: alerts, BLOCKED runs, backlogs](guides/operating.md) | Done (Phase 3) |
| [Replay testing](guides/replay-testing.md) | Done |
| [Restore runbook (database and payload files)](guides/restore-runbook.md) | Done |

## Reference
- [Folder structure](reference/folder-structure.md)
- [HTTP API](reference/http-api.md): Done (Phase 3)
- [Settings / env vars](reference/settings.md): Done (Phase 3)
- [Database tables](reference/database.md): Done (Phase 3)
- [Metrics and alerts](reference/metrics.md): Done (Phase 3)

## Testing
- [Test plan](testing/README.md): what we test and how
- Local results: saved output of each e2e and load run
