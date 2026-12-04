-- 0002: Phase 2 — ordered replay, cancel, child workflows, continue-as-new,
-- versions, tags/state, concurrency groups, queue limits.
-- See docs/reference/database.md.

ALTER TABLE runs
    ADD COLUMN task_count          int     NOT NULL DEFAULT 0,      -- workflow tasks completed so far
    ADD COLUMN parent_run_id       uuid,                            -- set for child workflows
    ADD COLUMN parent_seq          int,                             -- the parent's journal step for this child
    ADD COLUMN parent_close_policy text,                            -- TERMINATE | REQUEST_CANCEL | ABANDON
    ADD COLUMN tags                jsonb   NOT NULL DEFAULT '{}',
    ADD COLUMN state               bytea,                           -- last value from SetState
    ADD COLUMN versions            jsonb   NOT NULL DEFAULT '{}',   -- GetVersion choices: change id -> version
    ADD COLUMN concurrency_key     text,
    ADD COLUMN priority            int     NOT NULL DEFAULT 0,
    ADD COLUMN continued_from      uuid;                            -- run this one continued (continue-as-new)

-- QUEUED runs (waiting for a concurrency slot) also hold their workflow ID.
DROP INDEX runs_open_workflow_id;
CREATE UNIQUE INDEX runs_open_workflow_id ON runs (ns, workflow_id) WHERE status IN ('RUNNING', 'QUEUED');
CREATE INDEX runs_queued ON runs (ns, concurrency_key, priority DESC, created_at) WHERE status = 'QUEUED';
CREATE INDEX runs_group_running ON runs (ns, concurrency_key) WHERE status = 'RUNNING' AND concurrency_key IS NOT NULL;
CREATE INDEX runs_open_children ON runs (parent_run_id) WHERE parent_run_id IS NOT NULL AND status IN ('RUNNING', 'QUEUED');
CREATE INDEX runs_tags ON runs USING gin (tags jsonb_path_ops);

ALTER TABLE steps
    ADD COLUMN seen_task        int,                         -- the workflow task that first saw this step's result
    ADD COLUMN cancel_requested boolean NOT NULL DEFAULT false,
    ADD COLUMN child_run_id     uuid;

ALTER TABLE signals
    ADD COLUMN seen_task int;                                -- the workflow task that first saw this signal

-- Concurrency groups: at most max_running RUNNING runs per key; the rest wait as QUEUED.
CREATE TABLE concurrency_groups (
    ns          text NOT NULL,
    key         text NOT NULL,
    max_running int  NOT NULL CHECK (max_running >= 0),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (ns, key)
);

-- Per-queue limits for activity tasks.
CREATE TABLE queues (
    ns          text    NOT NULL,
    name        text    NOT NULL,
    max_running int,                                     -- max activity tasks leased at once (null = no limit)
    max_rate    double precision,                        -- max activity tasks started per second (null = no limit)
    burst       int     NOT NULL DEFAULT 1,
    tokens      double precision NOT NULL DEFAULT 0,
    tokens_at   timestamptz NOT NULL DEFAULT now(),
    paused      boolean NOT NULL DEFAULT false,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (ns, name)
);
CREATE INDEX tasks_leased_by_queue ON tasks (ns, queue, kind) WHERE lease_token IS NOT NULL;
