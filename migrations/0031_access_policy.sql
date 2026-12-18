ALTER TABLE api_keys
    ADD COLUMN expires_at timestamptz,
    DROP CONSTRAINT api_keys_role_check,
    ADD CONSTRAINT api_keys_role_check CHECK (role IN ('admin','client','worker','reader'));

ALTER TABLE namespaces
    ADD COLUMN deletion_protected boolean NOT NULL DEFAULT true,
    ADD COLUMN recovery_days integer NOT NULL DEFAULT 7 CHECK (recovery_days BETWEEN 0 AND 90),
    ADD COLUMN deletion_id uuid,
    ADD COLUMN purge_after timestamptz,
    ADD COLUMN purge_started_at timestamptz;

-- Existing jobs may have removed objects already. Never offer cancellation for them.
UPDATE namespaces SET deletion_protected = false WHERE deleting_at IS NOT NULL;
ALTER TABLE namespaces ADD CONSTRAINT namespace_delete_guard CHECK (
    (deleting_at IS NULL OR NOT deletion_protected)
    AND ((deletion_id IS NULL AND purge_after IS NULL)
         OR (deletion_id IS NOT NULL AND purge_after IS NOT NULL AND deleting_at IS NOT NULL))
);

-- Deliberately no cascading references to keys or namespaces.
CREATE TABLE security_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    namespace_id bigint,
    ns text NOT NULL,
    actor_key uuid NOT NULL,
    action text NOT NULL,
    target_id uuid,
    details jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX security_events_scope ON security_events(ns, id DESC);

-- Keep the source ID for reconciliation when a one-time response is lost.
ALTER TABLE api_keys ADD COLUMN replaces_id uuid;
CREATE UNIQUE INDEX api_keys_one_replacement ON api_keys(replaces_id)
    WHERE replaces_id IS NOT NULL AND revoked_at IS NULL;
