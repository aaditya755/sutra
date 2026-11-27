-- 0010: workflow search (keyset paging + filters) and server-tracked bulk operations.
-- See docs/reference/http-api.md ("Search workflows", "Bulk operations").

-- ---- search indexes ----
-- Every list is ordered by (time, run_id) so a cursor can resume exactly where the
-- last page ended. These replace older indexes that had no run_id tie-breaker.
CREATE INDEX runs_search_created ON runs (ns, created_at DESC, run_id DESC);
CREATE INDEX runs_search_type ON runs (ns, workflow_type, created_at DESC, run_id DESC);
-- type + status together ("FAILED runs of type X", the usual incident and bulk query).
CREATE INDEX runs_search_type_status ON runs (ns, workflow_type, status, created_at DESC, run_id DESC);
CREATE INDEX runs_search_queue ON runs (ns, queue, created_at DESC, run_id DESC);
CREATE INDEX runs_search_status ON runs (ns, status, created_at DESC, run_id DESC);
DROP INDEX runs_by_status;
CREATE INDEX runs_search_closed ON runs (ns, closed_at DESC, run_id DESC) WHERE closed_at IS NOT NULL;
DROP INDEX runs_closed_at;
-- id_prefix: byte-wise index so "workflow IDs starting with X" is a range scan
-- under any database collation.
CREATE INDEX runs_search_wid_prefix ON runs (ns, workflow_id text_pattern_ops);
CREATE INDEX runs_search_parent ON runs (parent_run_id, created_at DESC) WHERE parent_run_id IS NOT NULL;
CREATE INDEX runs_search_ckey ON runs (ns, concurrency_key, created_at DESC) WHERE concurrency_key IS NOT NULL;
-- Runs with a workflow-task error are few; this small index finds them fast.
CREATE INDEX runs_search_task_error ON runs (ns, created_at DESC, run_id DESC) WHERE task_error IS NOT NULL;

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
