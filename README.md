# Sutra

[![CI](https://github.com/debrajrout/sutra/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/debrajrout/sutra/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/debrajrout/sutra/sdk.svg)](https://pkg.go.dev/github.com/debrajrout/sutra/sdk)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

**Durable workflows for Go, backed by PostgreSQL.** Run a job that waits for approval, retries a webhook, or resumes after a worker crashes. Sutra stores progress in PostgreSQL and serves its web console from the same binary. Workers run in your Go application.

[Quickstart](#run-your-first-workflow) · [Documentation](docs/README.md) · [Go SDK](sdk/README.md) · [HTTP API](docs/reference/http-api.md) · [Releases](https://github.com/debrajrout/sutra/releases) · [Roadmap](ROADMAP.md)

> **Public beta** · Use matching server and SDK versions. Validate replay, recovery and capacity with your own workload before putting critical jobs on Sutra. Read the [compatibility policy](docs/guides/upgrades.md).

## Run your first workflow

You need Docker with Compose v2. The example runs the worker for you. It simulates a charge, signals approval, waits on a durable timer and ships the order. No cloud account or Go installation is required.

The source build targets the [beta.2 candidate](docs/CHANGELOG.md). The published
images, offline bundle and SDK install commands below use beta.1 until the new
release is available. When testing from source, use the SDK in this checkout.

### Quickstart with published images

In an empty directory, download the [Compose file](compose.release.yaml). It pins the three Linux amd64 images by digest. Review it before starting the stack.

```sh
curl -fsSL https://raw.githubusercontent.com/debrajrout/sutra/main/compose.release.yaml -o compose.yaml
docker compose up -d --wait
docker compose run --rm hello
```

Skip to [check the result](#check-the-result). For a disconnected machine use the offline bundle below. On other CPU architectures use the source build.

### Prebuilt bundle · Linux amd64 containers

From the [beta release](https://github.com/debrajrout/sutra/releases/tag/v0.1.0-beta.1), download the two archives below and `SHA256SUMS` into one directory. In a Linux shell:

```sh
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf sutra-0.1.0-beta.1.tar.gz
docker load -i sutra-0.1.0-beta.1-linux-amd64.tar
cd sutra-0.1.0-beta.1
docker compose up -d --no-build --pull never --wait
docker compose run --rm --no-deps --pull never hello
```

Check that both archives report `OK` before extracting them. The bundle contains the server, demo worker and PostgreSQL 17. Docker Desktop must be in Linux container mode.

### Build from source

```sh
git clone https://github.com/debrajrout/sutra.git
cd sutra
docker compose --profile demo build
docker compose up -d --wait
docker compose run --rm hello
```

### Check the result

```text
started order-... ...
result: receipt-order-...-499 approved by demo, shipped TRK-order-...
```

Open the [console](http://localhost:7233/sutra-con/console) with the local key `sutra_local_dev_admin_key`. Select the default namespace and search for the printed order ID. The [built-in guide](http://localhost:7233/sutra-con/guide) walks through the timeline. The demo worker exits after one order.

The server binds to loopback. Keep the demo key local. Set `SUTRA_PORT` before starting Compose if 7233 is busy. Run `docker compose down` to stop the stack and preserve the named database volume. [Troubleshoot startup](docs/guides/troubleshooting.md).

## Write a workflow

Install the SDK in a Go 1.26 module:

```sh
go get github.com/debrajrout/sutra/sdk@v0.1.0-beta.1
```

A workflow coordinates steps. Activities perform I/O. This excerpt from the [runnable example](examples/hello/main.go) waits for a recorded activity result and a signal before continuing.

```go
receipt, err := sutra.ExecuteActivity[string](ctx, "Charge", o, opts).Get(ctx)
if err != nil {
    return "", err
}
var approver string
sutra.GetSignalChannel(ctx, "approve").Receive(ctx, &approver)
sutra.Sleep(ctx, 2*time.Second)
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
| [Storage](docs/concepts/payloads-and-gcs.md) | PostgreSQL-only mode keeps payloads inline and disables archival. Native offload and archival require GCS. |
| [Namespace limits](docs/concepts/namespace-limits.md) | Bound resource use and monitor backlog, database connections and disk growth. |

Sutra targets Go teams operating a single cluster. It has no built-in cross-region replication. Temporal histories and workers require a migration plan. See [moving from Temporal](docs/guides/moving-from-temporal.md).

## Operate and contribute

- **Deploy** with the [Linux or Kubernetes guide](docs/guides/self-hosting.md) and [Helm chart](deploy/helm/sutra). Provide a dedicated database, private credentials and TLS.
- **Operate** with the [runbook](docs/guides/operating.md), [metrics](docs/reference/metrics.md) and [restore drill](docs/guides/restore-runbook.md).
- **Develop** with the [contributor guide](CONTRIBUTING.md), [test plan](docs/testing/README.md) and [architecture](docs/ARCHITECTURE.md).
- **Get help** through [support](SUPPORT.md). Use [private reporting](SECURITY.md) for vulnerabilities.
- **Participate** under the [code of conduct](CODE_OF_CONDUCT.md). See [governance](GOVERNANCE.md) and the [changelog](docs/CHANGELOG.md).

## License

Sutra is licensed under [Apache License 2.0](LICENSE).
