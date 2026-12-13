# Compatibility, rollout and rollback

Sutra is in beta. The supported test unit is a matching server release and SDK tag, for example `v0.1.0-beta.1` and `sdk/v0.1.0-beta.1`. A successful HTTP call alone cannot establish replay compatibility. Review the [changelog](../CHANGELOG.md) for the interval between versions.

## Before changing anything

1. Inventory the server image digest, SDK module path, worker build IDs, schema versions, active queues and open runs. Retain the previous binaries and configuration.
2. Back up PostgreSQL and test restoration in isolation. If you use offload, verify every referenced object and its retention window with the [restore runbook](restore-runbook.md).
3. Export representative histories including unfinished workflows, retries, cancellations and version boundaries. Protect the fixtures as application data. Run the [offline replayer](replay-testing.md) against the proposed worker.
4. Evaluate connection headroom during a rolling update. With the default pool limits, budget up to 20 primary and 8 namespace-lock connections per replica, plus migrations, operators and other database clients. Include surge replicas.

## Upgrade a server

Rehearse against the restored copy with outbound effects disabled. Run the target image with the `migrate` argument and the restored database configuration. Check migration logs and readiness before testing a worker. Never change a previously applied migration.

For this beta, migrations 0021 and 0022 preserve replay boundaries and cancellation records. Complete the server upgrade and drain older replicas before introducing new SDK workers. If versions cannot coexist, stop intake and use a maintenance window. Record when the last old worker exits.

## Change a workflow

Keep registered names and prior JSON fields readable. Guard new commands with [GetVersion](../concepts/versioning-and-blocked.md). Keep old implementations available until existing runs finish. BuildQueue can isolate new starts when the corresponding workers are deployed. A sticky cache hit is insufficient evidence of compatibility. Verify cold replay too.

Run a canary that includes an activity, signal and timer. Check completion and history, then monitor blocked runs, retries, lease expiry, queues and database latency. Stop rollout on an unexpected mismatch or rising backlog.

## Recover

If only worker code changed, route work to compatible workers. Inspect blocked history before retrying. Revert server binaries only when the older version supports the migrated schema. Otherwise pause writers, restore the last compatible database and object state, and verify the restore before resuming. Reconcile payments and other external effects across the restore interval. Restoring a database cannot reverse an external action.
