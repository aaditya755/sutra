-- sutra:no-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_request_key ON runs (sutra_workflow_request_key('start', ns, workflow_id, request_id))
    WHERE request_id IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS archived_runs_latest ON archived_runs (ns, workflow_id, created_at DESC, run_id DESC);
