-- 0020: a cap on staged payload bytes per workflow-task lease (big fan-outs,
-- docs/concepts/payloads-and-gcs.md#big-fan-outs). Additive: a column with a constant
-- default is a catalog change in Postgres 11+ (no table rewrite). The runner sets
-- lock_timeout and retries, so a long transaction cannot hold writers behind it.
ALTER TABLE tasks ADD COLUMN staged_bytes bigint NOT NULL DEFAULT 0;
