-- sutra:no-transaction
-- 0018: the sticky worker's own claim path (docs/concepts/sticky-workers.md). Built
-- concurrently so task writes go on while it builds. Empty while sticky workers are off.
CREATE INDEX CONCURRENTLY IF NOT EXISTS tasks_sticky_ready ON tasks (ns, queue, sticky_worker, sticky_ready_at)
    WHERE sticky_worker IS NOT NULL AND lease_token IS NULL AND kind = 'workflow';
