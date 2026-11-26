# 0005: Event history in the state transaction, usage counted in memory

**Status:** accepted · 2026-11-26

## Context

When a run is stuck, operators could not see why. The data was there, but no page showed it. A stuck activity could be retrying for days, and there was no list of its failed attempts. There was also no way to see how busy a namespace was, or how much space it used.

Temporal shows pending activities, an event history per run, and usage. We want the same answers, without adding a new service.

## Decision

- **Event history** (`run_events`): each event is added to the transaction that makes the change. All events of one transaction are written in one batch insert, just before the commit. If the transaction fails, no event is saved.
- **Per-attempt events are capped** per step (default 50 attempts, then every 100th). The pending activities view always shows the current attempt.
- **Usage** (`usage_daily`) is counted in memory after each transaction commits. A background loop writes the counts to Postgres every 10 seconds, with one upsert per server. Busy rows are not updated on every action.
- **Storage** (`namespace_storage`) is measured by a background job every hour, by one server at a time.

## Why

- **Events and state cannot disagree.** One transaction changes both. After a crash, Postgres rolls back both or keeps both.
- **Events hold small facts.** No payloads, errors cut to 2 KB. So the history stays small enough to read.
- **The cap keeps retry-forever activities from filling the table.** One activity with unlimited retries could write millions of rows.
- **Batching usage keeps the database fast.** Every action adding to one row for the namespace would make all workers wait for each other on that row. An in-memory count with a periodic write avoids this.
- **No new service.** Everything runs inside the existing server and Postgres.

## Consequences

- Each transaction does one extra insert. The insert is batched, so the cost is small, but it is not zero.
- The history is bounded per step by the cap. Very long runs with many steps still grow, and retention removes them.
- Usage can lose at most one flush interval (about 10 seconds by default) if a server crashes. It is not an exact billing record.
- Storage numbers can be up to an hour old, and measuring them reads every run. Big databases need a longer interval.
- `SUTRA_HISTORY=off` turns off the event writes, for teams that do not need the history.
