import test from 'node:test';
import assert from 'node:assert/strict';
import { buildGantt, eventCategory, eventChips, eventLabel, eventOutcome, tickStep } from '../src/feature/workflows/diagnostics.ts';
import { formatAttempts, formatBytes, formatCountdown } from '../src/lib/format.ts';
import { daySpan, fillDays, groupValues, niceScale, percentChange, previousMonth, thisMonth } from '../src/feature/usage/usage.ts';

test('event types map to their category', () => {
  assert.equal(eventCategory('WorkflowTaskFailed'), 'workflow_task');
  assert.equal(eventCategory('WorkflowStarted'), 'workflow');
  assert.equal(eventCategory('ChildWorkflowCompleted'), 'child');
  assert.equal(eventCategory('ActivityAttemptFailed'), 'activity');
  assert.equal(eventCategory('TimerFired'), 'timer');
  assert.equal(eventCategory('SignalReceived'), 'signal');
  assert.equal(eventCategory('LocalStepRecorded'), 'local');
  assert.equal(eventCategory('TagsUpdated'), 'other');
  assert.equal(eventLabel('ActivityAttemptFailed'), 'Activity attempt failed');
  assert.equal(eventOutcome({ type: 'ActivityAttemptFailed' }), 'failure');
  assert.equal(eventOutcome({ type: 'ActivityCompleted' }), 'success');
});

test('a failed attempt shows attempt, error, retry and worker chips', () => {
  const chips = eventChips({
    id: 1, number: 9, at: '2026-11-26T11:02:18Z', type: 'ActivityAttemptFailed', seq: 2, attempt: 214, worker: 'w1',
    details: { error: { type: 'WebhookDown', message: 'always fails' }, retry_in_ms: 5_400_000, next_attempt_at: '2026-11-26T12:32:18Z' },
  });
  const byLabel = Object.fromEntries(chips.map((c) => [c.label, c]));
  assert.equal(byLabel.attempt.value, '214');
  assert.equal(byLabel.error.value, 'WebhookDown: always fails');
  assert.equal(byLabel['retry in'].value, '1h 30m');
  assert.equal(byLabel['retry in'].title, 'Next attempt at 2026-11-26T12:32:18Z');
  assert.equal(byLabel.worker.value, 'w1');
  const child = eventChips({ id: 2, number: 3, at: '2026-11-26T11:00:00Z', type: 'ChildWorkflowStarted', seq: 1, details: { child_workflow_id: 'c1', child_run_id: 'r1' } });
  assert.equal(child.find((c) => c.label === 'child').workflowId, 'c1');
});

test('close events show abandoned work', () => {
  const chips = eventChips({ id: 3, number: 20, at: '2026-11-26T12:00:00Z', type: 'WorkflowTerminated', details: { reason: 'ops', abandoned_activities: 2, abandoned_timers: 0 } });
  const byLabel = Object.fromEntries(chips.map((c) => [c.label, c]));
  assert.equal(byLabel['abandoned activities'].value, '2');
  assert.equal(byLabel['abandoned timers'], undefined);
  assert.equal(byLabel.reason.value, 'ops');
});

test('countdowns and attempts read well', () => {
  assert.equal(formatCountdown(12_000), '12s');
  assert.equal(formatCountdown(252_000), '4m 12s');
  assert.equal(formatCountdown(5_409_000), '1h 30m');
  assert.equal(formatCountdown(200 * 86_400_000 + 3_600_000), '200d 1h');
  assert.equal(formatCountdown(-5), '0s');
  assert.equal(formatAttempts(214, 0), '214 / ∞');
  assert.equal(formatAttempts(3, 5), '3 / 5');
  assert.equal(formatBytes(512), '512 B');
  assert.equal(formatBytes(1536), '1.5 KB');
});

test('gantt places a 200-day retrying step and its retry ticks', () => {
  const day = 86_400_000;
  const start = Date.parse('2026-05-10T00:00:00Z');
  const now = start + 200 * day;
  const steps = [
    { seq: 1, kind: 'activity', name: 'Init', status: 'COMPLETED', attempt: 1, scheduled_at: new Date(start).toISOString(), started_at: new Date(start + 1000).toISOString(), closed_at: new Date(start + 2000).toISOString() },
    { seq: 2, kind: 'activity', name: 'PostWebhookData', status: 'SCHEDULED', attempt: 214, scheduled_at: new Date(start + 3000).toISOString(), started_at: new Date(start + 4000).toISOString() },
  ];
  const failures = [1, 100, 199].map((d, i) => ({ id: i, number: i, type: 'ActivityAttemptFailed', seq: 2, attempt: i + 1, at: new Date(start + d * day).toISOString() }));
  const g = buildGantt({ steps, attemptEvents: failures, runStart: steps[0].scheduled_at, now });
  assert.equal(g.rows.length, 2);
  assert.equal(g.rows[1].open, true);
  assert.equal(g.rows[1].end, 1);
  assert.equal(g.rows[1].attemptEvents.length, 3);
  assert.ok(Math.abs(g.rows[1].attemptEvents[1].x - 0.5) < 0.001);
  assert.equal(g.now, 1);
  assert.ok(g.ticks.length >= 3 && g.ticks.length <= 8, `ticks ${g.ticks.length}`);

  // Zoom to the last day: the finished step drops out, earlier retries are counted.
  const z = buildGantt({ steps, attemptEvents: failures, runStart: steps[0].scheduled_at, now, window: day });
  assert.equal(z.rows.length, 1);
  assert.equal(z.rows[0].earlierAttempts, 2);
  assert.equal(z.rows[0].scheduled, 0);
  assert.equal(tickStep(60_000), 10_000);
  assert.equal(tickStep(200 * day), 30 * day);
});

test('gantt uses the actual time range for subsecond runs and shows releases', () => {
  const start = Date.parse('2026-11-28T04:11:01.163Z');
  const at = (offset) => new Date(start + offset).toISOString();
  const step = { seq: 1, kind: 'activity', name: 'extract', status: 'COMPLETED', attempt: 1,
    scheduled_at: at(10), started_at: at(100), closed_at: at(155) };
  const attemptEvents = [
    { number: 1, seq: 1, type: 'ActivityAttemptFailed', at: at(40) },
    { number: 2, seq: 1, type: 'ActivityReleased', at: at(90) },
  ];
  const g = buildGantt({ steps: [step], attemptEvents, runStart: at(0), runEnd: at(166), now: start + 200 });
  assert.equal(g.end - g.start, 166);
  assert.deepEqual(g.rows[0].attemptEvents.map((e) => e.kind), ['failed', 'released']);
  assert.equal(g.rows[0].started, 100 / 166);
  assert.equal(g.rows[0].end, 155 / 166);
  assert.deepEqual(g.ticks.map((t) => t.label), ['0 ms', '50 ms', '100 ms', '150 ms']);
  const instant = buildGantt({ steps: [], attemptEvents: [], runStart: at(0), runEnd: at(0), now: start });
  assert.equal(instant.end, instant.start);
  assert.equal(instant.ticks[0].x, 0);
});

test('usage helpers group actions and build ranges', () => {
  assert.deepEqual(groupValues({ workflows_started: 3, child_workflows_started: 1, continue_as_new: 1, activity_attempts: 7, timers: 2 }), [6, 7, 0, 0, 2, 0]); // a child start is 2 actions
  assert.deepEqual(thisMonth(new Date('2026-11-26T10:00:00Z')), { from: '2026-11-01', to: '2026-11-26' });
  assert.deepEqual(previousMonth(new Date('2026-03-05T10:00:00Z')), { from: '2026-02-01', to: '2026-02-28' });
  assert.equal(daySpan('2026-11-01', '2026-11-30'), 30);
  const filled = fillDays([{ day: '2026-11-02', metrics: { signals: 1 }, actions: 1 }], '2026-11-01', '2026-11-03');
  assert.deepEqual(filled.map((d) => d.actions), [0, 1, 0]);
  assert.equal(percentChange(150, 100), 50);
  assert.equal(percentChange(5, 0), null);
  assert.deepEqual(niceScale(77), { max: 80, step: 20 });
});

test('thinned attempt history is explained only when it applies', async () => {
  const { thinnedAttemptsNote, attemptsThinned } = await import('../src/feature/workflows/diagnostics.ts');
  assert.equal(thinnedAttemptsNote(0), null);
  assert.equal(thinnedAttemptsNote(50), 'Failed attempts 1–50 and every 100th are kept in history; the current attempt is always shown above.');
  assert.equal(attemptsThinned(51, 50), false);
  assert.equal(attemptsThinned(214, 50), true);
  assert.equal(attemptsThinned(214, 0), false);
});
