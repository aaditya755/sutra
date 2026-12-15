-- Namespace names remain stable API keys (also used in request hashes and archive paths).
-- Keep old ON CONFLICT targets usable during rolling upgrades.
ALTER TABLE namespaces
    ADD COLUMN id bigint GENERATED ALWAYS AS IDENTITY,
    DROP CONSTRAINT namespaces_pkey,
    ADD PRIMARY KEY (id),
    ADD UNIQUE (name),
    ADD UNIQUE (id, name);

CREATE FUNCTION sutra_keep_namespace_identity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.name IS DISTINCT FROM OLD.name OR NEW.id IS DISTINCT FROM OLD.id THEN
        RAISE EXCEPTION 'namespace identity cannot change' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER keep_namespace_identity BEFORE UPDATE OF name, id ON namespaces
    FOR EACH ROW EXECUTE FUNCTION sutra_keep_namespace_identity();

-- Legacy writers provide only ns. Configuration can be written before the
-- first workflow. The composite FK also checks explicitly supplied pairs.
CREATE FUNCTION sutra_bind_namespace() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.namespace_id IS NOT NULL OR (TG_TABLE_NAME = 'api_keys' AND NEW.ns = '*') THEN
        RETURN NEW;
    END IF;
    SELECT id INTO NEW.namespace_id FROM namespaces WHERE name = NEW.ns;
    IF NOT FOUND THEN
        INSERT INTO namespaces(name) VALUES (NEW.ns) ON CONFLICT (name) DO NOTHING;
        SELECT id INTO STRICT NEW.namespace_id FROM namespaces WHERE name = NEW.ns;
    END IF;
    RETURN NEW;
END $$;

-- Only configuration and administrative records. No callback per workflow,
-- task claim, heartbeat, history event or queue token debit.
DO $$
DECLARE
    tbl text;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['queues','concurrency_groups','schedules','api_keys',
                               'bulk_operations','schedule_backfills','namespace_storage']
    LOOP
        EXECUTE format('ALTER TABLE %I ADD COLUMN namespace_id bigint', tbl);
        EXECUTE format('INSERT INTO namespaces(name) SELECT DISTINCT ns FROM %I
                        WHERE NOT ($1 AND ns = ''*'') ON CONFLICT (name) DO NOTHING', tbl)
            USING tbl = 'api_keys';
        EXECUTE format('UPDATE %I AS t SET namespace_id = n.id FROM namespaces n
                        WHERE n.name = t.ns AND NOT ($1 AND t.ns = ''*'')', tbl)
            USING tbl = 'api_keys';
        IF tbl = 'api_keys' THEN
            ALTER TABLE api_keys ADD CONSTRAINT api_keys_namespace_scope
                CHECK ((ns = '*') = (namespace_id IS NULL));
        ELSE
            EXECUTE format('ALTER TABLE %I ALTER COLUMN namespace_id SET NOT NULL', tbl);
        END IF;
        EXECUTE format('ALTER TABLE %I ADD FOREIGN KEY (namespace_id, ns) REFERENCES namespaces(id, name)', tbl);
        EXECUTE format('CREATE TRIGGER bind_namespace BEFORE INSERT ON %I
                        FOR EACH ROW EXECUTE FUNCTION sutra_bind_namespace()', tbl);
    END LOOP;
END $$;

ALTER TABLE queues DROP CONSTRAINT queues_pkey,
    ADD PRIMARY KEY (namespace_id, name), ADD UNIQUE (ns, name);
ALTER TABLE concurrency_groups DROP CONSTRAINT concurrency_groups_pkey,
    ADD PRIMARY KEY (namespace_id, key), ADD UNIQUE (ns, key);
ALTER TABLE schedules DROP CONSTRAINT schedules_pkey,
    ADD PRIMARY KEY (namespace_id, id), ADD UNIQUE (ns, id);
ALTER TABLE namespace_storage DROP CONSTRAINT namespace_storage_pkey,
    ADD PRIMARY KEY (namespace_id), ADD UNIQUE (ns);
