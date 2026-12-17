# Production checklist

Work through this list before real customers depend on a workflow. Each item says why it matters and where to read more. Sutra is a public beta, so test with your own workload too. On the website you can tick items, and your browser remembers them.

## Your code

- [ ] **Every activity is safe to run twice.** A crash can repeat one. Send the [idempotency key](../concepts/activities.md#idempotency) to payment, email and shipping services.
- [ ] **Every activity has a time limit.** Set `StartToClose`, and `HeartbeatTimeout` for long work. See [timeouts](../concepts/timeouts-and-deadlines.md).
- [ ] **Steps that can fail for good have `MaxAttempts`.** The default is to retry forever.
- [ ] **Workflow code has no clock, random numbers or network calls.** See [the rules](writing-workflows.md#the-rules).
- [ ] **A replay test runs in CI.** It catches a change that would block running orders. See [replay testing](replay-testing.md).
- [ ] **Inputs are small and hold no secrets.** Anyone with a key for the namespace can read them. Pass an ID instead.

## The database

- [ ] **PostgreSQL is highly available**, with synchronous replication and automatic failover. Workflows stop while the database is down. See [production database](self-hosting.md#production-database).
- [ ] **Backups and point-in-time recovery are on**, and you have [restored one](restore-runbook.md) as a drill.
- [ ] **You have tried a failover** with running orders, and no run was stuck afterwards.
- [ ] **No transaction-mode pooler** sits between Sutra and PostgreSQL.
- [ ] **There are enough connections.** The defaults can use 28 for each server. See [database connections](operating.md#database-connections).
- [ ] **You have a plan for disk space.** Without a Cloud Storage bucket, finished runs stay in PostgreSQL. See [retention and archive](../concepts/retention-and-archive.md).

## Access

- [ ] **The demo key is gone.** Set your own random `SUTRA_BOOTSTRAP_ADMIN_KEY`.
- [ ] **Workers use a worker key and your API uses a client key.** See [keys and namespaces](../concepts/auth-and-namespaces.md).
- [ ] **HTTPS is in front of Sutra**, and only trusted networks can reach it.
- [ ] **Your API checks that the caller owns the order** before it sends a signal or a cancel.

## Running it

- [ ] **At least two servers and two workers** run in different zones.
- [ ] **Probes use the right address.** `/readyz` for traffic and `/healthz` for restarts. See [health](../concepts/health-and-supervision.md).
- [ ] **These four alerts reach a person:** a queue without workers, an old backlog, a blocked run, and Sutra being down. See [alerts and what to do](operating.md#alerts-and-what-to-do).
- [ ] **Worker shutdown has enough time.** Keep `ShutdownGrace` below the time your platform gives a process to stop.
- [ ] **Server and SDK versions match**, and you have read the [upgrade guide](upgrades.md).

## A one-hour rehearsal

Do this in a test environment that looks like production:

1. Start 100 workflows that use an activity, a timer and a signal.
2. Kill a worker with `kill -9`. Every run should finish.
3. Restart a Sutra server. Every run should finish.
4. Fail over the database. Expect errors for a short time, then every run should finish.
5. Deploy a workflow change guarded by `GetVersion` while some runs are waiting. None should be blocked.

If a step surprises you, [open a discussion](https://github.com/debrajrout/sutra/discussions). That is what the beta is for.
