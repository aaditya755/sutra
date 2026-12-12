-- Zero means an older server did not record the scheduling task.
ALTER TABLE steps ADD COLUMN scheduled_task integer NOT NULL DEFAULT 0;
-- Only successful tasks that took more than one attempt need an entry.
ALTER TABLE runs ADD COLUMN replay_attempts jsonb;
