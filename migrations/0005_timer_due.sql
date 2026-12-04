CREATE INDEX tasks_due_timers ON tasks (ready_at) INCLUDE (run_id) WHERE kind = 'timer';
