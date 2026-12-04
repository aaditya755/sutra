ALTER TABLE namespaces
    ADD COLUMN deleting_at timestamptz,
    ADD COLUMN deleted_at timestamptz,
    ADD COLUMN deletion_error text NOT NULL DEFAULT '';

CREATE INDEX namespaces_pending_deletion ON namespaces (deleting_at)
    WHERE deleting_at IS NOT NULL AND deleted_at IS NULL AND deletion_error = '';
