CREATE TABLE access_roles (
    ns text NOT NULL REFERENCES namespaces(name),
    name text NOT NULL CHECK (name ~ '^custom:[a-z][a-z0-9_-]{0,47}$'),
    policy jsonb NOT NULL CHECK (jsonb_typeof(policy) = 'object'),
    retired_at timestamptz,
    PRIMARY KEY(ns,name),
    CHECK (ns <> '*')
);
ALTER TABLE api_keys
    DROP CONSTRAINT api_keys_role_check,
    ADD CONSTRAINT api_keys_role_check CHECK (
        role IN ('admin','reader','client','worker')
        OR (ns <> '*' AND (role = 'viewer' OR role ~ '^custom:[a-z][a-z0-9_-]{0,47}$'))
    );
