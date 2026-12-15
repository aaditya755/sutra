-- Check existing rows against 0027's constraints. VALIDATE takes a lock that does not
-- block reads or writes; it only scans. If an old row breaks a rule the migration fails
-- and nothing is changed: fix or remove that row, then start the server again.
ALTER TABLE runs VALIDATE CONSTRAINT runs_status_known;
ALTER TABLE archived_runs VALIDATE CONSTRAINT archived_runs_status_known;
ALTER TABLE tasks VALIDATE CONSTRAINT tasks_kind_known;
ALTER TABLE steps VALIDATE CONSTRAINT steps_kind_known;
ALTER TABLE steps VALIDATE CONSTRAINT steps_status_known;
