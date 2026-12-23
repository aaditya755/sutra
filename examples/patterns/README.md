# Five workflows to try locally

Use a checkout of main, Go 1.26 or later and Docker Compose v2. From the repository root, start a dedicated local stack on port 7233 and run all five checks.

```sh
docker compose -p sutra-patterns -f compose.release.yaml up -d --wait
go run ./examples/patterns
```

Leave `SUTRA_URL` and `SUTRA_API_KEY` unset for these commands. If port 7233 is busy, set `SUTRA_PORT` to a free port before starting Compose and set both `SUTRA_URL` and `SUTRA_API_KEY` to match that disposable installation. Never use the demo key outside local development.

To run one check, use `go run ./examples/patterns payment` or substitute a name below. Each run prints the workflow ID and run ID so you can find its history in the console. A failed check exits with an error.

| Name | What to look for in history | Expected result |
| --- | --- | --- |
| payment | The provider records a charge but loses the response. The retry uses the same key to retrieve the receipt. | `receipt-demo` |
| webhook | A local HTTP endpoint returns 503, then 204. The receiver sees two attempts with one key. | `delivered` |
| saga | A supplier declines after inventory is reserved. A compensating activity releases the reservation. | `released` |
| review | A fixture drafts a reply. The client signals approval once the workflow publishes its waiting state. | `approved: follow up on demo` |
| batch | Two CSV activities are scheduled before the workflow waits for either result. Headers are excluded. | `3 rows` |

Read [workflows.go](workflows.go) for the decisions, [providers.go](providers.go) for the activities and [main.go](main.go) for worker setup and result checks. To try rejection, change the review signal in main.go to `false` and the expected result to `rejected`. Without a signal, the one-minute timer returns `expired`.

## Before connecting real services

The worker and PostgreSQL history are real. The provider maps live only in the worker process. No money moves, no model runs and no reply is sent. Store deduplication records durably and reconcile uncertain outcomes before compensating. Authenticate reviewers and bind decisions to a specific run. For large batches, bound concurrency and pass file references.

When finished, remove the dedicated stack and its demo data.

```sh
docker compose -p sutra-patterns -f compose.release.yaml down -v
```
