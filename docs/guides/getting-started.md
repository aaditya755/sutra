# Getting started

This guide takes about 10 minutes. You will start the local Sutra server, run the hello example, and then start a workflow with plain `curl`.

## What you need

- Docker (running)
- Go 1.26 or newer
- This repo, checked out

## 1. Start the local server

From the repo folder:

```bash
make dev
```

This starts five containers:
- **fake-gcs**: test object storage.
- **postgres**: the database. It is on port 5433 of your machine.
- **sutra-1** and **sutra-2**: two Sutra server copies.
- **lb**: a small load balancer on port **7233**. Your code talks to `http://localhost:7233`.

Check that the server is up:

```bash
curl http://localhost:7233/healthz
# ok
```

To stop everything and delete the data:

```bash
make down
```

### The console and the local API key

The console is built into the server. Open it in your browser:

```
http://localhost:7233/sutra-con/
```

Auth is on by default, so every API call needs a key. The local compose stack starts the server with a super-admin key:

```
sutra_local_dev_admin_key
```

Use it for local tests only. It is set by `SUTRA_BOOTSTRAP_ADMIN_KEY` in `deploy/compose/docker-compose.yml`. Sign in to the console with it, or send it as a header:

```bash
export SUTRA_API_KEY=sutra_local_dev_admin_key
curl -s http://localhost:7233/api/v1/whoami \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

```json
{"name": "bootstrap", "namespace": "*", "role": "admin"}
```

For a real service, make its own key with the API (see [Auth and namespaces](../concepts/auth-and-namespaces.md)).

## 2. Run the hello example

`examples/hello/main.go` has one workflow, `OrderWorkflow`. It:
1. runs an activity called `Charge`,
2. waits for an `approve` signal,
3. sleeps for 2 seconds (a durable timer),
4. runs an activity called `Ship`,
5. returns a result string.

Run it:

```bash
go run ./examples/hello
```

Expected output (the IDs will differ):

```
started order-1763373000123456789 2b7c1f0e-...
result: receipt-order-1763373000123456789-499 approved by debaraj, shipped TRK-order-1763373000123456789
```

The program does four things:

```go
// 1. Make a client that points at the server.
c, err := sutra.NewClient(sutra.ClientOptions{
    URL:    "http://localhost:7233",
    APIKey: "sutra_local_dev_admin_key", // local only; a real service gets its own key
})

// 2. Make a worker for the "orders" queue, and register the code.
w := sutra.NewWorker(c, "orders", sutra.WorkerOptions{})
sutra.RegisterWorkflow(w, "OrderWorkflow", OrderWorkflow)
sutra.RegisterActivity(w, "Charge", Charge)
sutra.RegisterActivity(w, "Ship", Ship)
w.Start()
defer w.Stop()

// 3. Start a run. The ID must be unique among open runs.
run, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: id, Queue: "orders"}, "OrderWorkflow", Order{...})

// 4. Send the approval signal, then wait for the result.
c.SignalWorkflow(ctx, id, "approve", "debaraj")
run.Get(ctx, &result)
```

The example runs the worker and the client in one program. In real life, the worker and the client are usually different services.

## 3. Start a workflow with curl

You can call the HTTP API from any language. Try it with `curl`. Every call needs the key in an `Authorization` header. The examples below use `$KEY`. Set it once:

```bash
export KEY=sutra_local_dev_admin_key
```

Start another run with its own ID:

```bash
curl -s -H "Authorization: Bearer $KEY" -X POST http://localhost:7233/api/v1/namespaces/default/workflows \
  -H 'Content-Type: application/json' \
  -d '{"workflow_id":"order-curl-1","workflow_type":"OrderWorkflow","queue":"orders","input":{"id":"c1","amount":10}}'
```

Reply:

```json
{"run_id":"6f1d...","started":true}
```

The run now waits in the `orders` queue. No worker is running for it yet, so it just waits. Now check its status:

```bash
curl -s -H "Authorization: Bearer $KEY" http://localhost:7233/api/v1/namespaces/default/workflows/order-curl-1
```

It shows `"status":"RUNNING"`. The hello example's worker is not running, so nothing moves.

Send the signal:

```bash
curl -s -H "Authorization: Bearer $KEY" -X POST http://localhost:7233/api/v1/namespaces/default/workflows/order-curl-1/signals \
  -H 'Content-Type: application/json' \
  -d '{"name":"approve","payload":"alice"}'
```

To see the steps so far, read the history:

```bash
curl -s -H "Authorization: Bearer $KEY" http://localhost:7233/api/v1/namespaces/default/workflows/order-curl-1/history
```

The run needs a worker on the `orders` queue to move on. The hello program's worker stops when the program ends, so it cannot finish this run. Use a worker-only program that stays up. Its code is the worker part of `examples/hello/main.go`: create the client, make a worker for `orders`, register `OrderWorkflow`, `Charge` and `Ship`, then call `w.Run(sutra.InterruptCh())`. Start it, and the run moves on. Then wait for the result with `?wait=30s` (the server holds the request up to that time):

```bash
curl -s -H "Authorization: Bearer $KEY" "http://localhost:7233/api/v1/namespaces/default/workflows/order-curl-1?wait=30s"
```

Notes:
- The `input` in the curl call is a JSON object. The `OrderWorkflow` in the hello example takes an `Order` with fields `id` and `amount`.
- Each run needs a unique workflow ID while it is open. Starting the same ID again returns `409 ALREADY_STARTED`.
- Every route is listed in [HTTP API](../reference/http-api.md).

## 4. Run the tests

```bash
make test      # unit tests (no Docker needed)
make e2e       # end-to-end tests in Docker, including failure cases (kill workers, restart servers)
```

`make e2e` takes a while. It saves its output to `test/e2e/last-run.log`.

## Next

- [Writing workflows](writing-workflows.md): the rules, and patterns for real code
- [Workflows and the step journal](../concepts/workflows-and-journal.md)
- [Activities](../concepts/activities.md)
- [Settings](../reference/settings.md): what you can change on the server
