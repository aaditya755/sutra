# Run Sutra in five minutes

You will start Sutra, run one order and look at every step it took. You need **Docker with Compose v2**. You do not need Go or a cloud account.

## 1. Start Sutra

Download the pinned beta.5 file into an empty folder. The copy in the beta.5 source tag still refers to beta.4 images. In Windows PowerShell, use `curl.exe` in place of `curl`.

```sh
curl -fsSL https://raw.githubusercontent.com/debrajrout/sutra/dd111d6edab6ee3d16cb9198acddd3b4dc7cfc35/compose.release.yaml -o compose.yaml
docker compose up -d --wait
```

This starts two containers: the Sutra server and PostgreSQL. Check that the server is ready:

```sh
curl http://localhost:7233/readyz
```

It prints `ok`.

> [!NOTE]
> The images are built for Linux amd64. On a Mac with Apple silicon they run through Docker's emulation, so the first start is slower. You can also [build from source](../../README.md#build-from-source).

## 2. Run an order

```sh
docker compose run --rm hello
```

```text
started order-1797428754250803048 5b52c02b-f2f1-4fab-bf62-e64de64125aa
result: receipt-order-1797428754250803048-499 approved by demo, shipped TRK-order-1797428754250803048
```

In those few seconds, the [example program](../../examples/hello/main.go) started a worker, "charged" a card, waited for an approval, slept for two seconds and "shipped" the order. Nothing real was charged.

Your order has a different number. Copy it from the first line.

## 3. See what happened

Open the [console](http://localhost:7233/sutra-con/console) and sign in with this local key:

```text
sutra_local_dev_admin_key
```

Choose the `default` namespace and open your order. Each row is one saved step.

![The console timeline of one order: Charge, approve, timer and Ship](../console-timeline.png)

You can ask for the same order from a terminal:

```sh
SUTRA_API_KEY=sutra_local_dev_admin_key  # Local demo only
curl -s -H "Authorization: Bearer $SUTRA_API_KEY" \
  http://localhost:7233/api/v1/namespaces/default/workflows/order-REPLACE_ME
```

The answer has `"status":"COMPLETED"`.

## 4. Restart it

```sh
docker compose restart server
docker compose up -d --wait
```

Open the order again. It is still there, because it lives in PostgreSQL and not in the server.

## Stop it

`docker compose down` stops the containers and keeps your data. To delete the data too, run `docker compose down --volumes`.

## If something goes wrong

| What you see | What to do |
| --- | --- |
| `port is already allocated` | Choose another port: `SUTRA_PORT=8233 docker compose up -d --wait`. Use that port in the links above. |
| `--wait` never finishes | Run `docker compose logs server postgres` and read the last lines. |
| The console rejects the key | Copy the key again without spaces. It works only with this local setup. |

More in [Troubleshooting](troubleshooting.md).

## Next

Keep Sutra running and [build the order app yourself](tutorial.md). You will write the workflow, kill the worker and watch the order survive.
