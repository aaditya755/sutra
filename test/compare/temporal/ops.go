package main

// Scenarios h (Signal-With-Start), i (workflow timeouts) and j (schedule backfill).

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	commonpb "go.temporal.io/api/common/v1"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	taskqueuepb "go.temporal.io/api/taskqueue/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"
	"google.golang.org/protobuf/types/known/durationpb"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// ---- engine-specific helpers ----

type swsResult struct {
	RunID   string
	Started bool
	Err     error
}

// errKind turns each engine's "already started" error into one word.
func errKind(err error) string {
	if err == nil {
		return "ok"
	}
	var as *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &as) || strings.Contains(err.Error(), "ALREADY_STARTED") {
		return "ALREADY_STARTED"
	}
	return "error: " + err.Error()
}

// tSWS calls Temporal's SignalWithStartWorkflowExecution directly so the request_id can be set
// and the "started" flag read.
func (h *harness) tSWS(id, queue string, in Input, v int, reqID string, reject bool) swsResult {
	dc := converter.GetDefaultDataConverter()
	inP, _ := dc.ToPayloads(in)
	sigP, _ := dc.ToPayloads(v)
	if reqID == "" {
		reqID = fmt.Sprintf("%s-%d", id, time.Now().UnixNano())
	}
	req := &workflowservice.SignalWithStartWorkflowExecutionRequest{
		Namespace: *temporalNS, WorkflowId: id, WorkflowType: &commonpb.WorkflowType{Name: "SigWF"},
		TaskQueue: &taskqueuepb.TaskQueue{Name: queue, Kind: enumspb.TASK_QUEUE_KIND_NORMAL}, Input: inP,
		WorkflowTaskTimeout: durationpb.New(10 * time.Second), Identity: "compare-harness", RequestId: reqID,
		SignalName: "item", SignalInput: sigP,
	}
	if reject {
		req.WorkflowIdReusePolicy = enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE
	}
	resp, err := h.t.c.WorkflowService().SignalWithStartWorkflowExecution(h.ctx, req)
	if err != nil {
		return swsResult{Err: err}
	}
	return swsResult{RunID: resp.GetRunId(), Started: resp.GetStarted()}
}

func (h *harness) sSWS(id, queue string, in Input, v int, reqID string, reject bool) swsResult {
	o := sutra.StartOptions{ID: id, Queue: queue, RequestID: reqID}
	if reject {
		o.ReusePolicy = api.ReuseRejectDuplicate
	}
	r, err := h.s.c.SignalWithStart(h.ctx, o, "SigWF", in, "item", v)
	if err != nil {
		return swsResult{Err: err}
	}
	return swsResult{RunID: r.RunID, Started: r.Started}
}

type runInfo struct {
	ID, RunID, Status string
	Start, Close      time.Time
	Result            string
	ScheduledFor      string // search attribute / run field
}

// tRuns lists Temporal runs matching a visibility query (waits for visibility to catch up to want).
func (h *harness) tRuns(query string, want int, timeout time.Duration) []runInfo {
	deadline := time.Now().Add(timeout)
	for {
		var out []runInfo
		var token []byte
		for {
			resp, err := h.t.c.ListWorkflow(h.ctx, &workflowservice.ListWorkflowExecutionsRequest{Namespace: *temporalNS, Query: query, NextPageToken: token, PageSize: 1000})
			must(err, "temporal list")
			for _, e := range resp.GetExecutions() {
				ri := runInfo{ID: e.GetExecution().GetWorkflowId(), RunID: e.GetExecution().GetRunId(), Status: temporalStatus[e.GetStatus()], Start: e.GetStartTime().AsTime()}
				if e.GetCloseTime() != nil {
					ri.Close = e.GetCloseTime().AsTime()
				}
				if sa := e.GetSearchAttributes().GetIndexedFields()["TemporalScheduledStartTime"]; sa != nil {
					var t time.Time
					if converter.GetDefaultDataConverter().FromPayload(sa, &t) == nil {
						ri.ScheduledFor = t.UTC().Format(time.RFC3339)
					}
				}
				out = append(out, ri)
			}
			token = resp.GetNextPageToken()
			if len(token) == 0 {
				break
			}
		}
		if len(out) >= want || time.Now().After(deadline) {
			return out
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (h *harness) sRuns(o sutra.ListOptions) []runInfo {
	if o.Limit == 0 {
		o.Limit = 1000
	}
	list, err := h.s.c.ListWorkflows(h.ctx, o)
	must(err, "sutra list")
	var out []runInfo
	for _, r := range list {
		ri := runInfo{ID: r.WorkflowID, RunID: r.RunID, Status: r.Status, Start: r.CreatedAt, Result: strings.Trim(string(r.Result), `"`)}
		if r.ClosedAt != nil {
			ri.Close = *r.ClosedAt
		}
		if r.ScheduledFor != nil {
			ri.ScheduledFor = r.ScheduledFor.UTC().Format(time.RFC3339)
		}
		out = append(out, ri)
	}
	return out
}

// peakOpen is the most runs that were open at the same moment.
func peakOpen(runs []runInfo) int {
	type ev struct {
		at time.Time
		d  int
	}
	var evs []ev
	for _, r := range runs {
		evs = append(evs, ev{r.Start, 1})
		end := r.Close
		if end.IsZero() {
			end = time.Now()
		}
		evs = append(evs, ev{end, -1})
	}
	sort.Slice(evs, func(i, j int) bool {
		if evs[i].at.Equal(evs[j].at) {
			return evs[i].d < evs[j].d
		}
		return evs[i].at.Before(evs[j].at)
	})
	cur, peak := 0, 0
	for _, e := range evs {
		cur += e.d
		peak = max(peak, cur)
	}
	return peak
}

func (h *harness) tResult(id, runID string, out any) error {
	ctx, cancel := context.WithTimeout(h.ctx, 60*time.Second)
	defer cancel()
	return h.t.c.GetWorkflow(ctx, id, runID).Get(ctx, out)
}

func (h *harness) sResult(id string, out any) error {
	ctx, cancel := context.WithTimeout(h.ctx, 60*time.Second)
	defer cancel()
	r, err := h.s.c.GetWorkflow(ctx, id)
	if err != nil {
		return err
	}
	return r.Get(ctx, out)
}

func countRaw(evs []Ev, raws ...string) int {
	n := 0
	for _, r := range raws {
		n += count(evs, r)
	}
	return n
}

// ---- h. Signal-With-Start ----

func (h *harness) scenarioH(s *Scenario) {
	q := h.uniq("h")
	defer h.workers(q, "h-worker")()
	tEv := func(id, runID string) []Ev { e, err := h.t.Events(h.ctx, id, runID); must(err, "t events"); return e }
	sEv := func(id, runID string) []Ev { e, err := h.s.Events(h.ctx, id, runID); must(err, "s events"); return e }
	firstTwo := func(evs []Ev) string {
		var c []string
		for _, e := range evs {
			if e.Canon != "" && e.Canon != api.EventWorkflowTaskCompleted {
				c = append(c, e.Canon)
			}
			if len(c) == 2 {
				break
			}
		}
		return strings.Join(c, " → ")
	}

	// (1) no run: starts and the signal is delivered; (2) open run: only signals.
	id := h.uniq("h1")
	in := Input{Count: 2}
	t1, s1 := h.tSWS(id, q, in, 1, "", false), h.sSWS(id, q, in, 1, "", false)
	s.eq("1. no run: error", errKind(t1.Err), errKind(s1.Err), "")
	s.eq("1. no run: started", fmt.Sprint(t1.Started), fmt.Sprint(s1.Started), "")
	// Wait until each run has finished its first workflow task, so call 2 lands in the same place.
	for _, e := range []Engine{h.t, h.s} {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			evs, err := e.Events(h.ctx, id, "")
			must(err, "events")
			if first(evs, api.EventWorkflowTaskCompleted) != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	t2, s2 := h.tSWS(id, q, in, 2, "", false), h.sSWS(id, q, in, 2, "", false)
	s.eq("2. open run: started", fmt.Sprint(t2.Started), fmt.Sprint(s2.Started), "")
	s.eq("2. open run: same run id as call 1", fmt.Sprint(t2.RunID == t1.RunID), fmt.Sprint(s2.RunID == s1.RunID), "")
	var tg, sg []int
	terr, serr := h.tResult(id, t1.RunID, &tg), h.sResult(id, &sg)
	s.eq("1+2. workflow result (signals in order)", fmt.Sprint(tg, errKind(terr)), fmt.Sprint(sg, errKind(serr)), "")
	te, se := tEv(id, t1.RunID), sEv(id, s1.RunID)
	s.eq("1. first two events (start + signal, one step)", firstTwo(te), firstTwo(se), "")
	s.eq("1+2. signal events", fmt.Sprint(count(te, "WORKFLOW_EXECUTION_SIGNALED")), fmt.Sprint(count(se, api.EventSignalReceived)), "")
	s.compareHistory(te, se)

	// (3) 30 concurrent callers on one ID.
	const n = 30
	id3 := h.uniq("h3")
	race := func(call func(v int) swsResult) (started, runs, errs int) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		ids := map[string]bool{}
		for i := 1; i <= n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := call(i)
				mu.Lock()
				defer mu.Unlock()
				if r.Err != nil {
					errs++
					return
				}
				if r.Started {
					started++
				}
				ids[r.RunID] = true
			}()
		}
		wg.Wait()
		return started, len(ids), errs
	}
	in3 := Input{Count: n}
	var tst, tri, ter, sst, sri, ser int
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		tst, tri, ter = race(func(v int) swsResult { return h.tSWS(id3, q, in3, v, "", false) })
	}()
	go func() {
		defer wg.Done()
		sst, sri, ser = race(func(v int) swsResult { return h.sSWS(id3, q, in3, v, "", false) })
	}()
	wg.Wait()
	s.eq("3. 30 callers: errors", fmt.Sprint(ter), fmt.Sprint(ser), "")
	s.eq("3. 30 callers: calls that started a run", fmt.Sprint(tst), fmt.Sprint(sst), "")
	s.eq("3. 30 callers: distinct run ids returned", fmt.Sprint(tri), fmt.Sprint(sri), "")
	tg, sg = nil, nil
	terr, serr = h.tResult(id3, "", &tg), h.sResult(id3, &sg)
	sort.Ints(tg)
	sort.Ints(sg)
	okSet := func(g []int) bool {
		if len(g) != n {
			return false
		}
		for i, v := range g {
			if v != i+1 {
				return false
			}
		}
		return true
	}
	s.check("3. every signal delivered once (1..30)", fmt.Sprintf("%d values, ok=%v %s", len(tg), okSet(tg), errKind(terr)),
		fmt.Sprintf("%d values, ok=%v %s", len(sg), okSet(sg), errKind(serr)), okSet(tg) && okSet(sg), "")
	tRuns := h.tRuns(fmt.Sprintf("WorkflowId = '%s'", id3), 1, 5*time.Second)
	sRuns := h.sRuns(sutra.ListOptions{SearchOptions: sutra.SearchOptions{IDPrefix: id3}})
	s.eq("3. runs for the workflow id", fmt.Sprint(len(tRuns)), fmt.Sprint(len(sRuns)), "")

	// (4) retry with the same request id.
	id4 := h.uniq("h4")
	req := "req-" + id4
	in4 := Input{Count: 2}
	ta, sa := h.tSWS(id4, q, in4, 7, req, false), h.sSWS(id4, q, in4, 7, req, false)
	tb, sb := h.tSWS(id4, q, in4, 7, req, false), h.sSWS(id4, q, in4, 7, req, false)
	s.eq("4. retry: error", errKind(tb.Err), errKind(sb.Err), "")
	s.eq("4. retry: same run id", fmt.Sprint(tb.RunID == ta.RunID), fmt.Sprint(sb.RunID == sa.RunID), "")
	s.add("4. retry: started flag on the retried call", fmt.Sprint(tb.Started), fmt.Sprint(sb.Started),
		verdictIf(sb.Started, map[bool]string{true: Pass, false: Expected}[tb.Started == sb.Started]), "ED18 if different: Sutra repeats the first call's answer")
	te, se = tEv(id4, ta.RunID), sEv(id4, sa.RunID)
	s.eq("4. retry: signal events in history", fmt.Sprint(count(te, "WORKFLOW_EXECUTION_SIGNALED")), fmt.Sprint(count(se, api.EventSignalReceived)), "")
	s.eq("4. retry: start events in history", fmt.Sprint(count(te, "WORKFLOW_EXECUTION_STARTED")), fmt.Sprint(count(se, api.EventWorkflowStarted)), "")
	// Finish the run with a different signal, then retry the first call again (late retry).
	h.tSWS(id4, q, in4, 8, "", false)
	h.sSWS(id4, q, in4, 8, "", false)
	terr, serr = h.tResult(id4, ta.RunID, nil), h.sResult(id4, nil)
	s.eq("4. run completed", errKind(terr), errKind(serr), "")
	tc, sc := h.tSWS(id4, q, in4, 7, req, false), h.sSWS(id4, q, in4, 7, req, false)
	s.add("4. late retry after close: run id", fmt.Sprintf("same=%v started=%v %s", tc.RunID == ta.RunID, tc.Started, errKind(tc.Err)),
		fmt.Sprintf("same=%v started=%v %s", sc.RunID == sa.RunID, sc.Started, errKind(sc.Err)),
		lateRetryVerdict(tc, ta, sc, sa), "ED19 if different")
	tRuns = h.tRuns(fmt.Sprintf("WorkflowId = '%s'", id4), 1, 5*time.Second)
	sRuns = h.sRuns(sutra.ListOptions{SearchOptions: sutra.SearchOptions{IDPrefix: id4}})
	s.add("4. runs for the workflow id after the late retry", fmt.Sprint(len(tRuns)), fmt.Sprint(len(sRuns)),
		verdictIf(len(sRuns) == 1, map[bool]string{true: Pass, false: Expected}[len(tRuns) == len(sRuns)]), "ED19 if different")
	for _, r := range tRuns {
		if r.Status == api.StatusRunning {
			_ = h.t.Terminate(h.ctx, r.ID, r.RunID, "compare done")
		}
	}

	// (5) after the run closed, REJECT_DUPLICATE.
	id5 := h.uniq("h5")
	in5 := Input{Count: 2}
	t5a, s5a := h.tSWS(id5, q, in5, 1, "", false), h.sSWS(id5, q, in5, 1, "", false)
	h.tSWS(id5, q, in5, 2, "", false)
	h.sSWS(id5, q, in5, 2, "", false)
	terr, serr = h.tResult(id5, t5a.RunID, nil), h.sResult(id5, nil)
	s.eq("5. first run completed", errKind(terr), errKind(serr), "")
	t5, s5 := h.tSWS(id5, q, in5, 3, "", true), h.sSWS(id5, q, in5, 3, "", true)
	s.eq("5. closed run + REJECT_DUPLICATE", errKind(t5.Err), errKind(s5.Err), "")
	t6, s6 := h.tSWS(id5, q, in5, 4, "", false), h.sSWS(id5, q, in5, 4, "", false)
	s.eq("5. closed run + default policy: starts new run", fmt.Sprintf("started=%v new=%v", t6.Started, t6.RunID != t5a.RunID),
		fmt.Sprintf("started=%v new=%v", s6.Started, s6.RunID != s5a.RunID), "")
	_ = h.t.Terminate(h.ctx, id5, t6.RunID, "compare done")
	_ = h.s.Terminate(h.ctx, id5, s6.RunID, "compare done")
}

func lateRetryVerdict(tc, ta, sc, sa swsResult) string {
	tSame, sSame := tc.RunID == ta.RunID, sc.RunID == sa.RunID
	if !sSame || sc.Err != nil {
		return Mismatch // Sutra promises: a retried request id returns the same run, never a new one
	}
	if tSame == sSame && tc.Started == sc.Started {
		return Pass
	}
	return Expected
}

// ---- i. workflow timeouts ----

func (h *harness) tStart(id, queue, wf string, in Input, o client.StartWorkflowOptions) string {
	o.ID, o.TaskQueue = id, queue
	r, err := h.t.c.ExecuteWorkflow(h.ctx, o, wf, in)
	must(err, "temporal start "+wf)
	return r.GetRunID()
}

func (h *harness) sStart(id, queue, wf string, in Input, o sutra.StartOptions) string {
	o.ID, o.Queue = id, queue
	r, err := h.s.c.StartWorkflow(h.ctx, o, wf, in)
	must(err, "sutra start "+wf)
	return r.RunID
}

// tTimeoutErr describes how Temporal's client reports the timeout.
func tTimeoutErr(err error) string {
	var te *temporal.TimeoutError
	if errors.As(err, &te) {
		return "TimeoutError(" + te.TimeoutType().String() + ")"
	}
	return errKind(err)
}

func sTimeoutErr(err error) string {
	var wf *sutra.WorkflowFailedError
	if errors.As(err, &wf) && wf.Err != nil {
		return wf.Status + " " + wf.Err.Type
	}
	return errKind(err)
}

// timeoutRows compares one timed-out run.
func (h *harness) timeoutRows(s *Scenario, label string, tid, sid string, deadlineFrom string, tTimeout time.Duration, sutraType string) {
	terr := h.tResult(tid, "", nil)
	serr := h.sResult(sid, nil)
	td, err := h.t.c.DescribeWorkflowExecution(h.ctx, tid, "")
	must(err, "t describe")
	sd, err := h.s.c.Describe(h.ctx, sid, "")
	must(err, "s describe")
	s.eq(label+": final status", temporalStatus[td.WorkflowExecutionInfo.GetStatus()], sd.Status, "")
	tE, sE := tTimeoutErr(terr), sTimeoutErr(serr)
	s.add(label+": error the client gets", tE, sE,
		verdictIf(strings.HasPrefix(tE, "TimeoutError(") && sE == api.StatusTimedOut+" "+sutraType, Expected), "ED16: Temporal says TimeoutError; Sutra names "+sutraType)
	tEvs, _ := h.t.Events(h.ctx, tid, td.WorkflowExecutionInfo.GetExecution().GetRunId())
	sEvs, _ := h.s.Events(h.ctx, sid, sd.RunID)
	tl, sl := tEvs[len(tEvs)-1], sEvs[len(sEvs)-1]
	s.eq(label+": close event (mapped)", tl.Canon, sl.Canon, "")
	s.add(label+": close event (raw)", tl.Raw, sl.Raw, Info, "")
	// Lateness: close event time minus the deadline.
	var tDeadline time.Time
	switch deadlineFrom {
	case "run":
		tDeadline = tEvs[0].At.Add(tTimeout)
	case "execution":
		tDeadline = h.tFirstStart(tid).Add(tTimeout)
	}
	tLate := tl.At.Sub(tDeadline)
	var sLate time.Duration
	if sd.Deadline != nil {
		sLate = sl.At.Sub(*sd.Deadline)
	}
	s.check(label+": close time − deadline", fmt.Sprintf("%.2fs", tLate.Seconds()), fmt.Sprintf("%.2fs (late_ms=%v)", sLate.Seconds(), sl.Extra["late_ms"]),
		tLate >= -100*time.Millisecond && tLate < 1500*time.Millisecond && sLate >= -100*time.Millisecond && sLate < 1500*time.Millisecond, "both must close within 1.5s after the deadline")
}

// tFirstStart is the start time of the first run of a workflow id (the execution start).
func (h *harness) tFirstStart(id string) time.Time {
	runs := h.tRuns(fmt.Sprintf("WorkflowId = '%s'", id), 1, 5*time.Second)
	first := runs[0].Start
	for _, r := range runs {
		if r.Start.Before(first) {
			first = r.Start
		}
	}
	return first
}

func (h *harness) scenarioI(s *Scenario) {
	q := h.uniq("i")
	defer h.workers(q, "i-worker")()

	// i1. run timeout.
	id := h.uniq("i1")
	h.tStart(id, q, "SleepWF", Input{SleepMS: 60000}, client.StartWorkflowOptions{WorkflowRunTimeout: time.Second})
	h.sStart(id, q, "SleepWF", Input{SleepMS: 60000}, sutra.StartOptions{RunTimeout: time.Second})
	td, err := h.t.c.DescribeWorkflowExecution(h.ctx, id, "")
	must(err, "t describe")
	sd, err := h.s.c.Describe(h.ctx, id, "")
	must(err, "s describe")
	s.eq("run timeout: shown while running", td.GetExecutionConfig().GetWorkflowRunTimeout().AsDuration().String(), sd.RunTimeout.D().String(), "")
	s.add("run timeout: deadline field", "— (derive: start + run timeout)", fmt.Sprintf("deadline %s", sd.Deadline.UTC().Format(time.RFC3339Nano)), Info, "Sutra shows the absolute deadline")
	h.timeoutRows(s, "run timeout", id, id, "run", time.Second, "WorkflowRunTimeout")

	// i2. execution timeout across continue-as-new.
	id2 := h.uniq("i2")
	h.tStart(id2, q, "LoopWF", Input{SleepMS: 300}, client.StartWorkflowOptions{WorkflowExecutionTimeout: 4 * time.Second})
	h.sStart(id2, q, "LoopWF", Input{SleepMS: 300}, sutra.StartOptions{ExecutionTimeout: 4 * time.Second})
	h.timeoutRows(s, "execution timeout", id2, id2, "execution", 4*time.Second, "WorkflowExecutionTimeout")
	tRuns := h.tRuns(fmt.Sprintf("WorkflowId = '%s'", id2), 3, 5*time.Second)
	sRuns := h.sRuns(sutra.ListOptions{SearchOptions: sutra.SearchOptions{IDPrefix: id2}})
	s.check("execution timeout: runs (continue-as-new chain)", fmt.Sprint(len(tRuns)), fmt.Sprint(len(sRuns)), len(tRuns) >= 3 && len(sRuns) >= 3,
		"both ≥ 3; exact count depends on timer speed (next row)")
	s.add("execution timeout: average run length (300ms timer + continue-as-new)", avgRun(tRuns), avgRun(sRuns), Info, "")
	// Is the same deadline carried to every run?
	tDeadlines := map[string]bool{}
	for _, r := range tRuns {
		evs, err := h.t.history(h.ctx, id2, r.RunID)
		must(err, "t history")
		if a := evs[0].GetWorkflowExecutionStartedEventAttributes(); a != nil && a.GetWorkflowExecutionExpirationTime() != nil {
			tDeadlines[a.GetWorkflowExecutionExpirationTime().AsTime().UTC().Format(time.RFC3339Nano)] = true
		}
	}
	sDeadlines := map[string]bool{}
	for _, r := range sRuns {
		d, err := h.s.c.Describe(h.ctx, id2, r.RunID)
		must(err, "s describe")
		if d.ExecutionDeadline != nil {
			sDeadlines[d.ExecutionDeadline.UTC().Format(time.RFC3339Nano)] = true
		}
	}
	s.eq("execution timeout: distinct execution deadlines across runs", fmt.Sprint(len(tDeadlines)), fmt.Sprint(len(sDeadlines)), "")

	// i3. run timeout is per run (continue-as-new gets a fresh one).
	id3 := h.uniq("i3")
	h.tStart(id3, q, "LoopWF", Input{SleepMS: 300}, client.StartWorkflowOptions{WorkflowRunTimeout: 3 * time.Second})
	h.sStart(id3, q, "LoopWF", Input{SleepMS: 300}, sutra.StartOptions{RunTimeout: 3 * time.Second})
	time.Sleep(6 * time.Second) // longer than one run timeout: only a fresh timeout per run keeps it alive
	tRuns = h.tRuns(fmt.Sprintf("WorkflowId = '%s'", id3), 3, 5*time.Second)
	sRuns = h.sRuns(sutra.ListOptions{SearchOptions: sutra.SearchOptions{IDPrefix: id3}})
	timedOut := func(rs []runInfo) int {
		n := 0
		for _, r := range rs {
			if r.Status == api.StatusTimedOut {
				n++
			}
		}
		return n
	}
	s.eq("run timeout 3s per run: timed-out runs after 6s", fmt.Sprint(timedOut(tRuns)), fmt.Sprint(timedOut(sRuns)), "")
	s.check("run timeout 3s per run: runs after 6s", fmt.Sprint(len(tRuns)), fmt.Sprint(len(sRuns)), len(tRuns) >= 3 && len(sRuns) >= 3, "both ≥ 3")
	s.add("run timeout per run: average run length", avgRun(tRuns), avgRun(sRuns), Info, "")
	_ = h.t.Terminate(h.ctx, id3, "", "compare done")
	_ = h.s.Terminate(h.ctx, id3, "", "compare done")

	// i4. child with a run timeout: the parent sees the failure.
	id4 := h.uniq("i4")
	child := id4 + "-child"
	in := Input{ChildID: child, ChildSleepMS: 60000, ChildRunTimeoutMS: 1000}
	h.tStart(id4, q, "TimeoutParentWF", in, client.StartWorkflowOptions{})
	h.sStart(id4, q, "TimeoutParentWF", in, sutra.StartOptions{})
	var tOut, sOut string
	terr, serr := h.tResult(id4, "", &tOut), h.sResult(id4, &sOut)
	s.add("child run timeout: what the parent sees", tOut+" "+errKind(terr), sOut+" "+errKind(serr),
		verdictIf(tOut == "timeout:StartToClose" && sOut == "error:WorkflowRunTimeout", Expected), "ED16: TimeoutError(StartToClose) = WorkflowRunTimeout")
	tcd, err := h.t.c.DescribeWorkflowExecution(h.ctx, child, "")
	must(err, "t child describe")
	scd, err := h.s.c.Describe(h.ctx, child, "")
	must(err, "s child describe")
	s.eq("child run timeout: child status", temporalStatus[tcd.WorkflowExecutionInfo.GetStatus()], scd.Status, "")
	te, se := h.events(&run{e: h.t, id: id4}), h.events(&run{e: h.s, id: id4})
	tch, sch := "—", "—"
	for _, e := range te {
		if strings.HasPrefix(e.Raw, "CHILD_WORKFLOW_EXECUTION_") && e.Raw != "CHILD_WORKFLOW_EXECUTION_STARTED" {
			tch = e.Raw + " → " + e.Canon
		}
	}
	for _, e := range se {
		if e.Raw == api.EventChildWorkflowFailed || e.Raw == api.EventChildWorkflowCompleted {
			sch = e.Raw + " (" + e.ErrType + ")"
		}
	}
	s.add("child run timeout: parent history event", tch, sch,
		verdictIf(strings.HasSuffix(tch, api.EventChildWorkflowFailed) && sch == api.EventChildWorkflowFailed+" (WorkflowRunTimeout)", Expected), "ED15")
	s.compareHistory(te, se)

	// i5. finishes in time.
	id5 := h.uniq("i5")
	h.tStart(id5, q, "SleepWF", Input{SleepMS: 100}, client.StartWorkflowOptions{WorkflowRunTimeout: 10 * time.Second, WorkflowExecutionTimeout: 20 * time.Second})
	h.sStart(id5, q, "SleepWF", Input{SleepMS: 100}, sutra.StartOptions{RunTimeout: 10 * time.Second, ExecutionTimeout: 20 * time.Second})
	terr, serr = h.tResult(id5, "", nil), h.sResult(id5, nil)
	s.eq("finishes in time: result", errKind(terr), errKind(serr), "")
	td, _ = h.t.c.DescribeWorkflowExecution(h.ctx, id5, "")
	sd, _ = h.s.c.Describe(h.ctx, id5, "")
	s.eq("finishes in time: status", temporalStatus[td.WorkflowExecutionInfo.GetStatus()], sd.Status, "")
}

// ---- j. schedule backfill ----

func (h *harness) scenarioJ(s *Scenario) {
	q := h.uniq("j")
	defer h.workers(q, "j-worker")()
	sched := h.uniq("j-sched")
	in := Input{SleepMS: 1000}

	// The same paused every-minute schedule on both. Temporal's action workflow ID is the
	// schedule ID, so both engines would name runs "<schedule id>-<fire time>".
	th, err := h.t.c.ScheduleClient().Create(h.ctx, client.ScheduleOptions{ID: sched, Paused: true,
		Spec:    client.ScheduleSpec{CronExpressions: []string{"* * * * *"}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action:  &client.ScheduleWorkflowAction{ID: sched, Workflow: "ReportWF", TaskQueue: q, Args: []any{in}}})
	must(err, "temporal create schedule")
	defer th.Delete(h.ctx) //nolint:errcheck
	inJSON := []byte(fmt.Sprintf(`{"sleep_ms":%d}`, in.SleepMS))
	_, err = h.s.c.CreateSchedule(h.ctx, api.Schedule{ID: sched, Paused: true, Spec: api.ScheduleSpec{Cron: "* * * * *"},
		Overlap: "SKIP", Action: api.ScheduleAction{WorkflowType: "ReportWF", Queue: q, Input: inJSON}})
	must(err, "sutra create schedule")
	defer h.s.c.DeleteSchedule(h.ctx, sched) //nolint:errcheck

	end := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
	from := end.Add(-9 * time.Minute) // fire times from..end = 10 if both ends count
	s.Notes = append(s.Notes, fmt.Sprintf("Range: %s .. %s (10 minute marks, both ends included). Temporal overlap BUFFER_ALL (one after another); Sutra max_concurrent 2. Each run sleeps 1s.",
		from.Format(time.RFC3339), end.Format(time.RFC3339)))

	p, err := h.s.c.PreviewBackfill(h.ctx, sched, api.BackfillRequest{StartAt: from, EndAt: end, MaxConcurrent: 2})
	must(err, "sutra preview")
	s.add("preview before starting", "— (no preview API)", fmt.Sprintf("total %d, will start %d, will skip %d", p.Total, p.WillStart, p.WillSkip), Info, "Sutra-only")

	must(th.Backfill(h.ctx, client.ScheduleBackfillOptions{Backfill: []client.ScheduleBackfill{{Start: from, End: end, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_BUFFER_ALL}}}), "temporal backfill")
	want := p.WillStart
	b, err := h.s.c.Backfill(h.ctx, sched, api.BackfillRequest{StartAt: from, EndAt: end, MaxConcurrent: 2, ExpectedCount: &want, RequestID: "bf1-" + sched})
	must(err, "sutra backfill")

	// Wait for both to finish.
	query := fmt.Sprintf("TemporalScheduledById = '%s'", sched)
	waitDone := func() ([]runInfo, *api.Backfill) {
		deadline := time.Now().Add(60 * time.Second)
		var tr []runInfo
		var sb *api.Backfill
		for time.Now().Before(deadline) {
			tr = h.tRuns(query, 0, 0)
			sb, err = h.s.c.GetBackfill(h.ctx, sched, b.ID)
			must(err, "sutra get backfill")
			open := 0
			for _, r := range tr {
				if r.Status == api.StatusRunning {
					open++
				}
			}
			if open == 0 && len(tr) > 0 && sb.Status == api.BackfillCompleted && sb.Open == 0 {
				time.Sleep(3 * time.Second) // buffered Temporal starts may still come
				tr2 := h.tRuns(query, 0, 0)
				if len(tr2) == len(tr) {
					return tr, sb
				}
			}
			time.Sleep(500 * time.Millisecond)
		}
		panic(fmt.Sprintf("backfills did not finish: temporal %d runs, sutra %+v", len(tr), sb))
	}
	tr, sb := waitDone()
	sr := h.sRuns(sutra.ListOptions{SearchOptions: sutra.SearchOptions{ScheduleID: sched}})
	s.eq("runs started", fmt.Sprint(len(tr)), fmt.Sprint(len(sr)), "")
	s.add("backfill record", "— (no backfill object; fire-and-forget call)", fmt.Sprintf("status %s, started %d, skipped %d", sb.Status, sb.Started, sb.Skipped), Info, "Sutra-only")

	// Workflow IDs and the fire time each run sees.
	tIDs, sIDs := map[string]bool{}, map[string]bool{}
	tFormat, sFormat := true, true
	tSees, sSees := true, true
	var tFires, sFires []string
	for _, r := range tr {
		tIDs[r.ID] = true
		var res string
		must(h.tResult(r.ID, r.RunID, &res), "temporal result")
		tFormat = tFormat && r.ID == sched+"-"+res
		tSees = tSees && res == r.ScheduledFor
		tFires = append(tFires, res)
	}
	for i, r := range sr {
		if r.Result == "" {
			d, err := h.s.c.Describe(h.ctx, r.ID, r.RunID)
			must(err, "sutra describe")
			sr[i].Result = strings.Trim(string(d.Result), `"`)
			r = sr[i]
		}
		sIDs[r.ID] = true
		sFormat = sFormat && r.ID == sched+"-"+r.Result
		sSees = sSees && r.Result == r.ScheduledFor
		sFires = append(sFires, r.Result)
	}
	sort.Strings(tFires)
	sort.Strings(sFires)
	ex := func(m map[string]bool) string {
		for k := range m {
			return k
		}
		return "—"
	}
	s.eq("workflow id format: <id>-<fire time RFC3339>", fmt.Sprint(tFormat), fmt.Sprint(sFormat), "")
	s.add("example workflow id", ex(tIDs), ex(sIDs), Info, "")
	s.eq("fire time seen in workflow = search attr / scheduled_for", fmt.Sprint(tSees), fmt.Sprint(sSees), "")
	s.eq("fire times covered", strings.Join(shortTimes(tFires), " "), strings.Join(shortTimes(sFires), " "), "")
	s.add("peak runs open at once", fmt.Sprint(peakOpen(tr)), fmt.Sprint(peakOpen(sr)),
		verdictIf(peakOpen(tr) == 1 && peakOpen(sr) <= 2 && peakOpen(sr) >= 1, Expected), "ED20: Temporal BUFFER_ALL runs one at a time; Sutra max_concurrent=2")

	// The same range a second time.
	before := len(tr)
	p2, err := h.s.c.PreviewBackfill(h.ctx, sched, api.BackfillRequest{StartAt: from, EndAt: end})
	must(err, "sutra preview 2")
	must(th.Backfill(h.ctx, client.ScheduleBackfillOptions{Backfill: []client.ScheduleBackfill{{Start: from, End: end, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_BUFFER_ALL}}}), "temporal backfill 2")
	b, err = h.s.c.Backfill(h.ctx, sched, api.BackfillRequest{StartAt: from, EndAt: end, MaxConcurrent: 2})
	must(err, "sutra backfill 2")
	time.Sleep(2 * time.Second)
	tr, sb = waitDone()
	sr = h.sRuns(sutra.ListOptions{SearchOptions: sutra.SearchOptions{ScheduleID: sched}})
	s.add("same range again: new runs", fmt.Sprint(len(tr)-before), fmt.Sprintf("%d (preview said start %d / skip %d; backfill skipped %d)", len(sr)-before, p2.WillStart, p2.WillSkip, sb.Skipped),
		verdictIf(len(sr)-before == 0 && sb.Skipped == p.WillStart, map[bool]string{true: Pass, false: Expected}[len(tr) == len(sr)]), "ED21 if different: Sutra skips fire times that already ran (skip_existing default true)")
	tIDs2 := map[string]int{}
	for _, r := range tr {
		tIDs2[r.ID]++
	}
	maxPer := 0
	for _, n := range tIDs2 {
		maxPer = max(maxPer, n)
	}
	s.add("same range again: runs per workflow id (max)", fmt.Sprint(maxPer), "1", Info, "")
	s.add("overlap policy used by backfill", "yes (BUFFER_ALL given on the request)", "no (max_concurrent instead)", Expected, "ED20")
}

func shortTimes(ts []string) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		if len(t) >= 16 {
			out[i] = t[11:16]
		} else {
			out[i] = t
		}
	}
	return out
}

// avgRun is the mean length of the closed runs of a continue-as-new chain.
func avgRun(rs []runInfo) string {
	var sum time.Duration
	n := 0
	for _, r := range rs {
		if !r.Close.IsZero() {
			sum += r.Close.Sub(r.Start)
			n++
		}
	}
	if n == 0 {
		return "—"
	}
	return fmt.Sprintf("%.2fs over %d closed runs", (sum / time.Duration(n)).Seconds(), n)
}
