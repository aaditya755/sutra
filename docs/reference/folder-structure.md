# Folder structure

Sutra follows the common Go project layout (`cmd/`, `internal/`, public packages at the top) plus a React console in `web/`.

**The rule of thumb:**
- Code other projects import goes in `sdk/`.
- Code only Sutra uses goes in `internal/`. Go blocks other modules from importing it.
- Everything runnable starts in `cmd/`.

```
sutra/
├── README.md                 What Sutra is, and a 5-minute quick start
├── Makefile                  Every common command: make dev, make test, make e2e, make load
├── go.mod                    The server module: github.com/debrajrout/sutra (see "Go modules" below)
├── compose.yaml              Local stack, built from source
├── compose.release.yaml      Local stack from published images
├── .env.example              Every setting, with its default value
│
├── cmd/
│   └── sutra/                The one binary: `sutra server`, `sutra migrate`, `sutra verify-payloads`
│
├── internal/                 Server code (private to this repo)
│   ├── config/               Reads settings from env vars
│   ├── server/               HTTP server: routes, middleware, graceful shutdown
│   ├── api/                  HTTP handlers for the client, worker and admin APIs
│   ├── engine/               The core rules: start, complete task, signal, retry, close
│   ├── matcher/              Long poll: hands tasks to waiting workers
│   ├── timers/               Fires due timers
│   ├── reaper/               Finds expired leases (dead workers) and retries
│   ├── scheduler/            Cron schedules
│   ├── archiver/             Moves old history to GCS, manages partitions
│   ├── store/                All SQL (Postgres). No SQL anywhere else.
│   ├── payload/              Small payloads inline, big ones in GCS
│   ├── payloadgc/            Restore-safe cleanup of unused payload files in GCS (and `verify-payloads`)
│   ├── limits/               Namespace limits: start-rate token bucket and open-run counter
│   ├── auth/                 Namespaces and API keys
│   ├── metrics/              Prometheus metrics
│   ├── usage/                Writes usage counts to Postgres, measures storage
│   └── ui/                   Serves the built console (web/dist) from the binary
│
├── migrations/               SQL schema changes, numbered: 0001_init.sql, 0002_...
│
├── sdk/                      Public Go SDK, its own module: import "github.com/debrajrout/sutra/sdk"
│   ├── cmd/
│   │   └── sutra-history/    Downloads replay histories to a folder (see the replay testing guide)
│   └── sutratest/            Planned test kit for apps, empty today
│
├── mcp/                      Optional MCP server for editors, its own module
│   └── cmd/
│       └── sutra-mcp/        Offline Go examples and read-only diagnostics
│
├── web/                      Sutra console (React).
│
├── examples/                 Small runnable workflows that show each feature
│
├── deploy/                   Docker, Helm and integration environments.
│   ├── docker/               Dockerfile for local and test runs
│   ├── compose/              docker-compose files: local dev, e2e, load
│   ├── helm/                 The Helm chart
│   └── prometheus/           Alert rules
│
├── test/
│   ├── e2e/                  End-to-end tests in Docker, including failure cases
│   ├── load/                 Load generator and load scenarios
│   ├── compare/temporal/     The same workflows on Temporal and Sutra, its own module
│   └── testdata/             Shared test fixtures
│
├── benchmarks/               Benchmark scripts and results
├── reports/                  Notes from performance and design investigations
├── scripts/                  Checks and tools for the repository, such as check-docs.py
├── docs-site/                The website built from docs/
│
└── docs/
    ├── README.md             Index of all docs (start here)
    ├── ARCHITECTURE.md       The design
    ├── CHANGELOG.md          What changed, per version
    ├── concepts/             How each feature works (workflows, activities, signals, ...)
    ├── guides/               How to do things (get started, write a workflow, deploy, operate)
    ├── reference/            Exact details (API, settings, metrics, SQL tables, this page)
    ├── testing/              Test plan; results of e2e and load runs in results/
    └── decisions/            Decision records (ADRs): why we chose X over Y
```

## Go modules

The repository holds four Go modules. `go test ./...` in one of them does not touch the others, so run the command for every module you changed.

| Module | What it is | Run its tests |
|---|---|---|
| [`go.mod`](../../go.mod) | The server and the examples | `go test -race ./internal/... ./cmd/sutra` |
| [`sdk/go.mod`](../../sdk/go.mod) | The Go SDK | `go -C sdk test -race ./...` |
| [`mcp/go.mod`](../../mcp/go.mod) | The MCP server | `go -C mcp test -race ./...` |
| [`test/compare/temporal/go.mod`](../../test/compare/temporal/go.mod) | The Temporal comparison | `go -C test/compare/temporal test ./...` |

`make test` runs the first two rows. The examples have their own tests: `go test ./examples/...`. The server and the comparison use the SDK from this checkout, so run their tests too when you change `sdk/`. `git ls-files '*go.mod'` lists every module.

## Where does new code go?

| I'm adding... | Put it in |
|---|---|
| A new HTTP endpoint | handler in `internal/api/`, logic in `internal/engine/`, SQL in `internal/store/` |
| A new MCP tool | `mcp/cmd/sutra-mcp/` |
| A new SDK feature | `sdk/` |
| A table or column | a new numbered file in `migrations/` (never edit an old one) |
| A new background loop | its own package under `internal/` |
| A new run event | a constant in `sdk/api/diagnostics.go`, and `tx.AddEvent` in the code that makes the change (same transaction) |
| A new usage metric | a constant in `sdk/api/diagnostics.go`, and `tx.Count` in the code that does the work |
| A console page | `web/src/pages/` + `web/src/feature/<name>/` |
| A failure test | `test/e2e/` |
| A doc | `docs/concepts`, `docs/guides` or `docs/reference`, and add it to `docs/README.md` |

## Self-hosting

See [deployment](../guides/self-hosting.md).
