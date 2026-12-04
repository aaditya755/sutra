# 0001: Postgres is the only state; GCS for big payloads; no Redis

**Status:** accepted · 2026-11-17

## Context
Sutra must never lose or double-apply a state change. Temporal needs several stores (DB + Elasticsearch). We want one.

## Decision
- All engine state (runs, steps, tasks, timers, signals, schedules, leases) lives in **Postgres**, and every change is one transaction.
- Payloads over 64 KB go to **GCS**; Postgres keeps the link.
- **No Redis.** It can lose acknowledged writes on crash or failover. Postgres covers what we'd use it for: `FOR UPDATE SKIP LOCKED` (claim tasks), `LISTEN/NOTIFY` (wake pollers), `ready_at` columns (timers).

## Consequences
- One system to back up, monitor and restore (Cloud SQL HA + point-in-time restore).
- Throughput is bounded by one Postgres. Target 2,000 tasks/sec is far above current need (~17/sec). If we ever outgrow it, we can split namespaces across databases.
- History must be moved out (partitions + archive) to keep the DB small. See ARCHITECTURE.md §7.
