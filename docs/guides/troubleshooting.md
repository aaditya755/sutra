# Troubleshooting

Find what you see, then follow the steps. Remove keys, hostnames and customer data before you share any output.

## Start with one question: what is this run waiting for?

Ask Sutra directly. It answers in plain sentences:

```sh
curl -s -H "Authorization: Bearer $SUTRA_API_KEY" \
  http://localhost:7233/api/v1/namespaces/default/workflows/order-42/summary
```

Look at `blockers` in the answer. For example: `Charge is waiting to retry: attempt 3 / 5 starts in 42s`. The console shows the same on the run's page.

## A run does not start or does not move

| What you see | Likely cause | What to do |
| --- | --- | --- |
| The run is `RUNNING` with no steps | No worker listens to its queue | Start the worker. Check that `StartOptions.Queue` and the name in `NewWorker` are exactly the same. |
| The run is `QUEUED` | Its concurrency group is full | Wait, or [raise the limit](../concepts/concurrency-and-queue-limits.md). |
| Task error `UnknownWorkflowType` | The worker does not know this workflow | Register it under the same name you used to start it. |
| Error `UnknownActivity` | The worker does not know this activity | Register it on the worker for the activity's queue. |
| An activity says `queue_paused` | Someone paused the queue | Unpause it in the console. |
| It waits for a signal that you sent | The name or the workflow ID is different | Compare the name with `GetSignalChannel`. A wrong ID returns 404. |
| The demo ran once and new runs wait | The demo worker exits after one order | Run [your own worker](tutorial.md). |

## A run is BLOCKED

The worker's code does not match the steps that were saved. The run has not failed and nothing is lost.

1. Read the error. It names the step, for example: `step 1: journal has activity "Charge" but code now calls activity "CheckFraud"`.
2. Run the old code again, or wrap the new step in [`GetVersion`](../concepts/versioning-and-blocked.md).
3. Sutra tries again within a minute. To try now, an admin can call `RetryWorkflowTask`.

[Replay testing](replay-testing.md) finds this before you deploy.

## An activity keeps failing or runs twice

| What you see | Likely cause | What to do |
| --- | --- | --- |
| It retries forever | That is the default | Set [`MaxAttempts`](../concepts/activities.md#retrypolicy), or return `NewNonRetryableError` for errors that will not go away. |
| `StartToCloseTimeout` | One attempt took too long | Raise `StartToClose`, or make the work smaller. |
| `HeartbeatTimeout` | The activity went quiet, or the worker died | Call `RecordHeartbeat` more often than the timeout. |
| It ran twice | The worker stopped before it could save the result | This can happen. Send the [idempotency key](../concepts/activities.md#idempotency) to the other service. |
| The log says `LEASE_LOST` | The worker answered too late and another took over | Usually harmless. If it happens a lot, the timeout is too short. |

## Connection and key errors

| What you see | What to do |
| --- | --- |
| Connection refused | Check the address. Inside a container, `localhost` is the container itself, so use the server's service name. |
| 401 | The key is missing, wrong or revoked. Test it with `GET /api/v1/whoami`. |
| 403 | The key is valid but has the wrong role or namespace. A worker key cannot start workflows. See [roles](../concepts/auth-and-namespaces.md#roles). |
| 409 when starting | A run with this ID is already open. Use `IsAlreadyStarted` to check for it. |
| 429 | A [namespace limit](../concepts/namespace-limits.md) was reached. Wait as long as the answer says. |

## The server does not start or is not ready

```sh
docker compose ps
docker compose logs --tail=100 server postgres
curl -i http://localhost:7233/healthz
curl -i http://localhost:7233/readyz
```

| What you see | What to do |
| --- | --- |
| Port already in use | Set `SUTRA_PORT` to a free port and use it in your links and clients. |
| `/healthz` works but `/readyz` does not | Sutra cannot use the database yet. Check the address, the password and the migration messages in the log. |
| PostgreSQL will not start | Check the owner of its volume and its major version. Keep the old data, and try any migration on a copy. |

## The database keeps growing

Without a Cloud Storage bucket, finished runs stay in PostgreSQL. Watch free space, keep payloads small, and read [retention and archive](../concepts/retention-and-archive.md). Do not delete rows by hand.

If a payload is missing after a restore, leave cleanup off and follow the [restore runbook](restore-runbook.md).

## Still stuck?

See [how to get help](../../SUPPORT.md). Include the Sutra version, the run's `summary` and the worker's log lines around the problem.
