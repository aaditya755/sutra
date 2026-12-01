package sutra

import (
	"encoding/json"
	"testing"

	"github.com/debrajrout/sutra/sdk/api"
)

// Two branches; the fast branch's results arrive before the slow branch's.
// Replay must rebuild the same order the code saw, so the next command gets seq 4
// (not a clash with the journal) — the bug ordered replay fixes.
func TestReplayFollowsOriginalTaskOrder(t *testing.T) {
	wf := func(ctx Context, _ struct{}) (string, error) {
		opts := ActivityOptions{Queue: "q"}
		done := 0
		Go(ctx, func(ctx Context) {
			ExecuteActivity[string](ctx, "A1", nil, opts).Get(ctx) //nolint:errcheck
			ExecuteActivity[string](ctx, "A2", nil, opts).Get(ctx) //nolint:errcheck
			done++
		})
		Go(ctx, func(ctx Context) {
			ExecuteActivity[string](ctx, "B1", nil, opts).Get(ctx) //nolint:errcheck
			ExecuteActivity[string](ctx, "B2", nil, opts).Get(ctx) //nolint:errcheck
			done++
		})
		Await(ctx, func() bool { return done == 2 })
		return "ok", nil
	}
	w := &Worker{workflows: map[string]workflowDef{}}
	RegisterWorkflow(w, "wf", wf)
	ok := json.RawMessage(`"x"`)
	task := &api.WorkflowTask{TaskNumber: 4, Run: api.Run{WorkflowType: "wf", Queue: "q"}, Steps: []api.Step{
		{Seq: 1, Kind: api.KindActivity, Name: "A1", Status: api.StepCompleted, Output: ok}, // seen now (task 4)
		{Seq: 2, Kind: api.KindActivity, Name: "B1", Status: api.StepCompleted, Output: ok, SeenTask: 2},
		{Seq: 3, Kind: api.KindActivity, Name: "B2", Status: api.StepCompleted, Output: ok, SeenTask: 3},
	}}
	req, failure := replay(w.workflows["wf"], task)
	if failure != nil {
		t.Fatalf("replay failed: %+v", failure)
	}
	if len(req.Commands) != 1 || req.Commands[0].Kind != api.CmdScheduleActivity || req.Commands[0].Seq != 4 || req.Commands[0].Name != "A2" {
		t.Fatalf("want one command: schedule A2 at seq 4, got %+v", req.Commands)
	}
	if len(req.SeenSteps) != 1 || req.SeenSteps[0] != 1 {
		t.Fatalf("this task should report seq 1 as newly seen, got %v", req.SeenSteps)
	}
}

// Code that no longer matches the journal is reported as NonDeterminism, not a crash.
func TestReplayDetectsMismatch(t *testing.T) {
	w := &Worker{workflows: map[string]workflowDef{}}
	RegisterWorkflow(w, "wf", func(ctx Context, _ struct{}) (string, error) {
		Sleep(ctx, 1) //nolint:errcheck
		return "", nil
	})
	task := &api.WorkflowTask{TaskNumber: 2, Run: api.Run{WorkflowType: "wf"}, Steps: []api.Step{
		{Seq: 1, Kind: api.KindActivity, Name: "Old", Status: api.StepScheduled},
	}}
	_, failure := replay(w.workflows["wf"], task)
	if failure == nil || failure.Type != "NonDeterminism" {
		t.Fatalf("want NonDeterminism, got %+v", failure)
	}
}

func TestReplaySignalsRespectVisibilityAndQueueOrder(t *testing.T) {
	w := &Worker{workflows: map[string]workflowDef{}}
	RegisterWorkflow(w, "wf", func(ctx Context, _ struct{}) ([5]int, error) {
		var received [5]int
		advance := GetSignalChannel(ctx, "advance")
		advance.Receive(ctx, &received[0])
		receive := func(ch SignalChannel) { ch.Receive(ctx, &received[1]) }
		NewSelector(ctx).AddReceive(advance, receive).AddReceive(GetSignalChannel(ctx, "other"), receive).Select(ctx)
		for i := 2; i < len(received); i++ {
			advance.Receive(ctx, &received[i])
		}
		return received, nil
	})
	task := &api.WorkflowTask{TaskNumber: 4, Run: api.Run{WorkflowType: "wf"}, Signals: []api.Signal{
		{ID: 1, Name: "advance", SeenTask: 3, ConsumedSeq: 3},
		{ID: 2, Name: "advance", SeenTask: 2, ConsumedSeq: 1},
		{ID: 3, Name: "other", SeenTask: 2, ConsumedSeq: 2},
		{ID: 4, Name: "advance", Payload: json.RawMessage(`4`)},
		{ID: 5, Name: "advance", Payload: json.RawMessage(`5`)},
	}, Steps: []api.Step{
		{Seq: 1, Kind: api.KindSignal, Name: "advance", Status: api.StepCompleted, SignalID: 2, Output: json.RawMessage(`2`), SeenTask: 2},
		{Seq: 2, Kind: api.KindSignal, Name: "other", Status: api.StepCompleted, SignalID: 3, Output: json.RawMessage(`3`), SeenTask: 2},
		{Seq: 3, Kind: api.KindSignal, Name: "advance", Status: api.StepCompleted, SignalID: 1, Output: json.RawMessage(`1`), SeenTask: 3},
	}}
	req, failure := replay(w.workflows["wf"], task)
	if failure != nil || len(req.Commands) != 3 {
		t.Fatalf("want two consumes and completion, got %+v, failure %+v", req, failure)
	}
	for i, want := range []int64{4, 5} {
		cmd := req.Commands[i]
		if cmd.Kind != api.CmdConsumeSignal || cmd.SignalID != want || cmd.Seq != i+4 {
			t.Fatalf("want to consume signal %d at sequence %d, got %+v", want, i+4, cmd)
		}
	}
	if last := req.Commands[2]; last.Kind != api.CmdCompleteWorkflow || string(last.Output) != `[2,3,1,4,5]` {
		t.Fatalf("unexpected completion: %+v", last)
	}
}
