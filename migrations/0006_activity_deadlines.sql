ALTER TABLE tasks ADD COLUMN schedule_deadline timestamptz;

-- The SDK persists canonical Go duration strings. Numeric API durations are
-- nanoseconds. PostgreSQL timestamps have microsecond precision.
CREATE FUNCTION sutra_schedule_budget(value jsonb) RETURNS interval
LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT CASE
        WHEN jsonb_typeof(value) = 'number' AND (value::text)::numeric > 0
            THEN ceil((value::text)::numeric / 1000) * interval '1 microsecond'
        WHEN jsonb_typeof(value) = 'string' AND left(value #>> '{}', 1) <> '-'
            THEN (SELECT ceil(sum(part[1]::numeric * CASE part[2]
                WHEN 'h' THEN 3600000000 WHEN 'm' THEN 60000000 WHEN 's' THEN 1000000
                WHEN 'ms' THEN 1000 WHEN 'ns' THEN 0.001 ELSE 1 END))
                * interval '1 microsecond'
                FROM regexp_matches(value #>> '{}', '([0-9]+(?:\.[0-9]+)?)(ms|ns|us|µs|μs|h|m|s)', 'g') AS part
                HAVING sum(part[1]::numeric) > 0)
    END
$$;

-- Also covers activity tasks inserted by older replicas during a rollout.
CREATE FUNCTION sutra_set_activity_deadline() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    SELECT scheduled_at + sutra_schedule_budget(options->'schedule_to_close')
        INTO NEW.schedule_deadline FROM steps WHERE run_id = NEW.run_id AND seq = NEW.seq;
    RETURN NEW;
END
$$;

CREATE TRIGGER set_activity_deadline BEFORE INSERT ON tasks FOR EACH ROW
    WHEN (NEW.kind = 'activity')
    EXECUTE FUNCTION sutra_set_activity_deadline();

UPDATE tasks t SET schedule_deadline = s.scheduled_at + sutra_schedule_budget(s.options->'schedule_to_close')
FROM steps s WHERE t.kind = 'activity' AND t.run_id = s.run_id AND t.seq = s.seq
    AND s.options ? 'schedule_to_close';

-- LEAST ignores null operands in Postgres. This covers queued tasks with an
-- overall deadline and leased tasks of either kind with a lease expiry.
CREATE INDEX tasks_next_expiry ON tasks (LEAST(lease_expires_at, schedule_deadline))
    WHERE LEAST(lease_expires_at, schedule_deadline) IS NOT NULL;
