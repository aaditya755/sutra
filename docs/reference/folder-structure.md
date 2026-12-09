# Folder structure

Sutra follows the common Go project layout (`cmd/`, `internal/`, public packages at the top) plus a React console in `web/`.

**The rule of thumb:**
- Code other projects import goes in `sdk/`.
- Code only Sutra uses goes in `internal/`. Go blocks other modules from importing it.
- Everything runnable starts in `cmd/`.

```
sutra/
├── README.md                 What Sutra is, and a 5-minute quick start
├── CLAUDE.md                 Rules for working in this repo (docs, tests, layout)
├── Makefile                  Every common command: make dev, make test, make e2e, make load
├── go.mod                    One Go module: github.com/debrajrout/sutra
├── .env.example              Every setting, with its default value
│
├── cmd/
│   └── sutra/                The one binary: `sutra server`, `sutra migrate`, `sutra admin ...`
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
├── sdk/                      Public Go SDK: import "github.com/debrajrout/sutra/sdk"
│   ├── cmd/
│   │   └── sutra-history/    Downloads replay histories to a folder (see the replay testing guide)
│   └── sutratest/            Test kit for apps: in-memory engine with time skipping
│
├── web/                      Sutra console (React). Same stack and layout as other-console.
│
├── examples/                 Small runnable workflows that show each feature
│
├── deploy/                   LOCAL ONLY (dev, e2e, load). Real deploys live in deployment.
│   ├── docker/               Dockerfile for local and test runs
│   └── compose/              docker-compose files: local dev, e2e, load
│
├── test/
│   ├── e2e/                  End-to-end tests in Docker, including failure cases
│   ├── load/                 Load generator and load scenarios
│   └── testdata/             Shared test fixtures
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

## Where does new code go?

| I'm adding... | Put it in |
|---|---|
| A new HTTP endpoint | handler in `internal/api/`, logic in `internal/engine/`, SQL in `internal/store/` |
| A new SDK feature | `sdk/` (and a fake in `sdk/sutratest/`) |
| A table or column | a new numbered file in `migrations/` (never edit an old one) |
| A new background loop | its own package under `internal/` |
| A new run event | a constant in `sdk/api/diagnostics.go`, and `tx.AddEvent` in the code that makes the change (same transaction) |
| A new usage metric | a constant in `sdk/api/diagnostics.go`, and `tx.Count` in the code that does the work |
| A console page | `web/src/pages/` + `web/src/feature/<name>/` |
| A failure test | `test/e2e/` |
| A doc | `docs/concepts`, `docs/guides` or `docs/reference`, and add it to `docs/README.md` |

## Where real deployments live

Everything for dev, UAT and production deploys lives in the **`deployment`** repo (`the deployment repository`), in the same shape as every other example service:

```
deployment/
└── sutra/
    ├── Dockerfile                    Production image
    ├── pipelines/
    │   ├── development/CIfile
    │   ├── uat/CIfile
    │   └── production/CIfile
    └── helm-chart/
        ├── Chart.yaml
        ├── values.yaml, values-development.yaml, values-uat.yaml, values-production.yaml
        ├── conf/                     development.env, uat.env, production.env (non-secret settings)
        └── templates/                deployment, service, hpa, job (migrations), serviceaccount,
                                      virtualservice / authpolicy (Istio), _helpers.tpl
```

Follow `deployment/DEPLOYMENTS.md` and copy the shape of `deployment/other-service`. Secrets come from Secret Manager through the CI pipeline, never from files in either repo.
