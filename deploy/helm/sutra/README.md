# Sutra Helm chart

This chart creates a Deployment and a ClusterIP Service. Supply an external PostgreSQL database, a reachable server image and an existing Secret. Workers are separate application processes. The chart does not provision a database, TLS endpoint or public ingress.

For production, use a highly available PostgreSQL. More server replicas do not protect you from a database failure. See [production database](../../../docs/guides/self-hosting.md#production-database).

This chart targets the 0.1.0-beta.3 candidate. Until it is published, set image.repository and image.tag to your tested build. For the older packaged beta.1 chart, explicitly set image.repository to ghcr.io/debrajrout/sutra.

## Prepare a namespace

Choose a dedicated namespace. Provision a Secret there named `sutra-server` from your secret manager. It must contain SUTRA_DATABASE_URL with a TLS-verified PostgreSQL DSN and SUTRA_BOOTSTRAP_ADMIN_KEY with a unique secret. The chart imports all keys in this Secret. Keep unrelated credentials out of it. See the [settings reference](../../../docs/reference/settings.md).

## Render and review

```sh
helm lint deploy/helm/sutra
helm template beta deploy/helm/sutra --namespace workflows \
  --set image.repository=registry.example.org/workflows/sutra \
  --set existingSecret=sutra-server
```

Replace the example registry with one your nodes can pull from. For the packaged Linux amd64 image, schedule on compatible nodes. The default image is the published Linux amd64 build.

| Value | Default | Purpose |
| --- | --- | --- |
| nodeSelector | Linux amd64 | Override for a custom build on another architecture. |
| replicas | 1 | Number of server pods. Budget database connections for surge pods. |
| image.repository | ghcr.io/debrajrout/sutra | Image name without tag |
| image.tag | Chart appVersion | Explicit matching version |
| image.pullPolicy | IfNotPresent | Kubernetes pull strategy |
| existingSecret | sutra-server | Secret in the release namespace |
| resources | {} | Container requests and limits. Size from measured workloads. |

## Install and verify

After reviewing the render and database backup, use the same values with `helm upgrade --install beta deploy/helm/sutra --namespace workflows`. Check `kubectl -n workflows rollout status deployment/beta-sutra`, then forward the service with `kubectl -n workflows port-forward service/beta-sutra 7233:7233`. Check /readyz and authenticate in the console.

The startup probe checks the process on /healthz. The readiness probe uses /readyz, which also checks database access. A rollout can add one pod and waits for five seconds of readiness before retiring an old pod. Plan for the additional connections and ensure the schema permits overlap. Use a maintenance window for incompatible versions.

Restrict ingress and network access. Use a proxy timeout above the configured long poll. Restart pods after Secret changes. A Helm rollback does not undo database migrations. Follow the [upgrade guide](../../../docs/guides/upgrades.md) before changing versions.
