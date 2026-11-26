package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

type harness struct {
	ctx    context.Context
	t      *temporalEngine
	s      *sutraEngine
	prefix string
}

// run is one workflow run on one engine.
type run struct {
	e      Engine
	id     string
	runID  string
	anchor time.Time // the run's start event time
}

func (h *harness) uniq(s string) string { return h.prefix + "-" + s }

func must(err error, what string) {
	if err != nil {
		panic(fmt.Sprintf("%s: %v", what, err))
	}
}

// both runs fn on Temporal and Sutra at the same time.
func both[T any](h *harness, fn func(e Engine) T) (T, T) {
	var tv, sv T
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); tv = fn(h.t) }()
	go func() { defer wg.Done(); sv = fn(h.s) }()
	wg.Wait()
	return tv, sv
}

func (h *harness) workers(queue, identity string) func() {
	st, err := h.t.StartWorker(queue, identity)
	must(err, "temporal worker")
	ss, err := h.s.StartWorker(queue, identity)
	must(err, "sutra worker")
	return func() { st(); ss() }
}

func (h *harness) startBoth(id, queue, wfType string, in Input) (*run, *run) {
	start := func(e Engine) *run {
		rid, err := e.Start(h.ctx, id, queue, wfType, in)
		must(err, e.Name()+" start "+wfType)
		r := &run{e: e, id: id, runID: rid}
		evs, err := e.Events(h.ctx, id, rid)
		must(err, e.Name()+" events")
		r.anchor = evs[0].At
		return r
	}
	return start(h.t), start(h.s)
}

// waitPending polls until fn accepts the (first) pending activity of both runs at the same moment.
func (h *harness) waitPending(tr, sr *run, timeout time.Duration, fn func(tp, sp Pending) bool) (Pending, Pending, time.Time) {
	deadline := time.Now().Add(timeout)
	var lt, ls []Pending
	for time.Now().Before(deadline) {
		at := time.Now()
		tl, sl := both(h, func(e Engine) []Pending {
			r := tr
			if e.Name() == "sutra" {
				r = sr
			}
			l, err := e.Pending(h.ctx, r.id, r.runID)
			must(err, e.Name()+" pending")
			return l
		})
		lt, ls = tl, sl
		if len(tl) > 0 && len(sl) > 0 && fn(tl[0], sl[0]) {
			return tl[0], sl[0], at
		}
		time.Sleep(150 * time.Millisecond)
	}
	panic(fmt.Sprintf("pending activities never matched within %v; last temporal=%+v sutra=%+v", timeout, lt, ls))
}

func (h *harness) events(r *run) []Ev {
	evs, err := r.e.Events(h.ctx, r.id, r.runID)
	must(err, r.e.Name()+" events")
	return evs
}

func (h *harness) wait(r *run, timeout time.Duration) Closed {
	ctx, cancel := context.WithTimeout(h.ctx, timeout)
	defer cancel()
	c, err := r.e.Wait(ctx, r.id, r.runID)
	must(err, r.e.Name()+" wait")
	return c
}

func (h *harness) waitBoth(tr, sr *run, timeout time.Duration) (Closed, Closed) {
	return both(h, func(e Engine) Closed {
		if e.Name() == "sutra" {
			return h.wait(sr, timeout)
		}
		return h.wait(tr, timeout)
	})
}

func (h *harness) terminateBoth(tr, sr *run) {
	must(h.t.Terminate(h.ctx, tr.id, tr.runID, "compare done"), "temporal terminate")
	must(h.s.Terminate(h.ctx, sr.id, sr.runID, "compare done"), "sutra terminate")
}

// pendingCore adds the rows every pending-activity scenario compares.
func pendingCore(s *Scenario, tp, sp Pending) {
	s.eq("activity type", tp.Name, sp.Name, "")
	s.eq("state (engine's own word)", tp.RawState, sp.RawState, "ED6")
	s.eq("state (normalized)", tp.State, sp.State, "")
	s.eq("attempt", fmt.Sprint(tp.Attempt), fmt.Sprint(sp.Attempt), "")
	s.eq("maximum attempts", attemptsStr(tp.MaxAttempts), attemptsStr(sp.MaxAttempts), "")
	s.eq("last/current worker", orDash(tp.LastWorker), orDash(sp.LastWorker), "")
	s.eq("last failure type", orDash(tp.FailType), orDash(sp.FailType), "")
}

func blockerText(sum *api.RunSummary) string {
	var parts []string
	for _, b := range sum.Blockers {
		parts = append(parts, b.Kind+": "+b.Detail)
	}
	if len(parts) == 0 {
		return "(none)"
	}
	return strings.Join(parts, " / ")
}

func (h *harness) sutraSummaryRow(s *Scenario, sr *run) *api.RunSummary {
	sum, err := h.s.Summary(h.ctx, sr.id, sr.runID)
	must(err, "sutra summary")
	s.add("run summary blockers", "(no equivalent; UI shows pending activity panel)", blockerText(sum), Info, "Sutra-only one-line explanation")
	return sum
}

// ---- a. webhook retry forever ----

// snapshot reads both runs' first pending activity at the same moment.
func (h *harness) snapshot(tr, sr *run) (Pending, Pending, time.Time) {
	return h.waitPending(tr, sr, 5*time.Second, func(tp, sp Pending) bool { return true })
}

// waitEach waits, separately per engine, until fn accepts that engine's pending activity.
func (h *harness) waitEach(tr, sr *run, timeout time.Duration, fn func(p Pending) bool) (Pending, Pending) {
	return both(h, func(e Engine) Pending {
		r := tr
		if e.Name() == "sutra" {
			r = sr
		}
		deadline := time.Now().Add(timeout)
		var last []Pending
		for time.Now().Before(deadline) {
			l, err := e.Pending(h.ctx, r.id, r.runID)
			must(err, e.Name()+" pending")
			last = l
			if len(l) > 0 && fn(l[0]) {
				return l[0]
			}
			time.Sleep(100 * time.Millisecond)
		}
		panic(fmt.Sprintf("%s: pending activity never matched within %v; last %+v", e.Name(), timeout, last))
	})
}

// lastStarted compares last started time; Temporal clears it once an attempt ends (ED14).
func lastStarted(s *Scenario, tp, sp Pending, tr, sr *run) {
	if tp.LastStartedAt == nil && sp.LastStartedAt != nil && tp.State == api.PendingRetryWait {
		s.add("last started time", "— (cleared after the attempt)", rel(sp.LastStartedAt, sr.anchor), Expected, "ED14")
		return
	}
	s.relTimes("last started time", tp.LastStartedAt, tr.anchor, sp.LastStartedAt, sr.anchor, time.Second)
}

func (h *harness) scenarioA(s *Scenario) {
	q := h.uniq("a")
	defer h.workers(q, "webhook-worker")()
	id := h.uniq("a-webhook")
	tr, sr := h.startBoth(id, q, "WebhookWF", Input{InitialMS: 1000, MaxMS: 4000})

	// 1) Both runs at the same moment, ~12s after they started.
	time.Sleep(time.Until(maxTime(tr.anchor, sr.anchor).Add(12 * time.Second)))
	tp, sp, at := h.snapshot(tr, sr)
	s.add("— snapshot 1: same moment —", fmt.Sprintf("+%.1fs", at.Sub(tr.anchor).Seconds()), fmt.Sprintf("+%.1fs", at.Sub(sr.anchor).Seconds()), Info, "")
	pendingCore(s, tp, sp)
	s.eq("last failure message", tp.FailMsg, sp.FailMsg, "")
	s.relTimes("next attempt time", tp.NextAttemptAt, tr.anchor, sp.NextAttemptAt, sr.anchor, time.Second)
	s.durs("current retry interval", tp.RetryInterval, sp.RetryInterval, 100*time.Millisecond)
	lastStarted(s, tp, sp, tr, sr)
	s.relTimes("last attempt failed/complete time", tp.LastFailedAt, tr.anchor, sp.LastFailedAt, sr.anchor, time.Second)
	h.sutraSummaryRow(s, sr)

	// 2) Each run while it waits for attempt 6, whenever that happens on that engine.
	const n = 6
	tp, sp = h.waitEach(tr, sr, 30*time.Second, func(p Pending) bool { return p.State == api.PendingRetryWait && p.Attempt == n })
	s.add(fmt.Sprintf("— snapshot 2: each waiting for attempt %d —", n), "", "", Info, "")
	pendingCore(s, tp, sp)
	s.relTimes("next attempt time", tp.NextAttemptAt, tr.anchor, sp.NextAttemptAt, sr.anchor, time.Second)
	s.relTimes("last attempt failed/complete time", tp.LastFailedAt, tr.anchor, sp.LastFailedAt, sr.anchor, time.Second)
	s.durs("current retry interval", tp.RetryInterval, sp.RetryInterval, 100*time.Millisecond)
	if tp.NextAttemptAt != nil && tp.LastFailedAt != nil && sp.NextAttemptAt != nil && sp.LastFailedAt != nil {
		td, sd := tp.NextAttemptAt.Sub(*tp.LastFailedAt), sp.NextAttemptAt.Sub(*sp.LastFailedAt)
		s.durs("next attempt − last failure", &td, &sd, 150*time.Millisecond)
	}
	lastStarted(s, tp, sp, tr, sr)

	// How late each Sutra retry really started (from its own events).
	sEvs := h.events(sr)
	var lags []string
	worst := time.Duration(0)
	var prevNext *time.Time
	for _, e := range sEvs {
		if e.Raw != api.EventActivityAttemptFailed {
			continue
		}
		if prevNext != nil && e.StartedAt != nil {
			lag := e.StartedAt.Sub(*prevNext)
			worst = max(worst, lag)
			lags = append(lags, fmt.Sprintf("#%d %+.2fs", e.Attempt, lag.Seconds()))
		}
		if v, ok := e.Extra["next_attempt_at"].(string); ok {
			if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
				prevNext = &t
			}
		}
	}
	s.check("retry start lag (started − next_attempt_at)", "— (not exposed per attempt)", strings.Join(lags, ", "), worst < 500*time.Millisecond,
		"Sutra-only data; a retry should start within 0.5s of its planned time")

	tEvs := h.events(tr)
	s.compareHistory(tEvs, sEvs)
	got := count(sEvs, api.EventActivityAttemptFailed)
	want := min(sp.Attempt-1, *attemptCap)
	s.add("per-attempt failure events", "0 (retries live only in pending info)", fmt.Sprintf("%d ActivityAttemptFailed", got),
		verdictIf(got == want, Expected), fmt.Sprintf("ED3; Sutra must have min(attempt−1, cap %d) = %d", *attemptCap, want))

	h.terminateBoth(tr, sr)
	tc, sc := h.waitBoth(tr, sr, 20*time.Second)
	s.eq("close status", tc.Status, sc.Status, "")
	tl, _ := h.t.Pending(h.ctx, tr.id, tr.runID)
	sl, _ := h.s.Pending(h.ctx, sr.id, sr.runID)
	s.add("pending activities after the run closed", pendingDesc(tl), pendingDesc(sl), verdictIf(len(sl) == 0, Expected), "ED12: a closed Sutra run lists no pending activities")
	tEvs, sEvs = h.events(tr), h.events(sr)
	tt, st := tEvs[len(tEvs)-1], sEvs[len(sEvs)-1]
	s.eq("last event", tt.Canon, st.Canon, "")
	s.check("terminate reason in last event", tt.ErrMsg, fmt.Sprint(st.Extra["error"]), strings.Contains(fmt.Sprint(st.Extra["error"]), tt.ErrMsg), "")
}

func verdictIf(ok bool, v string) string {
	if ok {
		return v
	}
	return Mismatch
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// ---- b. heartbeating activity running ----

func (h *harness) scenarioB(s *Scenario) {
	q := h.uniq("b")
	defer h.workers(q, "hb-worker")()
	id := h.uniq("b-long")
	tr, sr := h.startBoth(id, q, "LongWF", Input{Seconds: 5, HBTimeoutMS: 2000, MaxAttempts: 3})
	time.Sleep(time.Until(maxTime(tr.anchor, sr.anchor).Add(2500 * time.Millisecond)))
	tp, sp, at := h.waitPending(tr, sr, 10*time.Second, func(tp, sp Pending) bool {
		return tp.State == api.PendingStarted && sp.State == api.PendingStarted && tp.HeartbeatDetails != "" && sp.HeartbeatDetails != ""
	})
	pendingCore(s, tp, sp)
	s.durs("heartbeat timeout", tp.HeartbeatTimeout, sp.HeartbeatTimeout, 0)
	tAge, sAge := heartbeatAge(tp, at), heartbeatAge(sp, at)
	s.check("last heartbeat age (at snapshot)", tAge.String(), sAge.String(), tp.LastHeartbeatAt != nil && sp.LastHeartbeatAt != nil &&
		tAge < 2*time.Second && sAge < 2*time.Second, "both must be younger than the 2s heartbeat timeout (ED9 for the gap)")
	tn, terr := strconv.Atoi(tp.HeartbeatDetails)
	sn, serr := strconv.Atoi(sp.HeartbeatDetails)
	s.add("heartbeat details (ticks done)", tp.HeartbeatDetails, sp.HeartbeatDetails,
		verdictIf(terr == nil && serr == nil && absInt(tn-sn) <= 10, Expected), "ED9: same counter, sampled at different times; must be within 10 ticks (2s)")
	s.relTimes("last started time", tp.LastStartedAt, tr.anchor, sp.LastStartedAt, sr.anchor, time.Second)
	s.eq("next attempt time (while running)", rel(tp.NextAttemptAt, tr.anchor), rel(sp.NextAttemptAt, sr.anchor), "")
	h.sutraSummaryRow(s, sr)

	tc, sc := h.waitBoth(tr, sr, 30*time.Second)
	s.eq("close status", tc.Status, sc.Status, "")
	tEvs, sEvs := h.events(tr), h.events(sr)
	s.compareHistory(tEvs, sEvs)
	completion(s, tEvs, sEvs, tr, sr)
}

func heartbeatAge(p Pending, at time.Time) time.Duration {
	if p.LastHeartbeatAt == nil {
		return -1
	}
	return at.Sub(*p.LastHeartbeatAt).Round(10 * time.Millisecond)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// completion compares the ActivityCompleted event of each history.
func completion(s *Scenario, tEvs, sEvs []Ev, tr, sr *run) {
	tc, sc := first(tEvs, api.EventActivityCompleted), first(sEvs, api.EventActivityCompleted)
	if tc == nil || sc == nil {
		s.check("activity completed event", fmt.Sprint(tc != nil), fmt.Sprint(sc != nil), false, "")
		return
	}
	s.eq("completed: attempt", fmt.Sprint(tc.Attempt), fmt.Sprint(sc.Attempt), "")
	s.eq("completed: worker", tc.Worker, sc.Worker, "")
	s.relTimes("completed: attempt started at", tc.StartedAt, tr.anchor, sc.StartedAt, sr.anchor, 1500*time.Millisecond)
	s.add("completed: where 'started' lives", "separate ActivityTaskStarted event", "started_at in ActivityCompleted details", Expected, "ED2")
}

// ---- c. no worker on the activity queue ----

func (h *harness) scenarioC(s *Scenario) {
	q, aq := h.uniq("c"), h.uniq("c-nobody")
	defer h.workers(q, "c-worker")()
	id := h.uniq("c-long")
	tr, sr := h.startBoth(id, q, "LongWF", Input{Seconds: 1, HBTimeoutMS: 2000, MaxAttempts: 3, ActivityQueue: aq})
	time.Sleep(2 * time.Second)
	tp, sp, _ := h.waitPending(tr, sr, 10*time.Second, func(tp, sp Pending) bool { return true })
	pendingCore(s, tp, sp)
	s.eq("last started time", rel(tp.LastStartedAt, tr.anchor), rel(sp.LastStartedAt, sr.anchor), "")
	s.eq("last heartbeat time", rel(tp.LastHeartbeatAt, tr.anchor), rel(sp.LastHeartbeatAt, sr.anchor), "")
	s.eq("next attempt time", rel(tp.NextAttemptAt, tr.anchor), rel(sp.NextAttemptAt, sr.anchor), "")
	s.durs("current retry interval", tp.RetryInterval, sp.RetryInterval, 0)
	s.relTimes("scheduled time", tp.ScheduledAt, tr.anchor, sp.ScheduledAt, sr.anchor, time.Second)
	s.durs("heartbeat timeout", tp.HeartbeatTimeout, sp.HeartbeatTimeout, 0)
	h.sutraSummaryRow(s, sr)
	h.terminateBoth(tr, sr)
	h.waitBoth(tr, sr, 20*time.Second)
	s.compareHistory(h.events(tr), h.events(sr))
}

// ---- d. worker killed mid-heartbeat ----

func (h *harness) scenarioD(s *Scenario) {
	q, aq := h.uniq("d"), h.uniq("d-act")
	defer h.workers(q, "d-wf-worker")()
	tw, err := spawnWorker("temporal", aq, "doomed")
	must(err, "spawn temporal worker")
	sw, err := spawnWorker("sutra", aq, "doomed")
	must(err, "spawn sutra worker")
	id := h.uniq("d-long")
	tr, sr := h.startBoth(id, q, "LongWF", Input{Seconds: 6, HBTimeoutMS: 2000, MaxAttempts: 5, ActivityQueue: aq})
	tp, sp, _ := h.waitPending(tr, sr, 15*time.Second, func(tp, sp Pending) bool {
		return tp.State == api.PendingStarted && sp.State == api.PendingStarted && tp.HeartbeatDetails != "" && sp.HeartbeatDetails != ""
	})
	s.eq("before kill: state", tp.State, sp.State, "")
	s.eq("before kill: worker", tp.LastWorker, sp.LastWorker, "")
	killAt := time.Now()
	tw.kill()
	sw.kill()
	s.Notes = append(s.Notes, fmt.Sprintf("Both `doomed` worker processes were SIGKILLed at the same moment, after %.1fs (Temporal) / %.1fs (Sutra) of run time.",
		killAt.Sub(tr.anchor).Seconds(), killAt.Sub(sr.anchor).Seconds()))

	tp, sp, _ = h.waitPending(tr, sr, 20*time.Second, func(tp, sp Pending) bool {
		return tp.Attempt == 2 && sp.Attempt == 2 && tp.State == api.PendingScheduled && sp.State == api.PendingScheduled
	})
	pendingCore(s, tp, sp)
	s.add("last failure message", tp.FailMsg, sp.FailMsg, verdictIf(tp.FailType == sp.FailType, Expected), "ED7")
	tDet, sDet := sinceKill(tp.LastFailedAt, killAt), sinceKill(sp.LastFailedAt, killAt)
	sOK := sp.LastFailedAt != nil && sp.LastFailedAt.Sub(killAt) < 3500*time.Millisecond
	if tp.LastFailedAt == nil {
		s.add("timeout noticed after kill (last attempt complete time − kill)", tDet+" (not set for timeouts)", sDet, verdictIf(sOK, Expected),
			"ED13; Sutra must be ≤ heartbeat timeout (2s) + 1.5s")
	} else {
		s.check("timeout noticed after kill (last attempt complete time − kill)", tDet, sDet, sOK && tp.LastFailedAt.Sub(killAt) < 3500*time.Millisecond,
			"both must be ≤ heartbeat timeout (2s) + 1.5s")
	}
	s.add("heartbeat details kept for the retry", tp.HeartbeatDetails, sp.HeartbeatDetails,
		verdictIf(tp.HeartbeatDetails != "" && sp.HeartbeatDetails != "", Expected), "ED9")
	h.sutraSummaryRow(s, sr)

	st, err := h.t.StartActivityWorker(aq, "rescuer")
	must(err, "temporal rescuer")
	defer st()
	ss, err := h.s.StartActivityWorker(aq, "rescuer")
	must(err, "sutra rescuer")
	defer ss()
	tc, sc := h.waitBoth(tr, sr, 40*time.Second)
	s.eq("close status", tc.Status, sc.Status, "")
	tEvs, sEvs := h.events(tr), h.events(sr)
	s.compareHistory(tEvs, sEvs)
	completion(s, tEvs, sEvs, tr, sr)
	// How each history records the killed attempt.
	tDone := first(tEvs, api.EventActivityCompleted)
	saf := first(sEvs, api.EventActivityAttemptFailed)
	tLF := "—"
	if tDone != nil && tDone.Extra["last_failure_type"] != nil {
		tLF = fmt.Sprint(tDone.Extra["last_failure_type"])
	}
	sLF, sW := "—", "—"
	if saf != nil {
		sLF, sW = saf.ErrType, saf.Worker
	}
	s.add("killed attempt in history: failure type", tLF+" (last_failure on ActivityTaskStarted)", sLF+" (ActivityAttemptFailed)",
		verdictIf(tLF == sLF && tLF == "HeartbeatTimeout", Expected), "ED2/ED3")
	s.add("killed attempt in history: worker", "— (not kept in history)", sW, verdictIf(sW == "doomed", Info), "Sutra keeps which worker died")
}

func sinceKill(t *time.Time, kill time.Time) string {
	if t == nil {
		return "—"
	}
	return fmt.Sprintf("%.2fs", t.Sub(kill).Seconds())
}

// ---- e. max attempts reached ----

func (h *harness) scenarioE(s *Scenario) {
	q := h.uniq("e")
	defer h.workers(q, "e-worker")()
	id := h.uniq("e-fail")
	tr, sr := h.startBoth(id, q, "FailWF", Input{MaxAttempts: 3})
	tc, sc := h.waitBoth(tr, sr, 30*time.Second)
	s.eq("close status", tc.Status, sc.Status, "")
	s.eq("workflow error: root cause type", tc.ErrType, sc.ErrType, "")
	s.eq("workflow error: root cause message", tc.ErrMsg, sc.ErrMsg, "")
	s.add("workflow error: wrapper", orDash(tc.Wrapped), "— (activity error stored directly)", Expected, "ED8")
	tEvs, sEvs := h.events(tr), h.events(sr)
	s.compareHistory(tEvs, sEvs)
	tf, sf := first(tEvs, api.EventActivityFailed), first(sEvs, api.EventActivityFailed)
	if tf == nil || sf == nil {
		s.check("final failure event", fmt.Sprint(tf != nil), fmt.Sprint(sf != nil), false, "")
		return
	}
	s.eq("final failure: event", tf.Canon, sf.Canon, "")
	s.eq("final failure: attempt", fmt.Sprint(tf.Attempt), fmt.Sprint(sf.Attempt), "")
	s.eq("final failure: worker", tf.Worker, sf.Worker, "")
	s.eq("final failure: error type", tf.ErrType, sf.ErrType, "")
	s.eq("final failure: error message", tf.ErrMsg, sf.ErrMsg, "")
	// Backoffs here are 100ms then 200ms. Timer precision for such short waits differs
	// (Temporal rounded them up to ~1s each in our runs), so only check the policy minimum.
	minStart := 300 * time.Millisecond
	tOK := tf.StartedAt != nil && tf.StartedAt.Sub(tr.anchor) >= minStart
	sOK := sf.StartedAt != nil && sf.StartedAt.Sub(sr.anchor) >= minStart
	s.check("final failure: attempt started at", rel(tf.StartedAt, tr.anchor), rel(sf.StartedAt, sr.anchor), tOK && sOK,
		"both must be ≥ +0.3s (100ms + 200ms backoff); sub-second retry timing differs by engine, not compared")
	s.add("final failure: event time", rel(&tf.At, tr.anchor), rel(&sf.At, sr.anchor), Info, "")
	s.add("final failure: retry_state", fmt.Sprint(tf.Extra["retry_state"]), "—", Expected, "ED11")
	n := count(sEvs, api.EventActivityAttemptFailed)
	tLF := "—"
	if ts := first(tEvs, "ACTIVITY_TASK_STARTED"); ts != nil {
		tLF = fmt.Sprintf("ActivityTaskStarted attempt %d", ts.Attempt)
	}
	s.add("earlier failed attempts in history", tLF+" (+ last_failure)", fmt.Sprintf("%d ActivityAttemptFailed", n), verdictIf(n == 2, Expected), "ED3: Sutra must have exactly 2")
	sum := h.sutraSummaryRow(s, sr)
	ta, _ := h.t.Actions(h.ctx, tr.id, tr.runID, true)
	s.eq("actions (start + attempts)", fmt.Sprint(ta["total"]), fmt.Sprint(sum.Actions.Total), "")
}

// ---- f. activity + timer + signal + child + completion ----

func (h *harness) scenarioF(s *Scenario) {
	// A fresh Sutra namespace so its usage totals contain only this scenario.
	ns := h.uniq("f-ns")
	fs, err := newSutra(*sutraURL, *sutraKey, ns)
	must(err, "sutra client")
	must(fs.ensureNamespace(h.ctx), "create namespace")
	hh := &harness{ctx: h.ctx, t: h.t, s: fs, prefix: h.prefix}
	q := h.uniq("f")
	defer hh.workers(q, "f-worker")()
	id := h.uniq("f-flow")
	tr, sr := hh.startBoth(id, q, "FlowWF", Input{TimerMS: 1000, ChildID: id + "-child", ChildSleepMS: 500})
	// Send the signal only once each run waits for it (timer fired and the next task done),
	// so both histories have the same order.
	waitIdleAfterTimer := func(r *run) {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			evs := hh.events(r)
			if first(evs, api.EventTimerFired) != nil && evs[len(evs)-1].Raw == lastWTRaw(r.e) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		panic(r.e.Name() + ": run never waited for the signal")
	}
	both(hh, func(e Engine) bool {
		if e.Name() == "sutra" {
			waitIdleAfterTimer(sr)
		} else {
			waitIdleAfterTimer(tr)
		}
		return true
	})
	must(h.t.Signal(h.ctx, tr.id, tr.runID, "go", "hello"), "temporal signal")
	must(fs.Signal(h.ctx, sr.id, sr.runID, "go", "hello"), "sutra signal")
	tc, sc := hh.waitBoth(tr, sr, 30*time.Second)
	s.eq("close status", tc.Status, sc.Status, "")
	tEvs, sEvs := hh.events(tr), hh.events(sr)
	s.compareHistory(tEvs, sEvs)
	s.add("raw Temporal history", strings.Join(raw(tEvs), ", "), strings.Join(raw(sEvs), ", "), Info, "")
	tWT, sWT := count(tEvs, "WORKFLOW_TASK_COMPLETED"), count(sEvs, api.EventWorkflowTaskCompleted)
	s.add("workflow tasks completed", fmt.Sprint(tWT), fmt.Sprint(sWT), verdictIf(tWT-sWT == count(tEvs, "CHILD_WORKFLOW_EXECUTION_STARTED") || tWT == sWT, Expected), "ED5: Temporal may run one extra task per child start")

	// Child history.
	tcid, tcrun, err := h.t.ChildRunID(h.ctx, tr.id, tr.runID)
	must(err, "temporal child")
	scid, scrun, err := fs.ChildRunID(h.ctx, sr.id, sr.runID)
	must(err, "sutra child")
	s.eq("child workflow id", tcid, scid, "")
	tChild, sChild := &run{e: h.t, id: tcid, runID: tcrun}, &run{e: fs, id: scid, runID: scrun}
	tcEvs, scEvs := hh.events(tChild), hh.events(sChild)
	tChild.anchor, sChild.anchor = tcEvs[0].At, scEvs[0].At
	tcs, scs := canon(tcEvs), canon(scEvs)
	s.check("child history (mapped)", strings.Join(tcs, " → "), strings.Join(scs, " → "), strings.Join(tcs, ",") == strings.Join(scs, ","), "")

	// Signal and timer details.
	tsg, ssg := first(tEvs, api.EventSignalReceived), first(sEvs, api.EventSignalReceived)
	if tsg != nil && ssg != nil {
		s.relTimes("signal received at", &tsg.At, tr.anchor, &ssg.At, sr.anchor, 1500*time.Millisecond)
	}
	tts, tfi := first(tEvs, api.EventTimerStarted), first(tEvs, api.EventTimerFired)
	sts, sfi := first(sEvs, api.EventTimerStarted), first(sEvs, api.EventTimerFired)
	if tts != nil && tfi != nil && sts != nil && sfi != nil {
		td, sd := tfi.At.Sub(tts.At), sfi.At.Sub(sts.At)
		s.durs("timer started → fired", &td, &sd, 600*time.Millisecond)
	}

	// Actions: per run, and for the namespace.
	ta, err := h.t.Actions(h.ctx, tr.id, tr.runID, true)
	must(err, "temporal actions")
	sum, err := fs.Summary(h.ctx, sr.id, sr.runID)
	must(err, "sutra summary")
	sa := sum.Actions
	s.eq("parent actions: workflow start", fmt.Sprint(ta["workflow"]), fmt.Sprint(sa.Workflow), "")
	s.eq("parent actions: activity attempts", fmt.Sprint(ta["activity_attempts"]), fmt.Sprint(sa.ActivityAttempts), "")
	s.eq("parent actions: timers", fmt.Sprint(ta["timers"]), fmt.Sprint(sa.Timers), "")
	s.eq("parent actions: signals", fmt.Sprint(ta["signals"]), fmt.Sprint(sa.Signals), "")
	s.eq("parent actions: child starts", fmt.Sprint(ta["child_workflows"]), fmt.Sprint(sa.ChildWorkflows), "ED10")
	s.eq("parent actions: total", fmt.Sprint(ta["total"]), fmt.Sprint(sa.Total), "")
	tca, err := h.t.Actions(h.ctx, tcid, tcrun, false) // the child's start is counted in the parent
	must(err, "temporal child actions")
	nsTotal := ta["total"] + tca["total"]

	var u *api.UsageResponse
	deadline := time.Now().Add(20 * time.Second)
	for {
		u, err = fs.Usage(h.ctx)
		must(err, "sutra usage")
		if int(u.Actions) >= nsTotal || time.Now().After(deadline) {
			time.Sleep(1500 * time.Millisecond) // one more flush, so a too-high count would show
			u, err = fs.Usage(h.ctx)
			must(err, "sutra usage")
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	s.eq("namespace: workflow starts", "1", fmt.Sprint(u.Totals[api.UsageWorkflowsStarted]), "")
	s.eq("namespace: child starts", fmt.Sprint(ta["child_workflows"]), fmt.Sprint(u.Totals[api.UsageChildWorkflowsStarted]), "")
	s.eq("namespace: activity attempts", fmt.Sprint(ta["activity_attempts"]+tca["activity_attempts"]), fmt.Sprint(u.Totals[api.UsageActivityAttempts]), "")
	s.eq("namespace: timers", fmt.Sprint(ta["timers"]+tca["timers"]), fmt.Sprint(u.Totals[api.UsageTimers]), "")
	s.eq("namespace: signals", fmt.Sprint(ta["signals"]+tca["signals"]), fmt.Sprint(u.Totals[api.UsageSignals]), "")
	s.eq("namespace: heartbeats", "0", fmt.Sprint(u.Totals[api.UsageActivityHeartbeats]), "")
	s.eq("namespace: total actions", fmt.Sprint(nsTotal), fmt.Sprint(u.Actions), "")
	s.add("namespace: events written", fmt.Sprint(len(tEvs)+len(tcEvs))+" (history length)", fmt.Sprint(u.Totals[api.UsageEvents]), Info, "different event models (ED1–ED5)")
	s.add("namespace: workflow tasks", fmt.Sprint(tWT+count(tcEvs, "WORKFLOW_TASK_COMPLETED")), fmt.Sprint(u.Totals[api.UsageWorkflowTasks]), Info, "not an action on either side")
	s.Notes = append(s.Notes, fmt.Sprintf("Sutra namespace for this scenario: `%s`. Temporal actions are counted from the parent and child histories (brief's rule; heartbeats none).", ns))
}

func lastWTRaw(e Engine) string {
	if e.Name() == "sutra" {
		return api.EventWorkflowTaskCompleted
	}
	return "WORKFLOW_TASK_COMPLETED"
}

// ---- g. cancel while an activity runs ----

func (h *harness) scenarioG(s *Scenario) {
	q := h.uniq("g")
	defer h.workers(q, "g-worker")()
	id := h.uniq("g-cancel")
	tr, sr := h.startBoth(id, q, "CancelWF", Input{Seconds: 60, HBTimeoutMS: 1000})
	tp, sp, _ := h.waitPending(tr, sr, 15*time.Second, func(tp, sp Pending) bool {
		return tp.State == api.PendingStarted && sp.State == api.PendingStarted
	})
	s.eq("before cancel: state", tp.State, sp.State, "")
	must(h.t.Cancel(h.ctx, tr.id, tr.runID), "temporal cancel")
	must(h.s.Cancel(h.ctx, sr.id, sr.runID), "sutra cancel")
	tc, sc := h.waitBoth(tr, sr, 30*time.Second)
	s.eq("close status", tc.Status, sc.Status, "")
	time.Sleep(3 * time.Second) // let any late activity events land
	tEvs, sEvs := h.events(tr), h.events(sr)
	s.compareHistory(tEvs, sEvs)
	s.add("raw histories", strings.Join(raw(tEvs), ", "), strings.Join(raw(sEvs), ", "), Info, "")
	tl, _ := h.t.Pending(h.ctx, tr.id, tr.runID)
	sl, _ := h.s.Pending(h.ctx, sr.id, sr.runID)
	s.add("pending activities after the run closed", pendingDesc(tl), pendingDesc(sl), verdictIf(len(sl) == 0, Expected), "ED12: a closed Sutra run lists no pending activities")
}

func pendingDesc(l []Pending) string {
	var parts []string
	for _, p := range l {
		parts = append(parts, fmt.Sprintf("%s %s attempt %d worker %s", p.Name, p.RawState, p.Attempt, orDash(p.LastWorker)))
	}
	return strings.TrimSpace(fmt.Sprintf("%d %s", len(l), strings.Join(parts, "; ")))
}
