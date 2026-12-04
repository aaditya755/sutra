# Sutra

**Sutra** (सूत्र, "thread") is a small, self-hosted workflow engine. It runs long jobs that keep going through crashes and restarts. You get workflows, workers, retries, timers, signals, schedules and concurrency limits, all from **one Go binary plus Postgres** (and optionally Google Cloud Storage for large data).

It is a light alternative to [Temporal](https://temporal.io) for teams that want the same reliability with less to run.

## Why Sutra

- **Simple to run**: one binary and one Postgres database. No extra cluster to manage.
- **Reliable**: every state change happens in one database transaction. Workers hold a lease, so a late or duplicate result is ignored. Every write to the API is safe to repeat.
- **Workers pull work**: your services ask Sutra for tasks, so this works across networks and firewalls.
- **Built-in console**: a web UI to search runs, see their history, and retry, cancel or terminate them.
- **Familiar model**: if you know Temporal, you'll feel at home. See [Moving from Temporal](docs/guides/moving-from-temporal.md).

## Features

| Area | What you get |
|---|---|
| Workflows | Durable code that replays after a crash ([journal](docs/concepts/workflows-and-journal.md)) |
| Activities | Retries, timeouts, heartbeats ([activities](docs/concepts/activities.md)) |
| Time | [Timers](docs/concepts/timers.md), [schedules](docs/concepts/schedules.md) (cron/interval) |
| Messaging | [Signals](docs/concepts/signals.md), [signal-with-start](docs/concepts/signal-with-start.md), [child workflows](docs/concepts/child-workflows.md) |
| Control | [Concurrency and queue limits](docs/concepts/concurrency-and-queue-limits.md), [cancel / terminate / continue-as-new](docs/concepts/cancel-terminate-continue-as-new.md) |
| Ops | [Auth and namespaces](docs/concepts/auth-and-namespaces.md), [search and bulk actions](docs/concepts/search-and-bulk-operations.md), [retention and archive](docs/concepts/retention-and-archive.md), Prometheus metrics |

## Quick start (local)

You need **Docker** and **Go 1.25+**.

```bash
git clone https://github.com/debrajrout/sutra.git
cd sutra
make dev        # starts Postgres + fake GCS + Sutra server in Docker
```

Then open:

| What | Link |
|---|---|
| API | http://localhost:7233 |
| Health check | http://localhost:7233/healthz |
| Web console | http://localhost:7233/sutra-con/ |

```bash
curl http://localhost:7233/healthz
```

Stop everything with `make down`.

## Use it from a Go service

```bash
go get github.com/debrajrout/sutra/sdk
```

```go
import sutra "github.com/debrajrout/sutra/sdk"
```

A full example is in [examples/hello](examples/hello). The step-by-step guide is [Getting started](docs/guides/getting-started.md).

## Commands

```bash
make dev    # run locally in Docker
make test   # unit tests
make e2e    # end-to-end tests in Docker (includes crash and failure cases)
make load   # load test in Docker
make lint   # linters
make help   # list everything
```

## Deploying

Sutra runs as a normal container next to Postgres. Point it at your database with `SUTRA_DATABASE_URL` and (for production) set a GCS bucket with `SUTRA_GCS_BUCKET`. All settings with defaults are in [.env.example](.env.example) and [docs/reference/settings.md](docs/reference/settings.md). Day-to-day running is in [Operating Sutra](docs/guides/operating.md).

## Project layout

```
cmd/sutra      server entry point
internal/      server code (API, store, timers, workers, console)
sdk/           public Go SDK
migrations/    database schema
web/           console (React + Vite + Tailwind)
deploy/        Docker files for local dev, e2e and load tests
test/          e2e, load and comparison tests
docs/          all documentation
```

More detail: [folder structure](docs/reference/folder-structure.md).

## Docs

- [Architecture](docs/ARCHITECTURE.md): how it works and why
- [All docs](docs/README.md)
- [Changelog](docs/CHANGELOG.md)

## License

Apache License 2.0. See [LICENSE](LICENSE).
