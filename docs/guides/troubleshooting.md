# Troubleshooting

For the two-service Compose stack, start with:

```sh
docker compose ps
docker compose logs --tail=100 server postgres
curl -i http://localhost:7233/healthz
curl -i http://localhost:7233/readyz
```

Use your configured port. Remove secrets, hostnames and payloads before sharing output.

| Symptom | Check | Next action |
| --- | --- | --- |
| Port already in use | Another Compose project owns 7233 | Set SUTRA_PORT to a free port, run Compose again and use that port for the browser and client. |
| Database fails at startup | Volume ownership and PostgreSQL major version | Use a named volume writable by postgres. Preserve existing data and rehearse migration on a copy. |
| Healthy process, unready service | Startup migration errors, database reachability and pool saturation | Hold traffic until readiness succeeds. Review [supervision](../concepts/health-and-supervision.md). |
| 401 or 403 | Bearer key, namespace and operation | Use a valid scoped key with the required role. Check the [role matrix](../reference/http-api.md). |
| Run never starts | Worker process, namespace, queue, registered type and concurrency | Start the matching worker. The demo worker exits after one order. Look for paused queues or limits. |
| Activity repeated | Lease expiry, heartbeat and downstream latency | Reconcile using the business key before manual retries. Adjust heartbeat and timeout budgets together. |
| Run becomes BLOCKED | Worker version and command mismatch | Restore compatible code and replay a sanitized history before retrying. See [versioning](../concepts/versioning-and-blocked.md). |
| Growing disk usage | History size, inline payloads and retention | Monitor free space. With no bucket the archiver is disabled. Avoid deleting database rows manually. |
| Missing payload after a restore | Bucket, credentials, object lifetime and restore point | Keep cleanup disabled. Follow the [restore runbook](restore-runbook.md). |

If the issue persists, follow [support guidance](../../SUPPORT.md).
