<div align="center">

<img src="web/public/favicon.svg" width="64" alt="">

# Sutra

**Durable workflows for Go, backed by PostgreSQL.**

[![10,605,650 workflows completed across trials. All 36 Mac worker recovery drills passed and all 8,000 Windows restart workflows finished.](docs/benchmark-combined.svg)](#performance-and-recovery)

**117M+ history events** &middot; Independent Mac and Windows trials, 14–15 December 2026 &middot; [Benchmark report](benchmarks/results/2026-12-14-15/report.md)

An open-source, self-hosted workflow engine with retries, timers, signals, schedules and a web console.

[![CI](https://github.com/debrajrout/sutra/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/debrajrout/sutra/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/debrajrout/sutra/sdk.svg)](https://pkg.go.dev/github.com/debrajrout/sutra/sdk)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

[Quickstart](#run-your-first-workflow) · [How it works](https://debrajrout.github.io/sutra/guides/how-sutra-works/) · [Tutorial](docs/guides/tutorial.md) · [Recipes](docs/guides/recipes.md) · [Integrate your service](docs/guides/service-integration.md) · [Documentation](https://debrajrout.github.io/sutra/) · [Go SDK](sdk/README.md) · [HTTP API](docs/reference/http-api.md) · [Releases](https://github.com/debrajrout/sutra/releases) · [Roadmap](ROADMAP.md) · [Discussions](https://github.com/debrajrout/sutra/discussions)

[Try the browser simulation](https://debrajrout.github.io/sutra/#what-happens-if-the-worker-stops) · [Restart a real worker](#restart-a-real-worker) · [Good first issues](https://github.com/debrajrout/sutra/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22)

</div>

Write a workflow in Go. Restart the worker while it waits for approval. Sutra uses the history in PostgreSQL to pick up where it left off. Follow each step in the built-in console.

![Sutra timeline for order-1050 showing Charge, approve, timer and Ship completed in four seconds](docs/console-timeline.png)

<details>
<summary><strong>Tour the console</strong> · Find a run and inspect a payment</summary>

### Find a run

Filter by status, workflow type or queue. In this demo, order-1047 failed, order-1049 is waiting for approval and order-1050 completed.

![Workflows list showing completed, running and failed orders in the orders queue](docs/console-workflows.png)

### Inspect a payment

Open order-1050 and expand **Charge**. The first attempt took 427 ms. Compare the order ID and amount with the receipt the activity returned.

![Expanded Charge activity showing the ten-second attempt timeout, order input and receipt output](docs/console-details.png)

</details>

## What happens when a worker restarts?

An order has been charged and is waiting for approval. You deploy a new worker. **Does the customer get charged again?**

Sutra records the result of the charge in PostgreSQL. When the new worker replays the workflow, it reads the recorded receipt and continues waiting for approval. If the payment went through but the worker crashed *before* saving the receipt, the charge can retry. Use the order ID as an idempotency key with your payment provider.

![Charge an order, receive approval, wait two seconds, then ship it](docs/order-flow.svg)

Your Go application runs the workers. One Sutra binary serves the API and web console. You can run the whole example locally with Docker.

> [!NOTE]
> **Public beta** · Keep the server and SDK on matching versions. Test replay, recovery and capacity with your workload before running critical jobs. Use a [highly available PostgreSQL](docs/guides/self-hosting.md#production-database) in production. [Compatibility policy](docs/guides/upgrades.md)

## Restart a real worker

![Illustration of an order approved while its worker is down, then shipped on the same run](docs/worker-recovery.gif)

From a checkout of the current main branch with Python 3.10+ and Docker Compose v2, run

```sh
python3 examples/orders/restart.py
```

Use `py -3` instead of `python3` on Windows. The first build downloads the Go toolchain image. The script submits the same order twice, kills the worker, approves the order while the worker is offline and restarts it. Look for the same run ID and `TRK-demo`. It removes its temporary Compose stack and database on exit. Shipping is simulated. Real external writes still need idempotency keys.

[Follow the manual walkthrough](docs/guides/service-integration.md) to inspect each step yourself.

## When to use Sutra

Use Sutra for Go processes that have several steps and must finish: order fulfillment, payments with refunds, customer onboarding, document processing or anything that waits for an approval.

Choose another tool if you need several SDK languages, a managed cloud service or only a simple job queue. [Compare Sutra with Temporal, DBOS, Hatchet and River](docs/guides/when-to-use-sutra.md).

## Run your first workflow

Use **Docker Compose v2** with Linux amd64 containers. The demo includes a Go worker, simulates payment and shipping, and sends its own approval signal. You don't need Go or a cloud account.

Using another architecture? [Build from source](#build-from-source). Working offline? [Use the release bundle](#offline-installation).

### Quickstart with published images

In an empty directory, download the [beta.5 Compose file](https://github.com/debrajrout/sutra/blob/e07b68382edc2037e57503fa191bb91b7990a6db/compose.release.yaml). Review it before starting the stack. It pins all three images by digest.

The copy in the beta.5 source tag still refers to beta.4 images. In Windows PowerShell, use `curl.exe` in place of `curl`.

```sh
curl -fsSL https://raw.githubusercontent.com/debrajrout/sutra/e07b68382edc2037e57503fa191bb91b7990a6db/compose.release.yaml -o compose.yaml
docker compose up -d --wait
docker compose run --rm hello
```

### Check the result

The worker runs one order and exits. Look for a receipt, the approver and a tracking number in the output.

```text
started order-... ...
result: receipt-order-...-499 approved by demo, shipped TRK-order-...
```

1. Open the [local console](http://localhost:7233/sutra-con/console) and enter `sutra_local_dev_admin_key`. Keep this demo key local.
2. Select the `default` namespace and search for the printed order ID.
3. Follow the charge, approval, timer and shipment in the timeline. The [built-in guide](http://localhost:7233/sutra-con/guide) explains each event.

**Run another order** with `docker compose run --rm hello`. **Stop the stack** with `docker compose down`. The named database volume keeps your history.

The server listens on loopback. If port 7233 is busy, set `SUTRA_PORT` before starting Compose and use that port in the console URL. [Troubleshoot startup](docs/guides/troubleshooting.md)

### Offline installation

<details>
<summary>Load the Linux amd64 images from a release bundle</summary>

From the [beta release](https://github.com/debrajrout/sutra/releases/tag/v0.1.0-beta.5), download the two archives below and `SHA256SUMS` into one directory. Use the GitHub CLI online to verify the signed checksum list before going offline. In a Linux shell, verify that both archives report `OK` before extracting them.

```sh
gh attestation verify SHA256SUMS --repo debrajrout/sutra \
  --signer-workflow debrajrout/sutra/.github/workflows/release-checksums.yml \
  --predicate-type https://github.com/debrajrout/sutra/release-checksums/v1
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf sutra-0.1.0-beta.5.tar.gz
docker load -i sutra-0.1.0-beta.5-linux-amd64.tar
cd sutra-0.1.0-beta.5
docker compose up -d --no-build --pull never --wait
docker compose run --rm --no-deps --pull never hello
```

The bundle contains the server, demo worker and PostgreSQL 17. Docker Desktop must be in Linux container mode.

</details>

### Build from source

<details>
<summary>Build the demo from a local checkout with Docker Compose</summary>

```sh
git clone https://github.com/debrajrout/sutra.git
cd sutra
docker compose --profile demo build
docker compose up -d --wait
docker compose run --rm hello
```

</details>

## Integrate Sutra into your service

Follow the [Go service integration guide](docs/guides/service-integration.md) to run a separate API and worker, send an approval while the worker is offline and verify the result after restart.

[Runnable order service](examples/orders/) · [Feature guide](docs/guides/service-integration.md#feature-guide) · [Safe deployments](docs/guides/service-integration.md#deploy-changes) · [Integration tests](docs/guides/service-integration.md#test-and-troubleshoot)

## Use Sutra with an AI assistant

[Set up the optional MCP server](mcp/README.md) to get Go examples offline or inspect a queue from your editor. A scoped read-only key lets you ask questions like "Which orders are waiting to retry?" The server runs locally over stdio and cannot start or cancel workflows.

## Try a workflow pattern

[Run five Go examples](examples/patterns/) against a local server. Recover a lost payment receipt, retry a webhook, release inventory after a decline, review a draft or process CSV files in parallel. Each example checks its own result and uses local fixtures.

## Write a workflow

Install the SDK in a Go 1.26 module.

```sh
go get github.com/debrajrout/sutra/sdk@v0.1.0-beta.5
```

A workflow coordinates steps. Activities perform I/O. This excerpt from the [runnable example](examples/hello/main.go) waits for a recorded activity result and a signal before continuing.

```go
receipt, err := sutra.ExecuteActivity[string](ctx, "Charge", o, opts).Get(ctx)
if err != nil {
    return "", err
}
var approver string
sutra.GetSignalChannel(ctx, "approve").Receive(ctx, &approver)
sutra.Sleep(ctx, 2*time.Second) // The timer survives worker restarts.

tracking, err := sutra.ExecuteActivity[string](ctx, "Ship", o.ID, opts).Get(ctx)
```

Run `go run ./examples/hello` from the checkout against the default local server. See [writing workflows](docs/guides/writing-workflows.md) for timers, cancellation and retries.

## How it works

```mermaid
flowchart LR
    App[Go client or HTTP caller] --> Server[Sutra server]
    Browser[Browser] --> Server
    Worker[Go workers] -->|Poll and complete| Server
    Server --> DB[(PostgreSQL)]
    Server -. Optional payloads and archives .-> GCS[Cloud Storage]
```

| Mechanism | What to design for |
| --- | --- |
| [Journal replay](docs/concepts/workflows-and-journal.md) | Keep commands deterministic. Use version markers and test existing histories before changing workflow logic. |
| [Leases and recovery](docs/concepts/queues-workers-leases.md) | An expired task can be reassigned. Late completions are fenced. External effects can repeat, so use idempotency keys. |
| [Sticky workers](docs/concepts/sticky-workers.md) | Optional in-memory state reduces replay work. Worker loss or eviction can require full replay. |
| [Database availability](docs/guides/self-hosting.md#production-database) | Workflows stop while PostgreSQL is down. In production, use a highly available PostgreSQL with synchronous replication, backups and a tested failover. |
| [Storage](docs/concepts/payloads-and-gcs.md) | PostgreSQL-only mode keeps payloads inline and disables archival. Native offload and archival require GCS. |
| [Namespace limits](docs/concepts/namespace-limits.md) | Bound resource use and monitor backlog, database connections and disk growth. |

Sutra targets Go teams operating a single cluster. It has no built-in cross-region replication. Temporal histories and workers require a migration plan. See [moving from Temporal](docs/guides/moving-from-temporal.md).

## Performance and recovery

**Endurance limit.** In a separate [pre-beta.4 VM trial](https://github.com/debrajrout/sutra/blob/main/docs/testing/results/2026-12-22-vm-endurance-progress.md), the queue grew after 43.5 hours. The run stopped early with 48,905 unfinished workflows. The shorter trials below do not establish sustained throughput.

Sutra completed **10,605,650 workflows across 1,161 phases** in independent Mac and Windows trials. The tests recorded at least **117,251,164 history events**. These totals span fresh databases and different configurations.

| Recovery test | What happened |
|---|---|
| Mac · all four workers stopped | **36/36 drills passed.** All 600 activities per drill reached a second attempt in 3.5 seconds at the median and 4.7 seconds in the slowest drill. |
| Windows · Sutra and PostgreSQL restarted in separate trials | **8,000/8,000 workflows completed.** The driver reported zero lost, stuck or failed workflows in those two trials. |

The Windows restart trials recorded 63 activity retries. Use idempotency keys to prevent repeated external actions. [Try worker recovery yourself](docs/guides/service-integration.md).

The Mac completed 5,253,000 workflows, including 564,000 in nine phases that missed their steady-load checks. Windows completed 5,352,650 workflows. Event counts were available for 992 of the 1,161 phases.

[Combined report and verification steps](benchmarks/results/2026-12-14-15/report.md) &middot; [Mac phase data](benchmarks/results/2026-12-14-15/mac.csv) &middot; [Windows phase data](benchmarks/results/v0.1.0-beta.2/phases.csv)

### Sustained throughput on Windows

Sutra beta.2, PostgreSQL and the load generator shared Docker Desktop's 5.79 GiB of memory on a Ryzen 5 5600H laptop.

| Test | What we measured |
|---|---|
| Sustained load | **24 workflows/s** with three activities each. Two 30-minute windows completed 86,400 workflows. |
| Latency under load | **86 ms p99 at 30/s** in a 45-second step. At an offered 40/s, p99 climbed to 3.07 s and the target was missed. |
| Waiting workflows | **100,000 timers parked** in one database. The separate 100/s throughput probe missed its target. |

The planned 48-hour run ended early. The totals exclude unfinished batches and three unsuccessful probe phases.

[Windows report and charts](benchmarks/results/v0.1.0-beta.2/report.md) &middot; [Reproduce the Windows tests](benchmarks/README.md)

## Operate and contribute

- **Deploy** with the [Linux or Kubernetes guide](docs/guides/self-hosting.md) and [Helm chart](deploy/helm/sutra). Provide a dedicated database, private credentials and TLS.
- **Operate** with the [runbook](docs/guides/operating.md), [metrics](docs/reference/metrics.md) and [restore drill](docs/guides/restore-runbook.md).
- **Develop** with the [contributor guide](CONTRIBUTING.md), [test plan](docs/testing/README.md) and [architecture](docs/ARCHITECTURE.md).
- **Get help** in [Discussions](https://github.com/debrajrout/sutra/discussions), [report a bug](https://github.com/debrajrout/sutra/issues/new?template=bug.yml), or read the [support guide](SUPPORT.md). Use [private reporting](SECURITY.md) for vulnerabilities.
- **Participate** under the [code of conduct](CODE_OF_CONDUCT.md). See [governance](GOVERNANCE.md) and the [changelog](docs/CHANGELOG.md).

## License

Sutra is licensed under [Apache License 2.0](LICENSE).
