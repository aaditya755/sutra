-- 0003: Phase 3 — namespaces, API keys, schedules, archive index.
-- See docs/reference/database.md.

-- Namespaces keep each project's workflows apart. They are created on first use.
CREATE TABLE namespaces (
    name           text PRIMARY KEY,
    retention_days int  NOT NULL DEFAULT 30 CHECK (retention_days >= 1),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
INSERT INTO namespaces (name) SELECT DISTINCT ns FROM runs ON CONFLICT DO NOTHING;
INSERT INTO namespaces (name) VALUES ('default') ON CONFLICT DO NOTHING;

-- API keys. Only a SHA-256 hash is stored; the key is shown once when created.
CREATE TABLE api_keys (
    id           uuid PRIMARY KEY,
    ns           text NOT NULL,                     -- '*' = every namespace (super admin)
    name         text NOT NULL,
    role         text NOT NULL CHECK (role IN ('admin', 'client', 'worker')),
    prefix       text NOT NULL,                     -- first characters, to recognise a key
    hash         bytea NOT NULL UNIQUE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    revoked_at   timestamptz
);
CREATE INDEX api_keys_ns ON api_keys (ns, created_at DESC);

-- Schedules start a workflow on a cron expression or a fixed interval.
CREATE TABLE schedules (
    ns              text NOT NULL,
    id              text NOT NULL,
    spec            jsonb NOT NULL,                 -- cron | interval, timezone, jitter, start/end
    overlap         text NOT NULL DEFAULT 'SKIP',   -- SKIP | BUFFER_ONE | ALLOW_ALL | CANCEL_OTHER | TERMINATE_OTHER
    catchup_ms      bigint NOT NULL DEFAULT 3600000,-- after downtime, fires older than this are skipped
    paused          boolean NOT NULL DEFAULT false,
    note            text NOT NULL DEFAULT '',
    action          jsonb NOT NULL,                 -- workflow type, queue, input, tags, concurrency key
    next_nominal_at timestamptz,                    -- next fire time (the time in the workflow ID)
    next_fire_at    timestamptz,                    -- when it actually fires (nominal + jitter)
    last_fire_at    timestamptz,
    last_workflow_id text,
    buffered        int    NOT NULL DEFAULT 0,      -- BUFFER_ONE: a fire is waiting for the open run to finish
    fires_total     bigint NOT NULL DEFAULT 0,
    skipped_total   bigint NOT NULL DEFAULT 0,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (ns, id)
);
CREATE INDEX schedules_due ON schedules (next_fire_at) WHERE NOT paused AND next_fire_at IS NOT NULL;
CREATE INDEX schedules_buffered ON schedules (ns, id) WHERE buffered > 0;

ALTER TABLE runs ADD COLUMN schedule_id text;
CREATE INDEX runs_by_schedule ON runs (ns, schedule_id, created_at DESC) WHERE schedule_id IS NOT NULL;
CREATE INDEX runs_closed_at ON runs (ns, closed_at) WHERE closed_at IS NOT NULL;

-- Where each archived run went (runs are deleted from the tables above after retention).
CREATE TABLE archived_runs (
    ns            text NOT NULL,
    workflow_id   text NOT NULL,
    run_id        uuid NOT NULL,
    workflow_type text NOT NULL,
    status        text NOT NULL,
    created_at    timestamptz NOT NULL,
    closed_at     timestamptz NOT NULL,
    object        text,                              -- GCS object name ('' = deleted without archive)
    archived_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (run_id)
);
CREATE INDEX archived_runs_wid ON archived_runs (ns, workflow_id, closed_at DESC);
