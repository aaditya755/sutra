# Auth and namespaces

> **Unreleased changes after beta.3.** Reader keys, expiry, strict revocation and deletion protection require migration 0031 and upgraded servers. Beta.3 can accept a revoked key for up to 30 seconds by default and has no deletion recovery window.

## What it is

Sutra has two ways to keep projects apart and keep callers safe:

- **Namespaces** keep each project's workflows, schedules and keys in their own space. The namespace is part of every URL: `/api/v1/namespaces/{ns}/...`.
- **API keys** prove who is calling. Each key has one **role** (what it may do) and one **namespace** (where it may do it).

Auth is **on by default**. Every call to `/api/v1` needs a key.

## How to use it

### Send your key

Set SUTRA_API_KEY to your scoped key. Put the key in the `Authorization` header:

```bash
curl -s http://localhost:7233/api/v1/whoami \
  -H "Authorization: Bearer $SUTRA_API_KEY"
```

```json
{"name": "bootstrap", "namespace": "*", "role": "admin"}
```

With the Go SDK, set `APIKey` in `ClientOptions`:

```go
c, err := sutra.NewClient(sutra.ClientOptions{
    URL:       "http://localhost:7233",
    Namespace: "billing",
    APIKey:    os.Getenv("SUTRA_API_KEY"),
})
```

Use a **worker** key for workers, and a **client** key for the services that start workflows. Keep admin keys for people and tools that manage keys and limits.

### Roles

Each key has one role. An `admin` key can do everything in its namespace. A `client` key and a `worker` key can each do only their own part, plus read.

| Role | Can do |
|---|---|
| `admin` | Everything in its namespace. Also: create and revoke keys, set queue and concurrency limits, set retention, retry a BLOCKED run (`retry-task`). |
| `client` | Start, signal, cancel and terminate workflows. Manage schedules. Read everything. |
| `reader` | Read workflow contents, signals and history including exports. Cannot poll, change workflows or manage keys. |
| `worker` | Poll for tasks, send results, heartbeats and releases. Read everything. |
| (any valid key) | Read: list and get workflows, history, stats, queues, schedules. |

Read access is open to every role. A worker key can read runs, but it cannot start one. A client key cannot poll for tasks.

A key with namespace `*` is a **super admin**. It works in every namespace. Use it only to set things up.

### Create a key

Only an admin key can create keys. The key is made in the namespace in the URL:

```bash
curl -s -X POST http://localhost:7233/api/v1/namespaces/billing/api-keys \
  -H "Authorization: Bearer $ADMIN_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"name":"invoice-service","role":"client"}'
```

```json
{"id": "b2c1...", "key": "sutra_9f3a..."}
```

The `key` is shown **once**. Sutra stores only its SHA-256 hash. If you lose it, revoke it and make a new one.

List keys with `GET .../api-keys`. Each row shows the name, role, a short `prefix` (the first characters, so you can recognise it), when it was last used, and whether it was revoked.

For an expiring key, use `POST .../api-keys/expiring` with a future RFC 3339 `expires_at` timestamp including the time zone. Older servers reject this route. Existing keys keep their original lifetime. In Settings, the API keys table shows unrevoked keys by default. Admins can check **Show revoked keys** when revoked records exist.

Revoke a key with `DELETE .../api-keys/{id}`. After commit, every replica checks new requests against the primary. Requests authorized earlier can finish.

### Create a namespace

You do not need to create a namespace first. It is made the first time you use it: when you start a workflow, create a schedule or create a key. Its retention starts at 30 days.

To change retention, use `PUT /api/v1/namespaces/{ns}` with an admin key:

```bash
curl -s -X PUT http://localhost:7233/api/v1/namespaces/billing \
  -H "Authorization: Bearer $ADMIN_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"retention_days": 90}'
```

`retention_days` must be between 1 and 3650. See [Retention and archive](retention-and-archive.md).

`GET /api/v1/namespaces` lists namespaces. A super admin sees all of them. Other keys see only their own.

## What happens

### Every call is checked

For each request, Sutra does two checks:

1. **Is the key valid?** A missing, wrong or revoked key gets `401 UNAUTHENTICATED`.
2. **Does the key's role and namespace allow this route?** A key for `billing` used on `shop` gets `403 PERMISSION_DENIED`. A worker key that tries to start a workflow also gets `403`.

Every route and the role it needs is listed in [HTTP API](../reference/http-api.md).

### Key validation and caching

Every successful authorization requires a fresh PostgreSQL primary lookup. Database errors deny access. Rejected keys and last-used refreshes are cached for `SUTRA_AUTH_CACHE_TTL` (default 30 seconds). Each replica keeps up to 4,096 SHA-256 digests with their lookup results, including invalid keys. An eviction may cause an earlier refresh. Requests for the same key share an in-flight lookup. A database error is never cached.

The last-used timestamp is approximate. A successful refresh triggers one best-effort update per replica with a two-second timeout. Use application audit logs when you need a record of every request.

### Protect a namespace

All active namespaces start protected. A global admin can change protection and the recovery window in Settings. The default is seven days. Setting zero allows immediate removal. After accepting deletion, Sutra closes the namespace and revokes its keys. A global admin can cancel before the deadline. Cancellation restores protection. Issue fresh keys and resume paused schedules manually. Normal retention still applies. See [the deletion API](../reference/http-api.md#delete-a-namespace).

### The bootstrap key

Set `SUTRA_BOOTSTRAP_ADMIN_KEY` to a key you choose (at least 16 characters). When the server starts, it makes sure a super-admin key with that value exists. Its name is `bootstrap`.

This is how you get the first key. Use it once to create real keys for your services, then keep the bootstrap key in your secret store.

Local compose uses the key `sutra_local_dev_admin_key`. Do not use it outside your laptop.

### Auth off (local dev only)

`SUTRA_AUTH=off` turns auth off. Every call then acts as a super admin. Use it only for quick local tests. Never set it in a deployed environment.

## Limits

- Keys are not scoped to single queues or single workflow types. A key has a role for a whole namespace.
- A key cannot move between namespaces. Make a new key in the other namespace.
- Use the primary database for authorization. Read replicas may lag.
- Namespace names are part of the URL. Pick short, plain names such as `billing` or `shop-prod`.

## See also

- [HTTP API](../reference/http-api.md): the auth header, errors, and the role for each route.
- [Settings](../reference/settings.md): `SUTRA_AUTH`, `SUTRA_BOOTSTRAP_ADMIN_KEY`, `SUTRA_AUTH_CACHE_TTL`.
- [Operating Sutra](../guides/operating.md): how to rotate keys.
