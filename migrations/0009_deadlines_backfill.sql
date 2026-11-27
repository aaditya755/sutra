-- 0009: workflow deadlines (execution / run timeout), the schedule time a run
-- stands for, and schedule backfills. See docs/concepts/timeouts-and-deadlines.md
-- and docs/concepts/schedules.md.

ALTER TABLE runs
    ADD COLUMN deadline           timestamptz, -- the run closes as TIMED_OUT at this time (earliest of the two below)
    ADD COLUMN execution_deadline timestamptz, -- whole workflow, kept across continue-as-new
    ADD COLUMN run_timeout_ms     bigint,      -- per run; each continue-as-new run gets a fresh one
    ADD COLUMN scheduled_for      timestamptz, -- schedule runs: the fire time this run stands for
    ADD COLUMN backfill_id        uuid;        -- set for runs started by a backfill

CREATE INDEX runs_due_deadline ON runs (deadline) WHERE deadline IS NOT NULL AND status IN ('RUNNING', 'QUEUED');
CREATE INDEX runs_open_backfill ON runs (backfill_id) WHERE backfill_id IS NOT NULL AND status IN ('RUNNING', 'QUEUED');

-- A backfill starts a schedule's workflow for past fire times, a few at a time.
CREATE TABLE schedule_backfills (
    id             uuid PRIMARY KEY,
    ns             text        NOT NULL,
    schedule_id    text        NOT NULL,
    start_at       timestamptz NOT NULL,           -- first fire time included
    end_at         timestamptz NOT NULL,           -- last fire time included (must be in the past)
    max_concurrent int         NOT NULL,           -- at most this many backfill runs open at once
    skip_existing  boolean     NOT NULL DEFAULT true, -- fire times that already have a run are skipped
    status         text        NOT NULL,           -- RUNNING | COMPLETED | CANCELED
    cursor_at      timestamptz,                    -- fire times up to here are handled
    total          int         NOT NULL,           -- fire times in the range
    started        int         NOT NULL DEFAULT 0,
    skipped        int         NOT NULL DEFAULT 0,
    request_id     text        NOT NULL,
    note           text        NOT NULL DEFAULT '',
    created_by     text        NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    finished_at    timestamptz,
    UNIQUE (ns, schedule_id, request_id)
);
CREATE INDEX schedule_backfills_active ON schedule_backfills (created_at) WHERE status = 'RUNNING';
CREATE INDEX schedule_backfills_by_schedule ON schedule_backfills (ns, schedule_id, created_at DESC);
