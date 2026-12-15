-- Reject values the code never writes, so a bug cannot store an unknown status or kind.
-- NOT VALID: new and updated rows are checked now, without scanning existing rows,
-- so the table lock lasts milliseconds. 0028 checks existing rows without blocking writes.
-- A new status or kind needs a migration that widens the matching check first,
-- deployed before any server writes the new value.
ALTER TABLE runs ADD CONSTRAINT runs_status_known CHECK (status IN
    ('QUEUED', 'RUNNING', 'COMPLETED', 'FAILED', 'CANCELED', 'TERMINATED', 'CONTINUED_AS_NEW', 'TIMED_OUT')) NOT VALID;
ALTER TABLE archived_runs ADD CONSTRAINT archived_runs_status_known CHECK (status IN
    ('COMPLETED', 'FAILED', 'CANCELED', 'TERMINATED', 'CONTINUED_AS_NEW', 'TIMED_OUT')) NOT VALID;
ALTER TABLE tasks ADD CONSTRAINT tasks_kind_known CHECK (kind IN ('workflow', 'activity', 'timer')) NOT VALID;
ALTER TABLE steps ADD CONSTRAINT steps_kind_known CHECK (kind IN ('activity', 'timer', 'local', 'signal', 'child')) NOT VALID;
ALTER TABLE steps ADD CONSTRAINT steps_status_known CHECK (status IN
    ('SCHEDULED', 'STARTED', 'COMPLETED', 'FAILED', 'CANCELED')) NOT VALID;
