-- Only workflow-issued cancellations need a task number. Existing histories
-- and ordinary steps stay NULL. No backfill or index is needed.
ALTER TABLE steps ADD COLUMN cancel_task integer;
