package sutra

import (
	"encoding/json"
	"fmt"
	"net/http"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

// WorkerHealth is a worker's state, for your service's own health check.
//
// Healthy is false only when restarting your process could help: a poll loop is
// stuck (no poll attempt finished for HealthStallAfter while a slot was free) or
// keeps crashing. When the Sutra server cannot be reached, Healthy stays true and
// Degraded is true: restarting your service would not fix that, so do not fail a
// Kubernetes liveness probe for it (a readiness or alerting check may use Degraded).
type WorkerHealth struct {
	Healthy  bool   `json:"healthy"`
	Degraded bool   `json:"degraded"`
	Reason   string `json:"reason,omitempty"`
	Running  bool   `json:"running"`
	// Tasks whose code is still running more than a minute after their limit passed
	// (activity: deadline, lost lease or cancel; workflow task: MaxWorkflowTaskTime).
	// Their slots stay taken. All slots of a kind taken like this: unhealthy.
	OverdueActivities    int            `json:"overdue_activities"`
	OverdueWorkflowTasks int            `json:"overdue_workflow_tasks"`
	Pollers              []PollerHealth `json:"pollers"`
}

// PollerHealth is one poll loop (workflow or activity tasks).
type PollerHealth struct {
	Kind              string    `json:"kind"`
	State             string    `json:"state"`                    // polling | busy (all slots in use) | stopped
	LastPollAt        time.Time `json:"last_poll_at,omitzero"`    // last poll attempt that finished (task, empty or error)
	LastSuccessAt     time.Time `json:"last_success_at,omitzero"` // last poll the server answered
	LastError         string    `json:"last_error,omitempty"`
	ConsecutiveErrors int       `json:"consecutive_errors"`
	Panics            int       `json:"panics"` // recovered panics in this loop since start
}

// minHealthStall keeps HealthStallAfter above the longest legitimate poll, so an idle
// worker whose long poll is simply waiting is never reported stuck.
const minHealthStall = 2 * time.Minute

// overdueGrace is how long task code may keep running after its limit before its
// slot counts as held by an overdue task. A var so tests can shorten it.
var overdueGrace = time.Minute

// watchOverdue counts the task as overdue in n once limit is done and the task has
// not finished within overdueGrace. Call the returned func when the task's code returns.
func (w *Worker) watchOverdue(limit <-chan struct{}, n *atomic.Int32, what string) (finished func()) {
	done := make(chan struct{})
	go func() {
		defer w.recoverTask("watching a task's time limit", nil)
		select {
		case <-done:
			return
		case <-limit:
		}
		t := time.NewTimer(overdueGrace)
		defer t.Stop()
		select {
		case <-done:
			return
		case <-t.C:
		}
		n.Add(1)
		w.log.Warn("task code still running after its time limit; its slot stays taken until it returns", "task", what, "over_by", overdueGrace)
		<-done
		n.Add(-1)
	}()
	return func() { close(done) }
}

// pollerState is updated by a poll loop and read by Health.
type pollerState struct {
	mu                sync.Mutex
	kind              string
	busy              bool
	stopped           bool
	startedAt         time.Time
	pollStartedAt     time.Time // when the loop last got a free slot and began polling
	lastPollAt        time.Time
	lastSuccessAt     time.Time
	lastError         string
	consecutiveErrors int
	consecutivePanics int
	panics            int
}

func (p *pollerState) waitingForSlot(b bool) {
	p.mu.Lock()
	p.busy = b
	if !b {
		p.pollStartedAt = time.Now()
	}
	p.mu.Unlock()
}

func (p *pollerState) finished(ok bool, err string, panicked bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastPollAt = time.Now()
	if panicked {
		p.panics++
		p.consecutivePanics++
	} else {
		p.consecutivePanics = 0
	}
	if ok {
		p.lastSuccessAt, p.lastError, p.consecutiveErrors = p.lastPollAt, "", 0
		return
	}
	p.consecutiveErrors++
	if err != "" {
		p.lastError = err
	}
}

// Health returns the worker's state now. Safe to call from any goroutine.
func (w *Worker) Health() WorkerHealth {
	w.shutdownMu.Lock()
	running := w.started && !w.stopped
	pollers := w.pollStates // Start publishes this slice once under shutdownMu.
	w.shutdownMu.Unlock()
	h := WorkerHealth{Healthy: true, Running: running, Pollers: []PollerHealth{}}
	now := time.Now()
	for _, p := range pollers {
		p.mu.Lock()
		ph := PollerHealth{Kind: p.kind, State: "polling", LastPollAt: p.lastPollAt, LastSuccessAt: p.lastSuccessAt,
			LastError: p.lastError, ConsecutiveErrors: p.consecutiveErrors, Panics: p.panics}
		// Stalled = no progress since the latest of: start, the last finished poll, and
		// the moment a slot freed up (a long task must not count as poll time).
		since := p.startedAt
		for _, t := range []time.Time{p.lastPollAt, p.pollStartedAt} {
			if t.After(since) {
				since = t
			}
		}
		switch {
		case p.stopped || !running:
			ph.State = "stopped"
		case p.busy:
			ph.State = "busy"
		case p.consecutivePanics >= 3:
			h.Healthy, h.Reason = false, fmt.Sprintf("%s poll loop keeps crashing (%d panics in a row)", p.kind, p.consecutivePanics)
		case now.Sub(since) > w.opts.HealthStallAfter:
			h.Healthy, h.Reason = false, fmt.Sprintf("%s poll loop stuck: no poll finished for %s", p.kind, now.Sub(since).Round(time.Second))
		}
		if running && p.consecutiveErrors >= 3 && !p.lastSuccessAt.Equal(p.lastPollAt) {
			h.Degraded = true
			if h.Reason == "" {
				h.Reason = "cannot reach the Sutra server: " + p.lastError
			}
		}
		p.mu.Unlock()
		h.Pollers = append(h.Pollers, ph)
	}
	h.OverdueActivities, h.OverdueWorkflowTasks = int(w.overdueActs.Load()), int(w.overdueWFs.Load())
	for _, k := range []struct {
		name  string
		n     int
		slots int
	}{{"activity", h.OverdueActivities, w.opts.MaxConcurrentActivities}, {"workflow task", h.OverdueWorkflowTasks, w.opts.MaxConcurrentWorkflowTasks}} {
		switch {
		case k.n == 0 || !running:
		case k.n >= k.slots:
			h.Healthy = false
			h.Reason = fmt.Sprintf("all %d %s slots are held by tasks running past their deadline (code ignoring its context?); only a restart frees them", k.slots, k.name)
		default:
			h.Degraded = true
			if h.Reason == "" {
				h.Reason = fmt.Sprintf("%d of %d %s slots are held by tasks running past their deadline", k.n, k.slots, k.name)
			}
		}
	}
	return h
}

// HealthHandler serves Health as JSON: 200 when healthy, 503 when not (Degraded
// alone is 200). Mount it in your service, e.g. at /health/sutra.
func (w *Worker) HealthHandler() http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		h := w.Health()
		code := http.StatusOK
		if !h.Healthy {
			code = http.StatusServiceUnavailable
		}
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(code)
		_ = json.NewEncoder(rw).Encode(h)
	})
}

// recoverTask turns a panic in the SDK's own task code (user code is already
// protected) into a log line and a call to onPanic, instead of a crashed process.
func (w *Worker) recoverTask(what string, onPanic func(msg string)) {
	if r := recover(); r != nil {
		msg := fmt.Sprintf("panic in the Sutra SDK while %s: %v", what, r)
		w.log.Error(msg, "stack", string(debug.Stack()))
		if onPanic != nil {
			func() {
				defer func() { _ = recover() }()
				onPanic(msg)
			}()
		}
	}
}
