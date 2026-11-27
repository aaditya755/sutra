# Temporal vs Sutra: Signal-With-Start, workflow timeouts and backfill (2026-11-27)

## Result

The full run of all scenarios a-j passed. The harness exit code is 0, with 0 mismatches.

| Scenario | PASS | EXPECTED-DIFF | MISMATCH | INFO |
|---|---|---|---|---|
| a. Webhook retry forever (pending activity while it backs off) | 25 | 7 | 0 | 4 |
| b. Heartbeating activity while it runs | 16 | 3 | 0 | 2 |
| c. No worker on the activity queue | 14 | 1 | 0 | 2 |
| d. Worker killed mid-heartbeat, new worker finishes | 14 | 6 | 0 | 3 |
| e. Max attempts (3) reached | 11 | 4 | 0 | 3 |
| f. Activity + timer + signal + child + complete: history and actions | 19 | 2 | 0 | 4 |
| g. Cancel while an activity runs | 3 | 2 | 0 | 2 |
| h. Signal-With-Start | 21 | 4 | 0 | 1 |
| i. Workflow timeouts (run, execution across continue-as-new, child) | 15 | 5 | 0 | 6 |
| j. Schedule backfill | 4 | 3 | 0 | 4 |

Totals across a-j: PASS 142, EXPECTED-DIFF 37, MISMATCH 0, INFO 31 (210 checks in all).

Scenarios a-g are described in [2026-11-26-temporal-diagnostics-compare.md](2026-11-26-temporal-diagnostics-compare.md). This report covers h, i and j.

## Setup and how to run

Same as the [2026-11-26 report](2026-11-26-temporal-diagnostics-compare.md):

- Temporal: official image temporalio/temporal:1.10.1 (Temporal Server 1.32.2), running `server start-dev`, host port 17233. Compose file: deploy/compose/docker-compose.temporal.yml.
- Go SDK: go.temporal.io/sdk v1.52.0.
- Sutra: the running e2e stack on :7233 (2 replicas behind nginx, SUTRA_HISTORY_MAX_ATTEMPT_EVENTS=5).
- Harness: test/compare/temporal.

How to run:

1. Start the Sutra e2e stack if it is not running: `docker compose -f deploy/compose/docker-compose.yml -f deploy/compose/docker-compose.e2e.yml up -d --build --wait`
2. Run `make compare-temporal`. It starts Temporal, runs the harness, and writes test/compare/temporal/last-run.md and last-run.log. The exit code is non-zero on any MISMATCH.
3. Run `make compare-temporal-down` to stop Temporal.

Flags:

- `-only h,i,j` runs just the new scenarios (h, i and j).

## Notes on this run

1. The retry gap reported on 2026-11-26 (retries starting up to 1s late) is fixed in the current Sutra build (delayed wake-ups in internal/matcher/delayed.go). Scenario a now shows retry start lag +0.00s for attempts 2-5 and 0 mismatches.
2. During runs on 2026-11-26 at about 15:42-15:53 UTC, other work rebuilt and restarted the Sutra replicas. One run overlapped a rebuild. It showed one retry starting 2.10s late plus 6 mismatches in a. Another run overlapped a restart. The Temporal worker process in d could not reach Temporal, and h3 on Temporal timed out. The final run (15:51:34-15:53:24) ran on one image on both replicas. The replicas were restarted again at 15:53:17-22, during the last seconds of scenario j, and j still passed.
3. Timers: Temporal's dev server fired 300ms timers after about 1s (average run length 1.00s vs Sutra 0.49s in scenario i). This is Temporal timer precision, not a Sutra issue. So i only checks "at least 3 runs".

## h. Signal-With-Start

What it does:

1. No run: starts a run and delivers the signal.
2. Open run: only signals the run.
3. 30 concurrent callers on one ID.
4. Retry with the same request id (Temporal: `request_id` on SignalWithStartWorkflowExecution, called through the raw gRPC API so the id and the "started" flag are visible).
5. After the run closed: REJECT_DUPLICATE, then the default policy.

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| 1. no run: error | ok | ok | PASS |  |
| 1. no run: started | true | true | PASS |  |
| 2. open run: started | false | false | PASS |  |
| 2. open run: same run id as call 1 | true | true | PASS |  |
| 1+2. workflow result (signals in order) | [1 2]ok | [1 2]ok | PASS |  |
| 1. first two events (start + signal, one step) | WorkflowStarted → SignalReceived | WorkflowStarted → SignalReceived | PASS |  |
| 1+2. signal events | 2 | 2 | PASS |  |
| history (mapped, in order) | WorkflowStarted → SignalReceived → WorkflowTaskCompleted → SignalReceived → WorkflowTaskCompleted → WorkflowCompleted | WorkflowStarted → SignalReceived → WorkflowTaskCompleted → SignalReceived → WorkflowTaskCompleted → WorkflowCompleted | PASS | after the mapping table; dropped events listed below |
| events with no counterpart | 2× WORKFLOW_TASK_SCHEDULED (ED1), 2× WORKFLOW_TASK_STARTED (ED1) | 2× SignalConsumed (ED4) | EXPECTED-DIFF | see ED ids |
| raw event count | 10 | 8 | INFO |  |
| 3. 30 callers: errors | 0 | 0 | PASS |  |
| 3. 30 callers: calls that started a run | 1 | 1 | PASS |  |
| 3. 30 callers: distinct run ids returned | 1 | 1 | PASS |  |
| 3. every signal delivered once (1..30) | 30 values, ok=true ok | 30 values, ok=true ok | PASS |  |
| 3. runs for the workflow id | 1 | 1 | PASS |  |
| 4. retry: error | ok | ok | PASS |  |
| 4. retry: same run id | true | true | PASS |  |
| 4. retry: started flag on the retried call | false | true | EXPECTED-DIFF | ED18 if different: Sutra repeats the first call's answer |
| 4. retry: signal events in history | 1 | 1 | PASS |  |
| 4. retry: start events in history | 1 | 1 | PASS |  |
| 4. run completed | ok | ok | PASS |  |
| 4. late retry after close: run id | same=false started=true ok | same=true started=true ok | EXPECTED-DIFF | ED19 if different |
| 4. runs for the workflow id after the late retry | 2 | 1 | EXPECTED-DIFF | ED19 if different |
| 5. first run completed | ok | ok | PASS |  |
| 5. closed run + REJECT_DUPLICATE | ALREADY_STARTED | ALREADY_STARTED | PASS |  |
| 5. closed run + default policy: starts new run | started=true new=true | started=true new=true | PASS |  |

Findings:

- Both engines start exactly one run for 30 concurrent callers and deliver all 30 signals once.
- Both put start + first signal as the first two events.
- On a retry with the same request id, both return the same run and record the signal once. But Temporal says `started=false` on the retry, while Sutra repeats `started=true` (ED18).
- After the run closed, a retry with the same request id makes Temporal start a second run (2 runs for the ID). Sutra returns the original run and starts nothing (ED19). Sutra's behaviour is the safer one for retries.
- REJECT_DUPLICATE gives ALREADY_STARTED on both.

## i. Workflow timeouts

What it does:

1. Run timeout 1s on a 60s sleep.
2. Execution timeout 4s across a continue-as-new loop (300ms sleep per run).
3. Run timeout 3s per run on the same loop, for 6s.
4. A child with a 1s run timeout (the parent catches the error).
5. A run that finishes in time (run 10s, execution 20s).

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| run timeout: shown while running | 1s | 1s | PASS |  |
| run timeout: deadline field | — (derive: start + run timeout) | deadline 2026-11-26T15:52:17.13928Z | INFO | Sutra shows the absolute deadline |
| run timeout: final status | TIMED_OUT | TIMED_OUT | PASS |  |
| run timeout: error the client gets | TimeoutError(StartToClose) | TIMED_OUT WorkflowRunTimeout | EXPECTED-DIFF | ED16: Temporal says TimeoutError; Sutra names WorkflowRunTimeout |
| run timeout: close event (mapped) | WorkflowTimedOut | WorkflowTimedOut | PASS |  |
| run timeout: close event (raw) | WORKFLOW_EXECUTION_TIMED_OUT | WorkflowTimedOut | INFO |  |
| run timeout: close time − deadline | 0.00s | 0.13s (late_ms=128) | PASS | both must close within 1.5s after the deadline |
| execution timeout: final status | TIMED_OUT | TIMED_OUT | PASS |  |
| execution timeout: error the client gets | TimeoutError(StartToClose) | TIMED_OUT WorkflowExecutionTimeout | EXPECTED-DIFF | ED16: Temporal says TimeoutError; Sutra names WorkflowExecutionTimeout |
| execution timeout: close event (mapped) | WorkflowTimedOut | WorkflowTimedOut | PASS |  |
| execution timeout: close event (raw) | WORKFLOW_EXECUTION_TIMED_OUT | WorkflowTimedOut | INFO |  |
| execution timeout: close time − deadline | 0.00s | 0.37s (late_ms=365) | PASS | both must close within 1.5s after the deadline |
| execution timeout: runs (continue-as-new chain) | 4 | 9 | PASS | both ≥ 3; exact count depends on timer speed (next row) |
| execution timeout: average run length (300ms timer + continue-as-new) | 1.00s over 4 closed runs | 0.49s over 9 closed runs | INFO |  |
| execution timeout: distinct execution deadlines across runs | 1 | 1 | PASS |  |
| run timeout 3s per run: timed-out runs after 6s | 0 | 0 | PASS |  |
| run timeout 3s per run: runs after 6s | 6 | 13 | PASS | both ≥ 3 |
| run timeout per run: average run length | 1.01s over 5 closed runs | 0.49s over 12 closed runs | INFO |  |
| child run timeout: what the parent sees | timeout:StartToClose ok | error:WorkflowRunTimeout ok | EXPECTED-DIFF | ED16: TimeoutError(StartToClose) = WorkflowRunTimeout |
| child run timeout: child status | TIMED_OUT | TIMED_OUT | PASS |  |
| child run timeout: parent history event | CHILD_WORKFLOW_EXECUTION_TIMED_OUT → ChildWorkflowFailed | ChildWorkflowFailed (WorkflowRunTimeout) | EXPECTED-DIFF | ED15 |
| history (mapped, in order) | WorkflowStarted → WorkflowTaskCompleted → ChildWorkflowStarted → ChildWorkflowFailed → WorkflowTaskCompleted → WorkflowCompleted | WorkflowStarted → WorkflowTaskCompleted → ChildWorkflowStarted → ChildWorkflowFailed → WorkflowTaskCompleted → WorkflowCompleted | PASS | after the mapping table; dropped events listed below |
| events with no counterpart | 1× CHILD_WORKFLOW_EXECUTION_STARTED (ED5), 1× WORKFLOW_TASK_COMPLETED (ED5), 3× WORKFLOW_TASK_SCHEDULED (ED1), 3× WORKFLOW_TASK_STARTED (ED1) | none | EXPECTED-DIFF | see ED ids |
| raw event count | 14 | 6 | INFO |  |
| finishes in time: result | ok | ok | PASS |  |
| finishes in time: status | COMPLETED | COMPLETED | PASS |  |

Findings:

- Status is TIMED_OUT on both.
- The close event WORKFLOW_EXECUTION_TIMED_OUT maps to WorkflowTimedOut.
- Lateness (close time minus deadline):

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| run timeout: close time − deadline | 0.00s | 0.13s (late_ms=128) | PASS | both must close within 1.5s after the deadline |
| execution timeout: close time − deadline | 0.00s | 0.37s (late_ms=365) | PASS | both must close within 1.5s after the deadline |

- One execution deadline is carried across all continue-as-new runs on both.
- The run timeout is fresh for each run on both.
- Temporal's client error is TimeoutError(StartToClose) for both kinds of timeout. Sutra names WorkflowRunTimeout or WorkflowExecutionTimeout (ED16).
- The parent of a timed-out child: Temporal history has ChildWorkflowExecutionTimedOut. Sutra has ChildWorkflowFailed with type WorkflowRunTimeout (ED15).

## j. Schedule backfill

What it does:

1. The same paused every-minute schedule on both. The Temporal action workflow id equals the schedule id, so both name runs "<id>-<fire time>".
2. Backfill the last 10 minute marks. Temporal overlap is BUFFER_ALL. Sutra max_concurrent is 2.
3. Each run sleeps 1s and returns the fire time it sees. Temporal reads the TemporalScheduledStartTime search attribute. Sutra uses GetWorkflowInfo(ctx).ScheduledFor.
4. Then backfill the same range again.

| Field | Temporal | Sutra | Verdict | Note |
|---|---|---|---|---|
| preview before starting | — (no preview API) | total 10, will start 10, will skip 0 | INFO | Sutra-only |
| runs started | 10 | 10 | PASS |  |
| backfill record | — (no backfill object; fire-and-forget call) | status COMPLETED, started 10, skipped 0 | INFO | Sutra-only |
| workflow id format: <id>-<fire time RFC3339> | true | true | PASS |  |
| example workflow id | cmp-1795708295-j-sched-2026-11-26T15:51:00Z | cmp-1795708295-j-sched-2026-11-26T15:50:00Z | INFO |  |
| fire time seen in workflow = search attr / scheduled_for | true | true | PASS |  |
| fire times covered | 15:42 15:43 15:44 15:45 15:46 15:47 15:48 15:49 15:50 15:51 | 15:42 15:43 15:44 15:45 15:46 15:47 15:48 15:49 15:50 15:51 | PASS |  |
| peak runs open at once | 1 | 2 | EXPECTED-DIFF | ED20: Temporal BUFFER_ALL runs one at a time; Sutra max_concurrent=2 |
| same range again: new runs | 10 | 0 (preview said start 0 / skip 10; backfill skipped 10) | EXPECTED-DIFF | ED21 if different: Sutra skips fire times that already ran (skip_existing default true) |
| same range again: runs per workflow id (max) | 2 | 1 | INFO |  |
| overlap policy used by backfill | yes (BUFFER_ALL given on the request) | no (max_concurrent instead) | EXPECTED-DIFF | ED20 |

Range: 2026-11-26T15:42:00Z .. 2026-11-26T15:51:00Z (10 minute marks, both ends included). Temporal overlap BUFFER_ALL (one after another); Sutra max_concurrent 2. Each run sleeps 1s.

Findings:

- Same 10 runs and same fire times on both. Both ends of the range are included on both.
- Same workflow id format on both.
- Each run sees its own fire time on both.
- Concurrency differs by design (ED20).
- Second backfill: Temporal starts all 10 again (2 runs per workflow id). Sutra skips all 10 (ED21).
- Sutra only: the preview, and a backfill record with started and skipped counts.

Temporal docs checked (https://docs.temporal.io/schedule):

- "When a Schedule is Backfilled, all the Actions that would have been taken over a specified time period are taken now".
- Backfills run "in parallel if the AllowAll Overlap Policy is used; sequentially if BufferAll is used".
- "The Action's timestamp is appended to the Workflow Id".
- TemporalScheduledStartTime "value is the Action's timestamp".

## Sutra gaps or bugs found

None in h, i and j in this run. (The earlier retry-lag gap is fixed, see Notes.)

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
| ED15 | When a child passes its run timeout, Temporal writes ChildWorkflowExecutionTimedOut in the parent. Sutra writes ChildWorkflowFailed with error type WorkflowRunTimeout (mapped to the same row). |
| ED16 | A timed-out workflow: Temporal's client returns TimeoutError(StartToClose) for both run and execution timeouts. Sutra returns status TIMED_OUT with error type WorkflowRunTimeout or WorkflowExecutionTimeout, so it says which limit was hit. |
| ED18 | Retrying Signal-With-Start with the same request id: Sutra repeats the first call's answer (started=true). Temporal answers for the retry itself. |
| ED19 | A Signal-With-Start retried with the same request id after the run closed: Sutra returns the original run and starts nothing. Temporal treats it as a new request for a closed ID (see rows). |
| ED20 | Backfill concurrency: Temporal applies the overlap policy given on the backfill request (BUFFER_ALL = one at a time, ALLOW_ALL = all at once). Sutra ignores the overlap policy for backfills and uses max_concurrent (1..100). |
| ED21 | Backfilling the same range twice: Sutra skips fire times that already have a run (skip_existing, default true) and offers a preview. Temporal starts them again. |
| ED12 | After a run is canceled or terminated, Temporal's DescribeWorkflowExecution still lists the activity that was pending at that moment (frozen, e.g. CANCEL_REQUESTED or SCHEDULED), and the cancel-requested activity never gets ActivityTaskStarted/ActivityTaskCanceled events (default TRY_CANCEL). Sutra lists no pending activities for a closed run. |
