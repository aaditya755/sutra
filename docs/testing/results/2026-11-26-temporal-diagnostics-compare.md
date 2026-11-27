# Temporal vs Sutra: operator diagnostics compared (2026-11-26)

> Update 2026-11-27: the retry gap below is fixed (delayed wake-ups in internal/matcher/delayed.go). A re-run of all scenarios a–j passed with 0 mismatches: see 2026-11-27-temporal-workflow-ops-compare.md.

## Result

The harness exits 0 (PASS) with 0 mismatches. The 6 mismatches in scenario a came from one Sutra gap, now fixed (see "Sutra gap found and fixed" below). Scenarios b to g have no mismatches.

| Scenario | PASS | EXPECTED-DIFF | MISMATCH | INFO |
|---|---|---|---|---|
| a. Webhook retry forever (pending activity while it backs off) | 25 | 7 | 0 | 4 |
| b. Heartbeating activity while it runs | 16 | 3 | 0 | 2 |
| c. No worker on the activity queue | 14 | 1 | 0 | 2 |
| d. Worker killed mid-heartbeat, new worker finishes | 14 | 6 | 0 | 3 |
| e. Max attempts (3) reached | 11 | 4 | 0 | 3 |
| f. Activity + timer + signal + child + complete: history and actions | 19 | 2 | 0 | 4 |
| g. Cancel while an activity runs | 3 | 2 | 0 | 2 |

## Setup

- Temporal: official image temporalio/temporal:1.10.1 (Temporal Server 1.32.2, UI 2.56.4), running `server start-dev`, host port 17233 (UI 18233). Compose file: deploy/compose/docker-compose.temporal.yml.
- Go SDK: go.temporal.io/sdk v1.52.0.
- Sutra: the running e2e stack on :7233 (2 replicas behind nginx, SUTRA_HISTORY_MAX_ATTEMPT_EVENTS=5).
- Harness: test/compare/temporal (its own Go module).
- Same workflows run on both engines, started at the same moment. Times are shown as seconds after each run's own start event (+N.NNs).

## How to run

1. Start the Sutra e2e stack if it is not running:
   `docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.e2e.yml up -d --build --wait`
   (`make compare-temporal` does not start or restart Sutra.)
2. Run `make compare-temporal`. It starts Temporal, runs the harness, and writes test/compare/temporal/last-run.md and last-run.log. The exit code is non-zero on any MISMATCH.
3. Run `make compare-temporal-down` to stop Temporal.

Flags:
- `-only a,c` runs only the listed scenarios.
- `-sutra-attempt-event-cap N` must match SUTRA_HISTORY_MAX_ATTEMPT_EVENTS (5 in e2e).

## Verdicts

- PASS: same value. Times are within the tolerance in the Note column.
- EXPECTED-DIFF: differs only in a way on the fixed list. The ED id is in the Note column.
- MISMATCH: any other difference. It fails the run.
- INFO: shown by one engine only. It never fails the run.

## Sutra gap found and fixed: retries started up to 1s late

Sutra planned retry attempt N for next_attempt_at, but the attempt started later.

### Before the fix

Measured lags (from the "retry start lag" row in scenario a):
- #2 +0.06s
- #3 +0.56s
- #4 +0.43s
- #5 +1.00s

Cause: a delayed task (a retry with backoff) sends no wake-up. `RequeueTask` in internal/store/tasks.go returns without NOTIFY when delay > 0 ("the poller's periodic recheck picks up delayed tasks"). The matcher rechecks queues only every 1s (internal/matcher/matcher.go, `recheck: time.Second`). Whole-second backoffs land just after a recheck, so the wait is often almost a full second.

The lag adds up. At the same moment (+12s), Temporal is waiting for attempt 6 (next at +15.11s) while Sutra is still waiting for attempt 5. When each one waits for attempt 6, Temporal plans it for +15.11s and Sutra for +17.13s (2.03s later). Temporal starts each retry on time.

Impact:
- Retry-forever activities run fewer attempts than the policy says.
- The console's "next attempt" time is earlier than the real start.

### After the fix

`RequeueTask` (internal/store/tasks.go) now sends NOTIFY with the ready time of a delayed task. Each replica's matcher (internal/matcher/delayed.go) keeps the waiting tasks in a time-ordered heap (up to 100,000 entries) and wakes one poller at the ready time. The 1s recheck stays as a safety net.

Retry start lag, same scenario a (started − next_attempt_at):
- Before: #2 +0.06s, #3 +0.56s, #4 +0.43s, #5 +1.00s
- After: #2 +0.00s, #3 +0.00s, #4 +0.00s, #5 +0.00s

## Other observations (not mismatches)

1. Timers: in this run a 1s timer fired after 1.00s on Temporal and 1.02s on Sutra (scenario f). In an earlier run Sutra took 1.21s. Sutra fires timers from a loop that runs every 500ms (SUTRA_TIMER_INTERVAL), so a timer can be up to about 0.5s late. This is within the 0.6s tolerance.
2. For sub-second backoffs (100ms, 200ms), Temporal was the slower one in one run. Its 3rd attempt started at about +2.0s, while Sutra's started at about +0.9s. So scenario e only checks the policy minimum (+0.3s).

## Per scenario

### a. Webhook retry forever (pending activity while it backs off)

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| — snapshot 1: same moment — | +12.0s | +12.0s | INFO |  |
| activity type | PostWebhookData | PostWebhookData | PASS |  |
| state (engine's own word) | SCHEDULED | RETRY_WAIT | EXPECTED-DIFF | ED6 |
| state (normalized) | RETRY_WAIT | RETRY_WAIT | PASS |  |
| attempt | 6 | 6 | PASS |  |
| maximum attempts | ∞ (0) | ∞ (0) | PASS |  |
| last/current worker | webhook-worker | webhook-worker | PASS |  |
| last failure type | WebhookDown | WebhookDown | PASS |  |
| last failure message | always fails | always fails | PASS |  |
| next attempt time | +15.11s | +15.11s | PASS | Δ 0.00s (tolerance 1.0s) |
| current retry interval | 4.000004083s | 4s | PASS |  |
| last started time | — (cleared after the attempt) | +11.10s | EXPECTED-DIFF | ED14 |
| last attempt failed/complete time | +11.11s | +11.11s | PASS | Δ 0.00s (tolerance 1.0s) |
| run summary blockers | (no equivalent; UI shows pending activity panel) | activity: PostWebhookData is waiting to retry: attempt 6 / ∞ starts at the next retry time. Last failure: WebhookDown: always fails | INFO | Sutra-only one-line explanation |
| — snapshot 2: each waiting for attempt 6 — |  |  | INFO |  |
| activity type | PostWebhookData | PostWebhookData | PASS |  |
| state (engine's own word) | SCHEDULED | RETRY_WAIT | EXPECTED-DIFF | ED6 |
| state (normalized) | RETRY_WAIT | RETRY_WAIT | PASS |  |
| attempt | 6 | 6 | PASS |  |
| maximum attempts | ∞ (0) | ∞ (0) | PASS |  |
| last/current worker | webhook-worker | webhook-worker | PASS |  |
| last failure type | WebhookDown | WebhookDown | PASS |  |
| next attempt time | +15.11s | +15.11s | PASS | Δ 0.00s (tolerance 1.0s) |
| last attempt failed/complete time | +11.11s | +11.11s | PASS | Δ 0.00s (tolerance 1.0s) |
| current retry interval | 4.000004083s | 4s | PASS |  |
| next attempt − last failure | 4.000004083s | 4s | PASS |  |
| last started time | — (cleared after the attempt) | +11.10s | EXPECTED-DIFF | ED14 |
| retry start lag (started − next_attempt_at) | — (not exposed per attempt) | #2 +0.00s, #3 +0.00s, #4 +0.00s, #5 +0.00s | PASS | Sutra-only data; a retry should start within 0.5s of its planned time |
| history (mapped, in order) | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → ActivityCompleted → WorkflowTaskCompleted → ActivityScheduled | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → ActivityCompleted → WorkflowTaskCompleted → ActivityScheduled | PASS | after the mapping table; dropped events listed below |
| events with no counterpart | 1× ACTIVITY_TASK_STARTED (ED2), 2× WORKFLOW_TASK_SCHEDULED (ED1), 2× WORKFLOW_TASK_STARTED (ED1) | 5× ActivityAttemptFailed (ED3) | EXPECTED-DIFF | see ED ids |
| raw event count | 11 | 11 | INFO |  |
| per-attempt failure events | 0 (retries live only in pending info) | 5 ActivityAttemptFailed | EXPECTED-DIFF | ED3; Sutra must have min(attempt−1, cap 5) = 5 |
| close status | TERMINATED | TERMINATED | PASS |  |
| pending activities after the run closed | 1 PostWebhookData SCHEDULED attempt 6 worker webhook-worker | 0 | EXPECTED-DIFF | ED12: a closed Sutra run lists no pending activities |
| last event | WorkflowTerminated | WorkflowTerminated | PASS |  |
| terminate reason in last event | compare done | map[message:compare done type:Terminated] | PASS |  |

_Values above are from the run after the retry-timing fix. The before-fix numbers are in "Sutra gap found and fixed"._

### b. Heartbeating activity while it runs

A long activity heartbeats a tick count every 200ms, with a heartbeat timeout of 2s. The tick count is read while it runs.

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| activity type | Long | Long | PASS |  |
| state (engine's own word) | STARTED | STARTED | PASS |  |
| state (normalized) | STARTED | STARTED | PASS |  |
| attempt | 1 | 1 | PASS |  |
| maximum attempts | 3 | 3 | PASS |  |
| last/current worker | hb-worker | hb-worker | PASS |  |
| last failure type | — | — | PASS |  |
| heartbeat timeout | 2s | 2s | PASS |  |
| last heartbeat age (at snapshot) | 690ms | 490ms | PASS | both must be younger than the 2s heartbeat timeout (ED9 for the gap) |
| heartbeat details (ticks done) | 8 | 9 | EXPECTED-DIFF | ED9: same counter, sampled at different times; must be within 10 ticks (2s) |
| last started time | +0.01s | +0.01s | PASS | Δ 0.00s (tolerance 1.0s) |
| next attempt time (while running) | — | — | PASS |  |
| run summary blockers | (no equivalent; UI shows pending activity panel) | activity: Long attempt 1 / 3 is running on worker hb-worker. | INFO | Sutra-only one-line explanation |
| close status | COMPLETED | COMPLETED | PASS |  |
| history (mapped, in order) | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → ActivityCompleted → WorkflowTaskCompleted → WorkflowCompleted | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → ActivityCompleted → WorkflowTaskCompleted → WorkflowCompleted | PASS | after the mapping table; dropped events listed below |
| events with no counterpart | 1× ACTIVITY_TASK_STARTED (ED2), 2× WORKFLOW_TASK_SCHEDULED (ED1), 2× WORKFLOW_TASK_STARTED (ED1) | none | EXPECTED-DIFF | see ED ids |
| raw event count | 11 | 6 | INFO |  |
| completed: attempt | 1 | 1 | PASS |  |
| completed: worker | hb-worker | hb-worker | PASS |  |
| completed: attempt started at | +0.01s | +0.01s | PASS | Δ 0.00s (tolerance 1.5s) |
| completed: where 'started' lives | separate ActivityTaskStarted event | started_at in ActivityCompleted details | EXPECTED-DIFF | ED2 |

### c. No worker on the activity queue

The activity is sent to a queue that no worker polls. Then the run is terminated.

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| activity type | Long | Long | PASS |  |
| state (engine's own word) | SCHEDULED | SCHEDULED | PASS |  |
| state (normalized) | SCHEDULED | SCHEDULED | PASS |  |
| attempt | 1 | 1 | PASS |  |
| maximum attempts | 3 | 3 | PASS |  |
| last/current worker | — | — | PASS |  |
| last failure type | — | — | PASS |  |
| last started time | — | — | PASS |  |
| last heartbeat time | — | — | PASS |  |
| next attempt time | — | — | PASS |  |
| current retry interval | — | — | PASS |  |
| scheduled time | +0.01s | +0.00s | PASS | Δ 0.00s (tolerance 1.0s) |
| heartbeat timeout | 2s | 2s | PASS |  |
| run summary blockers | (no equivalent; UI shows pending activity panel) | activity: Long attempt 1 / 3 is waiting for a worker on queue "cmp-1795691883-c-nobody" (for 2s). | INFO | Sutra-only one-line explanation |
| history (mapped, in order) | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → WorkflowTerminated | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → WorkflowTerminated | PASS | after the mapping table; dropped events listed below |
| events with no counterpart | 1× WORKFLOW_TASK_SCHEDULED (ED1), 1× WORKFLOW_TASK_STARTED (ED1) | none | EXPECTED-DIFF | see ED ids |
| raw event count | 6 | 4 | INFO |  |

### d. Worker killed mid-heartbeat, new worker finishes

A separate worker process named "doomed" runs the activity. Both workers are SIGKILLed in the middle of a heartbeat. After the 2s heartbeat timeout, attempt 2 waits. A new worker named "rescuer" finishes it.

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| before kill: state | STARTED | STARTED | PASS |  |
| before kill: worker | doomed | doomed | PASS |  |
| activity type | Long | Long | PASS |  |
| state (engine's own word) | SCHEDULED | SCHEDULED | PASS |  |
| state (normalized) | SCHEDULED | SCHEDULED | PASS |  |
| attempt | 2 | 2 | PASS |  |
| maximum attempts | 5 | 5 | PASS |  |
| last/current worker | doomed | doomed | PASS |  |
| last failure type | HeartbeatTimeout | HeartbeatTimeout | PASS |  |
| last failure message | activity Heartbeat timeout | activity did not heartbeat in time | EXPECTED-DIFF | ED7 |
| timeout noticed after kill (last attempt complete time − kill) | — (not set for timeouts) | 2.17s | EXPECTED-DIFF | ED13; Sutra must be ≤ heartbeat timeout (2s) + 1.5s |
| heartbeat details kept for the retry | 1 | 3 | EXPECTED-DIFF | ED9 |
| run summary blockers | (no equivalent; UI shows pending activity panel) | activity: Long attempt 2 / 5 is waiting for a worker on queue "cmp-1795691883-d-act" (for under a second). | INFO | Sutra-only one-line explanation |
| close status | COMPLETED | COMPLETED | PASS |  |
| history (mapped, in order) | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → ActivityCompleted → WorkflowTaskCompleted → WorkflowCompleted | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → ActivityCompleted → WorkflowTaskCompleted → WorkflowCompleted | PASS | after the mapping table; dropped events listed below |
| events with no counterpart | 1× ACTIVITY_TASK_STARTED (ED2), 2× WORKFLOW_TASK_SCHEDULED (ED1), 2× WORKFLOW_TASK_STARTED (ED1) | 1× ActivityAttemptFailed (ED3) | EXPECTED-DIFF | see ED ids |
| raw event count | 11 | 7 | INFO |  |
| completed: attempt | 2 | 2 | PASS |  |
| completed: worker | rescuer | rescuer | PASS |  |
| completed: attempt started at | +4.02s | +3.12s | PASS | Δ 0.90s (tolerance 1.5s) |
| completed: where 'started' lives | separate ActivityTaskStarted event | started_at in ActivityCompleted details | EXPECTED-DIFF | ED2 |
| killed attempt in history: failure type | HeartbeatTimeout (last_failure on ActivityTaskStarted) | HeartbeatTimeout (ActivityAttemptFailed) | EXPECTED-DIFF | ED2/ED3 |
| killed attempt in history: worker | — (not kept in history) | doomed | INFO | Sutra keeps which worker died |

Both `doomed` worker processes were SIGKILLed at the same moment, after 0.8s (Temporal) / 0.8s (Sutra) of run time.

### e. Max attempts (3) reached

The activity always fails, with max attempts 3 and a backoff of 100ms.

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| close status | FAILED | FAILED | PASS |  |
| workflow error: root cause type | Boom | Boom | PASS |  |
| workflow error: root cause message | always fails | always fails | PASS |  |
| workflow error: wrapper | ActivityFailure: activity error | — (activity error stored directly) | EXPECTED-DIFF | ED8 |
| history (mapped, in order) | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → ActivityFailed → WorkflowTaskCompleted → WorkflowFailed | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → ActivityFailed → WorkflowTaskCompleted → WorkflowFailed | PASS | after the mapping table; dropped events listed below |
| events with no counterpart | 1× ACTIVITY_TASK_STARTED (ED2), 2× WORKFLOW_TASK_SCHEDULED (ED1), 2× WORKFLOW_TASK_STARTED (ED1) | 2× ActivityAttemptFailed (ED3) | EXPECTED-DIFF | see ED ids |
| raw event count | 11 | 8 | INFO |  |
| final failure: event | ActivityFailed | ActivityFailed | PASS |  |
| final failure: attempt | 3 | 3 | PASS |  |
| final failure: worker | e-worker | e-worker | PASS |  |
| final failure: error type | Boom | Boom | PASS |  |
| final failure: error message | always fails | always fails | PASS |  |
| final failure: attempt started at | +2.01s | +1.63s | PASS | both must be ≥ +0.3s (100ms + 200ms backoff); sub-second retry timing differs by engine, not compared |
| final failure: event time | +2.02s | +1.64s | INFO |  |
| final failure: retry_state | MaximumAttemptsReached | — | EXPECTED-DIFF | ED11 |
| earlier failed attempts in history | ActivityTaskStarted attempt 3 (+ last_failure) | 2 ActivityAttemptFailed | EXPECTED-DIFF | ED3: Sutra must have exactly 2 |
| run summary blockers | (no equivalent; UI shows pending activity panel) | (none) | INFO | Sutra-only one-line explanation |
| actions (start + attempts) | 4 | 4 | PASS |  |

### f. Activity + timer + signal + child + complete: history and actions

Activity, then a 1s timer, then wait for the signal "go", then a child workflow (0.5s timer), then complete. Sutra uses a fresh namespace, so its usage totals hold only this run. Temporal actions are counted from history (start, each activity attempt, timers, signals, child starts).

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| close status | COMPLETED | COMPLETED | PASS |  |
| history (mapped, in order) | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → ActivityCompleted → WorkflowTaskCompleted → TimerStarted → TimerFired → WorkflowTaskCompleted → SignalReceived → WorkflowTaskCompleted → ChildWorkflowStarted → ChildWorkflowCompleted → WorkflowTaskCompleted → WorkflowCompleted | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → ActivityCompleted → WorkflowTaskCompleted → TimerStarted → TimerFired → WorkflowTaskCompleted → SignalReceived → WorkflowTaskCompleted → ChildWorkflowStarted → ChildWorkflowCompleted → WorkflowTaskCompleted → WorkflowCompleted | PASS | after the mapping table; dropped events listed below |
| events with no counterpart | 1× ACTIVITY_TASK_STARTED (ED2), 1× CHILD_WORKFLOW_EXECUTION_STARTED (ED5), 1× WORKFLOW_TASK_COMPLETED (ED5), 6× WORKFLOW_TASK_SCHEDULED (ED1), 6× WORKFLOW_TASK_STARTED (ED1) | 1× SignalConsumed (ED4) | EXPECTED-DIFF | see ED ids |
| raw event count | 29 | 15 | INFO |  |
| raw Temporal history | WORKFLOW_EXECUTION_STARTED, WORKFLOW_TASK_SCHEDULED, WORKFLOW_TASK_STARTED, WORKFLOW_TASK_COMPLETED, ACTIVITY_TASK_SCHEDULED, ACTIVITY_TASK_STARTED, ACTIVITY_TASK_COMPLETED, WORKFLOW_TASK_SCHEDULED, WORKFLOW_TASK_STARTED, WORKFLOW_TASK_COMPLETED, TIMER_STARTED, TIMER_FIRED, WORKFLOW_TASK_SCHEDULED, WORKFLOW_TASK_STARTED, WORKFLOW_TASK_COMPLETED, WORKFLOW_EXECUTION_SIGNALED, WORKFLOW_TASK_SCHEDULED, WORKFLOW_TASK_STARTED, WORKFLOW_TASK_COMPLETED, START_CHILD_WORKFLOW_EXECUTION_INITIATED, CHILD_WORKFLOW_EXECUTION_STARTED, WORKFLOW_TASK_SCHEDULED, WORKFLOW_TASK_STARTED, WORKFLOW_TASK_COMPLETED, CHILD_WORKFLOW_EXECUTION_COMPLETED, WORKFLOW_TASK_SCHEDULED, WORKFLOW_TASK_STARTED, WORKFLOW_TASK_COMPLETED, WORKFLOW_EXECUTION_COMPLETED | WorkflowStarted, WorkflowTaskCompleted, ActivityScheduled, ActivityCompleted, WorkflowTaskCompleted, TimerStarted, TimerFired, WorkflowTaskCompleted, SignalReceived, WorkflowTaskCompleted, SignalConsumed, ChildWorkflowStarted, ChildWorkflowCompleted, WorkflowTaskCompleted, WorkflowCompleted | INFO |  |
| workflow tasks completed | 6 | 5 | EXPECTED-DIFF | ED5: Temporal may run one extra task per child start |
| child workflow id | cmp-1795691883-f-flow-child | cmp-1795691883-f-flow-child | PASS |  |
| child history (mapped) | WorkflowStarted → WorkflowTaskCompleted → TimerStarted → TimerFired → WorkflowTaskCompleted → WorkflowCompleted | WorkflowStarted → WorkflowTaskCompleted → TimerStarted → TimerFired → WorkflowTaskCompleted → WorkflowCompleted | PASS |  |
| signal received at | +1.15s | +1.15s | PASS | Δ 0.01s (tolerance 1.5s) |
| timer started → fired | 1.003523459s | 1.022594s | PASS |  |
| parent actions: workflow start | 1 | 1 | PASS |  |
| parent actions: activity attempts | 1 | 1 | PASS |  |
| parent actions: timers | 1 | 1 | PASS |  |
| parent actions: signals | 1 | 1 | PASS |  |
| parent actions: child starts | 1 | 1 | PASS |  |
| parent actions: total | 5 | 5 | PASS |  |
| namespace: workflow starts | 1 | 1 | PASS |  |
| namespace: child starts | 1 | 1 | PASS |  |
| namespace: activity attempts | 1 | 1 | PASS |  |
| namespace: timers | 2 | 2 | PASS |  |
| namespace: signals | 1 | 1 | PASS |  |
| namespace: heartbeats | 0 | 0 | PASS |  |
| namespace: total actions | 6 | 6 | PASS |  |
| namespace: events written | 39 (history length) | 21 | INFO | different event models (ED1–ED5) |
| namespace: workflow tasks | 8 | 7 | INFO | not an action on either side |

Sutra namespace for this scenario: `cmp-1795691883-f-ns`. Temporal actions are counted from the parent and child histories (brief's rule; heartbeats none).

### g. Cancel while an activity runs

The workflow is cancelled while its heartbeating activity runs.

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| before cancel: state | STARTED | STARTED | PASS |  |
| close status | CANCELED | CANCELED | PASS |  |
| history (mapped, in order) | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → WorkflowCancelRequested → WorkflowTaskCompleted → ActivityCancelRequested → WorkflowCanceled | WorkflowStarted → WorkflowTaskCompleted → ActivityScheduled → WorkflowCancelRequested → WorkflowTaskCompleted → ActivityCancelRequested → WorkflowCanceled | PASS | after the mapping table; dropped events listed below |
| events with no counterpart | 2× WORKFLOW_TASK_SCHEDULED (ED1), 2× WORKFLOW_TASK_STARTED (ED1) | none | EXPECTED-DIFF | see ED ids |
| raw event count | 11 | 7 | INFO |  |
| raw histories | WORKFLOW_EXECUTION_STARTED, WORKFLOW_TASK_SCHEDULED, WORKFLOW_TASK_STARTED, WORKFLOW_TASK_COMPLETED, ACTIVITY_TASK_SCHEDULED, WORKFLOW_EXECUTION_CANCEL_REQUESTED, WORKFLOW_TASK_SCHEDULED, WORKFLOW_TASK_STARTED, WORKFLOW_TASK_COMPLETED, ACTIVITY_TASK_CANCEL_REQUESTED, WORKFLOW_EXECUTION_CANCELED | WorkflowStarted, WorkflowTaskCompleted, ActivityScheduled, WorkflowCancelRequested, WorkflowTaskCompleted, ActivityCancelRequested, WorkflowCanceled | INFO |  |
| pending activities after the run closed | 1 Long CANCEL_REQUESTED attempt 1 worker g-worker | 0 | EXPECTED-DIFF | ED12: a closed Sutra run lists no pending activities |

## What Sutra shows that Temporal does not

- A one-line run summary of what is blocking, for example:
  - "PostWebhookData is waiting to retry: attempt 5 / ∞ starts in under a second. Last failure: WebhookDown: always fails"
  - "waiting for a worker on queue ... (for 2s)"
- An ActivityAttemptFailed event for each failed attempt, with error, worker, started_at, retry_in_ms and next_attempt_at. The number kept is capped by SUTRA_HISTORY_MAX_ATTEMPT_EVENTS.
- The worker that died stays in history (the "doomed" worker).
- last_attempt_failed_at is set even for timeouts.
- The last started time is kept while the activity waits to retry.
- A closed run lists no pending activities.
- Per-namespace usage (actions, events, workflow tasks, storage) from one API call.
- A queue_paused flag on pending activities.

## What Temporal shows that Sutra does not

- retry_state on the final failure (for example, MaximumAttemptsReached).
- Separate WorkflowTaskScheduled and WorkflowTaskStarted events, and ActivityTaskStarted events, each with its own timestamp.
- A separate ChildWorkflowExecutionStarted step.
- The pending activity of a closed run. It is frozen (for example, CANCEL_REQUESTED), which shows what was running when the run closed.
- A built-in web UI on the dev server.

## Expected differences

| ID | Difference |
|---|---|
| ED1 | Temporal writes WorkflowTaskScheduled, WorkflowTaskStarted and WorkflowTaskCompleted. Sutra writes one WorkflowTaskCompleted with scheduled_at and started_at in its details. |
| ED2 | Temporal writes ActivityTaskStarted only when the activity closes, and it shows the last attempt (number, worker, previous failure). Sutra puts the worker, attempt and started_at on the closing event itself. |
| ED3 | Sutra writes an ActivityAttemptFailed event for every failed attempt that will be retried (up to SUTRA_HISTORY_MAX_ATTEMPT_EVENTS). Temporal keeps retries only in the pending-activity info, plus last_failure on the final ActivityTaskStarted. |
| ED4 | Sutra writes SignalConsumed when workflow code reads a signal. Temporal has no such event. |
| ED5 | Temporal starts a child in two steps (StartChildWorkflowExecutionInitiated, then ChildWorkflowExecutionStarted) and runs one extra workflow task when the child starts. Sutra creates the child in the same transaction: one ChildWorkflowStarted, no extra workflow task. |
| ED6 | While an activity waits between retries, Temporal says state SCHEDULED (with next_attempt_schedule_time set). Sutra says RETRY_WAIT. |
| ED7 | Timeout failures have different message text. Both report the same kind (Temporal TimeoutFailureInfo.timeout_type HEARTBEAT = Sutra type HeartbeatTimeout). |
| ED8 | When a workflow fails because an activity failed, Temporal wraps the cause in an ActivityFailure ("activity error"). Sutra stores the activity's error as the workflow error. The root cause is the same. |
| ED9 | Heartbeats reach the server at different times: the Temporal SDK throttles them to 80% of the heartbeat timeout, the Sutra SDK sends the latest one every timeout/3. So last heartbeat time and details can differ by a few ticks. |
| ED10 | Temporal Cloud bills a child workflow start as 2 actions. This harness counts it as 1 on both sides (the brief's rule), like Sutra's child_workflows_started. |
| ED11 | Temporal records retry_state (e.g. RETRY_STATE_MAXIMUM_ATTEMPTS_REACHED) on the final ActivityTaskFailed. Sutra's ActivityFailed has no retry_state; the attempt number (= max attempts) tells the same story. |
| ED13 | When an attempt times out (no worker reported back), Temporal leaves last_attempt_complete_time empty. Sutra sets last_attempt_failed_at to the moment the timeout was noticed. |
| ED14 | Temporal clears last_started_time once an attempt ends, so it is empty while the activity waits to retry. Sutra keeps the last attempt's start time. |
| ED12 | After a run is canceled or terminated, Temporal's DescribeWorkflowExecution still lists the activity that was pending at that moment (frozen, e.g. CANCEL_REQUESTED or SCHEDULED), and the cancel-requested activity never gets ActivityTaskStarted/ActivityTaskCanceled events (default TRY_CANCEL). Sutra lists no pending activities for a closed run. |

## Event mapping

| Temporal event | Sutra event |
|---|---|
| ACTIVITY_TASK_CANCELED | ActivityCanceled |
| ACTIVITY_TASK_CANCEL_REQUESTED | ActivityCancelRequested |
| ACTIVITY_TASK_COMPLETED | ActivityCompleted |
| ACTIVITY_TASK_FAILED | ActivityFailed |
| ACTIVITY_TASK_SCHEDULED | ActivityScheduled |
| ACTIVITY_TASK_STARTED | — (ED2) |
| ACTIVITY_TASK_TIMED_OUT | ActivityTimedOut |
| CHILD_WORKFLOW_EXECUTION_COMPLETED | ChildWorkflowCompleted |
| CHILD_WORKFLOW_EXECUTION_FAILED | ChildWorkflowFailed |
| CHILD_WORKFLOW_EXECUTION_STARTED | — (ED5) |
| START_CHILD_WORKFLOW_EXECUTION_FAILED | ChildWorkflowStartFailed |
| START_CHILD_WORKFLOW_EXECUTION_INITIATED | ChildWorkflowStarted |
| TIMER_CANCELED | TimerCanceled |
| TIMER_FIRED | TimerFired |
| TIMER_STARTED | TimerStarted |
| WORKFLOW_EXECUTION_CANCELED | WorkflowCanceled |
| WORKFLOW_EXECUTION_CANCEL_REQUESTED | WorkflowCancelRequested |
| WORKFLOW_EXECUTION_COMPLETED | WorkflowCompleted |
| WORKFLOW_EXECUTION_CONTINUED_AS_NEW | WorkflowContinuedAsNew |
| WORKFLOW_EXECUTION_FAILED | WorkflowFailed |
| WORKFLOW_EXECUTION_SIGNALED | SignalReceived |
| WORKFLOW_EXECUTION_STARTED | WorkflowStarted |
| WORKFLOW_EXECUTION_TERMINATED | WorkflowTerminated |
| WORKFLOW_TASK_COMPLETED | WorkflowTaskCompleted |
| WORKFLOW_TASK_FAILED | WorkflowTaskFailed |
| WORKFLOW_TASK_SCHEDULED | — (ED1) |
| WORKFLOW_TASK_STARTED | — (ED1) |
| WORKFLOW_TASK_TIMED_OUT | WorkflowTaskTimedOut |
| — | ActivityAttemptFailed (ED3) |
| — | SignalConsumed (ED4) |
