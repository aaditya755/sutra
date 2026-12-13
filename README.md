# Sutra

A self-hosted Go workflow engine for jobs that outlive a process. One server embeds the console and uses PostgreSQL for durable state. Your application runs the Go workers.

**[v0.1.0-beta.1](https://github.com/debrajrout/sutra/releases/tag/v0.1.0-beta.1) | Apache-2.0**

## Run an order in Docker

With the matching Linux amd64 image bundle and Docker Compose v2, extract the source archive, open the extracted directory and run:

```sh
docker load -i ../sutra-0.1.0-beta.1-linux-amd64.tar
docker compose up -d --no-build --pull never --wait
docker compose run --rm --no-deps --pull never hello
```

The bundle includes PostgreSQL 17 running as the postgres user. Use a named volume or ensure the data directory is writable by that user. Verify SHA256SUMS before loading it. For a source build instead:

```sh
docker compose --profile demo build
docker compose up -d --wait
docker compose run --rm hello
```

Look for `approved by demo, shipped TRK-order-`. The sample runs a worker, executes a simulated charge, signals approval, waits on a durable timer and ships. It exits after printing the result. Run it again for a new ID.

Open [the guide](http://localhost:7233/sutra-con/guide) or [the console](http://localhost:7233/sutra-con/console). Use **sutra_local_dev_admin_key** locally. Choose the default namespace and look for the printed order ID. Keep this configuration on loopback. Use `docker compose down` to stop and preserve data.

Use the image bundle for the fastest setup. Cold compilation varies. Set SUTRA_PORT in your shell if 7233 is busy. Use the selected port in browser URLs.

Install the SDK with `go get github.com/debrajrout/sutra/sdk@v0.1.0-beta.1`. With Go 1.26 you can also run `go run ./examples/hello` against the default port. See the [SDK](sdk/README.md), [architecture](docs/ARCHITECTURE.md), [operations](docs/guides/self-hosting.md), [API](docs/reference/http-api.md) and [testing](docs/testing/README.md). The separate `make dev` stack uses two replicas, nginx and fake GCS on the same default port. Stop the quickstart first.

[Contribute](CONTRIBUTING.md) ? [Roadmap](ROADMAP.md) ? [Release process](RELEASING.md) ? [License](LICENSE)
