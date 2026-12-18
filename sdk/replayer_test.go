package sutra

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

// sim is a tiny stand-in for the server: it runs workflow tasks through the worker's
// replay (exactly as a Worker does), applies the commands to a journal the way the
// engine does, and lets the test complete steps and send signals in between. Its
// history is the same document the export endpoint returns.
type sim struct {
	t      *testing.T
	def    workflowDef
	doc    api.HistoryDocument
	nextID int64
}

func newSim(t *testing.T, wfType string, fn workflowDef, input any) *sim {
	in, _ := json.Marshal(input)
	return &sim{t: t, def: fn, nextID: 1, doc: api.HistoryDocument{Format: api.HistoryFormat, Version: api.HistoryFormatVersion,
		Namespace: "default", Source: api.HistorySourceLive,
		Run: api.Run{WorkflowID: "wf-1", RunID: "run-1", WorkflowType: wfType, Queue: "q", Status: api.StatusRunning, Input: in}}}
}

func def[In, Out any](fn func(Context, In) (Out, error)) workflowDef {
	r := NewReplayer()
	RegisterWorkflow(r, "x", fn)
	return r.workflows["x"]
}

func (s *sim) step(seq int) *api.Step {
	for i := range s.doc.Steps {
		if s.doc.Steps[i].Seq == seq {
			return &s.doc.Steps[i]
		}
	}
	s.t.Fatalf("no step %d", seq)
	return nil
}

// task runs one workflow task and applies its commands.
func (s *sim) task() []api.Command {
	s.t.Helper()
	if s.doc.Run.Status != api.StatusRunning {
		s.t.Fatalf("run is %s", s.doc.Run.Status)
	}
	n := s.doc.Run.TaskCount + 1
	task := &api.WorkflowTask{TaskNumber: n, Run: s.doc.Run, Steps: append([]api.Step(nil), s.doc.Steps...),
		Signals: append([]api.Signal(nil), s.doc.Signals...)}
	req, failure := replay(s.def, task)
	if failure != nil {
		s.t.Fatalf("task %d failed: %+v", n, failure)
	}
	return s.apply(req, n)
}

// apply records a completed workflow task n the way the engine does.
func (s *sim) apply(req *api.CompleteWorkflowTaskRequest, n int) []api.Command {
	for _, seq := range req.SeenSteps {
		s.step(seq).SeenTask = n
	}
	for _, id := range req.SeenSignals {
		for i := range s.doc.Signals {
			if s.doc.Signals[i].ID == id {
				s.doc.Signals[i].SeenTask = n
			}
		}
	}
	for _, c := range req.Commands {
		switch c.Kind {
		case api.CmdScheduleActivity:
			s.doc.Steps = append(s.doc.Steps, api.Step{ScheduledTask: n, Seq: c.Seq, Kind: api.KindActivity, Name: c.Name, Status: api.StepScheduled, Input: c.Input})
		case api.CmdStartTimer:
			s.doc.Steps = append(s.doc.Steps, api.Step{ScheduledTask: n, Seq: c.Seq, Kind: api.KindTimer, Name: c.Name, Status: api.StepScheduled})
		case api.CmdStartChild:
			s.doc.Steps = append(s.doc.Steps, api.Step{ScheduledTask: n, Seq: c.Seq, Kind: api.KindChild, Name: c.Name, Status: api.StepStarted, Input: c.Input})
		case api.CmdRecordLocal:
			st := api.Step{ScheduledTask: n, Seq: c.Seq, Kind: api.KindLocal, Name: c.Name, Status: api.StepCompleted, Output: c.Output, Error: c.Error, SeenTask: n}
			if c.Error != nil {
				st.Status = api.StepFailed
			}
			s.doc.Steps = append(s.doc.Steps, st)
		case api.CmdConsumeSignal:
			for i := range s.doc.Signals {
				if sg := &s.doc.Signals[i]; sg.ID == c.SignalID {
					sg.ConsumedSeq = c.Seq
					id := sg.ID
					s.doc.Steps = append(s.doc.Steps, api.Step{ScheduledTask: n, Seq: c.Seq, Kind: api.KindSignal, Name: sg.Name, Status: api.StepCompleted,
						Output: sg.Payload, SignalID: id, SeenTask: n})
				}
			}
		case api.CmdCancelActivity, api.CmdCancelTimer, api.CmdCancelChild:
			s.step(c.Seq).CancelTask = n
			if st := s.step(c.Seq); !api.StepClosed(st.Status) {
				st.Status, st.Error = api.StepCanceled, &api.Error{Type: "Canceled", Message: "canceled by the workflow"}
			}
		case api.CmdSetTags:
			s.doc.Run.Tags = c.Tags
		case api.CmdSetState:
			s.doc.Run.State = c.Output
		case api.CmdSetVersion:
			if s.doc.Run.Versions == nil {
				s.doc.Run.Versions = map[string]int{}
			}
			s.doc.Run.Versions[c.Name] = c.Version
		case api.CmdCompleteWorkflow:
			s.doc.Run.Status, s.doc.Run.Result = api.StatusCompleted, c.Output
		case api.CmdFailWorkflow:
			s.doc.Run.Status, s.doc.Run.Error = api.StatusFailed, c.Error
		case api.CmdCancelWorkflow:
			s.doc.Run.Status = api.StatusCanceled
		case api.CmdContinueAsNew:
			s.doc.Run.Status = api.StatusContinuedAsNew
		}
	}
	s.doc.Run.TaskCount = n
	return req.Commands
}

func (s *sim) complete(seq int, out any) {
	b, _ := json.Marshal(out)
	st := s.step(seq)
	st.Status, st.Output = api.StepCompleted, b
}

func (s *sim) failStep(seq int, msg string) {
	st := s.step(seq)
	st.Status, st.Error = api.StepFailed, &api.Error{Type: "Boom", Message: msg}
}

func (s *sim) signal(name string, payload any) {
	b, _ := json.Marshal(payload)
	s.doc.Signals = append(s.doc.Signals, api.Signal{ID: s.nextID, Name: name, Payload: b})
	s.nextID++
}

// history returns a copy of the history as JSON round-trips it (like a fixture file).
func (s *sim) history() *api.HistoryDocument {
	b, err := json.Marshal(s.doc)
	if err != nil {
		s.t.Fatal(err)
	}
	var out api.HistoryDocument
	if err := json.Unmarshal(b, &out); err != nil {
		s.t.Fatal(err)
	}
	return &out
}

func replayWith[In, Out any](t *testing.T, doc *api.HistoryDocument, fn func(Context, In) (Out, error)) error {
	t.Helper()
	r := NewReplayer()
	RegisterWorkflow(r, doc.Run.WorkflowType, fn)
	return r.ReplayHistory(doc)
}

func wantReplayError(t *testing.T, err error, kind string, seq int, contains string) {
	t.Helper()
	var re *ReplayError
	if !errors.As(err, &re) {
		t.Fatalf("want *ReplayError %s, got %v", kind, err)
	}
	if re.Kind != kind || re.Seq != seq || !strings.Contains(re.Message, contains) {
		t.Fatalf("want %s at seq %d containing %q, got %s at seq %d: %s", kind, seq, contains, re.Kind, re.Seq, re.Message)
	}
	if re.WorkflowID == "" || re.RunID == "" || !strings.Contains(err.Error(), re.Message) {
		t.Fatalf("error should name the run and carry the message: %v", err)
	}
}

var opts = ActivityOptions{Queue: "q"}

// ---- a three-step order workflow and its variants ----

func orderV1(ctx Context, id string) (string, error) {
	a, err := ExecuteActivity[string](ctx, "Reserve", id, opts).Get(ctx)
	if err != nil {
		return "", err
	}
	if _, err := ExecuteActivity[string](ctx, "Charge", a, opts).Get(ctx); err != nil {
		return "", err
	}
	if err := Sleep(ctx, time.Hour); err != nil {
		return "", err
	}
	return ExecuteActivity[string](ctx, "Ship", a, opts).Get(ctx)
}

// completedOrder runs orderV1 to the end: 5 workflow tasks.
func completedOrder(t *testing.T) *sim {
	s := newSim(t, "Order", def(orderV1), "o-1")
	s.task()
	s.complete(1, "r")
	s.task()
	s.complete(2, "c")
	s.task()
	s.complete(3, struct{}{})
	s.task()
	s.complete(4, "shipped")
	s.task()
	if s.doc.Run.Status != api.StatusCompleted {
		t.Fatalf("sim: want COMPLETED, got %s", s.doc.Run.Status)
	}
	return s
}

func TestReplaySameCodePasses(t *testing.T) {
	if err := replayWith(t, completedOrder(t).history(), orderV1); err != nil {
		t.Fatal(err)
	}
}

func TestReplayRenamedActivityIsMismatch(t *testing.T) {
	v2 := func(ctx Context, id string) (string, error) {
		a, _ := ExecuteActivity[string](ctx, "Reserve", id, opts).Get(ctx)
		ExecuteActivity[string](ctx, "ChargeCard", a, opts).Get(ctx) //nolint:errcheck
		return "", nil
	}
	err := replayWith(t, completedOrder(t).history(), v2)
	wantReplayError(t, err, ReplayMismatch, 2, `step 2: journal has activity "Charge" but code now calls activity "ChargeCard"`)
}

func TestReplayActivityReplacedBySleepIsMismatch(t *testing.T) {
	v2 := func(ctx Context, id string) (string, error) {
		ExecuteActivity[string](ctx, "Reserve", id, opts).Get(ctx) //nolint:errcheck
		Sleep(ctx, time.Minute)                                    //nolint:errcheck
		return "", nil
	}
	err := replayWith(t, completedOrder(t).history(), v2)
	wantReplayError(t, err, ReplayMismatch, 2, `journal has activity "Charge" but code now calls timer "timer"`)
}

func TestReplayExtraStepAfterHistoryEnds(t *testing.T) {
	v2 := func(ctx Context, id string) (string, error) {
		out, err := orderV1(ctx, id)
		if err != nil {
			return "", err
		}
		ExecuteActivity[string](ctx, "Notify", out, opts).Get(ctx) //nolint:errcheck
		return out, nil
	}
	err := replayWith(t, completedOrder(t).history(), v2)
	wantReplayError(t, err, ReplayExtraStep, 5, `step 5: journal has no step but code now calls activity "Notify"`)
}

func TestReplayMissingStep(t *testing.T) {
	v2 := func(ctx Context, id string) (string, error) { // Ship removed
		a, _ := ExecuteActivity[string](ctx, "Reserve", id, opts).Get(ctx)
		ExecuteActivity[string](ctx, "Charge", a, opts).Get(ctx) //nolint:errcheck
		Sleep(ctx, time.Hour)                                    //nolint:errcheck
		return "done", nil
	}
	err := replayWith(t, completedOrder(t).history(), v2)
	wantReplayError(t, err, ReplayMissingStep, 4, `step 4: journal has activity "Ship" but code did not call it (the workflow returned first)`)
}

func TestReplayDifferentOutcome(t *testing.T) {
	v2 := func(ctx Context, id string) (string, error) {
		if _, err := orderV1(ctx, id); err != nil {
			return "", err
		}
		return "", NewNonRetryableError("Nope", "refuse")
	}
	err := replayWith(t, completedOrder(t).history(), v2)
	wantReplayError(t, err, ReplayOutcome, 0, "the run ended with status COMPLETED but the code now fails")
}

func TestReplayOpenRunWaitingPasses(t *testing.T) {
	s := newSim(t, "Order", def(orderV1), "o-1")
	s.task()
	s.complete(1, "r")
	s.task() // Charge scheduled, not finished: the run waits here
	if err := replayWith(t, s.history(), orderV1); err != nil {
		t.Fatal(err)
	}
	// A result that arrived after the last task is hidden: no task showed it yet.
	s.complete(2, "c")
	if err := replayWith(t, s.history(), orderV1); err != nil {
		t.Fatalf("closed-but-unseen step: %v", err)
	}
	// A changed step before the end still fails on an open run.
	v2 := func(ctx Context, id string) (string, error) {
		ExecuteActivity[string](ctx, "Reserve", id, opts).Get(ctx) //nolint:errcheck
		return ExecuteActivity[string](ctx, "Refund", id, opts).Get(ctx)
	}
	wantReplayError(t, replayWith(t, s.history(), v2), ReplayMismatch, 2, `journal has activity "Charge" but code now calls activity "Refund"`)
}

func TestReplayOpenRunCodeFinishesEarly(t *testing.T) {
	s := newSim(t, "Order", def(orderV1), "o-1")
	s.task()
	v2 := func(ctx Context, id string) (string, error) {
		ExecuteActivity[string](ctx, "Reserve", id, opts) // no longer waits for it
		return "early", nil
	}
	wantReplayError(t, replayWith(t, s.history(), v2), ReplayOutcome, 0, "status RUNNING but the code now completes")
}

func TestReplayNothingRecordedPasses(t *testing.T) {
	s := newSim(t, "Order", def(orderV1), "o-1") // started, no task finished yet
	if err := replayWith(t, s.history(), func(ctx Context, _ string) (int, error) { panic("never runs") }); err != nil {
		t.Fatal(err)
	}
}

func TestReplayPanicAndUnknownTypeAndBadFormat(t *testing.T) {
	h := completedOrder(t).history()
	err := replayWith(t, h, func(ctx Context, _ string) (string, error) { panic("boom") })
	wantReplayError(t, err, ReplayPanic, 0, "workflow code panicked: boom")

	r := NewReplayer()
	RegisterWorkflow(r, "Other", orderV1)
	wantReplayError(t, r.ReplayHistory(h), ReplayUnknownType, 0, `workflow type "Order" is not registered`)

	h.Version = 99
	wantReplayError(t, replayWith(t, h, orderV1), ReplayBadHistory, 0, "update the SDK")
}

func TestReplayFailedActivityAndFailedRun(t *testing.T) {
	s := newSim(t, "Order", def(orderV1), "o-1")
	s.task()
	s.failStep(1, "out of stock")
	s.task()
	if s.doc.Run.Status != api.StatusFailed {
		t.Fatalf("want FAILED, got %s", s.doc.Run.Status)
	}
	if err := replayWith(t, s.history(), orderV1); err != nil {
		t.Fatal(err)
	}
	ignoreErr := func(ctx Context, id string) (string, error) {
		ExecuteActivity[string](ctx, "Reserve", id, opts).Get(ctx) //nolint:errcheck
		return "ok", nil
	}
	wantReplayError(t, replayWith(t, s.history(), ignoreErr), ReplayOutcome, 0, "status FAILED but the code now completes")
}

// ---- versioning ----

func TestReplayGetVersion(t *testing.T) {
	h := completedOrder(t).history() // made by code without GetVersion
	// New code guards the change: old runs keep the old path.
	guarded := func(ctx Context, id string) (string, error) {
		a, _ := ExecuteActivity[string](ctx, "Reserve", id, opts).Get(ctx)
		if GetVersion(ctx, "charge-card", DefaultVersion, 1) == 1 {
			ExecuteActivity[string](ctx, "ChargeCard", a, opts).Get(ctx) //nolint:errcheck
		} else {
			ExecuteActivity[string](ctx, "Charge", a, opts).Get(ctx) //nolint:errcheck
		}
		Sleep(ctx, time.Hour)                             //nolint:errcheck
		v := GetVersion(ctx, "notify", DefaultVersion, 1) // added after the last step: a closed run never got here
		out, err := ExecuteActivity[string](ctx, "Ship", a, opts).Get(ctx)
		if v == 1 {
			ExecuteActivity[string](ctx, "Notify", out, opts).Get(ctx) //nolint:errcheck
		}
		return out, err
	}
	if err := replayWith(t, h, guarded); err != nil {
		t.Fatalf("guarded change should replay: %v", err)
	}
	// Removing the old path while old runs exist is caught.
	removed := func(ctx Context, id string) (string, error) {
		GetVersion(ctx, "charge-card", 1, 1)
		return "", nil
	}
	wantReplayError(t, replayWith(t, h, removed), ReplayMismatch, 0, `run predates change "charge-card"`)

	// A run that recorded version 1 needs code that still supports 1.
	s := newSim(t, "V", def(guarded), "o")
	s.task()
	s.complete(1, "r")
	s.task()
	if s.doc.Run.Versions["charge-card"] != 1 {
		t.Fatalf("want version recorded, got %v", s.doc.Run.Versions)
	}
	if err := replayWith(t, s.history(), guarded); err != nil {
		t.Fatal(err)
	}
	v3 := func(ctx Context, id string) (string, error) {
		ExecuteActivity[string](ctx, "Reserve", id, opts).Get(ctx) //nolint:errcheck
		GetVersion(ctx, "charge-card", 2, 2)
		return "", nil
	}
	wantReplayError(t, replayWith(t, s.history(), v3), ReplayMismatch, 0, `version 1 of "charge-card" is no longer supported`)
}

// ---- Select, timers, signals, Go, children, continue-as-new, cancel ----

func approval(ctx Context, _ struct{}) (string, error) {
	var decision string
	timedOut := false
	tctx, cancelTimer := WithCancel(ctx)
	NewSelector(ctx).
		AddReceive(GetSignalChannel(ctx, "decision"), func(ch SignalChannel) { ch.Receive(ctx, &decision); cancelTimer() }).
		AddFuture(NewTimer(tctx, 24*time.Hour), func() { timedOut = true }).
		Select(ctx)
	if timedOut {
		return "expired", nil
	}
	return ExecuteActivity[string](ctx, "Apply", decision, opts).Get(ctx)
}

func TestReplaySelectSignalAndCanceledTimer(t *testing.T) {
	s := newSim(t, "Approval", def(approval), struct{}{})
	s.task() // timer scheduled
	s.signal("decision", "yes")
	s.task() // signal wins, timer canceled, Apply scheduled
	if st := s.step(1); st.Status != api.StepCanceled {
		t.Fatalf("timer should be canceled, got %+v", st)
	}
	s.complete(3, "applied")
	s.task()
	if err := replayWith(t, s.history(), approval); err != nil {
		t.Fatal(err)
	}
	// The other branch: the timer fires first.
	s2 := newSim(t, "Approval", def(approval), struct{}{})
	s2.task()
	s2.complete(1, struct{}{})
	s2.task()
	if s2.doc.Run.Status != api.StatusCompleted {
		t.Fatalf("want completed, got %s", s2.doc.Run.Status)
	}
	if err := replayWith(t, s2.history(), approval); err != nil {
		t.Fatal(err)
	}
	// Swapping what the timer branch does is caught on the history that took it.
	changed := func(ctx Context, _ struct{}) (string, error) {
		NewSelector(ctx).
			AddReceive(GetSignalChannel(ctx, "decision"), func(ch SignalChannel) { ch.Receive(ctx, nil) }).
			AddFuture(NewTimer(ctx, 24*time.Hour), func() {}).
			Select(ctx)
		return ExecuteActivity[string](ctx, "Escalate", nil, opts).Get(ctx)
	}
	wantReplayError(t, replayWith(t, s2.history(), changed), ReplayExtraStep, 2, `code now calls activity "Escalate"`)
}

func TestReplaySignalsInOrder(t *testing.T) {
	wf := func(ctx Context, _ struct{}) ([]int, error) {
		var got []int
		ch := GetSignalChannel(ctx, "add")
		for len(got) < 3 {
			var v int
			ch.Receive(ctx, &v)
			got = append(got, v)
			ExecuteActivity[int](ctx, "Record", v, opts).Get(ctx) //nolint:errcheck
		}
		return got, nil
	}
	s := newSim(t, "Sig", def(wf), struct{}{})
	s.task()
	s.signal("add", 1)
	s.signal("add", 2)
	s.task()
	s.complete(2, 1)
	s.task()
	s.complete(4, 2)
	s.signal("add", 3)
	s.task()
	s.complete(6, 3)
	s.task()
	if s.doc.Run.Status != api.StatusCompleted || string(s.doc.Run.Result) != "[1,2,3]" {
		t.Fatalf("sim: %s %s", s.doc.Run.Status, s.doc.Run.Result)
	}
	if err := replayWith(t, s.history(), wf); err != nil {
		t.Fatal(err)
	}
	// Receiving two signals before the first activity changes the journal order.
	batched := func(ctx Context, _ struct{}) ([]int, error) {
		ch := GetSignalChannel(ctx, "add")
		var a, b int
		ch.Receive(ctx, &a)
		ch.Receive(ctx, &b)
		return nil, nil
	}
	wantReplayError(t, replayWith(t, s.history(), batched), ReplayMismatch, 2, `journal has activity "Record" but code now calls signal "add"`)
}

func TestReplayGoOrdering(t *testing.T) {
	wf := func(ctx Context, _ struct{}) (int, error) {
		done := 0
		for _, name := range []string{"A", "B"} {
			Go(ctx, func(ctx Context) {
				ExecuteActivity[string](ctx, name+"1", nil, opts).Get(ctx) //nolint:errcheck
				ExecuteActivity[string](ctx, name+"2", nil, opts).Get(ctx) //nolint:errcheck
				done++
			})
		}
		Await(ctx, func() bool { return done == 2 })
		return done, nil
	}
	s := newSim(t, "Go", def(wf), struct{}{})
	s.task() // A1=1, B1=2
	s.complete(2, "b")
	s.task() // B2=3
	s.complete(1, "a")
	s.complete(3, "b")
	s.task() // A2=4
	s.complete(4, "a")
	s.task()
	if s.doc.Run.Status != api.StatusCompleted {
		t.Fatalf("sim: %s", s.doc.Run.Status)
	}
	if err := replayWith(t, s.history(), wf); err != nil {
		t.Fatal(err)
	}
	swapped := func(ctx Context, _ struct{}) (int, error) {
		for _, name := range []string{"B", "A"} {
			Go(ctx, func(ctx Context) { ExecuteActivity[string](ctx, name+"1", nil, opts).Get(ctx) }) //nolint:errcheck
		}
		Await(ctx, func() bool { return false })
		return 0, nil
	}
	wantReplayError(t, replayWith(t, s.history(), swapped), ReplayMismatch, 1, `journal has activity "A1" but code now calls activity "B1"`)
}

func TestReplayChildWorkflowAndContinueAsNew(t *testing.T) {
	wf := func(ctx Context, n int) (int, error) {
		v, err := ExecuteChildWorkflow[int](ctx, ChildOptions{ID: "child"}, "Child", n).Get(ctx)
		if err != nil {
			return 0, err
		}
		if n < 3 {
			return 0, NewContinueAsNewError(ctx, n+1)
		}
		return v, nil
	}
	s := newSim(t, "Loop", def(wf), 1)
	s.task()
	s.complete(1, 10)
	s.task()
	if s.doc.Run.Status != api.StatusContinuedAsNew {
		t.Fatalf("sim: %s", s.doc.Run.Status)
	}
	if err := replayWith(t, s.history(), wf); err != nil {
		t.Fatal(err)
	}
	renamed := func(ctx Context, n int) (int, error) {
		return ExecuteChildWorkflow[int](ctx, ChildOptions{ID: "child"}, "ChildV2", n).Get(ctx)
	}
	wantReplayError(t, replayWith(t, s.history(), renamed), ReplayMismatch, 1, `journal has child "Child" but code now calls child "ChildV2"`)
	noCAN := func(ctx Context, n int) (int, error) {
		return ExecuteChildWorkflow[int](ctx, ChildOptions{ID: "child"}, "Child", n).Get(ctx)
	}
	wantReplayError(t, replayWith(t, s.history(), noCAN), ReplayOutcome, 0, "status CONTINUED_AS_NEW but the code now completes")
}

func TestReplayCanceledRunAndTerminatedRun(t *testing.T) {
	wf := func(ctx Context, _ struct{}) (string, error) {
		if err := Sleep(ctx, time.Hour); err != nil {
			dctx := NewDisconnectedContext(ctx)
			ExecuteActivity[string](dctx, "Cleanup", nil, opts).Get(dctx) //nolint:errcheck
			return "", err
		}
		return "slept", nil
	}
	s := newSim(t, "Cancel", def(wf), struct{}{})
	s.task()
	s.doc.Signals = append(s.doc.Signals, api.Signal{ID: 99, Name: api.CancelSignal, Payload: json.RawMessage(`"stop"`)})
	s.task() // timer canceled, Cleanup scheduled
	s.complete(2, "ok")
	s.task()
	if s.doc.Run.Status != api.StatusCanceled {
		t.Fatalf("sim: %s", s.doc.Run.Status)
	}
	if err := replayWith(t, s.history(), wf); err != nil {
		t.Fatal(err)
	}
	// A terminated run ended while waiting: the code must still be waiting there.
	s2 := newSim(t, "Cancel", def(wf), struct{}{})
	s2.task()
	s2.doc.Run.Status = api.StatusTerminated
	if err := replayWith(t, s2.history(), wf); err != nil {
		t.Fatal(err)
	}
}

func TestReplayNowUUIDAndRunAreReadFromHistory(t *testing.T) {
	calls := 0
	wf := func(ctx Context, _ struct{}) (string, error) {
		calls++
		id := NewUUID(ctx)
		at := Now(ctx)
		v, err := Run(ctx, "lookup", func() (int, error) { return 7, nil })
		return id + at.String() + string(rune('0'+v)), err
	}
	s := newSim(t, "Local", def(wf), struct{}{})
	s.task()
	if s.doc.Run.Status != api.StatusCompleted {
		t.Fatalf("sim: %s", s.doc.Run.Status)
	}
	h := s.history()
	panicky := func(ctx Context, _ struct{}) (string, error) {
		NewUUID(ctx)
		Now(ctx)
		Run(ctx, "lookup", func() (int, error) { panic("local step must not run again on replay") }) //nolint:errcheck
		return "", nil
	}
	if err := replayWith(t, h, panicky); err != nil {
		t.Fatal(err)
	}
}

// ---- files and folders ----

func TestReplayHistoryDirAndFile(t *testing.T) {
	dir := t.TempDir()
	r := NewReplayer()
	RegisterWorkflow(r, "Order", orderV1)
	if err := r.ReplayHistoryDir(dir); err == nil || !strings.Contains(err.Error(), "no *.json histories") {
		t.Fatalf("empty dir must fail, got %v", err)
	}
	good := completedOrder(t).history()
	b, _ := json.MarshalIndent(good, "", "  ")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "Order"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "Order", "good.json"), b, 0o644))
	must(r.ReplayHistoryDir(dir))

	bad := good
	bad.Steps = append([]api.Step(nil), good.Steps...)
	bad.Steps[1].Name = "Refund"
	b, _ = json.Marshal(bad)
	badPath := filepath.Join(dir, "Order", "bad.json")
	must(os.WriteFile(badPath, b, 0o644))
	must(os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{"), 0o644))
	err := r.ReplayHistoryDir(dir)
	if err == nil || !strings.Contains(err.Error(), badPath) || !strings.Contains(err.Error(), `journal has activity "Refund" but code now calls activity "Charge"`) ||
		!strings.Contains(err.Error(), "decode history") {
		t.Fatalf("want both failures named, got %v", err)
	}
	var re *ReplayError
	if !errors.As(r.ReplayHistoryFile(badPath), &re) || re.File != badPath {
		t.Fatalf("ReplayHistoryFile should set File, got %+v", re)
	}
}

// The worker and the replayer run the same engine: the same mismatch gives the same
// words in the BLOCKED task error and in the replay error.
func TestReplayErrorMatchesBlockedTaskError(t *testing.T) {
	h := completedOrder(t).history()
	v2 := func(ctx Context, id string) (string, error) {
		ExecuteActivity[string](ctx, "Reserve", id, opts).Get(ctx) //nolint:errcheck
		return ExecuteActivity[string](ctx, "Refund", id, opts).Get(ctx)
	}
	w := &Worker{workflows: map[string]workflowDef{}}
	RegisterWorkflow(w, "Order", v2)
	task := &api.WorkflowTask{TaskNumber: h.Run.TaskCount + 1, Run: h.Run, Steps: h.Steps, Signals: h.Signals}
	_, failure := replay(w.workflows["Order"], task)
	if failure == nil || failure.Type != "NonDeterminism" {
		t.Fatalf("want NonDeterminism from the worker, got %+v", failure)
	}
	err := replayWith(t, h, v2)
	var re *ReplayError
	if !errors.As(err, &re) || !strings.HasSuffix(failure.Message, re.Message) {
		t.Fatalf("worker says %q, replayer says %v", failure.Message, err)
	}
}

// A replacement worker may run a build with different progress labels.
// Replaying an already committed task must not republish those labels.
func TestReplayPreservesCommittedProgress(t *testing.T) {
	build := func(label string) workflowDef {
		return def(func(ctx Context, _ int) (string, error) {
			SetTags(ctx, map[string]any{"stage": label})
			SetState(ctx, label)
			var approved bool
			GetSignalChannel(ctx, "approval").Receive(ctx, &approved)
			SetTags(ctx, map[string]any{"stage": "shipping"})
			SetState(ctx, "shipping")
			return "done", nil
		})
	}
	s := newSim(t, "order", build("waiting"), 0)
	s.task()
	s.def = build("awaiting approval")
	// An unrelated signal schedules a new task but leaves approval pending.
	s.signal("other", true)
	for _, c := range s.task() {
		if c.Kind == api.CmdSetTags || c.Kind == api.CmdSetState {
			t.Errorf("replay republished historical progress: %s", c.Kind)
		}
	}
	if s.doc.Run.Tags["stage"] != "waiting" || string(s.doc.Run.State) != `"waiting"` {
		t.Error("replay changed the last committed progress")
	}
	s.signal("approval", true)
	// Lose the first worker after it processes approval but before commit.
	// A new worker must reproduce the same commands from durable data alone.
	n := s.doc.Run.TaskCount + 1
	attempt := func(number int) *api.CompleteWorkflowTaskRequest {
		t.Helper()
		doc := s.history()
		req, failure := replay(s.def, &api.WorkflowTask{
			TaskNumber: n, Attempt: number, Run: doc.Run, Steps: doc.Steps, Signals: doc.Signals,
		})
		if failure != nil {
			t.Fatalf("attempt %d: %v", number, failure)
		}
		return req
	}
	first, retry := attempt(1), attempt(2)
	if !reflect.DeepEqual(first, retry) {
		t.Fatalf("retry changed completion: first=%+v retry=%+v", first, retry)
	}
	s.apply(retry, n)
	if s.doc.Run.Tags["stage"] != "shipping" || string(s.doc.Run.State) != `"shipping"` {
		t.Error("live progress was not published")
	}
}
