-- sutra:no-transaction
-- tasks_leased (0001) has had no reader since 0006: the lease reaper uses tasks_next_expiry
-- and the workers view uses tasks_leased_by_queue. Postgres still updated it on every task
-- claim and release, the busiest writes in Sutra. Measured under load: 0 scans while
-- tasks_ready had 239,723. CONCURRENTLY: writes continue while it is dropped.
DROP INDEX CONCURRENTLY IF EXISTS tasks_leased;
