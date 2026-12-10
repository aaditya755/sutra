# 0009: Sticky workers, with a full-history fallback

**Status:** accepted · 2026-12-10

## Context

Each workflow task used to send the run's full journal (its list of steps) to the worker. A long run has a long journal, so each task cost more than the last. The cost grew with the history length.

## Decision

- After a worker finishes a task, it keeps the run in memory (its journal and paused workflow code). The completion sends the worker's sticky ID, and the server saves it on the run (`runs.sticky_worker`).
- The run's next task is routed to that worker. Other workers see it only after `SUTRA_STICKY_TIMEOUT` (default 5s).
- That task is partial. It has only the steps and signals that no task has seen yet.
- Any doubt means a full replay. If the cache is missing or does not match the last task, the worker asks for the full journal for the same lease. If a task fails, the lease is lost, or the code does not match the journal, the server clears the sticky owner.
- Off by default (`SUTRA_STICKY=off`) and `StickyCacheSize` is 0.
- Correctness check: a differential test runs 60 random histories and checks that every cached task gives the same completion as a full replay. Database tests check the routing, the fallback timing, and that each task is claimed once under racing workers.

## Alternatives rejected

- **Always full replay.** Simple and always correct, but each task costs more as the history grows.
- **A server-side state cache.** The server would hold workflow state. That is a second copy of the journal that must stay in step with it.
- **Temporal-style sticky queues as separate queue rows.** More rows and more queue state to keep clean, and the same full-history fallback is still needed.

## Why

- The journal in Postgres stays the source of truth. The cache is only a copy, and any mismatch falls back to a full replay.
- The cost of a cached task no longer grows with history length.
- Off by default, so it can be turned on one namespace or worker set at a time, with metrics watched first.

## Consequences

- When a worker dies, each of its cached runs waits one sticky timeout on its next task.
- Each cached run uses memory for its paused workflow code.

## See also

- [Sticky workers](../concepts/sticky-workers.md)
- [Workflows and the step journal](../concepts/workflows-and-journal.md)
- [Decision 0003: step journal replay](0003-step-journal-replay.md)
