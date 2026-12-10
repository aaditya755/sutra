# 0008: Stage big payloads before the completion for big fan-outs

**Status:** accepted · 2026-12-10

## Context

A workflow task ends with one HTTP request. It sends every new step the task made: activities, timers, child workflows, and their inputs. The request size is limited to `SUTRA_PAYLOAD_MAX` plus 64 KB (about 10 MiB).

A **fan-out** is one task that starts many activities. With 64 KB inputs, one task could schedule only about 160 activities before it hit the limit.

## Decision

- When a completion would be bigger than `StagePayloadsOver` (default 4 MiB), the worker first uploads its big payloads. Payloads of at least `StageMinPayload` (default 16 KiB) are staged. Smaller ones stay inline.
- The upload goes to a new endpoint, `POST /api/v1/namespaces/{ns}/workflow-tasks/{id}/payloads`. The server replies with a ref for each payload. The completion then sends `input_ref` and `output_ref` instead of the data.
- Staging uses batches (`StageBatchBytes`, default 4 MiB) and parallel requests (`StageConcurrency`, default 4). The lease is renewed during the upload, with a `StageTimeout` (default 5m).
- The server checks the lease at staging (`409 LEASE_LOST` otherwise), and refuses payloads over `SUTRA_PAYLOAD_MAX` (`413`). It accepts a staged ref in a completion only if it is a payload file of this namespace, dated today or yesterday (UTC). Otherwise it replies `400`.
- Staging writes no database rows. A crashed upload leaves a file that nothing points to, and the [payload cleanup](../concepts/payload-cleanup.md) deletes it after its grace period.
- **Mixed versions (added after review, 2026-12-10).** A completion with refs goes to its own route, `POST .../workflow-tasks/{id}/complete-staged`, never to `/complete`. An older server (in a rolling deploy, or after a rollback) has no such route and answers 404; the SDK then puts the payloads back inline and sends the completion to `/complete`. An old server's `/complete` would ignore the unknown `input_ref`/`output_ref` fields and commit empty inputs and results, so refs are never sent there, and a new server's `/complete` refuses them (400). `/complete-staged` refuses unknown JSON fields.
- **Bounded staging.** Each workflow-task lease may stage at most `SUTRA_STAGE_MAX_BYTES` (default 1 GiB; `tasks.staged_bytes`, migration 0020). The bytes are reserved before the upload; a new claim starts a new budget. Over the cap: `413`.
- **Usage when committed.** Offloaded bytes of staged payloads are counted in the completion's transaction (from the sizes the completion carries, each at most `SUTRA_PAYLOAD_MAX`), not at upload, so retried or crashed attempts are not charged.
- **Age of a staged ref vs the cleanup grace.** A staged ref may name an object written yesterday (UTC), up to 48 hours old. Payload cleanup in `on` mode therefore needs `SUTRA_PAYLOAD_GC_GRACE` of at least 72 hours (otherwise it runs as `dry-run`), whatever `SUTRA_PITR_WINDOW` is.
- On the server, the GCS transfers of one completion (and the reads of one task) run in parallel, at most `SUTRA_PAYLOAD_CONCURRENCY` at once (default 16).

## Alternatives rejected

- **Raise the body limit.** A bigger limit still has a ceiling. It also makes every request heavier, and holds connections and memory for longer.
- **Split one completion into many tasks.** A completion is applied in one transaction with one lease check. Splitting it would break that rule, so a task could be applied only in part.
- **Accept refs on `/complete` and rely on version checks.** Old servers ignore unknown JSON fields, so nothing on the request would stop an old server from committing empty payloads. A new route fails closed.
- **Client-side direct upload to GCS with signed URLs.** The upload would happen outside the server. The server could not check the lease or the refs before the workflow used them.

## Why

- Each step still goes through one HTTP request and one transaction. The lease check still covers the whole completion.
- Big payloads do not need to fit in one request, and the upload is split into batches.
- Crash safety comes from the existing payload cleanup. Nothing is referenced until the completion commits.
- Tested: 2,000 activities of 20 KB each in one task (40 MB, test SC1), and 2,000 of 70 KB each (140 MB, load test L19).

## See also

- [Payloads and GCS: big fan-outs](../concepts/payloads-and-gcs.md#big-fan-outs)
- [Payload cleanup](../concepts/payload-cleanup.md)
- [Settings](../reference/settings.md#scale-and-observability-settings)
