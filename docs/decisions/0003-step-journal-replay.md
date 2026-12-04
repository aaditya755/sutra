# 0003: Step journal with replay (not Temporal's full event history)

**Status:** accepted · 2026-11-17

## Context
A workflow can wait for days (timers, signals). We can't keep it in memory, so after a wait it must be rebuilt.

## Decision
Each durable call gets a sequence number, and its result is saved in the `steps` table. To resume, the worker runs the workflow function from the top; calls already saved return their saved result, and new calls become commands. Each step stores its kind + name, so if code changed in a way that doesn't match, the run is parked as **BLOCKED** instead of corrupting state.

## Why
- Much smaller than Temporal's event history (one row per step, not ~3–5 events).
- Same guarantee: work is never lost and finished steps never run again.
- BLOCKED (instead of a crash loop or silent corruption) makes bad deploys safe and visible.

## Consequences
- Workflow code must make the same durable calls in the same order every time (no `time.Now()`, randomness or I/O in workflow code). The SDK gives `ctx.Now()`, `ctx.UUID()`, `ctx.Run()`.
- Replay cost grows with the number of steps; very long loops use continue-as-new.
