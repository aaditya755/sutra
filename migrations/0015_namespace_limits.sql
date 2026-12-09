-- 0015: per-namespace limits with backpressure (docs/concepts/namespace-limits.md).
-- Additive only. NULL limit = no limit, so existing namespaces behave as before.
--
-- Locks, taken first and always in this order (runs, then namespaces), so the
-- migration never holds one while queueing for the other in a different order from
-- another migration. The runner sets lock_timeout and retries (internal/store/migrate.go),
-- so a long transaction on runs makes this attempt give up and retry instead of
-- holding every run write behind it in the lock queue.
-- SHARE ROW EXCLUSIVE on runs: no run changes between the open-run count below and
-- the triggers (reads go on; writes wait for this short transaction).
LOCK TABLE runs IN SHARE ROW EXCLUSIVE MODE;
LOCK TABLE namespaces IN ACCESS EXCLUSIVE MODE; -- ALTER TABLE takes this anyway; tiny table

ALTER TABLE namespaces
    ADD COLUMN max_start_rate    double precision CHECK (max_start_rate > 0),   -- external starts per second
    ADD COLUMN start_burst       integer          CHECK (start_burst >= 1),     -- starts allowed at once (default: 1 second of rate)
    ADD COLUMN max_open_runs     bigint           CHECK (max_open_runs >= 0),   -- QUEUED + RUNNING (incl. BLOCKED) runs
    ADD COLUMN max_storage_bytes bigint           CHECK (max_storage_bytes >= 0); -- Postgres bytes from the hourly storage measurement

-- The shared start-rate token bucket of each limited namespace (one row; replicas take
-- tokens in small batches, see internal/limits). Uses the database clock only.
CREATE TABLE namespace_start_buckets (
    ns         text PRIMARY KEY,
    tokens     double precision NOT NULL,
    updated_at timestamptz NOT NULL
);

-- Open runs per namespace, kept by a trigger on runs in the same transaction as the
-- change, so the count cannot drift. Split in 16 shards so concurrent starts and
-- closes do not queue on one row; the count is the sum of the shards. A transaction
-- always uses one shard (picked by its transaction id) for all its changes, so two
-- transactions never wait for each other's shards in opposite order (no deadlocks).
-- A single shard may go below zero; only the sum means something.
CREATE TABLE namespace_open_runs (
    ns    text     NOT NULL,
    shard smallint NOT NULL,
    n     bigint   NOT NULL,
    PRIMARY KEY (ns, shard)
);

CREATE FUNCTION sutra_count_open_runs() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    r_ns  text;
    delta int;
BEGIN
    IF TG_OP = 'INSERT' THEN
        r_ns := NEW.ns; delta := 1;
    ELSIF TG_OP = 'DELETE' THEN
        r_ns := OLD.ns; delta := -1;
    ELSIF NEW.status IN ('RUNNING', 'QUEUED') THEN
        r_ns := NEW.ns; delta := 1;
    ELSE
        r_ns := NEW.ns; delta := -1;
    END IF;
    INSERT INTO namespace_open_runs AS c (ns, shard, n)
    VALUES (r_ns, (txid_current() % 16)::smallint, delta)
    ON CONFLICT (ns, shard) DO UPDATE SET n = c.n + EXCLUDED.n;
    RETURN NULL;
END
$$;

-- Deferred constraint triggers run at commit, so a shard row is locked only for the
-- last moment of a transaction, not for the whole start or close.
-- (runs is locked at the top of this file: no run changes between the count below and the triggers)
CREATE CONSTRAINT TRIGGER runs_count_open_insert AFTER INSERT ON runs
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    WHEN (NEW.status IN ('RUNNING', 'QUEUED'))
    EXECUTE FUNCTION sutra_count_open_runs();
CREATE CONSTRAINT TRIGGER runs_count_open_update AFTER UPDATE OF status ON runs
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    WHEN ((OLD.status IN ('RUNNING', 'QUEUED')) IS DISTINCT FROM (NEW.status IN ('RUNNING', 'QUEUED')))
    EXECUTE FUNCTION sutra_count_open_runs();
CREATE CONSTRAINT TRIGGER runs_count_open_delete AFTER DELETE ON runs
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    WHEN (OLD.status IN ('RUNNING', 'QUEUED'))
    EXECUTE FUNCTION sutra_count_open_runs();

INSERT INTO namespace_open_runs (ns, shard, n)
SELECT ns, 0, count(*) FROM runs WHERE status IN ('RUNNING', 'QUEUED') GROUP BY ns;
