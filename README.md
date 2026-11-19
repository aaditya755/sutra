# Sutra

**Sutra** (सूत्र, "thread") is a small, self-hosted, highly reliable workflow engine for example services. It runs long jobs that survive crashes and deploys: workflows, workers, retries, timers, signals, schedules and concurrency limits. It's one Go binary plus Postgres.

> Status: **building Phase 1** (core engine). Not ready for production yet.

## Quick start (local)
Needs Docker and Go 1.25+.
```bash
make dev      # starts Postgres + Sutra server in Docker → http://localhost:7233
make test     # unit tests
make e2e      # end-to-end tests in Docker (includes failure cases)
```

## Use it from a Go service
```go
import "github.com/debrajrout/sutra/sdk"
```
See [Getting started](docs/guides/getting-started.md) (Phase 1).

## Docs
Everything is in [docs/](docs/README.md). The design is in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Layout
See [docs/reference/folder-structure.md](docs/reference/folder-structure.md).
