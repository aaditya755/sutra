# One order, from charge to shipping

The smallest complete Sutra program. One file holds a workflow, its two activities, the worker that runs them and the client that starts an order. The order is charged, waits for an approval, sleeps for two seconds and ships. Nothing real is charged.

You need a checkout of main, Go 1.26 or later and Docker Compose v2. Port 7233 must be free, so stop any other local Sutra stack first. From the repository root, start a local stack and run the example.

```sh
docker compose -p sutra-hello -f compose.release.yaml up -d --wait
go run ./examples/hello
```

After about three seconds you should see two lines. Your order has a different number.

```text
started order-1798031508693921255 01a2a307-84e0-749b-a0e1-61d63820e9e6
result: receipt-order-1798031508693921255-499 approved by demo, shipped TRK-order-1798031508693921255
```

The first line shows the workflow ID and the run ID. The second is what the workflow returned. The program sends its own approval one second after the start, so there is nothing to type.

To see each saved step, open the [console](http://localhost:7233/sutra-con/console), sign in with the local key `sutra_local_dev_admin_key`, choose the `default` namespace and open your order.

Leave `SUTRA_URL` and `SUTRA_API_KEY` unset for these commands. Set both to use another installation.

When finished, stop the stack. Your orders stay in its volume for next time.

```sh
docker compose -p sutra-hello -f compose.release.yaml down
```

To delete this example's data as well, add `-v` to that command. The project name `sutra-hello` keeps it apart from the quickstart stack, so the quickstart data is not touched.

## Next

- [Run Sutra in five minutes](../../docs/guides/getting-started.md) explains this example step by step.
- [The tutorial example](../tutorial/) splits the worker and the client into separate commands.
- [Writing workflows](../../docs/guides/writing-workflows.md) covers the rules for your own code.
