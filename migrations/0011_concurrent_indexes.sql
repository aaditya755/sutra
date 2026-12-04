-- sutra:no-transaction
-- 0011: indexes on big tables, built without blocking writes (CREATE INDEX CONCURRENTLY).
-- Search indexes for runs (see 0010 and docs/concepts/search-and-bulk-operations.md), and
-- signals by run: every workflow task and run summary reads a run's signals.
-- Each statement runs on its own (no transaction). The runner drops an index left
-- INVALID by an interrupted build before building it again. Every statement is safe to rerun.

CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_search_created ON runs (ns, created_at DESC, run_id DESC);
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_search_type ON runs (ns, workflow_type, created_at DESC, run_id DESC);
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_search_type_status ON runs (ns, workflow_type, status, created_at DESC, run_id DESC);
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_search_queue ON runs (ns, queue, created_at DESC, run_id DESC);
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_search_status ON runs (ns, status, created_at DESC, run_id DESC);
DROP INDEX CONCURRENTLY IF EXISTS runs_by_status;
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_search_closed ON runs (ns, closed_at DESC, run_id DESC) WHERE closed_at IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS runs_closed_at;
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_search_wid_prefix ON runs (ns, workflow_id text_pattern_ops);
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_search_parent ON runs (parent_run_id, created_at DESC) WHERE parent_run_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_search_ckey ON runs (ns, concurrency_key, created_at DESC) WHERE concurrency_key IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_search_task_error ON runs (ns, created_at DESC, run_id DESC) WHERE task_error IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS signals_by_run ON signals (run_id, id);
