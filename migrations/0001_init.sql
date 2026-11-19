-- 0001: core tables for runs, steps (the journal), tasks (the queue) and signals.
-- See docs/reference/database.md for what every column means.

-- One row per workflow run.
CREATE TABLE runs (
    run_id        uuid PRIMARY KEY,
    ns            text        NOT NULL,
    workflow_id   text        NOT NULL,
    workflow_type text        NOT NULL,
    queue         text        NOT NULL,
    status        text        NOT NULL,          -- RUNNING | COMPLETED | FAILED | TERMINATED
    request_id    text,                          -- makes start calls safe to retry
    input         bytea,
    result        bytea,
    error         jsonb,                         -- final error (FAILED / TERMINATED)
    task_error    jsonb,                         -- last workflow-task error (run stays RUNNING)
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    closed_at     timestamptz
);
-- At most one open run per workflow ID in a namespace.
CREATE UNIQUE INDEX runs_open_workflow_id ON runs (ns, workflow_id) WHERE status = 'RUNNING';
CREATE INDEX runs_by_workflow_id ON runs (ns, workflow_id, created_at DESC);
CREATE INDEX runs_by_status ON runs (ns, status, created_at DESC);

-- The journal: one row per durable call made by a workflow.
CREATE TABLE steps (
    run_id            uuid        NOT NULL REFERENCES runs (run_id) ON DELETE CASCADE,
    seq               int         NOT NULL,
    kind              text        NOT NULL,      -- activity | timer | local | signal
    name              text        NOT NULL,
    status            text        NOT NULL,      -- SCHEDULED | STARTED | COMPLETED | FAILED
    input             bytea,
    output            bytea,
    error             jsonb,
    options           jsonb,                     -- activity queue, retry policy, timeouts
    attempt           int         NOT NULL DEFAULT 0,
    heartbeat         bytea,                     -- last heartbeat details
    last_heartbeat_at timestamptz,
    fire_at           timestamptz,               -- timers only
    signal_id         bigint,                    -- signal steps only
    scheduled_at      timestamptz NOT NULL DEFAULT now(),
    started_at        timestamptz,
    closed_at         timestamptz,
    PRIMARY KEY (run_id, seq)
);

-- The queue. A row exists only while there is work to hand out or in progress.
CREATE TABLE tasks (
    id               bigserial PRIMARY KEY,
    ns               text        NOT NULL,
    queue            text        NOT NULL,       -- '' for timers (fired by the server)
    kind             text        NOT NULL,       -- workflow | activity | timer
    run_id           uuid        NOT NULL REFERENCES runs (run_id) ON DELETE CASCADE,
    seq              int         NOT NULL DEFAULT 0,
    ready_at         timestamptz NOT NULL DEFAULT now(),
    attempt          int         NOT NULL DEFAULT 1,
    rerun            boolean     NOT NULL DEFAULT false,  -- workflow tasks: something new happened while leased
    lease_token      uuid,
    lease_owner      text,
    lease_expires_at timestamptz,
    attempt_deadline timestamptz,                -- activities: start-to-close limit of this attempt
    heartbeat_ms     bigint,                     -- activities: heartbeat timeout (null = none)
    created_at       timestamptz NOT NULL DEFAULT now()
);
-- At most one workflow task per run, and one task per step.
CREATE UNIQUE INDEX tasks_one_workflow_task ON tasks (run_id) WHERE kind = 'workflow';
CREATE UNIQUE INDEX tasks_one_per_step ON tasks (run_id, seq) WHERE kind <> 'workflow';
-- Fast "next ready task" lookups and lease expiry scans.
CREATE INDEX tasks_ready ON tasks (ns, queue, kind, ready_at) WHERE lease_token IS NULL;
CREATE INDEX tasks_leased ON tasks (lease_expires_at) WHERE lease_token IS NOT NULL;

-- Signal mailbox.
CREATE TABLE signals (
    id           bigserial PRIMARY KEY,
    run_id       uuid        NOT NULL REFERENCES runs (run_id) ON DELETE CASCADE,
    name         text        NOT NULL,
    payload      bytea,
    request_id   text,                           -- makes signal calls safe to retry
    consumed_seq int,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX signals_unconsumed ON signals (run_id, id) WHERE consumed_seq IS NULL;
CREATE UNIQUE INDEX signals_request_id ON signals (run_id, request_id) WHERE request_id IS NOT NULL;
