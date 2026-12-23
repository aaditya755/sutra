-- 0033: read each closed run once when measuring storage (docs/concepts/usage.md#storage).
-- Before this, every measurement read all runs still in Postgres. Additive only.
--
-- CREATE TRIGGER blocks run writes for a moment. The runner sets lock_timeout and retries.
LOCK TABLE runs IN SHARE ROW EXCLUSIVE MODE;

-- The running total of closed runs per namespace. It covers every closed run up to
-- (closed_through, run_through) that is still in Postgres.
CREATE TABLE closed_run_storage (
    ns             text PRIMARY KEY,
    closed_through timestamptz NOT NULL DEFAULT '-infinity',
    run_through    uuid        NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    runs           bigint      NOT NULL DEFAULT 0,
    bytes          bigint      NOT NULL DEFAULT 0,
    events         bigint      NOT NULL DEFAULT 0,
    updated_at     timestamptz NOT NULL DEFAULT now()
);

-- Closed runs deleted since the last measurement (normally by the archiver). The next
-- measurement subtracts the ones it had counted and removes these rows.
CREATE TABLE closed_run_deletions (
    ns        text        NOT NULL,
    closed_at timestamptz NOT NULL,
    run_id    uuid        NOT NULL,
    bytes     bigint      NOT NULL,
    events    bigint      NOT NULL
);
CREATE INDEX closed_run_deletions_ns ON closed_run_deletions (ns);

-- The one definition of a run's size: its row, steps, signals and events.
CREATE FUNCTION sutra_run_size(p_run uuid) RETURNS TABLE (bytes bigint, events bigint) LANGUAGE sql STABLE AS $$
    SELECT (coalesce(octet_length(r.input), 0) + coalesce(octet_length(r.result), 0) + coalesce(octet_length(r.state), 0)
            + coalesce(pg_column_size(r.error), 0) + coalesce(pg_column_size(r.task_error), 0) + 200
            + coalesce((SELECT sum(coalesce(octet_length(s.input), 0) + coalesce(octet_length(s.output), 0)
                + coalesce(octet_length(s.heartbeat), 0) + coalesce(pg_column_size(s.error), 0)
                + coalesce(pg_column_size(s.options), 0) + 100) FROM steps s WHERE s.run_id = r.run_id), 0)
            + coalesce((SELECT sum(coalesce(octet_length(g.payload), 0) + 60) FROM signals g WHERE g.run_id = r.run_id), 0)
            + coalesce(e.bytes, 0))::bigint,
           coalesce(e.n, 0)::bigint
    FROM runs r
    LEFT JOIN LATERAL (SELECT count(*) AS n, sum(coalesce(pg_column_size(ev.details), 0) + 60) AS bytes
        FROM run_events ev WHERE ev.run_id = r.run_id) e ON true
    WHERE r.run_id = p_run
$$;

-- BEFORE DELETE: the steps, signals and events are still there. A trigger also covers
-- older servers during a rolling upgrade. A namespace being purged needs no records:
-- its totals are removed as well.
CREATE FUNCTION sutra_record_closed_run_delete() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM namespaces WHERE name = OLD.ns AND purge_started_at IS NOT NULL) THEN
        INSERT INTO closed_run_deletions (ns, closed_at, run_id, bytes, events)
        SELECT OLD.ns, OLD.closed_at, OLD.run_id, z.bytes, z.events FROM sutra_run_size(OLD.run_id) z;
    END IF;
    RETURN OLD;
END
$$;
CREATE TRIGGER runs_record_closed_delete BEFORE DELETE ON runs
    FOR EACH ROW WHEN (OLD.closed_at IS NOT NULL)
    EXECUTE FUNCTION sutra_record_closed_run_delete();

ALTER TABLE closed_run_storage SET (autovacuum_vacuum_threshold = 200, autovacuum_vacuum_scale_factor = 0, autovacuum_vacuum_cost_delay = 0);
