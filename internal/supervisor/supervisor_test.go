package supervisor

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fast(on func(Event)) Options {
	return Options{
		MinBackoff: 5 * time.Millisecond, MaxBackoff: 20 * time.Millisecond,
		StableAfter: time.Hour, DownAfter: 100 * time.Millisecond, FatalAfter: 100 * time.Millisecond,
		OnEvent: on,
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func status(s *Supervisor, name string) WorkerStatus {
	for _, w := range s.Status() {
		if w.Name == name {
			return w
		}
	}
	return WorkerStatus{}
}

func TestPanicIsRestartedAndOthersKeepRunning(t *testing.T) {
	var panics atomic.Int32
	s := New(fast(func(e Event) {
		if e.Kind == EventPanic {
			panics.Add(1)
		}
	}))
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	var runs, otherBeats atomic.Int32
	s.Go(ctx, &wg, Spec{Name: "crashy", Run: func(ctx context.Context) {
		if runs.Add(1) <= 2 {
			panic("boom")
		}
		for ctx.Err() == nil {
			Beat(ctx)
			time.Sleep(time.Millisecond)
		}
	}})
	s.Go(ctx, &wg, Spec{Name: "steady", Run: func(ctx context.Context) {
		for ctx.Err() == nil {
			Beat(ctx)
			otherBeats.Add(1)
			time.Sleep(time.Millisecond)
		}
	}})
	waitFor(t, "third run", func() bool { return runs.Load() >= 3 })
	if panics.Load() != 2 {
		t.Fatalf("panic events = %d, want 2", panics.Load())
	}
	st := status(s, "crashy")
	if st.Restarts != 2 || st.State != "running" || !st.Healthy {
		t.Fatalf("crashy status = %+v", st)
	}
	if otherBeats.Load() == 0 {
		t.Fatal("other worker did not run")
	}
	cancel()
	wg.Wait()
}

func TestUnexpectedReturnIsRestartedButOneShotIsNot(t *testing.T) {
	s := New(fast(nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	var loopRuns, oneRuns atomic.Int32
	s.Go(ctx, &wg, Spec{Name: "loop", Run: func(ctx context.Context) { loopRuns.Add(1) }})
	s.Go(ctx, &wg, Spec{Name: "once", OneShot: true, Run: func(ctx context.Context) { oneRuns.Add(1) }})
	waitFor(t, "loop restarted", func() bool { return loopRuns.Load() >= 3 })
	if oneRuns.Load() != 1 || status(s, "once").State != "finished" || !status(s, "once").Healthy {
		t.Fatalf("one-shot: runs=%d status=%+v", oneRuns.Load(), status(s, "once"))
	}
	cancel()
	wg.Wait()
}

func TestBackoffGrows(t *testing.T) {
	s := New(Options{MinBackoff: 10 * time.Millisecond, MaxBackoff: 40 * time.Millisecond, StableAfter: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	var mu sync.Mutex
	var at []time.Time
	s.Go(ctx, &wg, Spec{Name: "w", Run: func(ctx context.Context) {
		mu.Lock()
		at = append(at, time.Now())
		mu.Unlock()
		panic("x")
	}})
	waitFor(t, "5 runs", func() bool { mu.Lock(); defer mu.Unlock(); return len(at) >= 5 })
	cancel()
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	// Gaps: ~10, 20, 40, 40 ms.
	if g := at[3].Sub(at[2]); g < 35*time.Millisecond {
		t.Fatalf("third pause %s, want >= ~40ms", g)
	}
	if g := at[4].Sub(at[3]); g > 200*time.Millisecond {
		t.Fatalf("pause %s not capped", g)
	}
}

func TestStuckWorkerBecomesUnhealthyThenFatal(t *testing.T) {
	var kinds []EventKind
	var mu sync.Mutex
	s := New(fast(func(e Event) { mu.Lock(); kinds = append(kinds, e.Kind); mu.Unlock() }))
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	release := make(chan struct{})
	s.Go(ctx, &wg, Spec{Name: "stuck", StallAfter: 50 * time.Millisecond, Run: func(ctx context.Context) {
		Beat(ctx)
		<-release // stuck, no beats
		for ctx.Err() == nil {
			Beat(ctx)
			time.Sleep(time.Millisecond)
		}
	}})
	waitFor(t, "unhealthy", func() bool { return !status(s, "stuck").Healthy })
	if s.Healthy() {
		t.Fatal("Healthy() true with a stuck worker")
	}
	s.Check()
	time.Sleep(120 * time.Millisecond)
	s.Check()
	select {
	case name := <-s.Fatal():
		if name != "stuck" {
			t.Fatalf("fatal = %q", name)
		}
	case <-time.After(time.Second):
		t.Fatal("no fatal")
	}
	s.Check() // must not send or emit fatal twice
	close(release)
	waitFor(t, "healthy again", func() bool { return status(s, "stuck").Healthy })
	s.Check()
	mu.Lock()
	got := append([]EventKind(nil), kinds...)
	mu.Unlock()
	want := []EventKind{EventUnhealthy, EventFatal, EventRecovered}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events = %v, want %v", got, want)
		}
	}
	cancel()
	wg.Wait()
}

func TestCrashLoopBecomesUnhealthy(t *testing.T) {
	o := fast(nil)
	o.MinBackoff, o.MaxBackoff = 50*time.Millisecond, 50*time.Millisecond
	s := New(o)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	s.Go(ctx, &wg, Spec{Name: "loop", Run: func(ctx context.Context) {
		time.Sleep(time.Millisecond)
		panic("always")
	}})
	defer func() { cancel(); wg.Wait() }()
	waitFor(t, "crash loop unhealthy", func() bool {
		st := status(s, "loop")
		return st.Restarts >= 3 && !st.Healthy
	})
	waitFor(t, "crash loop fatal", func() bool {
		s.Check()
		select {
		case name := <-s.Fatal():
			if name != "loop" {
				t.Fatalf("fatal = %q", name)
			}
			return true
		default:
			return false
		}
	})
}

func TestStableRunResetsFailureStreak(t *testing.T) {
	o := fast(nil)
	o.StableAfter = 250 * time.Millisecond
	s := New(o)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	var attempts atomic.Int32
	failStableRun := make(chan struct{})
	s.Go(ctx, &wg, Spec{Name: "recovering", Run: func(ctx context.Context) {
		switch attempts.Add(1) {
		case 1:
			panic("first failure")
		case 2:
			select {
			case <-failStableRun:
				panic("new failure")
			case <-ctx.Done():
			}
		default:
			<-ctx.Done()
		}
	}})
	waitFor(t, "unhealthy during recovery", func() bool { return !status(s, "recovering").Healthy })
	waitFor(t, "healthy after stable run", func() bool { return status(s, "recovering").Healthy })
	close(failStableRun)
	waitFor(t, "new failure starts a fresh streak", func() bool {
		st := status(s, "recovering")
		return st.Restarts == 2 && st.Healthy
	})
}

func TestIdleIsNotStuckAndBeatOutsideIsNoop(t *testing.T) {
	Beat(context.Background())
	Idle(context.Background())
	s := New(fast(nil))
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	s.Go(ctx, &wg, Spec{Name: "off", StallAfter: 20 * time.Millisecond, Run: func(ctx context.Context) {
		Idle(ctx)
		<-ctx.Done()
	}})
	time.Sleep(80 * time.Millisecond)
	if st := status(s, "off"); !st.Healthy || st.State != "idle" {
		t.Fatalf("idle worker status = %+v", st)
	}
	cancel()
	wg.Wait()
}

func TestStopsCleanlyOnCancelDuringBackoff(t *testing.T) {
	s := New(Options{MinBackoff: time.Hour, MaxBackoff: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	s.Go(ctx, &wg, Spec{Name: "w", Run: func(ctx context.Context) { panic("x") }})
	waitFor(t, "restarting", func() bool { return status(s, "w").State == "restarting" })
	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("did not stop during backoff")
	}
}
