# Self-hosting Sutra

## Before rollout

- Choose a failure budget and restore target. Benchmark a representative workflow mix, including retries, history growth, large payloads and downtime. Start with synthetic data and an isolated database.
- Pin the image and configuration. The beta server is available as `ghcr.io/debrajrout/sutra:0.1.0-beta.2` for Linux amd64. For another architecture build from the matching tag.
- Restrict the API and console to authorized networks. Require HTTPS, verify database certificates, protect backups and avoid sending workflow payloads to logs.
- Test the [upgrade and recovery plan](upgrades.md) with the exact application workers that will poll each queue.

## Production database

**Use a highly available (HA) PostgreSQL for production.** An HA database keeps a standby copy that takes over when the primary fails. Sutra keeps its workflow state in PostgreSQL, so extra Sutra replicas do not help while the database is down. Workflows stop making progress until it returns.

| What to set up | Why |
| --- | --- |
| A standby in another zone with automatic failover | Losing one machine or zone should not stop every workflow. Use a managed service or run your own standby. |
| Synchronous replication | With asynchronous replication, a failover can lose writes that Sutra already confirmed, such as workflow starts, signals and activity results. A lost activity result means that activity can run again. |
| Backups and point-in-time recovery | A standby also copies bad data and accidental deletes. Only a backup can undo them. |
| One address that follows the primary | Sutra needs a writable database. Point `SUTRA_DATABASE_URL` at the failover endpoint, never at a read replica. |
| Direct or session-mode connections | Sutra uses `LISTEN/NOTIFY` and session advisory locks. Do not use a pooler in transaction or statement mode. |

Managed options include [Cloud SQL with high availability](https://cloud.google.com/sql/docs/postgres/high-availability), [Amazon RDS Multi-AZ](https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/Concepts.MultiAZ.html) and [Azure Database for PostgreSQL with zone redundancy](https://learn.microsoft.com/en-us/azure/postgresql/high-availability/concepts-high-availability). These are examples, not tested configurations. To run your own, see [PostgreSQL synchronous replication](https://www.postgresql.org/docs/17/warm-standby.html#SYNCHRONOUS-REPLICATION). With only one synchronous standby, writes wait while that standby is down, so plan for a second one.

If your own cluster has no failover address, list every host and let the driver find the primary:

```text
postgres://USER:PASSWORD@db-1:5432,db-2:5432/sutra?sslmode=verify-full&target_session_attrs=read-write
```

**Test a failover before going live.** Start workflows that include activities, timers and signals, then trigger a failover. Expect API errors and a pause while the standby takes over. Afterwards check that `/readyz` returns 200, new workflows complete and no run is stuck. Activities can run more than once, so use idempotency keys for external effects.

> [!NOTE]
> Sutra's tests restart a single PostgreSQL server under load. They do not yet cover promotion of a standby, so measure the failover time on your own database.

The PostgreSQL container in the Compose files is a single instance for local use. It has no standby or backups.

## Linux VM on AWS, Azure, GCP or bare metal

Use the same Linux image and reachable PostgreSQL (tested locally with 17). Build with `docker build -f deploy/docker/Dockerfile --build-arg VERSION=0.1.0-beta.2 -t sutra:0.1.0-beta.2 .`. Provision a dedicated database and schema owner with migration rights. For production, follow [production database](#production-database). Supply a protected env file outside the checkout with SUTRA_DATABASE_URL (PostgreSQL DSN with TLS verification and trusted CA) and SUTRA_BOOTSTRAP_ADMIN_KEY (unique random secret). Never reuse the demo key.

```sh
docker run -d --name sutra --restart unless-stopped --env-file /etc/sutra/server.env -p 127.0.0.1:7233:7233 sutra:0.1.0-beta.2
curl -f http://127.0.0.1:7233/readyz
```

Put a TLS proxy in front, restrict ingress to trusted networks, allow long polls, keep metrics internal and issue scoped keys for workers. Monitor backlog, database size and connections. Reserve connections for migrations and operators across replicas. See [alerts](operating.md).

## Kubernetes

Review [chart values and health probes](../../deploy/helm/sutra/README.md) before installing.

Load both settings into an existing dedicated Secret named sutra-server in the release namespace. Give nodes access to your approved registry. Preview with:

```sh
helm template beta deploy/helm/sutra --set image.repository=registry.example.org/team/sutra --set existingSecret=sutra-server
```

After review, use Helm upgrade --install with those values in your environment. The chart provides a ClusterIP and Deployment. Supply your own ingress, network policies, resource budgets, database and worker deployments. Change replicas after validating connection headroom. Restart pods after Secret changes.

## Recovery and upgrades

Back up and rehearse a restore before upgrading. Startup applies embedded migrations in order. Run the image with argument migrate against a restored copy first. Check readiness, replay old histories and execute a canary order. Roll back binaries only if schema compatibility is established. Otherwise pause writes and restore a compatible database and binary together. Account for effects already committed outside Sutra.

PostgreSQL-only mode keeps payloads inline. Archival is disabled and history can grow without bound. Limit payloads and monitor disk. Native offload and archival currently require GCS. For those deployments configure SUTRA_GCS_BUCKET and workload credentials, coordinate object retention with database restores and follow [payload cleanup](../concepts/payload-cleanup.md). S3 and Azure Blob are unsupported.
