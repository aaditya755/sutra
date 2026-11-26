-- 0008: event history, pending-activity details, namespace usage.
-- See docs/reference/database.md and docs/concepts/event-history.md.

-- Event history: one row per thing that happened to a run. Written in the same
-- transaction as the state change, so history and state never disagree.
-- id comes from one global sequence, so ordering by id is the order things happened.
CREATE SEQUENCE run_events_id_seq;
CREATE TABLE run_events (
    run_id  uuid        NOT NULL REFERENCES runs (run_id) ON DELETE CASCADE,
    id      bigint      NOT NULL DEFAULT nextval('run_events_id_seq'),
    at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    type    text        NOT NULL,
    seq     int,                    -- journal step this event is about (null = the run itself)
    attempt int,
    worker  text,
    details jsonb,                  -- small facts only (errors, ids, sizes); never payloads
    PRIMARY KEY (run_id, id)
);
ALTER SEQUENCE run_events_id_seq OWNED BY run_events.id;

-- Pending-activity details. claimed_at: when the current/last attempt started.
-- last_worker: who ran the last attempt (lease_owner is cleared on retry).
-- last_attempt_at: when the last failed attempt ended (next retry = ready_at).
ALTER TABLE tasks
    ADD COLUMN claimed_at      timestamptz,
    ADD COLUMN last_worker     text,
    ADD COLUMN last_attempt_at timestamptz;

-- Daily usage per namespace. Each replica adds its in-memory counts every SUTRA_USAGE_FLUSH_INTERVAL (default 10s).
CREATE TABLE usage_daily (
    ns     text   NOT NULL,
    day    date   NOT NULL,
    metric text   NOT NULL,
    value  bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (ns, day, metric)
);

-- Latest storage measurement per namespace (refreshed by a background job).
CREATE TABLE namespace_storage (
    ns             text PRIMARY KEY,
    measured_at    timestamptz NOT NULL,
    open_runs      bigint NOT NULL,
    closed_runs    bigint NOT NULL,
    active_bytes   bigint NOT NULL,   -- open runs: run + steps + signals + events
    retained_bytes bigint NOT NULL,   -- closed runs still in Postgres (until archived)
    events         bigint NOT NULL
);
