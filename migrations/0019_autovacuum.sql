-- 0019: autovacuum and analyze settings for the hot tables (docs/reference/database.md#autovacuum).
--
-- ALTER TABLE ... SET (storage parameters) takes SHARE UPDATE EXCLUSIVE: it does not
-- block reads or writes (INSERT/UPDATE/DELETE take ROW EXCLUSIVE, which does not
-- conflict). It conflicts only with VACUUM, ANALYZE, CREATE INDEX CONCURRENTLY and
-- other DDL; the runner's lock_timeout and retry cover those. No data is rewritten:
-- fillfactor applies to pages written from now on.
--
-- Why: the defaults (vacuum at 20% dead rows, analyze at 10%) are made for big,
-- slow-changing tables. Sutra's tables are queues and counters:
--   tasks: few live rows, every row inserted, updated and deleted within seconds.
--          At 20% of a few hundred live rows autovacuum runs constantly but late
--          relative to churn; a fixed threshold keeps it steady, cost delay 0 keeps
--          each pass short (the table is small), fresh stats keep the claim plan right.
--   runs, steps, signals: many updates per row (status, seen_task, task_count).
--          Vacuum at 5%, analyze at 2%; fillfactor 90 leaves room on each page so
--          updates stay HOT (no index writes) more often.
--   run_events, payload_refs, workflow_request_receipts: insert-mostly. Vacuum after
--          5% new rows (sets the visibility map for index-only scans), analyze at 2%.
--   namespace counters (usage_daily, namespace_storage, namespace_open_runs,
--          namespace_start_buckets): a handful of rows updated thousands of times;
--          vacuum every 200 dead rows with no cost delay.
ALTER TABLE tasks SET (autovacuum_vacuum_scale_factor = 0, autovacuum_vacuum_threshold = 2000,
    autovacuum_vacuum_insert_scale_factor = 0, autovacuum_vacuum_insert_threshold = 5000,
    autovacuum_analyze_scale_factor = 0, autovacuum_analyze_threshold = 5000,
    autovacuum_vacuum_cost_delay = 0);
ALTER TABLE runs SET (autovacuum_vacuum_scale_factor = 0.05, autovacuum_analyze_scale_factor = 0.02,
    autovacuum_vacuum_insert_scale_factor = 0.05, fillfactor = 90);
ALTER TABLE steps SET (autovacuum_vacuum_scale_factor = 0.05, autovacuum_analyze_scale_factor = 0.02,
    autovacuum_vacuum_insert_scale_factor = 0.05, fillfactor = 90);
ALTER TABLE signals SET (autovacuum_vacuum_scale_factor = 0.05, autovacuum_analyze_scale_factor = 0.02, fillfactor = 90);
ALTER TABLE run_events SET (autovacuum_vacuum_insert_scale_factor = 0.05, autovacuum_analyze_scale_factor = 0.02);
ALTER TABLE payload_refs SET (autovacuum_vacuum_scale_factor = 0.05, autovacuum_vacuum_insert_scale_factor = 0.05,
    autovacuum_analyze_scale_factor = 0.02);
ALTER TABLE workflow_request_receipts SET (autovacuum_vacuum_insert_scale_factor = 0.05, autovacuum_analyze_scale_factor = 0.02);
ALTER TABLE usage_daily SET (autovacuum_vacuum_scale_factor = 0, autovacuum_vacuum_threshold = 200, autovacuum_vacuum_cost_delay = 0);
ALTER TABLE namespace_storage SET (autovacuum_vacuum_scale_factor = 0, autovacuum_vacuum_threshold = 200, autovacuum_vacuum_cost_delay = 0);
ALTER TABLE namespace_open_runs SET (autovacuum_vacuum_scale_factor = 0, autovacuum_vacuum_threshold = 200, autovacuum_vacuum_cost_delay = 0);
ALTER TABLE namespace_start_buckets SET (autovacuum_vacuum_scale_factor = 0, autovacuum_vacuum_threshold = 200, autovacuum_vacuum_cost_delay = 0);
