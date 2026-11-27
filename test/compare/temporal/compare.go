package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Verdicts.
const (
	Pass     = "PASS"
	Expected = "EXPECTED-DIFF"
	Mismatch = "MISMATCH"
	Info     = "INFO" // shown by one engine only; never fails the run
)

// expectedDiffs is the fixed list of known, documented differences. A row may only
// be EXPECTED-DIFF if it names one of these ids; anything else that differs is a MISMATCH.
var expectedDiffs = []struct{ ID, Text string }{
	{"ED1", "Temporal writes WorkflowTaskScheduled, WorkflowTaskStarted and WorkflowTaskCompleted. Sutra writes one WorkflowTaskCompleted with scheduled_at and started_at in its details."},
	{"ED2", "Temporal writes ActivityTaskStarted only when the activity closes, and it shows the last attempt (number, worker, previous failure). Sutra puts the worker, attempt and started_at on the closing event itself."},
	{"ED3", "Sutra writes an ActivityAttemptFailed event for every failed attempt that will be retried (up to SUTRA_HISTORY_MAX_ATTEMPT_EVENTS). Temporal keeps retries only in the pending-activity info, plus last_failure on the final ActivityTaskStarted."},
	{"ED4", "Sutra writes SignalConsumed when workflow code reads a signal. Temporal has no such event."},
	{"ED5", "Temporal starts a child in two steps (StartChildWorkflowExecutionInitiated, then ChildWorkflowExecutionStarted) and runs one extra workflow task when the child starts. Sutra creates the child in the same transaction: one ChildWorkflowStarted, no extra workflow task."},
	{"ED6", "While an activity waits between retries, Temporal says state SCHEDULED (with next_attempt_schedule_time set). Sutra says RETRY_WAIT."},
	{"ED7", "Timeout failures have different message text. Both report the same kind (Temporal TimeoutFailureInfo.timeout_type HEARTBEAT = Sutra type HeartbeatTimeout)."},
	{"ED8", "When a workflow fails because an activity failed, Temporal wraps the cause in an ActivityFailure (\"activity error\"). Sutra stores the activity's error as the workflow error. The root cause is the same."},
	{"ED9", "Heartbeats reach the server at different times: the Temporal SDK throttles them to 80% of the heartbeat timeout, the Sutra SDK sends the latest one every timeout/3. So last heartbeat time and details can differ by a few ticks."},
	{"ED10", "Temporal Cloud bills a child workflow start as 2 actions. This harness counts it as 1 on both sides (the brief's rule), like Sutra's child_workflows_started."},
	{"ED11", "Temporal records retry_state (e.g. RETRY_STATE_MAXIMUM_ATTEMPTS_REACHED) on the final ActivityTaskFailed. Sutra's ActivityFailed has no retry_state; the attempt number (= max attempts) tells the same story."},
	{"ED13", "When an attempt times out (no worker reported back), Temporal leaves last_attempt_complete_time empty. Sutra sets last_attempt_failed_at to the moment the timeout was noticed."},
	{"ED14", "Temporal clears last_started_time once an attempt ends, so it is empty while the activity waits to retry. Sutra keeps the last attempt's start time."},
	{"ED15", "When a child passes its run timeout, Temporal writes ChildWorkflowExecutionTimedOut in the parent. Sutra writes ChildWorkflowFailed with error type WorkflowRunTimeout (mapped to the same row)."},
	{"ED16", "A timed-out workflow: Temporal's client returns TimeoutError(StartToClose) for both run and execution timeouts. Sutra returns status TIMED_OUT with error type WorkflowRunTimeout or WorkflowExecutionTimeout, so it says which limit was hit."},
	{"ED18", "Retrying Signal-With-Start with the same request id: Sutra repeats the first call's answer (started=true). Temporal answers for the retry itself."},
	{"ED19", "A Signal-With-Start retried with the same request id after the run closed: Sutra returns the original run and starts nothing. Temporal treats it as a new request for a closed ID (see rows)."},
	{"ED20", "Backfill concurrency: Temporal applies the overlap policy given on the backfill request (BUFFER_ALL = one at a time, ALLOW_ALL = all at once). Sutra ignores the overlap policy for backfills and uses max_concurrent (1..100)."},
	{"ED21", "Backfilling the same range twice: Sutra skips fire times that already have a run (skip_existing, default true) and offers a preview. Temporal starts them again."},
	{"ED12", "After a run is canceled or terminated, Temporal's DescribeWorkflowExecution still lists the activity that was pending at that moment (frozen, e.g. CANCEL_REQUESTED or SCHEDULED), and the cancel-requested activity never gets ActivityTaskStarted/ActivityTaskCanceled events (default TRY_CANCEL). Sutra lists no pending activities for a closed run."},
}

type Row struct {
	Field, Temporal, Sutra, Verdict, Note string
}

type Scenario struct {
	ID, Title string
	Rows      []Row
	Notes     []string
	Err       error
}

func (s *Scenario) add(field, t, su, verdict, note string) {
	s.Rows = append(s.Rows, Row{field, t, su, verdict, note})
}

// eq: same text = PASS, otherwise MISMATCH (or EXPECTED-DIFF when ed is given).
func (s *Scenario) eq(field, t, su, ed string) {
	switch {
	case t == su:
		s.add(field, t, su, Pass, "")
	case ed != "":
		s.add(field, t, su, Expected, ed)
	default:
		s.add(field, t, su, Mismatch, "")
	}
}

// check records a row whose verdict was decided by the caller (ok = PASS, else MISMATCH).
func (s *Scenario) check(field, t, su string, ok bool, note string) {
	v := Pass
	if !ok {
		v = Mismatch
	}
	s.add(field, t, su, v, note)
}

func (s *Scenario) mismatches() int {
	n := 0
	for _, r := range s.Rows {
		if r.Verdict == Mismatch {
			n++
		}
	}
	if s.Err != nil {
		n++
	}
	return n
}

// rel shows a time as seconds after the run started (each engine's own start event).
func rel(t *time.Time, anchor time.Time) string {
	if t == nil {
		return "—"
	}
	return fmt.Sprintf("+%.2fs", t.Sub(anchor).Seconds())
}

func relDiff(a *time.Time, aAnchor time.Time, b *time.Time, bAnchor time.Time) (time.Duration, bool) {
	if a == nil || b == nil {
		return 0, a == nil && b == nil
	}
	d := a.Sub(aAnchor) - b.Sub(bAnchor)
	if d < 0 {
		d = -d
	}
	return d, true
}

// relTimes compares two times as offsets from each run's start, within tol.
func (s *Scenario) relTimes(field string, a *time.Time, aAnchor time.Time, b *time.Time, bAnchor time.Time, tol time.Duration) {
	d, both := relDiff(a, aAnchor, b, bAnchor)
	note := ""
	if a != nil && b != nil {
		note = fmt.Sprintf("Δ %.2fs (tolerance %.1fs)", d.Seconds(), tol.Seconds())
	}
	s.check(field, rel(a, aAnchor), rel(b, bAnchor), both && d <= tol, note)
}

func durStr(d *time.Duration) string {
	if d == nil {
		return "—"
	}
	return d.String()
}

func (s *Scenario) durs(field string, a, b *time.Duration, tol time.Duration) {
	ok := (a == nil) == (b == nil)
	if a != nil && b != nil {
		d := *a - *b
		if d < 0 {
			d = -d
		}
		ok = d <= tol
	}
	s.check(field, durStr(a), durStr(b), ok, "")
}

func attemptsStr(n int) string {
	if n == 0 {
		return "∞ (0)"
	}
	return fmt.Sprint(n)
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// canon returns the canonical event list (dropped events left out).
func canon(evs []Ev) []string {
	var out []string
	for _, e := range evs {
		if e.Canon != "" {
			out = append(out, e.Canon)
		}
	}
	return out
}

func raw(evs []Ev) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		out[i] = e.Raw
	}
	return out
}

// dropped counts dropped events by expected-difference id.
func dropped(evs []Ev) string {
	m := map[string]int{}
	for _, e := range evs {
		if e.Canon == "" {
			m[e.Raw+" ("+e.DropWhy+")"]++
		}
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%d× %s", m[k], k))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// compareHistory adds the history rows: canonical sequences must be identical.
func (s *Scenario) compareHistory(tEvs, sEvs []Ev) {
	tc, sc := canon(tEvs), canon(sEvs)
	s.check("history (mapped, in order)", strings.Join(tc, " → "), strings.Join(sc, " → "),
		strings.Join(tc, ",") == strings.Join(sc, ","), "after the mapping table; dropped events listed below")
	s.add("events with no counterpart", dropped(tEvs), dropped(sEvs), Expected, "see ED ids")
	s.add("raw event count", fmt.Sprint(len(tEvs)), fmt.Sprint(len(sEvs)), Info, "")
}

func first(evs []Ev, canonType string) *Ev {
	for i := range evs {
		if evs[i].Canon == canonType || (evs[i].Canon == "" && evs[i].Raw == canonType) {
			return &evs[i]
		}
	}
	return nil
}

func count(evs []Ev, rawType string) int {
	n := 0
	for _, e := range evs {
		if e.Raw == rawType {
			n++
		}
	}
	return n
}

// ---- markdown ----

func markdown(scens []*Scenario, header string) string {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("\n## Summary\n\n| Scenario | PASS | EXPECTED-DIFF | MISMATCH | INFO |\n|---|---|---|---|---|\n")
	for _, s := range scens {
		c := map[string]int{}
		for _, r := range s.Rows {
			c[r.Verdict]++
		}
		mm := c[Mismatch]
		if s.Err != nil {
			mm++
		}
		fmt.Fprintf(&b, "| %s. %s | %d | %d | %d | %d |\n", s.ID, s.Title, c[Pass], c[Expected], mm, c[Info])
	}
	for _, s := range scens {
		fmt.Fprintf(&b, "\n## %s. %s\n\n", s.ID, s.Title)
		if s.Err != nil {
			fmt.Fprintf(&b, "**ERROR:** `%v`\n\n", s.Err)
		}
		b.WriteString("| Field | Temporal | Sutra | Verdict | Note |\n|---|---|---|---|---|\n")
		for _, r := range s.Rows {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", cell(r.Field), cell(r.Temporal), cell(r.Sutra), r.Verdict, cell(r.Note))
		}
		for _, n := range s.Notes {
			fmt.Fprintf(&b, "\n%s\n", n)
		}
	}
	b.WriteString("\n## Expected differences (the fixed list)\n\n| ID | Difference |\n|---|---|\n")
	for _, d := range expectedDiffs {
		fmt.Fprintf(&b, "| %s | %s |\n", d.ID, d.Text)
	}
	b.WriteString("\n## Event mapping table (Temporal → Sutra)\n\n| Temporal event | Sutra event |\n|---|---|\n")
	var lines []string
	for t, m := range temporalCanon {
		v := m.canon
		if v == "" {
			v = "— (" + m.drop + ")"
		}
		lines = append(lines, fmt.Sprintf("| %s | %s |", eventName(t), v))
	}
	sort.Strings(lines)
	b.WriteString(strings.Join(lines, "\n"))
	b.WriteString("\n| — | ActivityAttemptFailed (ED3) |\n| — | SignalConsumed (ED4) |\n")
	return b.String()
}

func cell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.ReplaceAll(s, "\n", " ")
}
