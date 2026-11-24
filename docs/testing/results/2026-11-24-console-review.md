# Sutra console review

## What changed for operators

| Operator question | Temporal reference | Sutra implementation |
| --- | --- | --- |
| Which execution am I investigating? | The workflow list and detail view distinguish workflow ID from run ID. | Desktop and mobile rows open an exact run. A detail tab can be bookmarked. Signal, cancel, terminate and retry address that execution and check its ID inside the server transaction. |
| Where did this run stop? | Execution history and pending activities expose different parts of the same execution. | The timeline defaults to 25 steps. Search by name, step number or error. Filter pending steps or steps with errors and expand one for payloads, worker identity, retry configuration, last heartbeat and applicable deadlines. |
| Is a worker doing work on this queue? | Temporal links task queues, pollers and pending work. | Workers lists current leases grouped by worker identity and queue. A queue link opens its backlog and limits. Idle pollers have no durable task lease, so an empty list alone cannot establish a worker outage. |
| What does this schedule do? | Temporal connects schedule configuration to recent executions and upcoming times. | Keep Sutra's timezone, overlap, catch-up, jitter, upcoming fires and recent runs together. Page the schedule list and link to the exact execution from recent runs. |
| Where did old runs go? | Temporal exposes archived executions when archival is enabled. | Look up a workflow ID after retention and copy its stored history or Parquet object path. Older archive records can have only a history object. Reading a GCS object requires the appropriate storage access. |

The design keeps Sutra's indigo and saffron thread, existing typography and status language. Overview puts blocked runs, failures and waiting queues first, and distinguishes current workload from outcomes in the last 24 hours. Errors while reading recent failures surface a retry control. Changing namespace closes forms and clears page-local selection.

Reference: [Temporal Web UI documentation](https://docs.temporal.io/web-ui).

## Local verification fixture

The Docker stack used two Sutra API replicas, PostgreSQL 17, nginx and a GCS emulator. The browser fixture included two runs sharing a workflow ID, an archive-only ID, 1,000 schedules, and an open run with 999 completed activities plus one pending activity. Each completed step had a 4 KiB string input.

| Request or render | Measured result |
| --- | ---: |
| Full history response | 4,281,058 bytes |
| Timeline summary response | 178,170 bytes |
| Full detail for one completed step | 4,281 bytes |
| Step rows initially rendered | 25 of 1,000 |

Measurements are uncompressed JSON response bodies for the fixture. The history summary still carries metadata for every step, so network cost grows with history length. Full payloads are read on expansion. These figures do not establish a production latency limit.

The regression test exercises full and summary reads, individual step lookup, stale run rejection on all four operator actions, and the appearance and removal of active worker assignments. Run it against the Docker test stack with `go test -tags e2e -count=1 -run TestConsoleHistoryAndRunScopedActions ./test/e2e`. In `web/`, run `npm test` on Node 22.18 or later and `npm run build`.

## Verification results

- The two-replica Docker end-to-end suite passed 42 of 42 tests in 200 seconds. After the final single-run payload projection change, the focused console API regression passed three more times. Server and SDK race-enabled unit tests, Go vet, the six frontend tests, and the production image build passed.
- Chromium checked nine authenticated views at both 1440 px and 390 px, including an archive-only workflow, schedule detail and the worker assignments page. The viewport checks found no document-level horizontal overflow. Additional interactions covered paging, filtering 1,000 steps down to one pending activity, expanding its details, switching tabs, browser Back and exact run links.
- A namespace-scoped worker key could read history and could not see the terminate action or open Settings. A simulated HTTP 503 on recent failures displayed an error instead of a healthy empty state.
- Axe-core WCAG 2 A/AA and 2.1 A/AA checks reported zero automated violations on each of seven populated desktop views in light and dark themes. These checks cover the tested page states. Manual assistive-technology testing and hosted GKE verification remain open.

[Desktop activity inspection](../../../web/screenshots/activity-inspection-desktop.png) · [Mobile activity inspection](../../../web/screenshots/activity-inspection-mobile.png)
