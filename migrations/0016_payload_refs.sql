-- 0016: restore-safe cleanup of big payloads in GCS (docs/concepts/payload-cleanup.md).
-- Additive. Nothing is deleted from GCS unless SUTRA_PAYLOAD_GC=on.
--
-- A payload over the inline limit is uploaded to GCS and the row stores a reference
-- ("\x00sutra-ref:" + object name). Uploads happen before the transaction, so a failed
-- transaction leaves an object no row points to, and archiving keeps payloads inside
-- the archive file, so the run's objects are no longer needed. The cleanup job finds
-- such objects and deletes them, but only after they have had no reference for the
-- whole grace period (default 9 days, longer than the 7-day restore window), so a
-- database restored to any point inside that window still finds every object it
-- refers to.
--
-- No advisory locks: a workflow task that schedules thousands of activities writes
-- thousands of references in one transaction, and per-reference locks would fill the
-- server-wide lock table. Instead the trigger takes a row lock on the object's orphan
-- row, only when the object is recorded as an orphan (rare), and the cleanup job waits
-- for every transaction older than its own change to end (a transaction-ID barrier)
-- before it trusts a "no reference" answer. Details: internal/store/payload_gc.go.

-- Locks, taken first and in a fixed order (runs first, as in 0015). CREATE TRIGGER
-- needs SHARE ROW EXCLUSIVE on each table; taking all four up front means the
-- migration never holds one table while queueing for the next behind a writer that
-- holds that one and wants the first. The runner's lock_timeout + retry bounds how long
-- writers can queue behind this (internal/store/migrate.go).
LOCK TABLE runs, steps, signals, bulk_operations IN SHARE ROW EXCLUSIVE MODE;

-- payload_refs: every payload reference held by a row, kept by the triggers below in
-- the same transaction as the row change (so it cannot miss a reference that commits).
-- Rows that existed before this migration are added by the cleanup job's backfill
-- before it is allowed to delete anything.
CREATE TABLE payload_refs (
    src    smallint NOT NULL, -- 1 runs.input, 2 runs.result, 3 runs.state, 4 steps.input, 5 steps.output,
                              -- 6 steps.heartbeat, 7 signals.payload, 8 bulk_operations.signal_payload
    key    text     NOT NULL, -- the row: run id, "<run id>/<seq>", signal id or bulk operation id
    object text     NOT NULL,
    PRIMARY KEY (src, key)
);
CREATE INDEX payload_refs_object ON payload_refs (object); -- new, empty table: no CONCURRENTLY needed

-- payload_orphans: objects the cleanup job saw with no reference. A row starts as a
-- candidate (unreferenced_since NULL); after the barrier, the job drops candidates that
-- got a reference and confirms the rest (unreferenced_since = marked_at). Writing a
-- reference deletes the row, so a confirmed unreferenced_since always means "no
-- reference since then". deleting_at is set right before the GCS delete; while it is
-- set, writing a reference to the object fails (a fence).
CREATE TABLE payload_orphans (
    object             text        PRIMARY KEY,
    generation         bigint      NOT NULL, -- the GCS generation seen; the delete is conditional on it
    size_bytes         bigint      NOT NULL,
    created_at         timestamptz NOT NULL, -- object creation time in GCS
    marked_at          timestamptz NOT NULL, -- when the job first saw it unreferenced
    unreferenced_since timestamptz,          -- NULL = candidate, not yet confirmed
    deleting_at        timestamptz
);

-- payload_gc_state: progress of the cleanup job (one row), so a pass can stop at its
-- time slice and the next pass, on any replica, continues where it stopped.
CREATE TABLE payload_gc_state (
    id                int         PRIMARY KEY CHECK (id = 1),
    backfill_table    text        NOT NULL DEFAULT 'runs', -- next table to backfill ('' = done)
    backfill_cursor   text        NOT NULL DEFAULT '',
    backfill_done_at  timestamptz,
    scan_cursor       text        NOT NULL DEFAULT '',     -- last object name looked at in this listing
    scan_started_at   timestamptz,
    last_full_scan_at timestamptz,
    updated_at        timestamptz NOT NULL DEFAULT now()
);
INSERT INTO payload_gc_state (id) VALUES (1);

-- sutra_payload_ref_set records that row (src, key) changed a payload column from
-- old to new. Writing a reference locks and drops the object's orphan row if there is
-- one, or fails if the object is being deleted right now. The object name is the
-- reference bytes after the prefix, read as UTF-8 text: exactly the string Go wrote
-- (namespaces may hold any UTF-8, so never encode(..., 'escape'), which rewrites
-- bytes >= 0x80 and backslashes).
CREATE FUNCTION sutra_payload_ref_set(p_src smallint, p_key text, p_old bytea, p_new bytea) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    pfx CONSTANT bytea := '\x0073757472612d7265663a'::bytea; -- NUL + "sutra-ref:"
    obj text;
    del timestamptz;
BEGIN
    IF p_old IS NOT DISTINCT FROM p_new THEN
        RETURN;
    END IF;
    IF substring(p_new FOR 11) = pfx THEN
        obj := convert_from(substring(p_new FROM 12), 'UTF8');
        SELECT deleting_at INTO del FROM payload_orphans WHERE object = obj FOR UPDATE;
        IF FOUND THEN
            IF del IS NOT NULL THEN
                RAISE EXCEPTION 'payload object % is being deleted by payload cleanup (no row referred to it for the whole grace period); this write cannot refer to it', obj
                    USING ERRCODE = 'SU001';
            END IF;
            DELETE FROM payload_orphans WHERE object = obj;
        END IF;
        INSERT INTO payload_refs (src, key, object) VALUES (p_src, p_key, obj)
        ON CONFLICT (src, key) DO UPDATE SET object = EXCLUDED.object;
    ELSIF substring(p_old FOR 11) = pfx THEN
        DELETE FROM payload_refs WHERE src = p_src AND key = p_key;
    END IF;
END
$$;

CREATE FUNCTION sutra_payload_refs_runs() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM sutra_payload_ref_set(1::smallint, OLD.run_id::text, OLD.input, NULL);
        PERFORM sutra_payload_ref_set(2::smallint, OLD.run_id::text, OLD.result, NULL);
        PERFORM sutra_payload_ref_set(3::smallint, OLD.run_id::text, OLD.state, NULL);
    ELSIF TG_OP = 'INSERT' THEN
        PERFORM sutra_payload_ref_set(1::smallint, NEW.run_id::text, NULL, NEW.input);
        PERFORM sutra_payload_ref_set(2::smallint, NEW.run_id::text, NULL, NEW.result);
        PERFORM sutra_payload_ref_set(3::smallint, NEW.run_id::text, NULL, NEW.state);
    ELSE
        PERFORM sutra_payload_ref_set(1::smallint, NEW.run_id::text, OLD.input, NEW.input);
        PERFORM sutra_payload_ref_set(2::smallint, NEW.run_id::text, OLD.result, NEW.result);
        PERFORM sutra_payload_ref_set(3::smallint, NEW.run_id::text, OLD.state, NEW.state);
    END IF;
    RETURN NULL;
END
$$;

CREATE FUNCTION sutra_payload_refs_steps() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM sutra_payload_ref_set(4::smallint, OLD.run_id::text || '/' || OLD.seq, OLD.input, NULL);
        PERFORM sutra_payload_ref_set(5::smallint, OLD.run_id::text || '/' || OLD.seq, OLD.output, NULL);
        PERFORM sutra_payload_ref_set(6::smallint, OLD.run_id::text || '/' || OLD.seq, OLD.heartbeat, NULL);
    ELSIF TG_OP = 'INSERT' THEN
        PERFORM sutra_payload_ref_set(4::smallint, NEW.run_id::text || '/' || NEW.seq, NULL, NEW.input);
        PERFORM sutra_payload_ref_set(5::smallint, NEW.run_id::text || '/' || NEW.seq, NULL, NEW.output);
        PERFORM sutra_payload_ref_set(6::smallint, NEW.run_id::text || '/' || NEW.seq, NULL, NEW.heartbeat);
    ELSE
        PERFORM sutra_payload_ref_set(4::smallint, NEW.run_id::text || '/' || NEW.seq, OLD.input, NEW.input);
        PERFORM sutra_payload_ref_set(5::smallint, NEW.run_id::text || '/' || NEW.seq, OLD.output, NEW.output);
        PERFORM sutra_payload_ref_set(6::smallint, NEW.run_id::text || '/' || NEW.seq, OLD.heartbeat, NEW.heartbeat);
    END IF;
    RETURN NULL;
END
$$;

CREATE FUNCTION sutra_payload_refs_signals() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM sutra_payload_ref_set(7::smallint, OLD.id::text, OLD.payload, NULL);
    ELSIF TG_OP = 'INSERT' THEN
        PERFORM sutra_payload_ref_set(7::smallint, NEW.id::text, NULL, NEW.payload);
    ELSE
        PERFORM sutra_payload_ref_set(7::smallint, NEW.id::text, OLD.payload, NEW.payload);
    END IF;
    RETURN NULL;
END
$$;

CREATE FUNCTION sutra_payload_refs_bulk() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        PERFORM sutra_payload_ref_set(8::smallint, OLD.id::text, OLD.signal_payload, NULL);
    ELSIF TG_OP = 'INSERT' THEN
        PERFORM sutra_payload_ref_set(8::smallint, NEW.id::text, NULL, NEW.signal_payload);
    ELSE
        PERFORM sutra_payload_ref_set(8::smallint, NEW.id::text, OLD.signal_payload, NEW.signal_payload);
    END IF;
    RETURN NULL;
END
$$;

-- The WHEN clauses keep the cost off rows without references: the function is called
-- only when an old or new value starts with the reference prefix. Row triggers do not
-- stop HOT updates (only indexes on the changed columns would).
CREATE TRIGGER runs_payload_refs_ins AFTER INSERT ON runs FOR EACH ROW
    WHEN (substring(NEW.input FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.result FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.state FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_runs();
CREATE TRIGGER runs_payload_refs_upd AFTER UPDATE OF input, result, state ON runs FOR EACH ROW
    WHEN (substring(OLD.input FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(OLD.result FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(OLD.state FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.input FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.result FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.state FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_runs();
CREATE TRIGGER runs_payload_refs_del AFTER DELETE ON runs FOR EACH ROW
    WHEN (substring(OLD.input FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(OLD.result FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(OLD.state FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_runs();

CREATE TRIGGER steps_payload_refs_ins AFTER INSERT ON steps FOR EACH ROW
    WHEN (substring(NEW.input FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.output FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.heartbeat FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_steps();
CREATE TRIGGER steps_payload_refs_upd AFTER UPDATE OF input, output, heartbeat ON steps FOR EACH ROW
    WHEN (substring(OLD.input FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(OLD.output FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(OLD.heartbeat FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.input FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.output FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.heartbeat FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_steps();
CREATE TRIGGER steps_payload_refs_del AFTER DELETE ON steps FOR EACH ROW
    WHEN (substring(OLD.input FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(OLD.output FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(OLD.heartbeat FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_steps();

CREATE TRIGGER signals_payload_refs_ins AFTER INSERT ON signals FOR EACH ROW
    WHEN (substring(NEW.payload FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_signals();
CREATE TRIGGER signals_payload_refs_upd AFTER UPDATE OF payload ON signals FOR EACH ROW
    WHEN (substring(OLD.payload FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.payload FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_signals();
CREATE TRIGGER signals_payload_refs_del AFTER DELETE ON signals FOR EACH ROW
    WHEN (substring(OLD.payload FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_signals();

CREATE TRIGGER bulk_payload_refs_ins AFTER INSERT ON bulk_operations FOR EACH ROW
    WHEN (substring(NEW.signal_payload FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_bulk();
CREATE TRIGGER bulk_payload_refs_upd AFTER UPDATE OF signal_payload ON bulk_operations FOR EACH ROW
    WHEN (substring(OLD.signal_payload FOR 11) = '\x0073757472612d7265663a'::bytea
       OR substring(NEW.signal_payload FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_bulk();
CREATE TRIGGER bulk_payload_refs_del AFTER DELETE ON bulk_operations FOR EACH ROW
    WHEN (substring(OLD.signal_payload FOR 11) = '\x0073757472612d7265663a'::bytea)
    EXECUTE FUNCTION sutra_payload_refs_bulk();
