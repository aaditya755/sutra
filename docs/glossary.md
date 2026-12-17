# Glossary

Short meanings of the terms used in these docs. The examples use an online order, `order-42`: charge the card, wait for approval, then ship.

## Activity

An activity is a normal Go function that does real work, such as calling a payment API. Sutra runs it on a worker and retries it if it fails. [Read more](concepts/activities.md)

Example: `order-42` calls the `ChargeCard` activity.

## Activity attempt

An activity attempt is one try at running an activity. The first try is attempt 1. A failed activity can get more attempts, based on its retry policy. [Read more](concepts/activities.md#info-about-the-attempt)

Example: `ChargeCard` times out, so attempt 2 starts.

## Backoff

Backoff is the wait between retries. The wait grows after each failure. By default it starts at 1 second and doubles, up to 100 seconds. [Read more](concepts/activities.md#retrypolicy)

Example: `ChargeCard` waits 1s, then 2s, then 4s.

## Blocked run

A blocked run is a run whose code no longer matches its saved steps. The run stays open, and Sutra retries it with a wait. [Read more](concepts/versioning-and-blocked.md#blocked-runs)

Example: you rename `ChargeCard` while `order-42` is waiting. `order-42` becomes blocked until the code matches again.

## Child workflow

A child workflow is a workflow that a parent workflow starts and waits for. It has its own ID, steps and history. [Read more](concepts/child-workflows.md)

Example: `order-42` starts a child `ShipItem` workflow.

## Concurrency group

A concurrency group limits how many runs can be running at once. Runs over the limit wait as `QUEUED`. [Read more](concepts/concurrency-and-queue-limits.md#concurrency-groups)

Example: at most 40 order runs in the group `orders` run at the same time.

## Continue-as-new

Continue-as-new ends the current run and starts a fresh run with the same workflow ID. Use it in long loops, so the history does not grow too large. [Read more](concepts/cancel-terminate-continue-as-new.md#continue-as-new)

Example: a loop that handles 10,000 items restarts itself every 500 items.

## Determinism

Determinism means workflow code makes the same calls, in the same order, every time it runs again. Use `sutra.Now` and `sutra.Sleep` instead of `time.Now` and `time.Sleep`. [Read more](concepts/workflows-and-journal.md#determinism-rules)

Example: if `order-42` called `time.Now()` directly, a replay could see a different time than the first run.

## Durable execution

Durable execution means work survives crashes and restarts. Sutra saves each step, so a workflow can continue where it stopped. [Read more](concepts/workflows-and-journal.md)

Example: the server restarts while `order-42` waits for approval. When it comes back, the workflow keeps waiting and does not charge the card again.

## Fencing token

A fencing token is a random ID that proves which worker holds a task. The worker sends it with every result, and Sutra rejects a result with the wrong token. [Read more](concepts/queues-workers-leases.md#leases-and-fencing)

Example: a worker freezes during `order-42`. Another worker takes over. When the frozen worker wakes up, its late result is rejected.

## Heartbeat

A heartbeat is a short "still alive" message from a long activity. It can also carry progress details. If heartbeats stop for too long, Sutra fails the attempt. [Read more](concepts/activities.md#heartbeats)

Example: a `ShipItem` activity records "rows done" every few seconds.

## Idempotency key

An idempotency key is a key you send to another system, so it does not do the same work twice. Sutra gives every attempt of an activity the same key. [Read more](concepts/activities.md#idempotency)

Example: `ChargeCard` sends its key to the payment API. A retry sends the same key, so the card is charged once.

## Journal

The journal is the saved list of steps for one run, with one row per step. When a worker restarts, Sutra uses the journal to pick up where the run stopped. [Read more](concepts/workflows-and-journal.md)

Example: the journal for `order-42` holds `charge` (receipt-42), then `approval` (received).

## Lease

A lease is a worker's temporary claim on a task. While the lease is alive, only that worker can finish the task. [Read more](concepts/queues-workers-leases.md#leases-and-fencing)

Example: worker A takes `order-42`'s workflow task. If worker A stops renewing the lease, another worker can take the task.

## Namespace

A namespace keeps one project's workflows, schedules and API keys apart from another's. The namespace is part of every API URL. [Read more](concepts/auth-and-namespaces.md)

Example: `billing` and `shipping` can each have their own `order-42`.

## Payload

A payload is the data that goes into or out of Sutra. This includes workflow input, activity output, signal data and results. Small payloads stay in Postgres. Big ones go to Google Cloud Storage. [Read more](concepts/payloads-and-gcs.md)

Example: the order JSON that is passed to `ChargeCard`.

## Queue

A queue is a named line of work. Workers listen to one queue, and each workflow or activity runs on the queue it is sent to. [Read more](concepts/queues-workers-leases.md)

Example: a queue called `orders`.

## Replay

Replay means running workflow code again from the top. Steps that already finished return their saved result, so they do not run again. [Read more](concepts/workflows-and-journal.md#ordered-replay)

Example: after a crash, `order-42` runs again. The `charge` step returns the saved receipt, so the card is not charged twice.

## Retention

Retention is how long Sutra keeps closed runs in Postgres before it moves them to an archive. The default is 30 days. Open runs are never archived. [Read more](concepts/retention-and-archive.md)

Example: `order-42` closed 31 days ago, so its record moves to the archive in Google Cloud Storage.

## Run

A run is one execution of a workflow. A workflow ID can have many runs over time, but only one can be open at a time. [Read more](concepts/signal-with-start.md)

Example: `order-42` has one run per order.

## Schedule

A schedule starts a workflow again and again, on a timetable. You set the timetable with a cron expression or a fixed interval. [Read more](concepts/schedules.md)

Example: a schedule starts `InvoiceRun` every day at 02:00.

## Signal

A signal is a message sent to a running workflow. The workflow waits for it, and each signal is received exactly once. [Read more](concepts/signals.md)

Example: `order-42` waits for an `approved` signal from a manager.

## Sticky worker

A sticky worker keeps one workflow's state in memory between tasks. The next task then does not need to reload the whole journal. This is off by default. [Read more](concepts/sticky-workers.md)

Example: worker A keeps `order-42` in memory after each task.

## Timer

A timer is a durable wait inside a workflow, made with `sutra.Sleep`. It survives restarts and deploys, and no worker holds the workflow while it waits. [Read more](concepts/timers.md)

Example: `order-42` waits 3 days before it ships.

## Worker

A worker is a process you run. It listens to one queue and runs the workflow and activity code that is registered on it. [Read more](concepts/queues-workers-leases.md)

Example: a worker on the `orders` queue runs `OrderWorkflow` and `ChargeCard`.

## Workflow

A workflow is a normal Go function that runs a list of steps in order. Sutra saves each step, so the function can resume after a crash. [Read more](concepts/workflows-and-journal.md)

Example: `order-42` charges the card, waits for approval, then ships.

## Workflow ID

A workflow ID is the name you give a workflow, such as `order-42`. Only one open run can use a given workflow ID at a time. [Read more](concepts/signal-with-start.md)

Example: `order-42` is the ID for one order.
