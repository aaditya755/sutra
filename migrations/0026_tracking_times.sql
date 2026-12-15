-- Times for the two tables whose rows could not say when they were written.
-- Unknown past times stay NULL (never the migration date); new rows get a time.

-- Receipts are kept until their namespace is deleted. created_at makes a future
-- receipt-retention rule possible and shows when a request first arrived.
ALTER TABLE workflow_request_receipts ADD COLUMN created_at timestamptz;
ALTER TABLE workflow_request_receipts ALTER COLUMN created_at SET DEFAULT now();

-- Usage counters are flushed every few seconds. updated_at shows the last flush,
-- so an operator can tell whether a namespace's usage is current. The trigger also
-- covers older servers during a rolling deploy (their upsert does not set it).
-- One row per namespace, day and metric: no per-workflow or per-task cost.
ALTER TABLE usage_daily ADD COLUMN updated_at timestamptz;
ALTER TABLE usage_daily ALTER COLUMN updated_at SET DEFAULT now();
CREATE TRIGGER touch_metadata BEFORE UPDATE ON usage_daily
    FOR EACH ROW EXECUTE FUNCTION sutra_touch_metadata();
