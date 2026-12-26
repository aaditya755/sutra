# The finished tutorial program

This is the program you end up with after the [tutorial](../../docs/guides/tutorial.md). An order gets a fraud check, is charged, waits up to a day for an approval and ships. The carrier fails twice on purpose, so you can watch the retries.

You need a checkout of main, Go 1.26 or later and Docker Compose v2. Port 7233 must be free, so stop any other local Sutra stack first. From the repository root, start a local stack, then the worker. Keep the worker running.

```sh
docker compose -p sutra-tutorial -f compose.release.yaml up -d --wait
go run ./examples/tutorial worker
```

In a second terminal, start an order. The command waits for the result.

```sh
go run ./examples/tutorial start order-1
```

In a third terminal, approve it.

```sh
go run ./examples/tutorial approve order-1
```

```text
approved order-1
```

The worker prints each activity. The two retries take about three seconds.

```text
worker is ready
checking order-1
charging order-1 499
carrier is down, attempt 1
carrier is down, attempt 2
shipping order-1 on attempt 3
```

The second terminal then prints the result.

```text
done: receipt-order-1, TRK-order-1
```

## Things to try

- Stop the worker with Ctrl+C before you approve, approve, and start it again. The order still ships and is not charged twice.
- Start another order with a new ID. While `order-1` is open, a second start with the same ID is refused.

When finished, stop the worker and the stack. Your orders stay in its volume for next time.

```sh
docker compose -p sutra-tutorial -f compose.release.yaml down
```

To delete this example's data as well, add `-v` to that command. The project name `sutra-tutorial` keeps it apart from the quickstart stack, so the quickstart data is not touched.

The [tutorial](../../docs/guides/tutorial.md) explains why each part is written this way, including `GetVersion` around the fraud check.
