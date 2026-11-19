# 0004: Retention by archive and delete (not partitions)

**Status:** accepted · 2026-11-17

## Context

Closed runs pile up. We must keep them for a while (the namespace's retention, default 30 days), then move them out of Postgres.

[ARCHITECTURE section 7.2](../ARCHITECTURE.md#72-hot-and-cold-tables) planned two cold tables, `runs_history` and `steps_history`, partitioned by the day each run closed. The archiver would copy a whole day to GCS and then drop that partition. Dropping a partition is instant and leaves no bloat.

## Decision

For v1, the archiver:

1. Copies each closed run past retention to GCS as one gzip JSON file.
2. Records the file in an `archived_runs` index table.
3. Deletes the run from the live tables, in small batches (200 runs), by one leader (a Postgres advisory lock).

We do not use partitioned history tables yet.

## Why

- **Much simpler.** No partition creation, no partition drops, no union of live and history tables.
- **Reads need no union.** The API reads the live tables only. It reads `archived_runs` to find archived ones.
- **Our volume is small enough.** Deleting a few hundred rows every 10 minutes is easy for autovacuum to keep up with.

## Consequences

- Under very high volume, the live tables will churn. Deleted rows leave dead space until autovacuum cleans it. This can grow table bloat between vacuum runs.
- Archived runs can only be read from GCS by file. The API does not read them back into the console.
- **Revisit partitioning** if closed runs per day go above about **5 million**. At that point, daily partitions would make archive and delete cheaper.
