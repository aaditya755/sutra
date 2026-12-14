# Run and inspect an order

Start with Docker Compose v2. Use the [prebuilt bundle](../../README.md#run-your-first-workflow) for Linux amd64 or build from the repository root:

```sh
docker compose --profile demo build
docker compose up -d --wait
docker compose ps
curl -fsS http://localhost:7233/readyz
```

Expect the server and PostgreSQL to be healthy and the probe to return `ok`. The default stack stores state in a named volume. Keep its known credentials on loopback.

## 1. Execute a workflow

```sh
docker compose run --rm hello
```

The [example](../../examples/hello/main.go) starts a worker on the orders queue, registers OrderWorkflow, Charge and Ship, then starts a unique order. The worker records a simulated charge. The client sends an approval signal. A durable timer expires before the shipping activity runs. The final line contains `approved by demo, shipped TRK-order-`. Copy the order ID from the first line.

## 2. Inspect the journal

Open the [console](http://localhost:7233/sutra-con/console). Use `sutra_local_dev_admin_key` and the default namespace. Find the order in Workflows, open its history and compare the activity results with the output.

To inspect the same run from a shell, substitute the printed ID:

```sh
export SUTRA_API_KEY=sutra_local_dev_admin_key
export ORDER_ID=order-REPLACE_ME
curl -fsS -H "Authorization: Bearer $SUTRA_API_KEY" \
  "http://localhost:7233/api/v1/namespaces/default/workflows/$ORDER_ID"
```

The status should be COMPLETED. See the [HTTP reference](../reference/http-api.md) for history and pending activity endpoints.

## 3. Check persistence

```sh
docker compose restart server
docker compose up -d --wait
```

Repeat the same GET. The completed order should still exist. Starting the example again creates a different order. The example worker exits after its own run. Keep a long-running worker polling the queue when accepting work from other clients.

## 4. Develop locally

Ready to handle real requests? [Run a separate API and worker](service-integration.md) and approve an order while the worker is offline.

With Go 1.26, run `go run ./examples/hello`. For another endpoint supply both SUTRA_URL and SUTRA_API_KEY. Use a dedicated development namespace and test credentials. Change the simulated Ship activity, run a new order and compare the recorded result. Before changing workflow decisions, learn [how to test replay](replay-testing.md).

Stop the server with `docker compose down`. It preserves the volume. The separate `make dev` environment shares the default HTTP port and adds test replicas, nginx and fake storage. See [troubleshooting](troubleshooting.md) for conflicts.
