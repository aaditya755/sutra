package sutra

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

// stickySim drives a sim with a cached workflow (as a sticky worker does) and, for
// every task, also replays the full journal from scratch (as a worker without cache
// does). Both must produce exactly the same completion.
type stickySim struct {
	*sim
	cache *cachedRun
	hits  int
}

// partial is the task a sticky server sends: only steps and signals no task saw yet.
func (s *stickySim) partial(n int) *api.WorkflowTask {
	t := &api.WorkflowTask{TaskNumber: n, Run: s.doc.Run, Partial: true}
	t.Run.Input = nil
	for _, st := range s.doc.Steps {
		if st.SeenTask == 0 {
			st.Input = nil // replay columns leave inputs out
			t.Steps = append(t.Steps, st)
		}
	}
	for _, sg := range s.doc.Signals {
		if sg.SeenTask == 0 {
			t.Signals = append(t.Signals, sg)
		}
	}
	return t
}

func (s *stickySim) task() []api.Command {
	s.t.Helper()
	n := s.doc.Run.TaskCount + 1
	full := &api.WorkflowTask{TaskNumber: n, Run: s.doc.Run, Steps: append([]api.Step(nil), s.doc.Steps...),
		Signals: append([]api.Signal(nil), s.doc.Signals...)}
	for i := range full.Steps {
		full.Steps[i].Input = nil
	}
	want, failure := replay(s.def, full)
	if failure != nil {
		s.t.Fatalf("task %d: full replay failed: %+v", n, failure)
	}
	var got *api.CompleteWorkflowTaskRequest
	var keep *replayOutcome
	if s.cache != nil && s.cache.taskNumber == n-1 {
		got, failure = s.cache.continueTask(s.partial(n))
		if failure != nil {
			s.t.Fatalf("task %d: cached run failed: %+v", n, failure)
		}
		s.hits++
		if !s.cache.out.finished {
			keep = s.cache.out
		} else {
			s.cache.out.env.disp.close()
		}
		s.cache.out = nil
	} else {
		got, keep, failure = replayKeep(s.def, full, true)
		if failure != nil {
			s.t.Fatalf("task %d: replay failed: %+v", n, failure)
		}
	}
	norm := func(r *api.CompleteWorkflowTaskRequest) string {
		c := *r
		sort.Ints(c.SeenSteps)
		sort.Slice(c.SeenSignals, func(i, j int) bool { return c.SeenSignals[i] < c.SeenSignals[j] })
		b, _ := json.Marshal(c)
		return string(b)
	}
	if norm(got) != norm(want) {
		s.t.Fatalf("task %d: cached run and full replay differ:\ncached: %s\nfull:   %s", n, norm(got), norm(want))
	}
	fullReplay := s.cache == nil
	s.cache = nil
	if keep != nil {
		keep.env.discardReplayData(fullReplay)
		s.cache = &cachedRun{runID: "run-1", taskNumber: n, out: keep}
	}
	return s.apply(got, n)
}

// A workflow that uses everything the replay engine keeps between tasks: parallel
// branches, a selector racing a signal and a timer, cancel scopes, local steps,
// versions, tags, state, child workflows and many signals.
func stickyWorkflow(ctx Context, in int) (string, error) {
	opts := ActivityOptions{Queue: "q"}
	log := ""
	v := GetVersion(ctx, "feature", DefaultVersion, 2)
	SetTags(ctx, map[string]any{"version": v})
	done := 0
	for b := 0; b < 3; b++ {
		Go(ctx, func(ctx Context) {
			for i := 0; i < 3; i++ {
				out, err := ExecuteActivity[string](ctx, fmt.Sprintf("B%d", b), map[string]any{"branch": b, "i": i, "n": in}, opts).Get(ctx)
				if err != nil {
					out = "err"
				}
				log += fmt.Sprintf("b%d:%s;", b, out)
			}
			done++
		})
	}
	sig := GetSignalChannel(ctx, "go")
	got := 0
	Go(ctx, func(ctx Context) {
		for {
			var x int
			sig.Receive(ctx, &x)
			got += x
			SetState(ctx, map[string]int{"signals": got})
		}
	})
	cctx, cancel := WithCancel(ctx)
	slow := ExecuteActivity[string](cctx, "Slow", nil, opts)
	sel := NewSelector(ctx)
	sel.AddFuture(NewTimer(ctx, time.Hour), func() { log += "timer;" })
	sel.AddReceive(GetSignalChannel(ctx, "stop"), func(ch SignalChannel) { ch.Receive(ctx, nil); log += "stop;" })
	sel.Select(ctx)
	cancel()
	_, err := slow.Get(ctx)
	log += fmt.Sprintf("slow:%v;", IsCanceled(err))
	n, _ := Run(ctx, "local", func() (int, error) { return 7, nil })
	child, err := ExecuteChildWorkflow[string](ctx, ChildOptions{ID: "child-1"}, "Child", map[string]int{"n": n}).Get(ctx)
	if err != nil {
		child = "child-err"
	}
	Await(ctx, func() bool { return done == 3 })
	return fmt.Sprintf("%s|%s|%d", log, child, got), nil
}

// Every seed completes steps and sends signals in a different random order, with
// tasks run at random points. Each task's cached result must equal a full replay.
func TestStickyCachedRunMatchesFullReplay(t *testing.T) {
	for seed := uint64(1); seed <= 60; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, seed*7))
			s := &stickySim{sim: newSim(t, "wf", def(stickyWorkflow), int(seed))}
			s.task()
			signals := 0
			stopSent := false
			for iter := 0; iter < 400 && s.doc.Run.Status == api.StatusRunning; iter++ {
				// Something happens: complete/fail an open step or send a signal.
				var open []int
				for _, st := range s.doc.Steps {
					if !api.StepClosed(st.Status) && st.Kind != api.KindTimer {
						open = append(open, st.Seq)
					}
				}
				switch r := rng.IntN(10); {
				case r < 2 && signals < 6:
					s.signal("go", rng.IntN(5))
					signals++
				case r == 2 && !stopSent && signals > 2:
					s.signal("stop", nil)
					stopSent = true
				case len(open) > 0:
					seq := open[rng.IntN(len(open))]
					st := s.step(seq)
					if st.CancelRequested || rng.IntN(8) == 0 {
						s.failStep(seq, "boom")
					} else {
						s.complete(seq, fmt.Sprintf("r%d", seq))
					}
				case !stopSent:
					s.signal("stop", nil)
					stopSent = true
				}
				if rng.IntN(3) == 0 || iter%7 == 0 {
					s.task()
				}
			}
			for i := 0; i < 50 && s.doc.Run.Status == api.StatusRunning; i++ { // drain
				for _, st := range s.doc.Steps {
					if !api.StepClosed(st.Status) && st.Kind != api.KindTimer {
						s.complete(st.Seq, "late")
					}
				}
				s.task()
			}
			if s.doc.Run.Status != api.StatusCompleted {
				t.Fatalf("run ended %s", s.doc.Run.Status)
			}
			if s.hits == 0 {
				t.Fatal("the cache was never used")
			}
		})
	}
}

// The worker must never use a cached workflow for any task other than the next one,
// and a full task always replays from scratch.
func TestStickyTakeForRules(t *testing.T) {
	c := newStickyCache(10)
	mk := func(n int) *cachedRun {
		s := newSim(t, "wf", def(stickyWorkflow), 1)
		task := &api.WorkflowTask{TaskNumber: 1, Run: s.doc.Run}
		_, out, failure := replayKeep(s.def, task, true)
		if failure != nil || out == nil {
			t.Fatalf("replay: %+v", failure)
		}
		return &cachedRun{runID: "run-1", taskNumber: n, out: out}
	}
	for _, tc := range []struct {
		cachedAt, task int
		partial, use   bool
	}{
		{1, 2, true, true},
		{1, 3, true, false},  // a task in between went elsewhere
		{2, 2, true, false},  // same task again (retry after an unknown outcome)
		{1, 2, false, false}, // the server sent a full task
	} {
		c.put(mk(tc.cachedAt))
		got := c.takeFor(&api.WorkflowTask{TaskNumber: tc.task, Partial: tc.partial, Run: api.Run{RunID: "run-1"}})
		if (got != nil) != tc.use {
			t.Fatalf("%+v: used=%v", tc, got != nil)
		}
		got.close()
		if c.len() != 0 {
			t.Fatalf("%+v: the cache must not keep a run that was taken", tc)
		}
	}
}

// Eviction ends the paused coroutines (no goroutine leak).
func TestStickyEvictionClosesCoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	c := newStickyCache(5)
	for i := 0; i < 50; i++ {
		s := newSim(t, "wf", def(stickyWorkflow), i)
		_, out, failure := replayKeep(s.def, &api.WorkflowTask{TaskNumber: 1, Run: s.doc.Run}, true)
		if failure != nil {
			t.Fatal(failure)
		}
		c.put(&cachedRun{runID: fmt.Sprint("run-", i), taskNumber: 1, out: out})
	}
	if c.len() != 5 {
		t.Fatalf("cache holds %d, want 5", c.len())
	}
	c.clear()
	time.Sleep(50 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Fatalf("goroutines: %d before, %d after eviction", before, after)
	}
}
