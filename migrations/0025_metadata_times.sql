-- Unknown creation dates stay NULL. New rows always get a timestamp.
ALTER TABLE queues ADD COLUMN created_at timestamptz;
ALTER TABLE queues ALTER COLUMN created_at SET DEFAULT now();
ALTER TABLE concurrency_groups ADD COLUMN created_at timestamptz;
ALTER TABLE concurrency_groups ALTER COLUMN created_at SET DEFAULT now();

-- Backfill the latest known activity, never the migration date.
ALTER TABLE api_keys ADD COLUMN updated_at timestamptz;
UPDATE api_keys SET updated_at = greatest(created_at, last_used_at, revoked_at);
ALTER TABLE api_keys ALTER COLUMN updated_at SET DEFAULT now(), ALTER COLUMN updated_at SET NOT NULL;
ALTER TABLE bulk_operations ADD COLUMN updated_at timestamptz;
UPDATE bulk_operations SET updated_at = greatest(created_at, started_at, finished_at);
ALTER TABLE bulk_operations ALTER COLUMN updated_at SET DEFAULT now(), ALTER COLUMN updated_at SET NOT NULL;
ALTER TABLE schedule_backfills ADD COLUMN updated_at timestamptz;
UPDATE schedule_backfills SET updated_at = greatest(created_at, finished_at);
ALTER TABLE schedule_backfills ALTER COLUMN updated_at SET DEFAULT now(), ALTER COLUMN updated_at SET NOT NULL;

CREATE FUNCTION sutra_touch_metadata() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := greatest(OLD.updated_at, clock_timestamp());
    RETURN NEW;
END $$;
CREATE TRIGGER touch_metadata BEFORE UPDATE ON namespaces
    FOR EACH ROW EXECUTE FUNCTION sutra_touch_metadata();
CREATE TRIGGER touch_metadata BEFORE UPDATE ON api_keys
    FOR EACH ROW EXECUTE FUNCTION sutra_touch_metadata();
CREATE TRIGGER touch_metadata BEFORE UPDATE ON bulk_operations
    FOR EACH ROW EXECUTE FUNCTION sutra_touch_metadata();
CREATE TRIGGER touch_metadata BEFORE UPDATE ON schedule_backfills
    FOR EACH ROW EXECUTE FUNCTION sutra_touch_metadata();
CREATE TRIGGER touch_metadata BEFORE UPDATE ON schedules
    FOR EACH ROW EXECUTE FUNCTION sutra_touch_metadata();
CREATE TRIGGER touch_metadata BEFORE UPDATE ON concurrency_groups
    FOR EACH ROW EXECUTE FUNCTION sutra_touch_metadata();
-- Token consumption is runtime state, not a configuration edit.
CREATE TRIGGER touch_metadata BEFORE UPDATE OF max_running, max_rate, burst, paused ON queues
    FOR EACH ROW EXECUTE FUNCTION sutra_touch_metadata();
