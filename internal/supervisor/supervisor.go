// Package supervisor runs Sutra's background loops (timers, reaper, scheduler,
// archiver, ...) and keeps them alive.
//
// A worker that panics or returns while the service is still running is
// restarted after a growing pause; the rest of the process (the API and every
// other worker) keeps running. A worker that is alive but stuck cannot be
// restarted from inside Go - a goroutine cannot be killed - so each worker
// reports a heartbeat with Beat, and a worker that stays unhealthy (stuck, or
// crashing over and over) past a grace period is reported on Fatal. The
// caller then exits the process, which is the only thing both Kubernetes and
// Docker's restart policy act on: Docker never restarts a container just
// because its healthcheck says "unhealthy". On Kubernetes the liveness probe
// (/healthz, 503 while a loop is unhealthy) restarts the pod first.
//
// Every worker's state is available through Status, for /health and metrics.
package supervisor

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/debrajrout/sutra/internal/testfault"
)

// Spec describes one worker.
type Spec struct {
	Name string
	Run  func(ctx context.Context)
	// StallAfter is how long the worker may go without a Beat before it
	// counts as stuck. It must be longer than the longest legitimate pause
	// between two beats (for example a 2h extraction run inside one tick).
	// 0 turns stall detection off.
	StallAfter time.Duration
	// OneShot workers finish their job and return; returning is then not a
	// failure and they are not restarted. A panic still is.
	OneShot bool
}

// EventKind names what happened to a worker.
type EventKind string

const (
	EventPanic     EventKind = "panic"     // crashed; will be restarted
	EventExited    EventKind = "exited"    // returned unexpectedly; will be restarted
	EventUnhealthy EventKind = "unhealthy" // stuck or crash-looping
	EventRecovered EventKind = "recovered" // healthy again after EventUnhealthy
	EventFatal     EventKind = "fatal"     // unhealthy past the grace period
)

// Event is passed to Options.OnEvent. It is called from the supervisor's
// goroutines, so it must not block for long.
type Event struct {
	Kind   EventKind
	Worker string
	Detail string
	// Restarts is the worker's restart count after this event.
	Restarts int
}

// Options tune the supervisor. Zero values take the defaults.
type Options struct {
	MinBackoff  time.Duration // first restart pause (default 1s)
	MaxBackoff  time.Duration // longest restart pause (default 1m)
	StableAfter time.Duration // a run this long resets the pause (default 5m)
	// DownAfter: a worker that keeps failing without a stable run for this
	// long counts as unhealthy (default 5m).
	DownAfter time.Duration
	// RecoverAfter: a restarted worker whose current run has lasted this long is not
	// crash-looping any more, even before StableAfter resets its pause (default
	// MaxBackoff: a run longer than the longest pause is not a tight crash loop).
	RecoverAfter time.Duration
	// FatalAfter: unhealthy continuously for this long is reported on Fatal
	// (default 5m).
	FatalAfter time.Duration
	OnEvent    func(Event)
	Now        func() time.Time
}

// WorkerStatus is one worker's state at a moment.
type WorkerStatus struct {
	Name          string    `json:"name"`
	State         string    `json:"state"` // running, restarting, idle, finished
	Healthy       bool      `json:"healthy"`
	Reason        string    `json:"reason,omitempty"`
	Restarts      int       `json:"restarts"`
	StartedAt     time.Time `json:"started_at"`
	LastBeat      time.Time `json:"last_beat,omitzero"`
	StallAfterSec int64     `json:"stall_after_seconds,omitempty"`
	LastFailure   string    `json:"last_failure,omitempty"`
	LastFailureAt time.Time `json:"last_failure_at,omitzero"`
}

// Supervisor owns a set of workers.
type Supervisor struct {
	opts      Options
	mu        sync.Mutex
	ws        map[string]*worker
	fatal     chan string
	fatalSent bool
	// excusedAt: the last time a shared dependency (the database) was seen down. Time
	// up to then does not count toward a stall: a loop waiting on a database that does
	// not answer is not something a restart fixes.
	excusedAt time.Time
}

type worker struct {
	spec          Spec
	running       bool
	idle          bool
	finished      bool
	startedAt     time.Time
	lastBeat      time.Time
	failureSince  time.Time
	restarts      int
	lastFailure   string
	lastFailureAt time.Time
	unhealthy     time.Time // when the current unhealthy spell began
}

// New returns a supervisor with the given options.
func New(opts Options) *Supervisor {
	if opts.MinBackoff <= 0 {
		opts.MinBackoff = time.Second
	}
	if opts.MaxBackoff <= 0 {
		opts.MaxBackoff = time.Minute
	}
	if opts.StableAfter <= 0 {
		opts.StableAfter = 5 * time.Minute
	}
	if opts.DownAfter <= 0 {
		opts.DownAfter = 5 * time.Minute
	}
	if opts.FatalAfter <= 0 {
		opts.FatalAfter = 5 * time.Minute
	}
	if opts.RecoverAfter <= 0 {
		opts.RecoverAfter = opts.MaxBackoff
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Supervisor{opts: opts, ws: map[string]*worker{}, fatal: make(chan string, 1)}
}

type ctxKey struct{}

type handle struct {
	s *Supervisor
	w *worker
}

// Beat records that the worker running under ctx is making progress. Call it
// at least once per loop. It is a no-op for a context the supervisor did not
// give out, so shared code can call it freely.
func Beat(ctx context.Context) {
	h, ok := ctx.Value(ctxKey{}).(handle)
	if !ok {
		return
	}
	h.s.mu.Lock()
	h.w.lastBeat = h.s.opts.Now()
	h.w.idle = false
	h.s.mu.Unlock()
}

// Idle marks the worker under ctx as deliberately doing nothing (for example
// switched off by configuration) until its next Beat, so it is not reported
// as stuck while it waits.
func Idle(ctx context.Context) {
	h, ok := ctx.Value(ctxKey{}).(handle)
	if !ok {
		return
	}
	h.s.mu.Lock()
	h.w.idle = true
	h.s.mu.Unlock()
}

// ExcuseStalls records that a dependency every loop needs (the database) is down
// right now. Stall detection then measures from this moment instead of the last
// beat, so no loop is reported stuck, and none goes fatal, while it stays down. Call
// it every few seconds while the dependency is down. Crash loops are not excused.
func (s *Supervisor) ExcuseStalls() {
	s.mu.Lock()
	s.excusedAt = s.opts.Now()
	s.mu.Unlock()
}

// Go starts spec under supervision. wg is marked done when the worker has
// stopped for good (ctx canceled, or a one-shot worker finished).
func (s *Supervisor) Go(ctx context.Context, wg *sync.WaitGroup, spec Spec) {
	if d := testfault.StallAfter(); d > 0 && spec.StallAfter > 0 && testfault.LoopHasFault(spec.Name) {
		spec.StallAfter = d
	}
	spec.Run = withTestFault(spec.Name, spec.Run)
	w := &worker{spec: spec}
	s.mu.Lock()
	if _, dup := s.ws[spec.Name]; dup {
		s.mu.Unlock()
		panic("supervisor: duplicate worker name " + spec.Name)
	}
	s.ws[spec.Name] = w
	s.mu.Unlock()

	wg.Add(1)
	go func() { //nolint:safego // loop recovers each run itself (runOnce)
		defer wg.Done()
		s.loop(ctx, w)
	}()
}

func (s *Supervisor) loop(ctx context.Context, w *worker) {
	wctx := context.WithValue(ctx, ctxKey{}, handle{s: s, w: w})
	backoff := s.opts.MinBackoff
	for {
		s.mu.Lock()
		now := s.opts.Now()
		w.running, w.idle, w.startedAt, w.lastBeat = true, false, now, now
		s.mu.Unlock()

		slog.Debug("background loop started", "loop", w.spec.Name)
		panicVal, stack := runOnce(wctx, w.spec.Run)

		if ctx.Err() != nil {
			s.mu.Lock()
			w.running = false
			s.mu.Unlock()
			slog.Info("background loop stopped", "loop", w.spec.Name)
			return
		}
		if panicVal == nil && w.spec.OneShot {
			s.mu.Lock()
			w.running, w.finished = false, true
			s.mu.Unlock()
			slog.Info("background loop finished", "loop", w.spec.Name)
			return
		}

		kind, detail := EventExited, "returned while the service was still running"
		if panicVal != nil {
			kind, detail = EventPanic, fmt.Sprintf("panic: %v", panicVal)
		}
		s.mu.Lock()
		now = s.opts.Now()
		stable := now.Sub(w.startedAt) >= s.opts.StableAfter
		if stable {
			backoff = s.opts.MinBackoff
		}
		if stable || w.failureSince.IsZero() {
			w.failureSince = now
		}
		w.running = false
		w.restarts++
		w.lastFailure, w.lastFailureAt = detail, now
		restarts := w.restarts
		s.mu.Unlock()

		slog.Error("background loop failed; restarting",
			"loop", w.spec.Name, "reason", detail, "restart_in", backoff, "restarts", restarts, "stack", stack)
		s.emit(Event{Kind: kind, Worker: w.spec.Name, Detail: detail, Restarts: restarts})

		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			slog.Info("background loop stopped", "loop", w.spec.Name)
			return
		case <-t.C:
		}
		backoff = min(backoff*2, s.opts.MaxBackoff)
	}
}

// runOnce runs fn and turns a panic into a value instead of a crash.
func runOnce(ctx context.Context, fn func(context.Context)) (panicVal any, stack string) {
	defer func() {
		if r := recover(); r != nil {
			panicVal, stack = r, string(debug.Stack())
		}
	}()
	fn(ctx)
	return nil, ""
}

func (s *Supervisor) emit(e Event) {
	if s.opts.OnEvent == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			slog.Error("supervisor: event handler panicked", "panic", r)
		}
	}()
	s.opts.OnEvent(e)
}

// evaluate returns whether w is healthy now and why not. Caller holds s.mu.
func (s *Supervisor) evaluate(w *worker, now time.Time) (bool, string) {
	switch {
	case w.finished:
		return true, ""
	case w.running && !w.idle && w.spec.StallAfter > 0 && now.Sub(later(w.lastBeat, s.excusedAt)) > w.spec.StallAfter:
		return false, fmt.Sprintf("no progress for %s (limit %s)", now.Sub(w.lastBeat).Round(time.Second), w.spec.StallAfter)
	case w.running && now.Sub(w.startedAt) >= min(s.opts.StableAfter, s.opts.RecoverAfter):
		return true, "" // running for a while: not (or no longer) crash-looping
	case !w.failureSince.IsZero() && now.Sub(w.failureSince) >= s.opts.DownAfter:
		return false, fmt.Sprintf("crashing and restarting for %s (last: %s)", now.Sub(w.failureSince).Round(time.Second), w.lastFailure)
	}
	return true, ""
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// Status returns every worker's state, sorted by name.
func (s *Supervisor) Status() []WorkerStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	out := make([]WorkerStatus, 0, len(s.ws))
	for _, w := range s.ws {
		ok, reason := s.evaluate(w, now)
		st := "running"
		switch {
		case w.finished:
			st = "finished"
		case !w.running:
			st = "restarting"
		case w.idle:
			st = "idle"
		}
		ws := WorkerStatus{
			Name: w.spec.Name, State: st, Healthy: ok, Reason: reason, Restarts: w.restarts,
			StartedAt: w.startedAt, LastFailure: w.lastFailure, LastFailureAt: w.lastFailureAt,
			StallAfterSec: int64(w.spec.StallAfter / time.Second),
		}
		if w.spec.StallAfter > 0 {
			ws.LastBeat = w.lastBeat
		}
		out = append(out, ws)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Healthy reports whether every worker is healthy.
func (s *Supervisor) Healthy() bool {
	for _, w := range s.Status() {
		if !w.Healthy {
			return false
		}
	}
	return true
}

// Fatal receives the name of a worker that stayed unhealthy past
// Options.FatalAfter. It fires at most once.
func (s *Supervisor) Fatal() <-chan string { return s.fatal }

// Watch checks the workers every interval until ctx is canceled, emitting
// EventUnhealthy / EventRecovered, and EventFatal plus a value on Fatal once a
// worker has been unhealthy for FatalAfter.
func (s *Supervisor) Watch(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Check()
		}
	}
}

// Check runs one Watch pass. Exported for tests.
func (s *Supervisor) Check() {
	var events []Event
	fatal := ""
	s.mu.Lock()
	now := s.opts.Now()
	for _, w := range s.ws {
		ok, reason := s.evaluate(w, now)
		switch {
		case !ok && w.unhealthy.IsZero():
			w.unhealthy = now
			events = append(events, Event{Kind: EventUnhealthy, Worker: w.spec.Name, Detail: reason, Restarts: w.restarts})
		case !ok && now.Sub(w.unhealthy) >= s.opts.FatalAfter && !s.fatalSent:
			s.fatalSent = true
			fatal = w.spec.Name
			events = append(events, Event{Kind: EventFatal, Worker: w.spec.Name, Detail: reason, Restarts: w.restarts})
		case ok && !w.unhealthy.IsZero():
			w.unhealthy = time.Time{}
			events = append(events, Event{Kind: EventRecovered, Worker: w.spec.Name, Restarts: w.restarts})
		}
	}
	s.mu.Unlock()

	for _, e := range events {
		switch e.Kind {
		case EventRecovered:
			slog.Info("background loop healthy again", "loop", e.Worker)
		default:
			slog.Error("background loop unhealthy", "loop", e.Worker, "reason", e.Detail, "kind", e.Kind)
		}
		s.emit(e)
	}
	if fatal != "" {
		s.fatal <- fatal // buffered, sent at most once
	}
}

// withTestFault wraps a loop with the failure SUTRA_TEST_FAULT asks for (tests only;
// see internal/testfault). Without fault injection it returns run unchanged.
func withTestFault(name string, run func(context.Context)) func(context.Context) {
	if !testfault.Enabled() {
		return run
	}
	return func(ctx context.Context) {
		switch testfault.LoopFault(name) {
		case "panic":
			panic("SUTRA_TEST_FAULT: injected panic in " + name)
		case "exit":
			return
		case "stuck":
			<-ctx.Done() // alive but never beats: looks like a hung call
			return
		case "hang":
			select {} // truly hung: never beats and ignores ctx (like a call with no timeout)
		}
		run(ctx)
	}
}
