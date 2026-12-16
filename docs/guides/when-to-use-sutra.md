# When to use Sutra

Sutra is one of several ways to run work that must survive a crash. This page helps you pick one. Facts about other projects come from their own documentation, checked on 16 December 2026. Follow the links for their current state.

## Choose Sutra when

- Your services are written in Go.
- A process has several steps and may wait for minutes, days or an approval. Examples are order fulfillment, payments with refunds, customer onboarding and document processing.
- You want a separate workflow server with a web console, and PostgreSQL as its only required dependency.
- You can run a beta, and you will test recovery and capacity with your own workload.

## Choose something else when

- You need SDKs for several languages, a managed cloud service or a long production record.
- You need replication across regions. Sutra runs in a single cluster.
- You only need background jobs with retries. A job queue is simpler.
- You need more throughput than one PostgreSQL database can give you. See the [benchmark report](../../benchmarks/results/2026-12-14-15/report.md) for measured results and missed targets.

## Compare the options

| Project | How it runs | Languages | Consider it when |
| --- | --- | --- | --- |
| **Sutra** | One server binary and PostgreSQL. Your workers connect over HTTP. | Go SDK and an HTTP API | You want workflows and a console for Go services, with few parts to operate. |
| [Temporal](https://github.com/temporalio/temporal) | A workflow server with [PostgreSQL, MySQL, Cassandra or SQLite](https://docs.temporal.io/temporal-service/persistence), or a managed cloud | Go, Java, Python, TypeScript, .NET and more | You need a mature platform, many languages or very large scale. |
| [DBOS Transact](https://github.com/dbos-inc/dbos-transact-golang) | A library inside your Go program, with state in PostgreSQL | Go, and separate libraries for other languages | You want durable steps without running a workflow server. |
| [Hatchet](https://github.com/hatchet-dev/hatchet) | A self-hosted platform or a managed cloud | Python, TypeScript, Go and Ruby | You want task queues, DAGs and durable tasks in one platform. |
| [River](https://github.com/riverqueue/river) | A job queue library on PostgreSQL or SQLite | Go, with clients for other languages | You need fast background jobs that commit with your own database transaction. |

## Sutra and Temporal

Sutra borrows Temporal's model: deterministic workflows, activities, signals, timers and replay. The main differences are:

- Sutra has one server binary and stores state only in PostgreSQL. Search uses the same database.
- Sutra has no query or update calls. A workflow publishes its state with `SetState`, and your API reads it.
- Sutra has one SDK, for Go. Temporal has a larger feature set, community and production record.
- Temporal histories cannot be imported. Plan to finish old runs on Temporal and start new runs on Sutra.

See [Moving from Temporal](moving-from-temporal.md) for a call-by-call mapping.

## Know the limits first

- Activities can run more than once after a crash. Use [idempotency keys](../concepts/activities.md) for payments, emails and other external effects. This applies to every engine that retries external work.
- Without a Cloud Storage bucket, closed runs stay in PostgreSQL and the database keeps growing. Plan disk space for this.
- Production needs a [highly available PostgreSQL](self-hosting.md#production-database), because workflows stop while the database is down.

## Try it

[Run an order workflow with Docker](getting-started.md), then [stop the worker and watch it recover](service-integration.md).
