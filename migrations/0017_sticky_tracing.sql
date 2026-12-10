-- 0017: sticky workers and tracing (docs/concepts/sticky-workers.md, docs/concepts/tracing.md).
-- Additive only: nullable columns with no default, so each ALTER is a catalog change
-- (no table rewrite). Locks are taken first, in the fixed order runs, steps, tasks,
-- and the runner sets lock_timeout and retries (internal/store/migrate.go), so a long
-- transaction makes this attempt give up and retry instead of holding writers behind it.
LOCK TABLE runs IN ACCESS EXCLUSIVE MODE;
LOCK TABLE steps IN ACCESS EXCLUSIVE MODE;
LOCK TABLE tasks IN ACCESS EXCLUSIVE MODE;

-- The worker cache (sticky ID) that holds the run after its last workflow task, or
-- NULL. Written with task_count when a workflow task completes.
ALTER TABLE runs ADD COLUMN sticky_worker text;
-- W3C trace context ("traceparent") of the span that started the run (tracing on only).
ALTER TABLE runs ADD COLUMN trace_ctx text;
-- W3C trace context of the workflow-task completion that scheduled the step.
ALTER TABLE steps ADD COLUMN trace_ctx text;

-- A workflow task routed to one worker's cache: only that worker may claim it until
-- ready_at (the sticky timeout); after that any worker may. sticky_ready_at is when the
-- task really became ready (ready_at is pushed out by the sticky timeout).
ALTER TABLE tasks ADD COLUMN sticky_worker text;
ALTER TABLE tasks ADD COLUMN sticky_ready_at timestamptz;
