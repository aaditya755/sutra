-- One small record per request, independent of live-run and archive retention.
CREATE TABLE workflow_request_receipts (
    request_key bytea PRIMARY KEY,
    ns text NOT NULL,
    run_id uuid NOT NULL,
    started boolean NOT NULL
);
CREATE INDEX workflow_request_receipts_by_namespace ON workflow_request_receipts (ns);

CREATE FUNCTION sutra_workflow_request_key(kind text, ns text, wid text, request_id text)
RETURNS bytea LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT sha256(convert_to(jsonb_build_array(kind, ns, wid, request_id)::text, 'UTF8'))
$$;

CREATE FUNCTION sutra_record_start_request() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO workflow_request_receipts (request_key, ns, run_id, started)
        VALUES (sutra_workflow_request_key('start', NEW.ns, NEW.workflow_id, NEW.request_id), NEW.ns, NEW.run_id, true);
        RETURN NEW;
    END IF;
    -- A run that predates the migration acquires a receipt when it is archived.
    IF EXISTS (SELECT 1 FROM archived_runs WHERE run_id = OLD.run_id) THEN
        INSERT INTO workflow_request_receipts (request_key, ns, run_id, started)
        VALUES (sutra_workflow_request_key('start', OLD.ns, OLD.workflow_id, OLD.request_id), OLD.ns, OLD.run_id, true)
        ON CONFLICT (request_key) DO NOTHING;
        IF EXISTS (SELECT 1 FROM signals WHERE run_id = OLD.run_id AND request_id = OLD.request_id) THEN
            INSERT INTO workflow_request_receipts (request_key, ns, run_id, started)
            VALUES (sutra_workflow_request_key('signal_with_start', OLD.ns, OLD.workflow_id, OLD.request_id), OLD.ns, OLD.run_id, true)
            ON CONFLICT (request_key) DO NOTHING;
        END IF;
    END IF;
    RETURN OLD;
END
$$;

CREATE TRIGGER runs_record_start_request AFTER INSERT ON runs
    FOR EACH ROW WHEN (NEW.request_id IS NOT NULL AND NEW.request_id <> '')
    EXECUTE FUNCTION sutra_record_start_request();
CREATE TRIGGER runs_archive_start_request BEFORE DELETE ON runs
    FOR EACH ROW WHEN (OLD.request_id IS NOT NULL AND OLD.request_id <> '')
    EXECUTE FUNCTION sutra_record_start_request();

CREATE FUNCTION sutra_clear_namespace_receipts() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM workflow_request_receipts WHERE ns = NEW.name;
    RETURN NEW;
END
$$;
CREATE TRIGGER namespaces_clear_workflow_receipts AFTER UPDATE OF deleted_at ON namespaces
    FOR EACH ROW WHEN (OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL)
    EXECUTE FUNCTION sutra_clear_namespace_receipts();
