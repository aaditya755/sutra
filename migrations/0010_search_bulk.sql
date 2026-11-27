-- 0010: workflow search (keyset paging + filters) and server-tracked bulk operations.
-- See docs/reference/http-api.md ("Search workflows", "Bulk operations").

-- ---- search indexes ----
-- The runs indexes for search are built in 0011 with CREATE INDEX CONCURRENTLY,
-- so adding them to a large live database does not block writes.

-- ---- bulk operations ----
-- One row per bulk cancel / terminate / signal. The runs it acts on are copied into
-- bulk_operation_items when the operation is created (a snapshot), so runs started
-- later are never touched.
CREATE TABLE bulk_operations (
    id             uuid PRIMARY KEY,
    ns             text        NOT NULL,
    action         text        NOT NULL CHECK (action IN ('cancel', 'terminate', 'signal')),
    filter         jsonb,                          -- the search filter used (null when run_ids was given)
    run_ids        uuid[],                         -- explicit run IDs (null when a filter was used)
    reason         text        NOT NULL DEFAULT '',
    signal_name    text,
    signal_payload bytea,                          -- inline or a GCS payload reference
    status         text        NOT NULL CHECK (status IN ('PENDING', 'RUNNING', 'COMPLETED', 'CANCELED', 'FAILED')),
    total          int         NOT NULL,           -- items in the snapshot
    succeeded      int         NOT NULL DEFAULT 0, -- final counts, written when the operation ends
    skipped        int         NOT NULL DEFAULT 0,
    failed         int         NOT NULL DEFAULT 0,
    rate           double precision NOT NULL CHECK (rate > 0), -- max items per second (all replicas together)
    next_batch_at  timestamptz NOT NULL DEFAULT now(),         -- rate limit: the next batch may start at this time
    max_runs       int         NOT NULL,
    created_by     text        NOT NULL DEFAULT '', -- API key name
    canceled_by    text,
    request_id     text        NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    started_at     timestamptz,
    finished_at    timestamptz,
    UNIQUE (ns, request_id)
);
CREATE INDEX bulk_operations_active ON bulk_operations (created_at) WHERE status IN ('PENDING', 'RUNNING');
CREATE INDEX bulk_operations_by_ns ON bulk_operations (ns, created_at DESC, id DESC);

-- One row per run in an operation's snapshot. An item is claimed with
-- FOR UPDATE SKIP LOCKED and finished in the same transaction that acts on the run,
-- so it is done exactly once even with many replicas and restarts.
CREATE TABLE bulk_operation_items (
    op_id       uuid        NOT NULL REFERENCES bulk_operations (id) ON DELETE CASCADE,
    seq         int         NOT NULL,              -- snapshot order (oldest run first)
    run_id      uuid        NOT NULL,
    workflow_id text        NOT NULL DEFAULT '',
    status      text        NOT NULL CHECK (status IN ('PENDING', 'SUCCEEDED', 'SKIPPED', 'FAILED')),
    error       text        NOT NULL DEFAULT '',   -- why it was skipped or failed
    attempts    int         NOT NULL DEFAULT 0,    -- failed tries (FAILED after 3)
    retry_at    timestamptz,                       -- after a failed try: not claimed again before this
    done_at     timestamptz,
    PRIMARY KEY (op_id, seq),
    UNIQUE (op_id, run_id)
);
CREATE INDEX bulk_items_pending ON bulk_operation_items (op_id, seq) WHERE status = 'PENDING';
CREATE INDEX bulk_items_by_status ON bulk_operation_items (op_id, status, seq);
