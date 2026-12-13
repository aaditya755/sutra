# Self-hosting Sutra

## Linux VM on AWS, Azure, GCP or bare metal

Use the same Linux image and reachable PostgreSQL (tested locally with 17). Build with `docker build -f deploy/docker/Dockerfile --build-arg VERSION=0.1.0-beta.1 -t sutra:0.1.0-beta.1 .`. Provision a dedicated database and schema owner with migration rights. Supply a protected env file outside the checkout with SUTRA_DATABASE_URL (PostgreSQL DSN with TLS verification and trusted CA) and SUTRA_BOOTSTRAP_ADMIN_KEY (unique random secret). Never reuse the demo key.

```sh
docker run -d --name sutra --restart unless-stopped --env-file /etc/sutra/server.env -p 127.0.0.1:7233:7233 sutra:0.1.0-beta.1
curl -f http://127.0.0.1:7233/readyz
```

Put a TLS proxy in front, restrict ingress to trusted networks, allow long polls, keep metrics internal and issue scoped keys for workers. Monitor backlog, database size and connections. Reserve connections for migrations and operators across replicas. See [alerts](operating.md).

## Kubernetes

Load both settings into an existing dedicated Secret named sutra-server in the release namespace. Give nodes access to your approved registry. Preview with:

```sh
helm template beta deploy/helm/sutra --set image.repository=registry.example.org/team/sutra --set existingSecret=sutra-server
```

After review, use Helm upgrade --install with those values in your environment. The chart provides a ClusterIP and Deployment. Supply your own ingress, network policies, resource budgets, database and worker deployments. Change replicas after validating connection headroom. Restart pods after Secret changes.

## Recovery and upgrades

Back up and rehearse a restore before upgrading. Startup applies embedded migrations in order. Run the image with argument migrate against a restored copy first. Check readiness, replay old histories and execute a canary order. Roll back binaries only if schema compatibility is established. Otherwise pause writes and restore a compatible database and binary together. Account for effects already committed outside Sutra.

PostgreSQL-only mode keeps payloads inline. Archival is disabled and history can grow without bound. Limit payloads and monitor disk. Native offload and archival currently require GCS. For those deployments configure SUTRA_GCS_BUCKET and workload credentials, coordinate object retention with database restores and follow [payload cleanup](../concepts/payload-cleanup.md). S3 and Azure Blob are unsupported.
