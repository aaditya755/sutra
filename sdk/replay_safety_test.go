package sutra

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestReplayLeavesTaskHistoryUnchanged(t *testing.T) {
	_, task := workflowReplayFixture(api.KindSignal, 4)
	// Older histories can omit ScheduledTask for local and signal steps. Replay
	// derives it internally and must not write that derived value into the API task.
	task.Steps[0].ScheduledTask = 0
	before := append([]api.Step(nil), task.Steps...)
	if _, bad := replay(def(func(ctx Context, n int) (int, error) {
		var total int
		for i := 0; i < n; i++ {
			var value int
			GetSignalChannel(ctx, "advance").Receive(ctx, &value)
			total += value
		}
		return total, nil
	}), task); bad != nil {
		t.Fatal(bad)
	}
	if !reflect.DeepEqual(task.Steps, before) {
		t.Fatal("replay mutated the task history")
	}
}

func TestReplayCancellationBoundary(t *testing.T) {
	for _, kind := range []string{api.KindActivity, api.KindChild, api.KindTimer} {
		t.Run(kind, func(t *testing.T) {
			workflow := func(when string) func(Context, int) (string, error) {
				return func(ctx Context, _ int) (string, error) {
					scoped, cancel := WithCancel(ctx)
					switch kind {
					case api.KindActivity:
						ExecuteActivity[int](scoped, "work", 1, ActivityOptions{})
					case api.KindChild:
						ExecuteChildWorkflow[int](scoped, ChildOptions{ID: "c"}, "child", 1)
					case api.KindTimer:
						NewTimer(scoped, time.Hour)
					}
					if when == "early" {
						cancel()
					}
					GetSignalChannel(ctx, "stop").Receive(ctx, nil)
					if when == "original" {
						cancel()
					}
					GetSignalChannel(ctx, "end").Receive(ctx, nil)
					if when == "late" {
						cancel()
					}
					return "done", nil
				}
			}
			sim := newSim(t, "cancel", def(workflow("original")), 0)
			sim.task()
			sim.signal("stop", nil)
			sim.task()
			if sim.step(1).CancelTask != 2 {
				t.Fatal("missing cancellation")
			}
			for _, when := range []string{"original", "early", "late", "removed"} {
				h := sim.history()
				err := replayWith(t, h, workflow(when))
				live := taskFromHistory(h)
				live.TaskNumber++
				live.Signals = append(live.Signals, api.Signal{Name: "end", ID: 2})
				req, bad := replay(def(workflow(when)), live)
				if when == "original" {
					if err != nil || bad != nil || len(req.Commands) != 2 {
						t.Fatalf("unchanged replay failed %v %v %+v", err, bad, req)
					}
				} else {
					if bad == nil || bad.Type != "NonDeterminism" || req != nil {
						t.Fatalf("accepted %s cancellation", when)
					}
					wantReplayError(t, err, ReplayMismatch, 1, "cancellation")
				}
			}
		})
	}
}

func TestReplayRejectsUnencodableInput(t *testing.T) {
	for _, child := range []bool{true, false} {
		fn := func(input any) func(Context, int) (int, error) {
			return func(ctx Context, _ int) (int, error) {
				if child {
					return ExecuteChildWorkflow[int](ctx, ChildOptions{ID: "id"}, "child", input).Get(ctx)
				}
				return ExecuteActivity[int](ctx, "work", input, ActivityOptions{}).Get(ctx)
			}
		}
		s := newSim(t, "inputs", def(fn(1)), 0)
		s.task()
		wantReplayError(t, replayWith(t, s.history(), fn(func() {})), ReplayInputMismatch, 1, "cannot encode")
	}
}

func TestStickyReleasesCommittedStepsAndKeepsLiveValues(t *testing.T) {
	wf := func(ctx Context, n int) (int, error) {
		first := ExecuteActivity[int](ctx, "first", 0, ActivityOptions{})
		for i := 1; i < n; i++ {
			if _, err := ExecuteActivity[int](ctx, "work", i, ActivityOptions{}).Get(ctx); err != nil {
				return 0, err
			}
		}
		var add int
		GetSignalChannel(ctx, "go").Receive(ctx, &add)
		v, err := first.Get(ctx)
		return v + add, err
	}
	s := &stickySim{sim: newSim(t, "cache", def(wf), 50)}
	s.task()
	s.complete(1, 42)
	s.signal("go", 5)
	for seq := 2; seq <= 50; seq++ {
		e := s.cache.out.env
		if e.journal != nil || e.commands != nil || e.wake != nil || len(e.waiting) > 2 || len(e.root.pending) > 2 {
			t.Fatalf("retained replay data at %d", seq)
		}
		s.complete(seq, seq)
		s.task()
	}
	if s.cache != nil || string(s.doc.Run.Result) != "47" {
		t.Fatalf("lost future or signal: %s", s.doc.Run.Result)
	}
}

func TestWideReplayVisibilityAndCancellation(t *testing.T) {
	for _, n := range []int{31, 32, 33, 256} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			_, task := workflowReplayFixture(api.KindActivity, n)
			for i := range task.Steps {
				task.Steps[i].ScheduledTask = 1
			}
			wf := func(ctx Context, n int) (int, error) {
				scoped, cancel := WithCancel(ctx)
				fs := make([]Future[int], n)
				for i := range n {
					fs[i] = ExecuteActivity[int](scoped, "work", i+1, ActivityOptions{})
				}
				for i := 0; i < n-1; i++ {
					v, err := fs[i].Get(ctx)
					if err != nil || v != i+1 || GetWorkflowInfo(ctx).TaskNumber != i+2 || fs[i+1].IsReady() {
						panic("wrong result visibility")
					}
				}
				cancel()
				GetSignalChannel(ctx, "go").Receive(ctx, nil)
				return n, nil
			}
			// The cancellation must be at the recorded task, even after many wakeups.
			task.Steps[n-1].CancelTask = n
			task.Signals = []api.Signal{{ID: 1, Name: "go"}}
			req, bad := replay(def(wf), task)
			if bad != nil || len(req.Commands) != 2 || string(req.Commands[1].Output) != fmt.Sprint(n) {
				t.Fatalf("%v %+v", bad, req)
			}
		})
	}
}

func TestRecoveredMismatchStillRejectsTask(t *testing.T) {
	swallow := func(fn func()) { defer func() { _ = recover() }(); fn() }
	fn := func(ctx Context, _ int) (string, error) {
		swallow(func() { ExecuteActivity[int](ctx, "renamed", 1, ActivityOptions{}) })
		GetSignalChannel(ctx, "go").Receive(ctx, nil)
		return "wrong", nil
	}
	s := newSim(t, "recover", def(func(ctx Context, _ int) (string, error) {
		ExecuteActivity[int](ctx, "original", 1, ActivityOptions{})
		GetSignalChannel(ctx, "go").Receive(ctx, nil)
		return "ok", nil
	}), 0)
	s.task()
	wantReplayError(t, replayWith(t, s.history(), fn), ReplayMismatch, 1, "renamed")
	task := taskFromHistory(s.history())
	task.TaskNumber++
	if req, bad := replay(def(fn), task); req != nil || bad == nil || bad.Type != "NonDeterminism" {
		t.Fatalf("recovered mismatch was accepted: %+v %v", req, bad)
	}
	// A version error may also arise after the next sticky delivery.
	sticky := func(ctx Context, _ int) (int, error) {
		GetVersion(ctx, "gate", DefaultVersion, 1)
		GetSignalChannel(ctx, "go").Receive(ctx, nil)
		swallow(func() { GetVersion(ctx, "gate", 2, 2) })
		return 0, nil
	}
	_, out, bad := replayKeep(def(sticky), &api.WorkflowTask{TaskNumber: 1}, true)
	if bad != nil || out == nil {
		t.Fatal(bad)
	}
	defer out.env.disp.close()
	out.env.discardReplayData(true)
	req, bad := (&cachedRun{out: out}).continueTask(&api.WorkflowTask{TaskNumber: 2, Partial: true, Signals: []api.Signal{{ID: 1, Name: "go"}}})
	if req != nil || bad == nil || bad.Type != "NonDeterminism" {
		t.Fatalf("sticky mismatch was accepted: %+v %v", req, bad)
	}
}

func TestReplaySignalIdentity(t *testing.T) {
	wf := func(ctx Context, _ int) (int, error) {
		var value int
		GetSignalChannel(ctx, "go").Receive(ctx, &value)
		return value, nil
	}
	s := newSim(t, "signal", def(wf), 0)
	s.signal("go", 1)
	s.signal("go", 2)
	s.task()
	h := s.history()
	h.Steps[0].SignalID = 2
	wantReplayError(t, replayWith(t, h, wf), ReplayMismatch, 1, "signal")
}

func TestReplayJournalGap(t *testing.T) {
	fn := func(ctx Context, in int) (int, error) { return in, nil }
	steps := []api.Step{{Seq: 2, Kind: api.KindActivity, ScheduledTask: 1, Status: api.StepStarted}}

	t.Run("public API", func(t *testing.T) {
		doc := newSim(t, "wf", def(fn), 0).history()
		doc.Run.TaskCount = 2
		doc.Steps = steps
		wantReplayError(t, replayWith(t, doc, fn), ReplayMissingStep, 1, "step 1: missing journal entry")
	})
	t.Run("worker", func(t *testing.T) {
		task := &api.WorkflowTask{TaskNumber: 2, Steps: steps}
		req, bad := replay(def(fn), task)
		if req != nil || bad == nil || bad.Type != "NonDeterminism" || bad.Message != "non-deterministic workflow: step 1: missing journal entry" {
			t.Fatalf("expected mismatch at step 1, got request %+v and failure %+v", req, bad)
		}
	})
}

func TestReplaySharesReadOnlySignalHistory(t *testing.T) {
	wf, task := workflowReplayFixture(api.KindSignal, 64)
	for i := range task.Steps {
		task.Steps[i].ScheduledTask = 0
	}
	t.Run("concurrent", func(t *testing.T) {
		for range 8 {
			t.Run("replay", func(t *testing.T) {
				t.Parallel()
				req, bad := replay(wf, task)
				if bad != nil || len(req.Commands) != 2 || string(req.Commands[1].Output) != "2080" {
					t.Fatalf("replay: %+v %v", req, bad)
				}
			})
		}
	})
	for _, s := range task.Steps {
		if s.ScheduledTask != 0 {
			t.Fatalf("replay changed step %d", s.Seq)
		}
	}
}

func TestReplaySparseRounds(t *testing.T) {
	const last = 1_000_000_000
	task := &api.WorkflowTask{TaskNumber: last, Steps: []api.Step{
		{Seq: 9, ScheduledTask: 5, SeenTask: 17, CancelTask: 11},
		{Seq: 2, ScheduledTask: 5, SeenTask: last},
	}, Signals: []api.Signal{{SeenTask: 17}, {SeenTask: last - 1}, {SeenTask: 0}}}
	env := newEnv(task)
	if got := env.rounds(); !slices.Equal(got, []int{1, 5, 11, 17, last - 1, last}) {
		t.Fatalf("rounds %v", got)
	}
	env.discardReplayData(true)
	env.applyPartial(&api.WorkflowTask{TaskNumber: last + 1, Steps: []api.Step{{Seq: 9, SeenTask: 0}}})
	if len(env.journal) != 1 || env.journal[9].SeenTask != 0 || env.journal[2] != nil {
		t.Fatal("partial poll retained stale steps")
	}
	env.discardReplayData(false)
	if env.journal != nil {
		t.Fatal("committed partial poll retained the journal")
	}
}
