# Try Sutra locally

From the Sutra source checkout, run these commands with Docker Compose.

```sh
docker compose --profile demo build
docker compose up -d --wait
docker compose run --rm hello
```

The server listens on localhost port 7233. The demo starts OrderWorkflow on the orders queue, signals approval, ships the order and prints a receipt and tracking number. Stop the local stack with `docker compose down`. Keep the demo credentials local.

For your own service, use the Go module github.com/debrajrout/sutra/sdk. The API starts a workflow with a stable business ID. A separate worker registers its workflow and activity functions and polls the same queue. Give the API a client key and the worker a worker key scoped to the same namespace. Never use either key for MCP. Ask for the workflow guide for a runnable example and retries for failure handling.
