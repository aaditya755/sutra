# Common questions

## The basics

### What is a durable workflow?

It is a function whose progress is saved after every step. If the program stops, the function continues from the last saved step, even on another machine. [See it happen](how-sutra-works.md#try-to-break-it).

### How is this different from a job queue?

A job queue runs one piece of work and retries it. A workflow connects several pieces and remembers where it is between them, for days if needed. If you only send emails in the background, a job queue is simpler. If you charge, wait for approval and then ship, use a workflow.

### How is this different from a cron job?

Cron starts something at a time and forgets about it. Sutra's [schedules](../concepts/schedules.md) also start work at a time, and then every step of that work is saved, retried and visible.

### Is Sutra ready for production?

It is a public beta. It has been tested with crashes, restarts and load, and the [benchmark report](../../benchmarks/results/2026-12-14-15/report.md) includes the targets it missed. Start with work you can afford to check by hand, and use the [production checklist](production-checklist.md).

### What does it cost?

Nothing. Sutra is open source under the Apache 2.0 license. You pay for the machines and the PostgreSQL you run it on.

## Fitting it into your system

### Which languages can I use?

Workflows and workers are written in Go. Any language can start a workflow, send a signal or read the result through the [HTTP API](../reference/http-api.md).

### Do I need Kubernetes?

No. Sutra is one program and a PostgreSQL database. It runs on a single Linux machine, and there is a [Helm chart](../../deploy/helm/sutra/README.md) if you do use Kubernetes.

### Can Sutra use the database I already have?

Yes, give it its own database on the same PostgreSQL server. The tests use PostgreSQL 17. Sutra creates its own tables at startup.

### Do my workers need an open port?

No. Workers call the Sutra server and ask for work. Nothing calls them.

### Do I need Google Cloud?

No. A Cloud Storage bucket is optional. With one, Sutra can move large payloads and old runs out of PostgreSQL. S3 and Azure Blob are not supported yet.

## When things go wrong

### Can a customer be charged twice?

Sutra never repeats a step whose result is saved. There is one gap: the payment went through, and the worker died before it could save the answer. Then Sutra runs the step again. Send the [idempotency key](../concepts/activities.md#idempotency) with the payment, and the provider can ignore the second request.

### What happens if PostgreSQL goes down?

Workflows pause, and starting new ones returns an error. Nothing that was saved is lost. Work continues when the database is back. A [highly available database](self-hosting.md#production-database) keeps that pause short.

### What happens if all my workers are down?

Work waits in the queue. Timers and signals are still recorded. When a worker returns, it picks everything up.

### I changed my workflow and a run is BLOCKED. Did I lose it?

No. The new code does not match the steps that were saved, so Sutra waits instead of guessing. Run code that matches and it continues. The [tutorial](tutorial.md#part-4-change-the-code-while-an-order-waits) walks through this exact case.

### How long can a workflow run?

As long as you like. A waiting workflow is a few rows in PostgreSQL. If it has many steps, let it [start a fresh run](../concepts/cancel-terminate-continue-as-new.md#continue-as-new) now and then, so replay stays quick.

## Choosing

### Should I use Sutra or Temporal?

Temporal is older, larger and supports many languages. Sutra has fewer parts to run and works only with Go workers. The [comparison](when-to-use-sutra.md) covers Temporal, DBOS, Hatchet and River, and says when each is the better choice.

### Where can I ask something else?

In [GitHub Discussions](https://github.com/debrajrout/sutra/discussions). For a bug, [open an issue](https://github.com/debrajrout/sutra/issues).
