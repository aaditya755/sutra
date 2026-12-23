# HTTP API

Sutra's API is plain HTTP with JSON bodies. The Go SDK uses it. You can call it with `curl` or from any language.

- Base URL (local): `http://localhost:7233`
- Every route is under `/api/v1/namespaces/{ns}`. `{ns}` is a namespace name, for example `default`.
- All bodies are JSON. Send `Content-Type: application/json`.
- The JSON types are defined in `sdk/api/types.go`. The server and the SDK use the same types.

## Conventions

### Authentication

Every call under `/api/v1` needs an API key in the `Authorization` header:

```
Authorization: Bearer sutra_0123456789abcdef0123456789abcdef01234567
```

- Keys look like `sutra_` followed by 40 hex characters. Create them with the API or the console. The key is shown once.
- Each key has a role (`admin`, `client`, `reader`, `worker`, `viewer` or `custom:<name>`) and a namespace. A key with namespace `*` works in every namespace.
- Auth is on by default. `SUTRA_AUTH=off` turns it off for local dev only.
- Read the full model in [Auth and namespaces](../concepts/auth-and-namespaces.md).

The examples below read the key from `SUTRA_API_KEY`. For the local stack from [Getting started](../guides/getting-started.md), set it to the demo key:

```sh
export SUTRA_API_KEY=sutra_local_dev_admin_key  # Local demo only
```

### Who can call which route

"read" allows admin, client, worker and reader keys. Viewer and custom permissions are listed separately below. An `admin` key can do everything in its namespace. A `client` key cannot poll for tasks. A `worker` key cannot start workflows or manage schedules.

| Route | Needs |
|---|---|
| `GET .../metadata` | viewer, custom role with metadata, or admin |
| `GET .../roles`, `POST .../roles`, `DELETE .../roles/{name}`, `GET .../security-events` | admin |
| `GET /api/v1/whoami` | any valid key |
| `GET /api/v1/namespaces` | any valid key (a `*` key sees all namespaces) |
| `POST /api/v1/namespaces` | global admin (`*`) |
| `PUT .../deletion-policy`, `POST .../cancel-deletion` | global admin, from beta.4 |
| `DELETE /api/v1/namespaces/{ns}` | global admin (`*`) |
| `PUT /api/v1/namespaces/{ns}` | admin |
| `GET /api/v1/namespaces/{ns}/stats` | read |
| `GET .../workflows/{wid}/events`, `.../workflows/{wid}/summary`, `.../workflows/{wid}/pending-activities` | read |
| `GET .../pending-activities`, `GET .../usage` | read |
| `POST /api/v1/namespaces/{ns}/workflows` | client |
| `GET .../workflows`, `GET .../workflows/{wid}`, `GET .../workflows/{wid}/history` | read |
| `GET .../workflows/{wid}/runs`, `.../children`, `.../signals`, `.../archived` | read |
| `POST .../workflows/{wid}/signals`, `.../signal-with-start`, `.../terminate`, `.../cancel` | client |
| `POST .../workflows/{wid}/retry-task` | admin |
| `GET .../schedules`, `GET .../schedules/{id}` | read |
| `POST .../schedules`, `PUT .../schedules/{id}`, `DELETE .../schedules/{id}` | client |
| `POST .../schedules/{id}/pause`, `POST .../schedules/{id}/trigger` | client |
| `GET .../concurrency-groups`, `GET .../queues`, `GET .../queues/{queue}` | read |
| `PUT .../concurrency-groups/{key}`, `PUT .../queues/{queue}`, `PATCH .../queues/{queue}` | admin |
| `POST .../api-keys/expiring`, `POST .../api-keys/{id}/replacement` | admin, from beta.4 |
| `GET .../api-keys`, `POST .../api-keys`, `DELETE .../api-keys/{id}` | admin |
| `POST .../bulk-operations/preview`, `POST .../bulk-operations`, `POST .../bulk-operations/{id}/cancel` | admin |
| `GET .../bulk-operations`, `GET .../bulk-operations/{id}`, `GET .../bulk-operations/{id}/items` | read |
| Worker routes (`.../poll`, `.../complete`, `.../fail`, `.../heartbeat`, `.../release`) | worker (admin also works) |

### Durations

Durations are strings like `"10s"`, `"30m"`, `"1h30m"` (Go duration format). The server also accepts a number of nanoseconds.

### Errors

Every error reply has this body, with a matching HTTP status:

```json
{"code": "NOT_FOUND", "message": "workflow \"order-9\" not found"}
```

| Code | HTTP status | Meaning |
|---|---|---|
| `BAD_REQUEST` | 400 | Bad JSON, missing field, bad `wait`, bad ID, unknown policy, bad schedule spec |
| `UNAUTHENTICATED` | 401 | No `Authorization` header, or the key is wrong or revoked. Check the key. Do not retry with the same key. |
| `PERMISSION_DENIED` | 403 | The key is valid, but its role or namespace does not allow this call. The error message names the key, role and namespace. |
| `NOT_FOUND` | 404 | The workflow, or its open run, does not exist |
| `ALREADY_STARTED` | 409 | An open run already has this workflow ID, or a reuse policy rejected the start |
| `CONFLICT` | 409 | A step or signal was already recorded in a way that clashes (for example a duplicate seq), or a workflow task's `task_number` does not match the run |
| `LEASE_LOST` | 409 | The task's lease token is wrong or expired. The worker must drop its result. |
| `PAYLOAD_TOO_LARGE` | 413 | The body is bigger than `SUTRA_PAYLOAD_MAX` (plus 64 KB of slack) |
| `CANCELED` | 499 | The client closed the request before the server answered |
| `UNAVAILABLE` | 503 | A temporary server or database error. Retry with backoff. |

The SDK retries `5xx` and `429`, and network errors. It does not retry `4xx`, except that it treats `409 LEASE_LOST` as a normal outcome for workers.

### Idempotency

- Start calls are safe to retry if you send the same `request_id`. The server returns the same run, with `started: false`.
- Signal calls are safe to retry if you send the same `request_id`. The server stores the signal once.
- Worker calls (complete, fail, heartbeat, release) are safe to repeat. The lease token protects them.

## Walkthrough: run an order with curl

This uses the `OrderWorkflow` from the [hello example](../../examples/hello/main.go), which charges an order, waits for an approval and ships it. Start [Sutra](../guides/getting-started.md#1-start-sutra) and set `SUTRA_API_KEY` as above.

Start an order. No worker is running yet, so it waits.

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/default/workflows \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' \
  -d '{"workflow_id":"curl-order-1","workflow_type":"OrderWorkflow","queue":"orders","input":{"id":"1","amount":499},"request_id":"start-1"}'
```

```json
{"run_id":"01a2a307-91c0-7e77-af20-3a4f751dedc1","started":true}
```

Send the approval. It is stored until the workflow asks for it.

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/default/workflows/curl-order-1/signals \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' \
  -d '{"name":"approve","payload":"curl","request_id":"approve-1"}'
```

Run the example. Its worker runs your order beside its own, then stops.

```sh
docker compose run --rm hello
```

Check the status. `wait` holds the reply until the order is finished, for up to 10 seconds.

```bash
curl -s "http://localhost:7233/api/v1/namespaces/default/workflows/curl-order-1?wait=10s" \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

The reply has `"status":"COMPLETED"` and `"result":"receipt-1-499 approved by curl, shipped TRK-1"`.

Read the history. It lists the four saved steps: `Charge`, `approve`, the timer and `Ship`.

```bash
curl -s http://localhost:7233/api/v1/namespaces/default/workflows/curl-order-1/history \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

## Client routes

### 1. Start a workflow

`POST /api/v1/namespaces/{ns}/workflows`

Request (`StartWorkflowRequest`):

| Field | Type | Required | Notes |
|---|---|---|---|
| `workflow_id` | string | yes | Your ID. One open run per ID. |
| `workflow_type` | string | yes | The name the worker registered, for example `OrderWorkflow` |
| `queue` | string | yes | Task queue for the workflow |
| `input` | any JSON | no | Passed to the workflow function |
| `request_id` | string | no | Makes the call safe to retry |
| `reuse_policy` | string | no | `ALLOW_DUPLICATE` (default), `ALLOW_DUPLICATE_FAILED_ONLY`, or `REJECT_DUPLICATE` |
| `tags` | object | no | Search labels, for example `{"customer": "acme"}`. See list route. |
| `concurrency_key` | string | no | Puts the run in a concurrency group. If the group is full, the run is `QUEUED`. |
| `priority` | int | no | Higher starts first among `QUEUED` runs of the same group. Default 0. |
| `execution_timeout` | duration | no | Limit for the whole workflow, across continue-as-new. The deadline is fixed at the first start. `0` or missing = no limit. Negative = `400`. See [Timeouts and deadlines](../concepts/timeouts-and-deadlines.md). |
| `run_timeout` | duration | no | Limit for this run. A continue-as-new run gets a fresh one. `0` or missing = no limit. Negative = `400`. |

Example:

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/default/workflows \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' \
  -d '{"workflow_id":"order-42","workflow_type":"OrderWorkflow","queue":"orders","input":{"id":"42","amount":499},"request_id":"req-42-1"}'
```

Response, `200` (`StartWorkflowResponse`):

```json
{"run_id": "6f1d5c2e-8a3b-4f7e-9c10-2b7a1e0d4c55", "started": true}
```

`started` is `false` when the `request_id` matches an earlier call. The `run_id` is that earlier run.

New workflow request receipts survive run archival and are removed when the namespace is deleted. Start request IDs on runs still live at upgrade time are preserved when those runs are archived. An archive created before this upgrade can still enforce workflow ID reuse rules, but it cannot recover a start request ID that was never recorded.

Indexed identifiers such as workflow IDs, workflow types, queues, concurrency keys, and request IDs are limited to 512 UTF-8 bytes on new writes. NUL is invalid. Schedule IDs have a separate 200-byte limit.

Reuse policies, which apply when a **closed** run with the same ID exists:
- `ALLOW_DUPLICATE`: start a new run (default).
- `ALLOW_DUPLICATE_FAILED_ONLY`: start only if the last run `FAILED` or `TERMINATED`. Other closed statuses return `409 ALREADY_STARTED`.
- `REJECT_DUPLICATE`: any earlier run blocks the start, with `409 ALREADY_STARTED`.

Errors: `400` for missing fields or an unknown reuse policy, `409 ALREADY_STARTED` when an open run has the same ID.

### 2. List and search workflows

`GET /api/v1/namespaces/{ns}/workflows`

Query parameters (all optional; filters combine with AND):

| Name | Meaning |
|---|---|
| `status` | Comma list, any of: `QUEUED`, `RUNNING`, `COMPLETED`, `FAILED`, `CANCELED`, `TERMINATED`, `CONTINUED_AS_NEW`, `TIMED_OUT`, `BLOCKED` (open runs whose code no longer matches their journal). The parameter may also be repeated. |
| `type` | Comma list of workflow types |
| `queue` | Task queue |
| `id_prefix` | Workflow IDs starting with this |
| `run_id` | One run |
| `tag.<key>=<value>` | Tag `<key>` equals `<value>` (string). Keys may contain dots, e.g. `tag.sutra.backfill=<id>`. Repeat for more tags. |
| `created_after`, `created_before` | RFC3339 times. `created_at >= after` and `< before`. |
| `closed_after`, `closed_before` | RFC3339 times, on `closed_at` (open runs never match) |
| `schedule_id`, `parent_run_id`, `concurrency_key` | Runs started by this schedule / children of this run / in this concurrency group |
| `has_task_error` | `true`: runs whose last workflow task failed (includes BLOCKED); `false`: the others |
| `order` | `created_desc` (default, newest first), `created_asc`, `closed_desc` (most recently closed first; lists closed runs only) |
| `limit` | 1–1000. Default 100. |
| `cursor` | The `next` value of the previous page (must be used with the same `order` and filters) |
| `count` | `true` also returns the total number of matching runs, counted up to 100,000 |

Response, `200`. `input` and `result` are left out to keep the list small.

```json
{"runs": [{"run_id": "...", "workflow_id": "order-42", "workflow_type": "OrderWorkflow",
           "queue": "orders", "status": "RUNNING", "created_at": "2026-11-17T10:00:00Z"}],
 "next": "eyJvIjoiY3JlYXRlZF9kZXNjIiwidCI6...",
 "count": 100000, "count_capped": true}
```

- `next` is empty on the last page. Paging is by key (sort time + run ID), not by offset: each run is returned once even while runs are created or closed, and page 500 is as fast as page 1. Runs created after you started paging show up only in `created_asc` (at the end).
- `count_capped: true` means "at least 100,000" (show it as `100000+`). `count` is left out unless `count=true`.
- Errors: `400 BAD_REQUEST` for an unknown status, a bad time, `limit` out of range, or a cursor from another order.
- SDK: `client.SearchWorkflows(ctx, sutra.ListOptions{...})` for one page; `for run, err := range client.Workflows(ctx, opts)` for all pages.

Example: failed runs of two types in the last hour, with a total:
`GET .../workflows?status=FAILED&type=Charge,Refund&created_after=2026-11-27T09:00:00Z&count=true`

### 3. Get a workflow run

`GET /api/v1/namespaces/{ns}/workflows/{wid}`

Query parameters (all optional):

| Name | Meaning |
|---|---|
| `run_id` | Get this run. Without it, you get the newest run of the workflow ID. |
| `wait` | A duration, for example `30s`. The server waits up to this long for the run to close, then replies. Capped at `SUTRA_POLL_TIMEOUT` (60s by default). |

Response, `200` (`Run`):

```json
{
  "run_id": "6f1d...",
  "workflow_id": "order-42",
  "workflow_type": "OrderWorkflow",
  "queue": "orders",
  "status": "COMPLETED",
  "input": {"id": "42", "amount": 499},
  "result": "receipt-42-499 approved by alice",
  "task_error": null,
  "created_at": "2026-11-17T10:00:00Z",
  "closed_at": "2026-11-17T10:00:05Z"
}
```

Fields:
- `status`: `QUEUED` (waiting for a concurrency slot), `RUNNING`, `COMPLETED`, `FAILED`, `CANCELED`, `TERMINATED`, `CONTINUED_AS_NEW` or `TIMED_OUT` (passed its execution or run timeout; the error type is `WorkflowExecutionTimeout` or `WorkflowRunTimeout`).
- `deadline` (time, optional): when this run closes as `TIMED_OUT` if still open. It is the earlier of `execution_deadline` and the run timeout.
- `execution_deadline` (time, optional): the deadline for the whole workflow. It is kept across continue-as-new.
- `run_timeout` (duration, optional): the run timeout this run was started with.
- `scheduled_for` (time, optional): for schedule and backfill runs, the fire time this run stands for. Use it instead of the clock.
- `schedule_id` (string, optional): the schedule that started the run.
- `backfill_id` (string, optional): the backfill that started the run.
- `result`: the value the workflow returned, when `COMPLETED`.
- `error` (`Error`): why the run ended, when it is not `COMPLETED`. An `Error` has `type`, `message` and `non_retryable`.
- `task_error` (`Error`): the last workflow-task error. The run stays `RUNNING` while this is set. Example: `NonDeterminism` or `Panic`. It clears when the next task succeeds.
- `blocked` (bool): `true` when `task_error` is `NonDeterminism`. The run waits for code that matches its journal. See [Versioning and BLOCKED runs](../concepts/versioning-and-blocked.md).
- `tags` (object): search labels. See [Tags, search and state](../concepts/tags-search-state.md).
- `state` (any JSON): the last value saved with `SetState`.
- `concurrency_key`, `priority`: the concurrency group and its priority, if any.
- `parent_run_id`: set for a child workflow.
- `continued_from`: set when this run was started by continue-as-new.
- `task_count` (int): how many workflow tasks have finished for this run.
- `versions` (object): the `GetVersion` choices this run made.

Errors: `404 NOT_FOUND` when there is no such run. `400` for a bad `wait` or `run_id`.

`wait` example: `GET ...?wait=30s` returns at once if the run is already closed. Otherwise it waits up to 30 seconds and returns the current status. It does not return a result until the run closes. Poll again if the status is still `RUNNING`.

The single-run GET accepts optional `view=summary`, `input`, `result` or `state`. The summary returns run metadata. The other views include only the named payload with the metadata. The default returns the complete run.

For run-specific actions use `POST .../workflows/{wid}/runs/{rid}/{action}`, where the action is `signals`, `cancel`, `terminate` or `retry-task`. These routes use the same request bodies and permissions as the workflow-level actions. The server verifies the run ID while holding the open run lock and returns `409 CONFLICT` if another execution now owns that workflow ID. Older replicas return a missing-route error during a rolling upgrade. The workflow-level routes continue to target the current open run.

### 4. Get the history (journal)

`GET /api/v1/namespaces/{ns}/workflows/{wid}/history`

Query: `run_id` (optional, as above).

The default response contains the run and its steps in sequence order, including resolved payloads. Add `view=summary` for the console timeline. This omits run input, result and state, and step inputs, outputs, heartbeat payloads and activity options. For open runs it also returns `pending_activities`, keyed by step number, with the eligible time, assigned worker and applicable lease, attempt and overall deadlines.

Use `GET .../workflows/{wid}/steps/{seq}?run_id={run_id}` to fetch one full step, including its payloads and activity settings. Both reads require namespace read access.

```json
{
  "run": {"run_id": "...", "status": "RUNNING", "...": "..."},
  "steps": [
    {"seq": 1, "kind": "activity", "name": "Charge", "status": "COMPLETED",
     "output": "receipt-42-499", "attempt": 1, "scheduled_at": "...", "closed_at": "..."},
    {"seq": 2, "kind": "signal", "name": "approve", "status": "COMPLETED",
     "output": "alice", "signal_id": 17, "scheduled_at": "...", "closed_at": "..."},
    {"seq": 3, "kind": "timer", "name": "timer", "status": "SCHEDULED",
     "fire_at": "2026-11-20T10:00:00Z", "scheduled_at": "..."}
  ]
}
```

Step fields:
- `kind`: `activity`, `timer`, `local`, `signal` or `child`.
- `status`: `SCHEDULED`, `STARTED`, `COMPLETED`, `FAILED` or `CANCELED`.
- `seen_task`: the workflow task number that first saw this step's result. This is what keeps replay in order.
- `cancel_requested` (bool): an activity was asked to cancel and has not closed yet.
- `child_run_id`: child steps only: the child's run ID.
- `attempt`: the current or last attempt number (activities).
- `error`: the last error (an activity keeps its last failed attempt here while it retries).
- `heartbeat` and `last_heartbeat_at`: the last heartbeat details (activities).
- `fire_at`: when a timer fires.
- `signal_id`: the signal that was received (signal steps).

Errors: `404 NOT_FOUND`.

### 5. Send a signal

`POST /api/v1/namespaces/{ns}/workflows/{wid}/signals`

Request (`SignalRequest`):

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | yes | The signal name the workflow receives |
| `payload` | any JSON | no | The value passed to `Receive` |
| `request_id` | string | no | Same `request_id` on the same run = stored once |

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/default/workflows/order-42/signals \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' \
  -d '{"name":"approve","payload":"alice","request_id":"sig-1"}'
```

Response, `200`: `{}`

Errors: `400` for an empty `name`. `404 NOT_FOUND` when no run with this ID is open.

### 6. Terminate a run

`POST /api/v1/namespaces/{ns}/workflows/{wid}/terminate`

Request (`TerminateRequest`): `{"reason": "bad input"}`

Stops the open run now. Its status becomes `TERMINATED`, with `error` type `Terminated` and the reason. Its tasks are removed. A worker still running an activity for it gets `LEASE_LOST` on its next heartbeat. Child runs follow their parent-close policy.

Response, `200`: `{}`. Errors: `404 NOT_FOUND` when no run with this ID is open.

### 6a. Cancel a run

`POST /api/v1/namespaces/{ns}/workflows/{wid}/cancel`

Request (`CancelRequest`): `{"reason": "customer asked"}`

Asks the open run to stop. This sends the reserved signal `sutra.cancel`. The workflow's context is canceled, so it can clean up and then return. It closes as `CANCELED`. A run that is `QUEUED` is canceled at once.

Response, `200`: `{}`. Errors: `404 NOT_FOUND` when no run with this ID is open.

### 6b. Retry a workflow task now

`POST /api/v1/namespaces/{ns}/workflows/{wid}/retry-task`

Request: `{}`

Runs the waiting workflow task of the open run now, instead of after its backoff. Use it after you deploy fixed code for a BLOCKED run.

Response, `200`: `{}`. Errors: `404 NOT_FOUND` when no run with this ID is open.

## Worker routes

Workers call these. The SDK calls them for you.

### 7. Poll for a workflow task

`POST /api/v1/namespaces/{ns}/queues/{queue}/workflow-tasks/poll`

Request (`PollRequest`): `{"worker_id": "host:123:abcd1234"}`

Workers can set `omit_consumed_signal_payloads` to `true`. A consumed signal keeps its metadata while its payload is available as `output` on the journal step identified by `consumed_seq`. Polls without the option receive the full mailbox payloads, and servers that predate the option continue to send them.

- Waits up to `SUTRA_POLL_TIMEOUT` for a task.
- `200` with a `WorkflowTask` when a task is claimed.
- `204` (no body) when no task came in time. Poll again.

`WorkflowTask` fields:

| Field | Meaning |
|---|---|
| `task_id` | ID used in the complete / fail / heartbeat calls |
| `lease_token` | The fencing token. Send it back. |
| `attempt` | Which try this task is on |
| `task_number` | This task's number (the run's `task_count` + 1). Send it back on complete. |
| `run` | The run, as in route 3 (no input is needed here, but it is included) |
| `steps` | The full journal so far. Each step has `seen_task`. |
| `signals` | Every signal of the run, oldest first, with `id`, `name`, `seen_task`, `consumed_seq`, and `payload` when included. |

### 8. Complete a workflow task

`POST /api/v1/namespaces/{ns}/workflow-tasks/{id}/complete`

Request (`CompleteWorkflowTaskRequest`):

```json
{
  "lease_token": "9b2f...",
  "task_number": 4,
  "seen_steps": [7, 8],
  "seen_signals": [17],
  "commands": [
    {"kind": "schedule_activity", "seq": 1, "name": "Charge", "input": {"id": "42"},
     "activity": {"queue": "orders", "start_to_close": "30s",
                  "retry_policy": {"initial_interval": "1s", "max_attempts": 5}}},
    {"kind": "start_timer", "seq": 2, "duration": "72h"}
  ]
}
```

Fields:
- `task_number`: must equal the run's `task_count` + 1. Otherwise `409 CONFLICT`.
- `seen_steps`: closed steps this task saw for the first time. The server sets their `seen_task`.
- `seen_signals`: signals this task saw for the first time. The server sets their `seen_task`.

Command kinds (the SDK sends these):
- `schedule_activity`: start an activity (`seq`, `name`, `input`, `activity` options).
- `start_timer`: start a timer (`seq`, `duration`).
- `cancel_timer`: cancel a timer (`seq`).
- `cancel_activity`: cancel an activity (`seq`).
- `start_child`: start a child workflow (`seq`, `name` = its type, `input`, `child` options).
- `cancel_child`: ask a child to cancel (`seq`).
- `record_local`: save a local step (`seq`, `name`, `output` or `error`).
- `consume_signal`: mark a signal as received (`seq`, `signal_id`).
- `complete_workflow`: end the run as `COMPLETED` (`output`).
- `fail_workflow`: end the run as `FAILED` (`error`).
- `cancel_workflow`: end the run as `CANCELED` (`error`). Sent when the workflow returns the canceled error after a cancel request.
- `continue_as_new`: close this run as `CONTINUED_AS_NEW` and start a new run (`input`).
- `set_version`: save a `GetVersion` choice (`name` = change ID, `version`).
- `set_tags`: replace the run's tags (`tags`).
- `set_state`: save the run's state (`output`).

All commands are applied in one transaction. Nothing is applied if any command fails.

Response, `200`: `{}`

Errors: `409 LEASE_LOST` if the token is wrong or expired. `409 CONFLICT` if the task number is wrong, a seq already exists, or a signal is no longer waiting. `400` for a bad command.

### 9. Fail a workflow task

`POST /api/v1/namespaces/{ns}/workflow-tasks/{id}/fail`

Request (`FailWorkflowTaskRequest`): `{"lease_token": "...", "error": {"type": "Panic", "message": "..."}}`

The run stays `RUNNING`. Its `task_error` is set, and the task is retried with backoff (1s, 2s, 4s ... up to 1 minute). Response `200`: `{}`. Error `409 LEASE_LOST`.

### 9a. Heartbeat a workflow task

`POST /api/v1/namespaces/{ns}/workflow-tasks/{id}/heartbeat`

Request (`WorkflowTaskHeartbeatRequest`): `{"lease_token": "..."}`

Renews the lease of a workflow task while its code runs. The SDK sends one every `WorkflowTaskHeartbeat` (5 seconds by default). Response `200`: `{}`. Error `409 LEASE_LOST`.

### 10. Poll for an activity task

`POST /api/v1/namespaces/{ns}/queues/{queue}/activity-tasks/poll`

Request: `{"worker_id": "..."}`. Responses: `200` with an `ActivityTask`, or `204` when none came in time.

`ActivityTask` fields:

| Field | Meaning |
|---|---|
| `task_id` | ID for the heartbeat, complete, fail and release calls |
| `lease_token` | The fencing token |
| `run_id`, `workflow_id`, `workflow_type` | Which run |
| `seq`, `name` | Which step, and the activity name |
| `input` | The activity input |
| `attempt` | Attempt number, starting at 1 |
| `heartbeat` | Details from the last heartbeat (from any earlier attempt) |
| `options` | The `ActivityOptions` (queue, timeouts, retry policy) |
| `deadline` | End of this attempt (when `start_to_close` is set) |
| `idempotency_key` | `<run_id>/<seq>`. Same for every attempt. |

### 11. Heartbeat an activity

`POST /api/v1/namespaces/{ns}/activity-tasks/{id}/heartbeat`

Request (`HeartbeatRequest`): `{"lease_token": "...", "details": {"done": 41200}}`

Extends the lease by the heartbeat timeout, and saves `details`.

Response, `200` (`HeartbeatResponse`): `{"cancel_requested": false}`

`cancel_requested` is `true` when the workflow canceled this activity. The worker should stop its work. Errors: `409 LEASE_LOST` when the attempt no longer belongs to this worker.

### 12. Complete an activity

`POST /api/v1/namespaces/{ns}/activity-tasks/{id}/complete`

Request (`CompleteActivityRequest`): `{"lease_token": "...", "output": "receipt-42"}`

Saves the output, marks the step `COMPLETED`, and queues the workflow task. Response `200`: `{}`. Error `409 LEASE_LOST`.

### 13. Fail an activity attempt

`POST /api/v1/namespaces/{ns}/activity-tasks/{id}/fail`

Request (`FailActivityRequest`): `{"lease_token": "...", "error": {"type": "GatewayDown", "message": "...", "non_retryable": false}}`

The server applies the retry policy. If another try is allowed, it schedules it. If not, it marks the step `FAILED` and queues the workflow task. Response `200`: `{}`. Error `409 LEASE_LOST`.

### 14. Release an activity

`POST /api/v1/namespaces/{ns}/tasks/{id}/release`

Request (`ReleaseTaskRequest`): `{"lease_token": "..."}`

Gives the task back to the queue at once, without counting a failed attempt. Used on worker shutdown. Response `200`: `{}`. Error `409 LEASE_LOST`.

## Admin routes

These set limits. They are used by operators and by the SDK's `SetConcurrencyLimit`, `ListConcurrencyGroups` and `SetQueueLimits`.

### 15. Set a concurrency limit

`PUT /api/v1/namespaces/{ns}/concurrency-groups/{key}`

Request (`ConcurrencyGroup`): `{"key": "batch:acme", "max_running": 40}`

Sets how many runs of the group may be `RUNNING` at once. Raising it starts queued runs at once. Response `200`: `{}`. Error `400` if `max_running` is negative.

### 16. List concurrency groups

`GET /api/v1/namespaces/{ns}/concurrency-groups`

Response, `200`: `{"groups": [{"key": "batch:acme", "max_running": 40, "running": 40, "queued": 1460}]}`

### 17. Set queue limits

`PUT /api/v1/namespaces/{ns}/queues/{queue}`

Request (`QueueSettings`): `{"max_running": 10, "max_rate": 5, "burst": 5, "paused": false}`

Replaces **all** the limits of the queue. Leave out a field to clear it. `max_running` and `max_rate` must be positive when set. `burst` below 1 becomes 1. Response `200`: `{}`.

Limits apply to activity tasks on the queue.

### 18. Get queue limits

`GET /api/v1/namespaces/{ns}/queues/{queue}`

Response, `200` (`QueueSettings`). A queue with no limits returns only its name.

## Phase 3 routes

These routes add namespaces, API keys, schedules, archives, stats and queue PATCH. Each route is listed with the role it needs in [Who can call which route](#who-can-call-which-route).

### 19. Who am I

`GET /api/v1/whoami`

Response, `200` (`WhoAmI`): `{"name": "invoice-service", "namespace": "billing", "role": "client"}`. Use it to check a key. With `SUTRA_AUTH=off`, it also sets `"auth_off": true`.

### 20. List namespaces

`GET /api/v1/namespaces`

Response, `200`: `{"namespaces": [{"name": "billing", "retention_days": 30, "created_at": "..."}]}`. A `*` key sees every namespace. Other keys see only their own.

### Create a namespace

`POST /api/v1/namespaces`

Send `{"name":"billing","retention_days":30}` with a global admin key. Start the name with a letter or number and use only letters, numbers, hyphens and underscores. Retention must be between 1 and 3650 days. The response contains the created namespace. An existing name returns `409 CONFLICT` and keeps its current retention.

### Scoped access and security activity

These endpoints require migration 0032. All paths below are relative to `/api/v1/namespaces/{ns}`. See the [permission table](../concepts/auth-and-namespaces.md#give-a-team-limited-access).

- `POST /roles` creates a fixed policy. Use a name starting with `custom:` followed by a lowercase letter and up to 47 lowercase letters, digits, hyphens or underscores. All lists must have 1–64 unique entries. Wildcards are rejected.
- `GET /roles` returns active definitions under `roles`. Supply the complete name in the key creation request. `DELETE /roles/{name}` permanently retires it and revokes linked keys.
- `GET /metadata` returns `counts` containing only `queue`, `workflow_type`, `status` and `count` for the most recent 500 matching runs in the live database.
- `GET /security-events?action=role.create` returns up to 50 committed events, newest ID first. Omit `action` for all events. Pass the returned `next` as `before` to fetch older events.

Example role request

```json
{"name":"custom:payments-watch","permissions":["metadata"],"queues":["billing"],"workflow_types":["Invoice"]}
```

### Delete a namespace

From beta.4, protection defaults to on. A global admin must first use `PUT .../deletion-policy` with all three fields, for example `{"confirm":"billing","protected":false,"recovery_days":7}`. Choose 0 through 90 days. Zero permits immediate purge. A protected namespace returns 409 on deletion.

For a pending request, use the `deletion_id` and `purge_after` returned by the namespace list. A global admin can send `POST .../cancel-deletion` with `{"confirm":"billing","deletion_id":"<current UUID>"}` before the deadline. A stale request or expired window returns 409. Cancellation enables protection again and leaves keys revoked and schedules paused. Ordinary retention continues. A retry never extends the deadline.

`DELETE /api/v1/namespaces/{ns}` with `{"confirm":"<namespace name>"}` starts or retries deletion. Use a global admin key. The `default` namespace and the global scope `*` are reserved. Open workflows and enabled schedules return `409`.

A `202` means Sutra accepted the job, disabled new namespace work, and revoked namespace keys. Poll `GET /api/v1/namespaces` for `deleting: true` and any `deletion_error`. If cleanup stops with an error, resolve its cause and repeat the confirmed request. When cleanup finishes, the namespace disappears from the list. Repeating deletion after completion returns `200`. The name remains reserved for stale clients and retries.

Sutra removes runs and their tasks, steps and signals, schedules, keys, queue limits, concurrency groups, payload objects, JSON archives and Parquet exports. The job resumes after a server restart. It cleans the configured bucket, including object versions. GCS retention, holds and soft-delete policies still apply, and database backups and exported copies follow their own retention. Use deletion only after all Sutra replicas are upgraded and keep the original bucket configured through cleanup.

### 21. Set a namespace's retention

`PUT /api/v1/namespaces/{ns}`

Request (`Namespace`): `{"retention_days": 90}`. Must be between 1 and 3650. The namespace is created if it does not exist yet. Response `200`: `{}`. Errors: `400` for a bad number. See [Retention and archive](../concepts/retention-and-archive.md).

### 22. Namespace stats

`GET /api/v1/namespaces/{ns}/stats`

Response, `200` (`Stats`):

```json
{
  "open": {"RUNNING": 12, "QUEUED": 3},
  "closed_24h": {"COMPLETED": 900, "FAILED": 4},
  "blocked": 0,
  "queues": [{"name": "sync", "max_running": 50, "workflow_ready": 0, "activity_ready": 2,
              "activity_running": 10, "oldest_ready_seconds": 1.4, "paused": false}],
  "groups": [{"key": "batch:acme", "max_running": 40, "running": 40, "queued": 1460}],
  "schedules": 7
}
```

The Overview page of the console uses this.

### 23. List runs of one workflow ID

`GET /api/v1/namespaces/{ns}/workflows/{wid}/runs`

Every run that used this workflow ID, newest first, up to 200. Use it to see past runs after the first one closed. Response `200` (`ListRunsResponse`), with `input`, `result` and `state` left out.

### 24. Children, signals and archived runs

- `GET .../workflows/{wid}/children?run_id=...`: the child runs of a run. Response `200`: `ListRunsResponse`.
- `GET .../workflows/{wid}/signals?run_id=...`: every signal a run received, oldest first. Response `200`: `{"signals": [Signal]}`.
- `GET .../workflows/{wid}/archived`: closed runs of this workflow ID that were moved to the archive. Response `200`: `{"runs": [ArchivedRun]}`. Each row has `object`, the GCS file name. See [Retention and archive](../concepts/retention-and-archive.md).

`run_id` is optional. Without it, the newest run of the workflow ID is used.

### 25. Schedules

A schedule starts a workflow on a timetable. See [Schedules](../concepts/schedules.md).

| Method and path | Role | What it does | Reply |
|---|---|---|---|
| `GET .../schedules` | read | List schedules | `200` `{"schedules": [Schedule]}` |
| `POST .../schedules` | client | Create a schedule | `200` `Schedule`. `409 ALREADY_STARTED` if the ID exists. |
| `GET .../schedules/{id}` | read | Get one, with upcoming fires and the last 10 runs | `200` `ScheduleDetail` |
| `PUT .../schedules/{id}` | client | Replace the settings. Counters are kept. Send `paused` too. | `200` `Schedule`. `404` if missing. |
| `DELETE .../schedules/{id}` | client | Delete the schedule. Its runs are not touched. | `200` `{}`. `404` if missing. |
| `POST .../schedules/{id}/pause` | client | Body `{"paused": true, "note": "why"}`. `false` resumes it. | `200` `{}` |
| `POST .../schedules/{id}/trigger` | client | Start one run now, ignoring the overlap policy | `200` `{"workflow_id": "...", "run_id": "..."}` |

Create example:

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/billing/schedules \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' \
  -d '{"id":"daily-invoices",
       "spec":{"cron":"0 2 * * *","timezone":"Asia/Kolkata","jitter":"5m"},
       "overlap":"SKIP",
       "catchup_window":"6h",
       "action":{"workflow_type":"InvoiceRun","queue":"billing","input":{"region":"in"}}}'
```

Fields of `Schedule`:
- `spec`: `cron` or `interval`, plus `timezone`, `jitter`, `start_at`, `end_at`.
- `overlap`: `SKIP` (default), `BUFFER_ONE`, `ALLOW_ALL`, `CANCEL_OTHER`, `TERMINATE_OTHER`.
- `catchup_window`: default `1h`.
- `action`: `workflow_type`, `queue` (both required), `input` (max 64 KB), `tags`, `concurrency_key`, `priority`.
- Read only: `next_fire_at`, `last_fire_at`, `last_workflow_id`, `fires_total`, `skipped_total`.

Errors: `400 BAD_REQUEST` for a bad cron or interval, an unknown timezone, both `cron` and `interval`, neither, an unknown overlap, or a missing field.

### 26. Queue limits: list and PATCH

`GET /api/v1/namespaces/{ns}/queues` returns `200` `{"queues": [QueueInfo]}`. Each queue has its limits and its counts: `workflow_ready`, `activity_ready`, `activity_running`, `oldest_ready_seconds`.

`PATCH /api/v1/namespaces/{ns}/queues/{queue}` changes **only the fields you send**:

| Send | Effect |
|---|---|
| `"max_running": 10` | Set the limit to 10 |
| `"max_running": null` | Clear the limit (no limit) |
| `"max_rate": 5` | Set the rate to 5 per second |
| `"max_rate": null` | Clear the rate |
| `"burst": 5` | Set the burst |
| `"paused": true` | Pause activity starts on the queue |

Fields you leave out keep their values. Any other field name gets `400`. A `max_running` below 0, or a `max_rate` of 0 or less, gets `400`.

```bash
curl -s -X PATCH http://localhost:7233/api/v1/namespaces/billing/queues/sync \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' -d '{"paused": true}'
```

Response `200`: the queue's settings. The SDK has `PauseQueue` for the `paused` field only.

Compare with `PUT .../queues/{queue}` (route 17), which replaces all the limits. A field you leave out in a `PUT` is cleared.

### 27. API keys

Admin only. See [Auth and namespaces](../concepts/auth-and-namespaces.md).

- `GET .../api-keys`: list keys in the namespace. Response `200`: `{"keys": [APIKey]}`. The key itself is never shown again. Each row has `prefix`, `role`, `last_used_at` and `revoked_at`.
- From beta.4, use `POST .../api-keys/expiring` with the same body plus a required future `expires_at` in RFC 3339 format. The list includes expiry. Reader keys can read workflow contents and export history.
- `POST .../api-keys`: body `{"name": "invoice-service", "role": "client"}`. Choose a built-in role or an active custom role in the same namespace. Response `200`: `{"id": "...", "key": "sutra_..."}`. Save the `key` now. It is not shown again.
- `POST .../api-keys/{id}/replacement` takes a future `expires_at` and returns a new key once with the same role and namespace. Switch consumers, verify use, then revoke the old ID. If the response is lost, list keys and find `replaces_id`. Revoke the unused replacement before retrying. An existing unrevoked replacement returns 409.
- `DELETE .../api-keys/{id}`: revoke a key. Response `200`: `{}`. `404` if the key is not an active key in this namespace.

## Health and metrics routes

These are outside `/api/v1`. They need no key.

| Route | Reply |
|---|---|
| `GET /healthz` | Liveness. `200` with `"starting"` while the server starts, `200` with `"ok"` when every background loop is healthy, `503` with `"unhealthy"` and the loop list when a loop is stuck or keeps crashing. The database is never a reason for `503`; when its ping fails the body shows `"database":"unreachable"`. |
| `GET /readyz` | Readiness. `200 ok` when the server is ready, not draining, and the database answers within 2 seconds. Otherwise `503` (starting, draining, or database down). |
| `GET /metrics` | Prometheus text format. See [Metrics and alerts](metrics.md). Keep it inside your network. |
| `GET /sutra-con/` | The web console. `/` redirects here. |

## Path prefix /sutra-con

The console and the API are also served under `/sutra-con`. The public URL uses this prefix. A path prefix is the start of the URL that every page shares.

- The console is at `/sutra-con/`. Old `/ui/...` links redirect (301, a "moved permanently" reply) to `/sutra-con/...`. `/` redirects to `/sutra-con/`.
- The API is also at `/sutra-con/api/v1/...`. It is the same API with the same key checks. The plain `/api/v1/...` path still works. Workers and the SDK use it inside the cluster.
- `/metrics`, `/healthz` and `/readyz` are not under `/sutra-con`. They stay internal.
- A missing static file gets `404`, not the HTML page. A static file is a JS, CSS or image file. This covers anything under `/sutra-con/assets/`, and a top-level name with a file extension, such as `/sutra-con/x.js`. App pages such as `/sutra-con/console/workflows/order-1.v2` still get the HTML page.
- The console accepts only `GET` and `HEAD` (a `HEAD` asks for the headers only). Other methods get `405`.

Why the `404`: during a rolling deploy, new pods replace old ones one at a time. A browser can load a new `index.html` and then ask an old pod for a new file. It gets a clean `404`, and a page refresh fixes it.

```bash
curl -s http://localhost:7233/sutra-con/api/v1/whoami -H "Authorization: Bearer $SUTRA_API_KEY"
```

### Active worker assignments

`GET /api/v1/namespaces/{ns}/workers` requires namespace read access. It returns a `workers` array grouped by worker identity and queue, with `workflow_tasks` and `activity_tasks` counts. Each count represents currently valid task leases across server replicas. Idle pollers have no lease. Processes configured with the same identity on the same queue appear together.

## Inspect waits and messages

Read the run history for timer steps and the signals endpoint for received messages. To send a message even if the workflow has not started, use [signal-with-start](../concepts/signal-with-start.md).

## Diagnostics routes

These routes show why a run is slow or stuck: its event history, what it waits on, and namespace usage. Every route needs a valid key for the namespace (`read`). A bad query value returns `400 BAD_REQUEST`. An unknown workflow or run returns `404 NOT_FOUND`.

See [Event history](../concepts/event-history.md), [Activities: seeing a stuck activity](../concepts/activities.md#seeing-a-stuck-activity) and [Usage](../concepts/usage.md).

Numbers 28 to 32 continue the list above. Numbers 25 to 27 are already used.

### 28. Get the event history

`GET /api/v1/namespaces/{ns}/workflows/{wid}/events`

Query:
- `run_id`: the run. Default: the newest run.
- `cursor`: the `next` value from the previous page. Default: start of the history.
- `limit`: 1 to 1000. Default 100.
- `order`: `asc` (default) or `desc` (newest first).
- `type`: a comma list of event types to keep, for example `type=ActivityAttemptFailed,ActivityFailed`.
- `seq`: only the events of this step, for example `seq=3`. A bad value returns `400 BAD_REQUEST`.

Response, `200`:

```json
{
  "events": [
    {"id": 101, "number": 1, "at": "2026-11-26T10:00:00Z", "type": "WorkflowStarted",
     "details": {"workflow_type": "OrderWorkflow", "queue": "orders", "input_bytes": 212}},
    {"id": 104, "number": 4, "at": "2026-11-26T10:00:03Z", "type": "ActivityAttemptFailed",
     "seq": 1, "attempt": 1, "worker": "worker-7",
     "details": {"error": {"type": "GatewayDown", "message": "payment gateway returned 503"},
                 "retry_in_ms": 1000, "next_attempt_at": "2026-11-26T10:00:04Z"}}
  ],
  "total": 9,
  "attempt_event_cap": 50,
  "next": "104"
}
```

- `number` counts 1, 2, 3 ... inside the run. `id` is global and only goes up.
- `total` is the count of all events in the run. Filters do not change it.
- `next` is set only when the page is full. Send it back as `cursor`.
- `attempt_event_cap` (int): the cap on per-attempt events. Attempts 1 to this number are kept, then every 100th attempt. `0` means all attempts are kept.

### 29. Get the run summary

`GET /api/v1/namespaces/{ns}/workflows/{wid}/summary`

Query: `run_id` (optional, as above).

The header of a run page. For a closed run, `blockers` and `pending_activities` are empty.

```json
{
  "run": {"run_id": "3f9c2a8e-6b1d-4e0a-9c55-1d2f8a7b9e10", "workflow_id": "order-42",
          "workflow_type": "OrderWorkflow", "status": "RUNNING", "queue": "orders"},
  "parent_workflow_id": "",
  "event_count": 9,
  "attempt_event_cap": 50,
  "history_bytes": 4120,
  "step_counts": {"COMPLETED": 2, "SCHEDULED": 1},
  "open_children": 0,
  "actions": {"workflow": 1, "activity_attempts": 4, "timers": 0, "signals": 0,
              "child_workflows": 0, "local_steps": 0, "total": 5},
  "blockers": [
    {"kind": "activity", "seq": 3, "name": "Charge", "state": "RETRY_WAIT",
     "until": "2026-11-26T10:05:00Z",
     "detail": "Charge is waiting to retry: attempt 3 / 5. Last failure: GatewayDown: payment gateway returned 503"}
  ],
  "pending_activities": [
    {"seq": 3, "name": "Charge", "queue": "orders", "state": "RETRY_WAIT", "attempt": 3,
     "max_attempts": 5, "ready_at": "2026-11-26T10:05:00Z", "next_attempt_at": "2026-11-26T10:05:00Z"}
  ]
}
```

- `blockers.kind` is one of `activity`, `timer`, `child`, `workflow_task`, `concurrency` or `idle`.
- `detail` is one plain sentence. Show it to people as-is. It has no relative times such as "in 42s". For times, use `until` (when the wait ends) or `since` (when it began). A timer's `detail` says "fires at 2026-11-29 12:00:00 UTC".
- `actions.total` is the same kind of count as in [Usage](../concepts/usage.md). A child workflow start counts as 2 actions in `total`, but `child_workflows` is still a plain count of starts.
- `attempt_event_cap` (int): the same cap as in the events route (route 28). `0` means all attempts are kept.
- `workflow_task` appears only when the run has a workflow task right now.

### 30. Pending activities of one run

`GET /api/v1/namespaces/{ns}/workflows/{wid}/pending-activities`

Query: `run_id` (optional, as above).

Lists the activities of the run that have not finished. Each one is in state `SCHEDULED`, `STARTED`, `RETRY_WAIT` or `CANCEL_REQUESTED`. Here, an activity is on **attempt 214** and its `max_attempts` is `0`, which means **no limit**. In the run summary text, this shows as `214 / ∞`.

```json
{
  "pending_activities": [
    {"workflow_id": "order-42", "run_id": "3f9c2a8e-6b1d-4e0a-9c55-1d2f8a7b9e10",
     "workflow_type": "OrderWorkflow", "seq": 4, "name": "DeliverWebhook",
     "queue": "webhooks", "state": "RETRY_WAIT", "attempt": 214, "max_attempts": 0,
     "queue_paused": false, "ready_at": "2026-11-26T10:20:00Z",
     "next_attempt_at": "2026-11-26T10:20:00Z", "current_retry_interval_ms": 100000,
     "last_started_at": "2026-11-26T10:18:20Z", "last_attempt_failed_at": "2026-11-26T10:18:20Z",
     "last_failure": {"type": "HTTPStatus", "message": "receiver returned 503"},
     "last_worker": "worker-7", "schedule_deadline": "2026-11-27T10:00:00Z"}
  ]
}
```

- `attempt` is the attempt running now, or the next one.
- `max_attempts` of `0` means unlimited. The `current_retry_interval_ms` is capped by the retry policy's `MaxInterval`.
- `worker` (if set) holds the attempt now. `last_worker` ran the latest one.
- `schedule_deadline` is the overall time limit (`ScheduleToClose`), if one is set.

### 31. Pending activities in a namespace

`GET /api/v1/namespaces/{ns}/pending-activities`

Query:
- `state`: `SCHEDULED`, `STARTED`, `RETRY_WAIT` or `CANCEL_REQUESTED`. Default: any.
- `queue`: only this queue.
- `name`: only this activity name.
- `min_attempt`: only activities on this attempt or later. For example `100` finds the ones that keep failing.
- `limit`: 1 to 500. Default 100.

The most retried activities come first. Each row also has `workflow_id`, `run_id` and `workflow_type`.

```bash
curl -s "http://localhost:7233/api/v1/namespaces/default/pending-activities?state=RETRY_WAIT&min_attempt=100&limit=50" \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

Response, `200`: the same `{"pending_activities": [...]}` shape as route 30.

Errors: `400 BAD_REQUEST` for a bad `state`, `limit` outside 1 to 500, or a bad `min_attempt`.

### 32. Namespace usage

`GET /api/v1/namespaces/{ns}/usage`

Query:
- `from`: `YYYY-MM-DD` (UTC, included). Default: the 1st of this month.
- `to`: `YYYY-MM-DD` (UTC, included). Default: today.

The range can be at most 366 days. The `previous_*` fields cover the same number of days just before `from`.

```json
{
  "from": "2026-11-20",
  "to": "2026-11-26",
  "days": [
    {"day": "2026-11-26", "metrics": {"workflows_started": 1200, "activity_attempts": 5400,
     "activity_heartbeats": 900, "signals": 40, "events": 31000}, "actions": 7540}
  ],
  "totals": {"workflows_started": 8100, "activity_attempts": 36000},
  "actions": 51000,
  "previous_from": "2026-11-13",
  "previous_to": "2026-11-19",
  "previous_actions": 47200,
  "previous_totals": {"workflows_started": 7100, "activity_attempts": 31000},
  "storage": {"measured_at": "2026-11-26T09:00:00Z", "open_runs": 1200, "closed_runs": 88000,
   "active_bytes": 48000000, "retained_bytes": 1900000000, "events": 2100000},
  "flush_interval_ms": 10000
}
```

- `days` has one entry per day in the range, with zero counts for days with no usage.
- `previous_totals` (object): a map of each metric to its total for the previous period (the same number of days just before `from`).
- `actions` is the sum of the action metrics. A child workflow start counts as 2. The list is in [Usage](../concepts/usage.md#actions-and-other-metrics).
- `totals` and `metrics` can include `storage_active_byte_hours` and `storage_retained_byte_hours`. These are storage over time, not actions. Divide by 1,048,576 for MB-hours.
- `storage` is the latest measurement. It is missing (`null`) until the first one runs. See [Settings](settings.md#history-and-usage-settings).
- `flush_interval_ms` is how late the newest counts can be.

Errors: `400 BAD_REQUEST` if a date is not `YYYY-MM-DD`, `to` is before `from`, or the range is over 366 days.

### 33. Signal-with-start

`POST /api/v1/namespaces/{ns}/workflows/{wid}/signal-with-start` (role: client)

Sends a signal to the open run of `{wid}`. If no run is open, it starts one (the reuse policy applies) and sends the signal to it, in one transaction. See [Signal-with-start](../concepts/signal-with-start.md).

New signal-with-start requests with a `request_id` keep their original run ID and `started` result through archival. Older calls that signaled an existing run have no dedicated receipt until retried while the signal is still present.

Request (`SignalWithStartRequest`):

| Field | Type | Required | Notes |
|---|---|---|---|
| `workflow_type` | string | yes | Used only if a run starts |
| `queue` | string | yes | Used only if a run starts |
| `input` | any JSON | no | Used only if a run starts |
| `signal_name` | string | yes | Cannot be `sutra.cancel` (reserved) |
| `signal_payload` | any JSON | no | The value passed to `Receive` |
| `request_id` | string | no | Same `request_id` = same result, even after the run closed. Use it for safe retries. |
| `reuse_policy` | string | no | As in route 1 |
| `tags`, `concurrency_key`, `priority` | | no | As in route 1 |
| `execution_timeout`, `run_timeout` | duration | no | As in route 1. Used only if a run starts. |

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/default/workflows/order-42/signal-with-start \
  -H "Authorization: Bearer $SUTRA_API_KEY" -H 'Content-Type: application/json' \
  -d '{"workflow_type":"OrderWorkflow","queue":"orders","input":{"id":"42"},
       "signal_name":"approve","signal_payload":"alice","request_id":"approve-42-1"}'
```

Response, `200` (`SignalWithStartResponse`):

```json
{"run_id": "6f1d5c2e-8a3b-4f7e-9c10-2b7a1e0d4c55", "started": true}
```

`started` is `true` when this call started the run.

Errors: `400 BAD_REQUEST` for a missing `workflow_type`, `queue` or `signal_name`, a reserved `signal_name`, or a negative timeout. `409 ALREADY_STARTED` when the reuse policy blocks a new start.

### 34. Preview a schedule backfill

`POST /api/v1/namespaces/{ns}/schedules/{id}/backfill-preview` (role: client)

Lists the fire times a backfill would cover, with `START` or `SKIP` for each. Nothing is written. See [Schedules: Backfill](../concepts/schedules.md#backfill).

Request (`BackfillRequest`): `start_at`, `end_at` (both required, inclusive, `end_at` not in the future), `max_concurrent` (1 to 100, default 1), `skip_existing` (default `true`), `request_id`, `expected_count`, `note` (up to 500 characters). The preview ignores `request_id` and `expected_count`.

Response, `200` (`BackfillPreview`):

```json
{"fires": [{"scheduled_for": "2026-11-20T02:00:00Z", "workflow_id": "daily-invoices-2026-11-20T02:00:00Z",
            "action": "START"}],
 "total": 4, "will_start": 3, "will_skip": 1}
```

`overlapping_backfill` (string, optional) is set when a `RUNNING` backfill of this schedule covers part of the range. It is the ID of that backfill. Left out otherwise. A create call for this range returns `409`.

Errors: `400 BAD_REQUEST` for a bad range, more than 1000 fire times, or a bad `max_concurrent`. `404 NOT_FOUND` if the schedule does not exist.

### 35. Create a schedule backfill

`POST /api/v1/namespaces/{ns}/schedules/{id}/backfills` (role: client)

Records a backfill. The scheduler loop starts its runs in the background. The same `request_id` returns the same backfill.

Request: the same `BackfillRequest` as route 34.

Response, `200` (`Backfill`):

```json
{"id": "b3c1...", "schedule_id": "daily-invoices", "start_at": "2026-11-20T02:00:00Z",
 "end_at": "2026-11-23T02:00:00Z", "max_concurrent": 5, "skip_existing": true,
 "status": "RUNNING", "total": 4, "started": 0, "skipped": 0, "open": 0,
 "note": "vendor outage, rerun", "created_by": "alice", "created_at": "2026-11-26T09:00:00Z"}
```

- `status`: `RUNNING`, `COMPLETED` or `CANCELED`.
- `total`: fire times in the range. `started` and `skipped` count what was handled so far. `open`: backfill runs still open.
- `cursor_at` (time, optional): fire times up to here are handled.
- `finished_at` (time, optional): set when the backfill ends.

Errors: `400 BAD_REQUEST` (as route 34). `409 CONFLICT` when either of these is true, and nothing is created:
- `expected_count` differs from the number of runs the backfill would start now. Preview again.
- A `RUNNING` backfill of this schedule overlaps the range (see `overlapping_backfill` in route 34). Wait for it to finish or cancel it.

### 36. List schedule backfills

`GET /api/v1/namespaces/{ns}/schedules/{id}/backfills` (role: read)

Returns the newest backfills of the schedule (up to 100).

Response, `200`: `{"backfills": [Backfill]}`

### 37. Get one schedule backfill

`GET /api/v1/namespaces/{ns}/schedules/{id}/backfills/{bid}` (role: read)

Response, `200`: `Backfill`. `404 NOT_FOUND` if the backfill is not in this schedule.

### 38. Cancel a schedule backfill

`POST /api/v1/namespaces/{ns}/schedules/{id}/backfills/{bid}/cancel` (role: client)

Stops the backfill from starting more runs. Runs it already started keep running. Find them with the tag `sutra.backfill`. Canceling a backfill that is already finished changes nothing.

Response, `200`: `Backfill` (status `CANCELED`).

Errors: `404 NOT_FOUND` if the backfill does not exist.

### 39. Export a replay history

`GET /api/v1/namespaces/{ns}/workflows/{wid}/history/export`

Query:
- `run_id`: the run to export. Empty = the newest run of this workflow ID (live runs first, then archived).

Any key for the namespace can call it. It works for archived runs too.

Response, `200`: a history document. `format` is `sutra.history` and `version` is `1`. It has the run, its steps (outputs and errors resolved), and its signals. Step inputs, heartbeat details and retry options are left out. The SDK reads it with `Client.ExportHistory`, and `sutra-history` saves it. See [Replay testing](../guides/replay-testing.md).

Errors: `404 NOT_FOUND` if the workflow or run is unknown.

## Bulk operations

Cancel, terminate or signal many runs at once, like Temporal batch operations (`temporal workflow terminate --query ...`). The server keeps track of the operation, so it survives restarts and runs on every replica; each run is acted on at most once.

How it works:
1. **Preview** with a filter to see how many runs match.
2. **Create** the operation with the number you confirmed (`expected_count`). In one transaction the server copies the matching **open** runs into the operation's items (a snapshot). Runs started later are never touched. If the live count differs from `expected_count`, nothing is created (`409`).
3. Every replica works through the items in the background, at most `rate` per second in total. Each item calls the normal cancel / terminate / signal for **that exact run ID**, so a newer run with the same workflow ID is never hit.
4. Each item ends as `SUCCEEDED`, `SKIPPED` (run already closed, not found, or the operation was canceled) or `FAILED` (another error, after 3 tries; see `error`). The operation is `COMPLETED` when no item is `PENDING`.

The run's history shows who did it: the close or cancel reason is `bulk op <id> by <key name>: <reason>`, the `WorkflowTerminated` event has `bulk_operation_id` and `operator`, and a bulk signal has request ID `bulk:<id>`.

### Preview

`POST /api/v1/namespaces/{ns}/bulk-operations/preview` (admin). Writes nothing.

```json
{"action": "terminate", "filter": {"status": ["RUNNING"], "type": ["Charge"], "created_before": "2026-11-27T09:00:00Z"}}
```

`filter` takes the same fields as search, as JSON: `status` (list), `type` (list), `queue`, `id_prefix`, `run_id`, `tags` (object), `created_after`, `created_before`, `closed_after`, `closed_before`, `schedule_id`, `parent_run_id`, `concurrency_key`, `has_task_error`. Use `"filter": {}` for every open run. Instead of a filter you can send `"run_ids": [...]` (up to 1000).

Response, `200`: `{"count": 1234, "count_capped": false, "runs": [ ...first 20, oldest first... ]}`. With a filter only open runs count. With `run_ids` every listed ID counts (closed or unknown ones will be SKIPPED).

### Create

`POST /api/v1/namespaces/{ns}/bulk-operations` (admin)

```json
{"action": "terminate", "filter": {"status": ["RUNNING"], "type": ["Charge"]},
 "expected_count": 1234, "reason": "incident 4411: bad deploy",
 "request_id": "8c1f...", "max_runs": 10000, "rate": 50}
```

| Field | Meaning |
|---|---|
| `action` | `cancel`, `terminate` or `signal` |
| `filter` or `run_ids` | Exactly one of them |
| `expected_count` | Required with a filter: the count you confirmed. Different now → `409`. |
| `reason` | Free text (max 1000 characters) |
| `signal` | For `signal`: `{"name": "pause", "payload": {...}}` |
| `request_id` | Same ID again returns the same operation (`created: false`) instead of a new one |
| `max_runs` | Refuse (`409`) if more runs match. Default 10,000; at most 100,000. |
| `rate` | Max runs per second, all replicas together. Default 50; at most 1000. |

Response, `200`: `{"operation": BulkOperation, "created": true}`.

Errors: `400` for a bad action, both or neither of filter/run_ids, a missing `expected_count`, a missing signal name, out-of-range `max_runs` or `rate`; `409 CONFLICT` when the count differs from `expected_count` or is over `max_runs`; `403` for client and worker keys.

### Get, list, items, cancel

- `GET .../bulk-operations/{id}` (read): the operation with live progress.
- `GET .../bulk-operations?limit=50&cursor=...` (read): newest first; `{"operations": [...], "next": "..."}`.
- `GET .../bulk-operations/{id}/items?status=SKIPPED&limit=100&cursor=...` (read): items in snapshot order; `{"items": [{"seq": 1, "run_id": "...", "workflow_id": "...", "status": "SKIPPED", "error": "run already closed (COMPLETED)", "done_at": "..."}], "next": "101"}`.
- `POST .../bulk-operations/{id}/cancel` (admin): stops the operation. Items not done yet become `SKIPPED` with error `operation canceled`; items being processed at that moment finish first. Canceling an operation that already ended changes nothing.

`BulkOperation`:

```json
{"id": "...", "namespace": "payments", "action": "terminate", "filter": {"type": ["Charge"]},
 "reason": "incident 4411", "status": "RUNNING", "total": 1234, "succeeded": 600, "skipped": 3,
 "failed": 0, "pending": 631, "rate": 50, "max_runs": 10000, "created_by": "ops-admin",
 "request_id": "8c1f...", "created_at": "...", "started_at": "...", "finished_at": null}
```

`status`: `PENDING` (not started yet), `RUNNING`, `COMPLETED`, `CANCELED`. (`FAILED` is reserved; today an operation always completes and reports failed items in `failed`.)

Metric: `sutra_bulk_items_total{action, result}` counts items finished on each replica (`succeeded`, `skipped`, `failed`).

## Namespace limits

Limits are per namespace. See [Namespace limits](../concepts/namespace-limits.md).

### Read limits

`GET /api/v1/namespaces/{ns}/limits`

Any key for the namespace. Response, `200`:

```json
{"namespace": "billing",
 "limits": {"max_start_rate": 50, "start_burst": 100, "max_open_runs": 20000, "max_storage_bytes": null},
 "open_runs": 1834, "storage_bytes": 2100000000, "storage_measured_at": "2026-12-08T09:00:00Z",
 "starts_rejected_today": {"NAMESPACE_START_RATE_LIMITED": 12}}
```

`open_runs` is exact. `storage_bytes` and `storage_measured_at` are missing until the first storage measurement. `starts_rejected_today` is from usage counts, up to `SUTRA_USAGE_FLUSH_INTERVAL` late.

### Set limits

`PUT /api/v1/namespaces/{ns}/limits`

Global admin key only. A namespace admin key gets `403 PERMISSION_DENIED`.

Body: the four fields. A field left out, or `null`, has no limit.

| Field | Type | Rule |
|---|---|---|
| `max_start_rate` | number | More than 0, and at most 1,000,000 per second |
| `start_burst` | integer | 1 to 1,000,000. Needs `max_start_rate`. Default: one second of the rate (at least 1). |
| `max_open_runs` | integer | 0 or more |
| `max_storage_bytes` | integer | 0 or more |

Response, `200`: the same shape as read limits.

Errors: `400 BAD_REQUEST` for a bad value. `403 PERMISSION_DENIED` for a non-global key.

### Recount open runs

`POST /api/v1/namespaces/{ns}/limits/recount`

Global admin key only (`403 PERMISSION_DENIED` otherwise). Sets the open-run counter to the real number of open runs.

Response, `200`: `{"before": 1834, "after": 1834}`.

### Limit errors (429)

A start over a limit returns `429 Too Many Requests`, with a `Retry-After` header (whole seconds) and `retry_after_ms` in the body:

```json
{"code": "NAMESPACE_START_RATE_LIMITED", "message": "...", "retry_after_ms": 240}
```

| Code | Meaning |
|---|---|
| `NAMESPACE_START_RATE_LIMITED` | Too many starts per second |
| `NAMESPACE_OPEN_RUNS_LIMIT` | Too many open runs |
| `NAMESPACE_STORAGE_LIMIT` | Storage over the limit |

Only external starts are refused. A retry with the same request ID is not refused again. The SDK waits and retries for `ClientOptions.RetryFor`, then returns `*NamespaceLimitError`.

