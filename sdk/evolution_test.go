package sutra

import (
	"strings"
	"testing"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestVersionAroundUnrecordedWait(t *testing.T) {
	wait := func(ctx Context) { GetSignalChannel(ctx, "go").Receive(ctx, nil) }
	s := newSim(t, "Gate", def(func(ctx Context, _ int) (int, error) { wait(ctx); return 0, nil }), 0)
	s.task()
	v2 := func(ctx Context, _ int) (int, error) {
		if GetVersion(ctx, "before", DefaultVersion, 1) != DefaultVersion {
			panic("upgraded an old task")
		}
		wait(ctx)
		return GetVersion(ctx, "after", DefaultVersion, 2), nil
	}
	if err := replayWith(t, s.history(), v2); err != nil {
		t.Fatal(err)
	}
	s.def = def(v2)
	s.signal("go", nil)
	s.task()
	if len(s.doc.Run.Versions) != 1 || s.doc.Run.Versions["after"] != 2 || string(s.doc.Run.Result) != "2" {
		t.Fatalf("wrong decisions: %+v", s.doc.Run)
	}
	if err := replayWith(t, s.history(), v2); err != nil {
		t.Fatal(err)
	}
}

func TestLiveAndOfflineRejectHistoricalChanges(t *testing.T) {
	activity := func(ctx Context, name string) { _, _ = ExecuteActivity[string](ctx, name, nil, opts).Get(ctx) }
	version := func(mode string) func(Context, int) (string, error) {
		return func(ctx Context, _ int) (string, error) {
			if mode == "moved" {
				a := ExecuteActivity[string](ctx, "A", nil, opts)
				b := ExecuteActivity[string](ctx, "B", nil, opts)
				_, _ = a.Get(ctx)
				_, _ = b.Get(ctx)
			} else {
				activity(ctx, "A")
				if mode == "removed" {
					return "bad", nil
				}
				if mode == "stalled" {
					GetSignalChannel(ctx, "other").Receive(ctx, nil)
				}
				activity(ctx, "B")
			}
			switch mode {
			case "early":
				return "bad", nil
			case "extra":
				activity(ctx, "C")
			case "inline":
				_, _ = Run(ctx, "C", func() (int, error) { panic("must not execute") })
			}
			GetSignalChannel(ctx, "go").Receive(ctx, nil)
			return "ok", nil
		}
	}
	s := newSim(t, "Order", def(version("original")), 0)
	s.task()
	s.complete(1, "A")
	s.task()
	s.complete(2, "B")
	s.task()
	for _, tc := range []struct {
		mode, kind string
		seq        int
	}{
		{"removed", ReplayMissingStep, 2}, {"stalled", ReplayMissingStep, 2}, {"early", ReplayOutcome, 0},
		{"extra", ReplayExtraStep, 3}, {"inline", ReplayExtraStep, 3}, {"moved", ReplayMismatch, 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			fn := version(tc.mode)
			h := s.history()
			wantReplayError(t, replayWith(t, h, fn), tc.kind, tc.seq, "")
			task := taskFromHistory(h)
			task.TaskNumber++
			task.Signals = append(task.Signals, api.Signal{ID: 1, Name: "go"})
			req, failure := replay(def(fn), task)
			if req != nil || failure == nil || failure.Type != "NonDeterminism" {
				t.Fatalf("accepted change: %+v %+v", req, failure)
			}
		})
	}
	// Old exports lack scheduled_task. Check both successful and invalid replays.
	h := s.history()
	for i := range h.Steps {
		h.Steps[i].ScheduledTask = 0
	}
	if err := replayWith(t, h, version("original")); err != nil {
		t.Fatal(err)
	}
	wantReplayError(t, replayWith(t, h, version("removed")), ReplayMissingStep, 2, "")
}

func TestReplayTaskMetadata(t *testing.T) {
	fn := func(ctx Context, _ int) ([4]int, error) {
		first := GetWorkflowInfo(ctx)
		GetSignalChannel(ctx, "go").Receive(ctx, nil)
		last := GetWorkflowInfo(ctx)
		return [4]int{first.TaskNumber, first.TaskAttempt, last.TaskNumber, last.TaskAttempt}, nil
	}
	s := newSim(t, "Info", def(fn), 0)
	first := &api.WorkflowTask{TaskNumber: 1, Attempt: 3, Run: s.doc.Run}
	req, out, bad := replayKeep(s.def, first, true)
	if bad != nil || out == nil {
		t.Fatal(bad)
	}
	defer out.env.disp.close()
	s.apply(req, 1)
	s.doc.Run.ReplayAttempts = map[int]int{1: 3}
	s.signal("go", nil)
	next := &api.WorkflowTask{TaskNumber: 2, Attempt: 2, Run: s.doc.Run, Signals: s.doc.Signals}
	full, bad := replay(s.def, next)
	if bad != nil {
		t.Fatal(bad)
	}
	next.Partial = true
	cached, bad := (&cachedRun{out: out}).continueTask(next)
	if bad != nil {
		t.Fatal(bad)
	}
	for _, r := range []*api.CompleteWorkflowTaskRequest{full, cached} {
		if got := string(r.Commands[len(r.Commands)-1].Output); got != "[1,3,2,2]" {
			t.Fatalf("metadata = %s", got)
		}
	}
}

func TestBuildQueue(t *testing.T) {
	if q, err := BuildQueue("payments", "v1.3"); err != nil || q != "payments@v1.3" {
		t.Fatal(q, err)
	}
	for _, pair := range [][2]string{{"", "v1"}, {"a", " "}, {"a@b", "c"}, {"a", "b@c"}, {"a", "b/c"}, {"q", strings.Repeat("x", 511)}} {
		if _, err := BuildQueue(pair[0], pair[1]); err == nil {
			t.Fatal(pair)
		}
	}
}

func TestReplayPendingChildCancellation(t *testing.T) {
	fn := func(ctx Context, _ int) (string, error) {
		child, cancel := WithCancel(ctx)
		ExecuteChildWorkflow[string](child, ChildOptions{ID: "child"}, "Child", nil)
		cancel()
		GetSignalChannel(ctx, "go").Receive(ctx, nil)
		return "done", nil
	}
	for _, tc := range []struct {
		name               string
		scheduled          int
		requested, blocked bool
	}{
		{"legacy", 0, false, false}, {"recorded", 1, true, false}, {"new cancellation", 1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := &api.WorkflowTask{TaskNumber: 2, Steps: []api.Step{{Seq: 1, Kind: api.KindChild, Name: "Child", ScheduledTask: tc.scheduled, Status: api.StepStarted, CancelRequested: tc.requested}}, Signals: []api.Signal{{ID: 1, Name: "go"}}}
			req, bad := replay(def(fn), task)
			if tc.blocked {
				if bad == nil || bad.Type != "NonDeterminism" {
					t.Fatalf("unexpected replay: %+v %v", req, bad)
				}
				return
			}
			if bad != nil || len(req.Commands) != 2 || req.Commands[0].Kind != api.CmdConsumeSignal || req.Commands[1].Kind != api.CmdCompleteWorkflow {
				t.Fatalf("repeated cancellation: %+v %v", req, bad)
			}
		})
	}
}

func TestGetVersionBoundsAndRepeatedCalls(t *testing.T) {
	for _, tc := range []struct {
		name     string
		min, max int
		versions map[string]int
	}{
		{"inverted", 2, 1, nil}, {"invalid minimum", -2, 1, nil},
		{"retired marker", 1, 2, map[string]int{"gate": 0}},
		{"future marker", DefaultVersion, 1, map[string]int{"gate": 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := func(ctx Context, _ int) (int, error) { return GetVersion(ctx, "gate", tc.min, tc.max), nil }
			_, bad := replay(def(fn), &api.WorkflowTask{TaskNumber: 1, Run: api.Run{Versions: tc.versions}})
			if bad == nil || bad.Type != "NonDeterminism" {
				t.Fatalf("expected incompatible range: %v", bad)
			}
		})
	}
	fn := func(ctx Context, _ int) (int, error) {
		GetVersion(ctx, "gate", DefaultVersion, 0)
		return GetVersion(ctx, "gate", DefaultVersion, 2), nil
	}
	s := newSim(t, "Gate", def(fn), 0)
	cmds := s.task()
	if len(cmds) != 2 || cmds[0].Kind != api.CmdSetVersion || cmds[0].Version != 0 || string(s.doc.Run.Result) != "0" {
		t.Fatalf("expected one marker for version zero: %+v", cmds)
	}
}
