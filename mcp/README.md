# Sutra MCP

Ask your editor for a Go workflow example or find out why a run is waiting. This optional [Model Context Protocol](https://modelcontextprotocol.io/) server runs as a local child process over stdio. It needs no inbound port. The Sutra engine and Go SDK do not depend on it.

## Start offline

From a beta.5 source checkout with Go 1.26 or newer, run

```sh
go -C mcp install ./cmd/sutra-mcp
```

Make sure your editor can find `sutra-mcp` on PATH, or use its absolute path. The default Go install directory is `$(go env GOPATH)/bin` unless GOBIN is set. On Windows the executable is `sutra-mcp.exe`. Your MCP client starts the process. Running it in a terminal simply waits for input.

Pick one setup below. Restart the client and ask **“Use Sutra's workflow guide to show me a Go worker with activity retries.”** No API key or running cluster is needed.

### Claude Code

```sh
claude mcp add --transport stdio sutra -- sutra-mcp
```

### Codex

Add this to your user `~/.codex/config.toml`.

```toml
[mcp_servers.sutra]
command = "sutra-mcp"
```

### Cursor

In your user `~/.cursor/mcp.json`, merge this entry with existing servers.

```json
{"mcpServers":{"sutra":{"command":"sutra-mcp","args":[]}}}
```

### VS Code

Run **MCP: Open User Configuration** and add the server to `mcp.json`.

```json
{"servers":{"sutra":{"type":"stdio","command":"sutra-mcp"}}}
```

### Docker instead of Go

Build from the repository root. Use `docker` as the client command with arguments `["run","--rm","-i","sutra-mcp:beta5"]`. Keep stdin open and omit `-t`. The image runs as a non-root user.

```sh
docker build -t sutra-mcp:beta5 ./mcp
```

## Connect one namespace

In the Sutra console create a dedicated **viewer** key for counts or a **reader** key for individual runs, scoped to one namespace. The reader key itself can read full workflow contents through Sutra's HTTP API. Only give it to a trusted local process. Prefer viewer access when identifiers are sensitive.

Pass all three variables to the child process through the client's environment or secret manager. Leave all three unset for offline use. Do not commit credentials or paste keys into chat.

| Variable | Value |
| --- | --- |
| `SUTRA_MCP_URL` | HTTPS origin, for example `https://sutra.example.org`. HTTP is allowed only on loopback, for example `http://127.0.0.1:7233`. No path or credentials. |
| `SUTRA_MCP_NAMESPACE` | Exact namespace, for example `default` |
| `SUTRA_MCP_API_KEY` | Dedicated reader or viewer key for that namespace |

In Codex, add the following line under `[mcp_servers.sutra]` and launch Codex with the variables set.

```toml
env_vars = ["SUTRA_MCP_URL", "SUTRA_MCP_NAMESPACE", "SUTRA_MCP_API_KEY"]
```

For Docker with a reachable HTTPS origin, forward the variable names with these client arguments.

```json
["run","--rm","-i","-e","SUTRA_MCP_URL","-e","SUTRA_MCP_NAMESPACE","-e","SUTRA_MCP_API_KEY","sutra-mcp:beta5"]
```

Container loopback belongs to the container. For a local Compose server, use the native binary or add `--network` and `container:<server-container-id>` before the image name and use `http://127.0.0.1:7233`. Obtain the ID with `docker compose ps -q server`. Never mount the Docker socket in the MCP server.

Restart the client after changing credentials. On startup and before each live read, the server checks `/api/v1/whoami`. It rejects wildcard keys, other namespaces, auth-off servers and roles other than viewer and reader. Tool arguments cannot override connection settings.

## What to ask

| Tool | Access | Example |
| --- | --- | --- |
| `sutra_get_guide` | All | “Show me the quickstart, workflow, retries or troubleshooting guide.” |
| `sutra_get_counts` | Viewer | “Group the most recent 500 runs by queue, type and status.” |
| `sutra_get_queues` | Reader | “Which paused queues have work ready? How old is the oldest task?” |
| `sutra_list_workflows` | Reader | “Find the last five BLOCKED runs on orders.” |
| `sutra_inspect_workflow` | Reader | “Check the blockers for order-42 and explain what to investigate.” |
| `sutra_list_pending_activities` | Reader | “Which activities are in RETRY_WAIT on orders?” |

Run lists accept `cursor` from the previous `next` with unchanged filters. Lists and pending activity searches default to 20 rows and accept a maximum limit of 50. Queue and count pages return `next_offset` when more rows exist. These snapshots can change between requests. Inspection reports `truncated` when either blockers or pending activities exceed 50. An execution ID pins a specific run. Workflow IDs containing path separators, %, ?, # or * are unsupported.

Live requests use only GET, reject redirects, time out after eight seconds per HTTP call and cap each response at 2 MiB. Up to four reads can run concurrently. The tools omit inputs, results, state, tags, raw errors, heartbeat details, worker identities and free-form blocker details. Names, workflow IDs, run IDs and timestamps may still be visible to the assistant. Treat them as untrusted data. Use the private console to investigate raw errors. Remote MCP transport and workflow mutations are unavailable.

## Verify locally

From the repository root with Docker Compose and Python 3.10+ available, run

```sh
go -C mcp test -race ./...
go -C mcp vet ./...
docker compose --profile demo build
docker build -t sutra-mcp:beta5 ./mcp
python3 mcp/test/smoke.py
```

The smoke test creates a fresh Compose project with a temporary database, starts two synthetic workflows and removes that project's volumes on exit. Pass the path to a native executable as the first argument to test it instead of the container.

For an offline assistant evaluation use [the ten guide questions](test/evaluation.xml). Give the assistant only the question text and compare its answers with the reference values.

## Official MCP Registry

[Sutra is listed in the MCP Registry](https://registry.modelcontextprotocol.io/v0.1/servers/io.github.debrajrout%2Fsutra/versions/latest). Use the published Linux amd64 image with this client configuration.

```json
{"mcpServers":{"sutra":{"command":"docker","args":["run","--rm","-i","ghcr.io/debrajrout/sutra-mcp:0.1.0-beta.5"]}}}
```

The [package manifest](server.json) declares optional credentials for live reads. The [registry](https://modelcontextprotocol.io/registry/package-types) checks the Docker image label against the manifest name. Keep the package tag, server version and manifest version together.

Before submitting, verify the published image can be pulled without credentials, test the offline guide and both scoped roles, and review the image digest. The registry publisher requires an authenticated owner. Never include a real Sutra key in the manifest.
