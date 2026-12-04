-- sutra:no-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS tasks_run_id ON tasks (run_id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS runs_open_by_schedule ON runs (ns, schedule_id, created_at)
    WHERE schedule_id IS NOT NULL AND status IN ('RUNNING', 'QUEUED');
