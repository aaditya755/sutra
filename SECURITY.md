# Security policy

## Report a vulnerability

[Open a private security advisory](https://github.com/debrajrout/sutra/security/advisories/new). Use this for suspected authorization bypasses, namespace isolation problems, exposed data or a failure that can corrupt persistent state. Keep sensitive details out of issues, pull requests and public logs.

Include the affected version or commit, deployment method, required permissions, observed impact and the smallest reproduction using synthetic data. Replace keys, connection strings, payloads and personal identifiers. If a real credential leaked, revoke it and rotate it independently of the report.

The maintainer will assess impact, coordinate fixes and agree on disclosure timing with the reporter. The project has no guaranteed response time or paid support. During beta, security fixes target the latest beta line. Verify affected and fixed versions in [published advisories](https://github.com/debrajrout/sutra/security/advisories).

## Deployment boundaries

- Keep the local Compose credentials on loopback. In shared environments terminate TLS, use a dedicated database role and issue scoped keys for each application. Restrict management and metrics access.
- Treat workers as trusted application code. A worker receives task inputs and executes registered functions. Isolate workloads with separate identities and namespaces.
- Treat exported histories, database backups, object buckets and traces as sensitive. Encrypt, restrict and expire copies according to your data policy.
- A lease protects state transitions. Use downstream idempotency keys to prevent duplicate effects after a crash or restore.

See [self-hosting](docs/guides/self-hosting.md), [key rotation](docs/guides/operating.md) and [payload recovery](docs/guides/restore-runbook.md).
