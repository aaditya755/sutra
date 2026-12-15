-- Separate transaction so rebuilding usage indexes does not keep exclusive
-- locks on namespaces and configuration tables. Budget a maintenance window.
ALTER TABLE usage_daily ADD COLUMN namespace_id bigint;
UPDATE usage_daily u SET namespace_id = n.id FROM namespaces n WHERE n.name = u.ns;
-- Metrics alone must never create an active namespace. Keep all data and
-- fail closed until an operator reconciles unowned legacy measurements.
DO $$
BEGIN
    IF EXISTS (SELECT FROM usage_daily WHERE namespace_id IS NULL) THEN
        RAISE EXCEPTION 'unowned usage_daily rows'
            USING HINT = 'Review SELECT DISTINCT ns FROM usage_daily WHERE NOT EXISTS (SELECT FROM namespaces WHERE name = ns) before retrying.';
    END IF;
END $$;
ALTER TABLE usage_daily
    ALTER COLUMN namespace_id SET NOT NULL,
    ADD FOREIGN KEY (namespace_id, ns) REFERENCES namespaces(id, name),
    DROP CONSTRAINT usage_daily_pkey,
    ADD PRIMARY KEY (namespace_id, day, metric),
    ADD UNIQUE (ns, day, metric);

-- Older servers can report a failed request in a nonexistent namespace.
-- Match the new writer's active-namespace join without creating that name.
CREATE FUNCTION sutra_bind_usage_namespace() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    SELECT id INTO NEW.namespace_id FROM namespaces
        WHERE name = NEW.ns AND deleting_at IS NULL AND deleted_at IS NULL;
    IF NOT FOUND THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER bind_namespace BEFORE INSERT ON usage_daily
    FOR EACH ROW WHEN (NEW.namespace_id IS NULL)
    EXECUTE FUNCTION sutra_bind_usage_namespace();
