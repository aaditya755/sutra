# Contributing to Sutra

Read the [code of conduct](CODE_OF_CONDUCT.md) and [governance model](GOVERNANCE.md). Small fixes can go directly to a pull request. Discuss protocol, schema, scheduling and replay changes in an issue first. Submit security reports [privately](SECURITY.md).

## Start contributing

- Ask setup questions and compare approaches in [Discussions](https://github.com/debrajrout/sutra/discussions).
- [Report a bug](https://github.com/debrajrout/sutra/issues/new?template=bug.yml) with a small reproduction, or [propose a feature](https://github.com/debrajrout/sutra/issues/new?template=feature.yml) with a concrete use case.
- For a first contribution, try the [quickstart](docs/guides/getting-started.md) on a clean checkout. A clarification for a confusing step or a focused regression test is welcome.

## Set up a checkout

Fork the repository, clone your fork and branch from current main. Use Go 1.26, Docker Compose v2 and Make. Use Linux for the failure tests because they rely on process signals. Node 22 and npm are needed only for local console development outside Docker.

```sh
git switch -c fix/short-description
docker compose up -d --build --wait
go run ./examples/hello
docker compose down
```

The root module uses a local replacement for the nested SDK. Run SDK checks from that module. The console lives in [web](web/README.md). Refer to the [source map](docs/reference/folder-structure.md).

## Choose tests for your change

| Change | Verification |
| --- | --- |
| Documentation | `python3 scripts/check-docs.py` and exercise changed examples. Preview the [website](docs-site/README.md) and add new pages to it |
| Worker or SDK | `go -C sdk test -race ./...` and replay affected histories |
| Server | `go test -race ./internal/...` and the relevant integration cases |
| Console | In web, run `npm ci`, `npm test` and `npm run build` |
| Deployment | `docker compose config -q`, `helm lint deploy/helm/sutra` and render a release with `helm template beta deploy/helm/sutra` |
| Performance | Compare the same workload, CPU count, Go version and input sizes on both revisions |

Use an isolated Docker environment for `make e2e`. It deliberately stops and restarts workers, servers and databases. Stop the quickstart first to free port 7233. With the integration stack healthy, run `go run ./test/load -scenario L1 -n 500`. See [testing](docs/testing/README.md) for additional workloads.

## Test the MCP server

The MCP server in [mcp](mcp/README.md) is a separate Go module. From the repository root, run its unit tests with the race detector and its static checks with:

```sh
go -C mcp test -race ./...
go -C mcp vet ./...
```

The `-C mcp` flag runs each command inside the `mcp` directory, so there is no need to change directory first. No live credentials are needed for either command.

For end-to-end coverage, run the [Docker smoke test](mcp/README.md#verify-locally). Beyond the unit tests, it starts the packaged server over stdio against a disposable Compose stack with a temporary database and two synthetic workflows, then checks the offline guides, the scoped viewer and reader tools, pagination, redaction of private inputs and keys, and rejection of wrong-namespace and unscoped keys. It removes the project's volumes when it finishes.

## Review checklist

1. Reproduce the issue and include a regression case. Format changed Go files with gofmt.
2. Preserve idempotent starts, lease fencing and transactional writes. Add numbered migrations instead of editing applied SQL.
3. Keep workflow decisions replayable. Explain old-worker behavior, resource usage and rollback for protocol changes.
4. Update the relevant guide and [changelog](docs/CHANGELOG.md). Provide synthetic examples, redacted evidence and screenshots for visible UI changes.
5. Run `git diff --check` and inspect the staged files. Exclude credentials, generated binaries, real workflow histories and raw test dumps.

Open a focused PR with the motivation, approach, tests and remaining risks. Contributions are accepted under the [Apache License 2.0](LICENSE).
