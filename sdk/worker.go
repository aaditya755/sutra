package sutra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/debrajrout/sutra/sdk/api"
	"runtime/debug"
	"sync/atomic"
)

// WorkerOptions configure a Worker. Zero values get sensible defaults.
type WorkerOptions struct {
	// MaxConcurrentActivities is how many activities this worker runs at once. Default 100.
	MaxConcurrentActivities int
	// MaxConcurrentWorkflowTasks is how many workflow tasks run at once. Default 10.
	MaxConcurrentWorkflowTasks int
	// ShutdownGrace is how long Stop waits for running tasks before canceling
	// activities and workflow task network requests. Default 10s.
	ShutdownGrace time.Duration
	// WorkflowTaskHeartbeat is how often a running workflow task renews its lease. Default 5s
	// (keep it well below the server's SUTRA_WORKFLOW_TASK_LEASE).
	WorkflowTaskHeartbeat time.Duration
	// MaxWorkflowTaskTime stops renewing the lease of workflow code that runs longer
	// than this (a bug, e.g. an endless loop), so another worker can try. Default 1m.
	MaxWorkflowTaskTime time.Duration
	// WorkflowTaskCompletionTimeout bounds the final save after workflow replay and
	// any staged uploads. The worker renews the lease during this time. Default 2m.
	WorkflowTaskCompletionTimeout time.Duration
	// Identity shows up as the task's owner. Default hostname:pid:random.
	Identity string
	// HealthStallAfter: a poll loop with a free slot that finishes no poll attempt for
	// this long makes Health report unhealthy. Default 3m, at least 2m: one long poll
	// may legitimately last up to 90s (the client's response-header timeout).
	HealthStallAfter time.Duration
	Logger           *slog.Logger
	// ObserveWorkflowReplay receives a timing sample after the worker attempts to
	// report the task result. Calls may run concurrently. Keep the callback fast because
	// it runs before the worker releases the task's concurrency slot.
	ObserveWorkflowReplay func(WorkflowReplayObservation)

	// StickyCacheSize turns on sticky workers (docs/concepts/sticky-workers.md): the
	// worker keeps up to this many workflows in memory between their tasks, and a
	// server with SUTRA_STICKY=on sends their next tasks here with only what is new,
	// so a task's cost no longer grows with the run's history. 0 (default) = off.
	// Memory: each cached workflow holds live state, buffered signals and paused
	// coroutines (one goroutine each).
	StickyCacheSize int

	// Big fan-outs (docs/concepts/payloads-and-gcs.md#big-fan-outs). When a task's
	// completion would be bigger than StagePayloadsOver bytes, payloads of at least
	// StageMinPayload bytes are uploaded first (StageConcurrency requests at once, each
	// up to StageBatchBytes) and the completion carries only their references.
	// Defaults: 4 MiB, 16 KiB, 4, 4 MiB. StagePayloadsOver < 0 never stages.
	StagePayloadsOver int
	StageMinPayload   int
	StageConcurrency  int
	StageBatchBytes   int
	// StageTimeout bounds the uploads of one task (the lease is renewed meanwhile). Default 5m.
	StageTimeout time.Duration
}

// WorkflowReplayObservation measures one SDK replay, excluding HTTP I/O.
type WorkflowReplayObservation struct {
	Duration time.Duration
	// Failed means the replay itself failed, for example due to nondeterminism.
	// A successful replay can still produce a workflow failure command.
	Failed bool
	// Sticky says how the task ran: "off" (no cache), "replay" (full replay from the
	// start), "cached" (a cached workflow ran on with only the new events), or "miss"
	// (a partial task whose run was no longer cached: the full journal was fetched).
	Sticky string
	// Steps is how many journal steps the task carried.
	Steps int
}

type workflowDef struct {
	run func(Context, json.RawMessage) (json.RawMessage, error)
}

type activityDef struct {
	run func(context.Context, json.RawMessage) (json.RawMessage, error)
}

// Worker polls one task queue and runs the workflows and activities registered on it.
type Worker struct {
	c     *Client
	queue string
	opts  WorkerOptions
	log   *slog.Logger

	workflows  map[string]workflowDef
	activities map[string]activityDef

	pollCtx    context.Context
	stopPoll   context.CancelFunc
	actCtx     context.Context // canceled when shutdown grace ends
	stopActs   context.CancelFunc
	pollers    sync.WaitGroup
	running    sync.WaitGroup
	wfSlots    chan struct{}
	actSlots   chan struct{}
	shutdownMu sync.Mutex
	started    bool
	stopped    bool
	pollStates []*pollerState // read by Health
	pollErr    atomic.Value   // string: the latest poll error, for Health

	overdueActs, overdueWFs atomic.Int32 // tasks still running past their limit (Health)

	stickyID string       // this process's cache ID ("" = sticky off)
	cache    *stickyCache // workflows paused between tasks (sticky workers)
}

// NewWorker creates a worker for queue. Register workflows and activities, then call Run or Start.
func NewWorker(c *Client, queue string, opts WorkerOptions) *Worker {
	if opts.MaxConcurrentActivities <= 0 {
		opts.MaxConcurrentActivities = 100
	}
	if opts.MaxConcurrentWorkflowTasks <= 0 {
		opts.MaxConcurrentWorkflowTasks = 10
	}
	if opts.WorkflowTaskHeartbeat <= 0 {
		opts.WorkflowTaskHeartbeat = 5 * time.Second
	}
	if opts.MaxWorkflowTaskTime <= 0 {
		opts.MaxWorkflowTaskTime = time.Minute
	}
	if opts.WorkflowTaskCompletionTimeout <= 0 {
		opts.WorkflowTaskCompletionTimeout = 2 * time.Minute
	}
	if opts.ShutdownGrace <= 0 {
		opts.ShutdownGrace = 10 * time.Second
	}
	if opts.HealthStallAfter <= 0 {
		opts.HealthStallAfter = 3 * time.Minute
	}
	opts.HealthStallAfter = max(opts.HealthStallAfter, minHealthStall)
	if opts.Identity == "" {
		host, _ := os.Hostname()
		opts.Identity = fmt.Sprintf("%s:%d:%s", host, os.Getpid(), uuid.NewString()[:8])
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.StagePayloadsOver == 0 {
		opts.StagePayloadsOver = 4 << 20
	}
	if opts.StageMinPayload <= 0 {
		opts.StageMinPayload = 16 << 10
	}
	if opts.StageConcurrency <= 0 {
		opts.StageConcurrency = 4
	}
	if opts.StageBatchBytes <= 0 {
		opts.StageBatchBytes = 4 << 20
	}
	if opts.StageTimeout <= 0 {
		opts.StageTimeout = 5 * time.Minute
	}
	w := &Worker{c: c, queue: queue, opts: opts, log: opts.Logger.With("queue", queue),
		workflows: map[string]workflowDef{}, activities: map[string]activityDef{},
		wfSlots: make(chan struct{}, opts.MaxConcurrentWorkflowTasks), actSlots: make(chan struct{}, opts.MaxConcurrentActivities)}
	w.pollCtx, w.stopPoll = context.WithCancel(context.Background())
	w.actCtx, w.stopActs = context.WithCancel(context.Background())
	if opts.StickyCacheSize > 0 {
		w.stickyID = uuid.NewString()
		w.cache = newStickyCache(opts.StickyCacheSize)
	}
	return w
}

// WorkflowRegistry is what workflows are registered on: a *Worker, or a *Replayer
// (see NewReplayer) that checks workflow code against exported histories.
type WorkflowRegistry interface {
	addWorkflow(name string, def workflowDef)
}

func (w *Worker) addWorkflow(name string, def workflowDef) { w.workflows[name] = def }

// RegisterWorkflow registers workflow code under a name, on a Worker or a Replayer.
func RegisterWorkflow[In, Out any](w WorkflowRegistry, name string, fn func(Context, In) (Out, error)) {
	w.addWorkflow(name, workflowDef{run: func(ctx Context, raw json.RawMessage) (json.RawMessage, error) {
		var in In
		if len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, NewNonRetryableError("BadInput", "decode workflow input: %v", err)
			}
		}
		out, err := fn(ctx, in)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	}})
}

// RegisterActivity registers activity code under a name.
func RegisterActivity[In, Out any](w *Worker, name string, fn func(context.Context, In) (Out, error)) {
	w.activities[name] = activityDef{run: func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
		var in In
		if len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, NewNonRetryableError("BadInput", "decode activity input: %v", err)
			}
		}
		out, err := fn(ctx, in)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	}}
}

// Start begins polling in the background. Call Stop to shut down.
func (w *Worker) Start() {
	w.shutdownMu.Lock()
	// Publish the pollers together. Stop must not wait before the last Add.
	defer w.shutdownMu.Unlock()
	if w.started || w.stopped {
		return
	}
	w.started = true
	start := func(kind string, slots chan struct{}, poll func() bool) {
		for i := range 2 {
			p := &pollerState{kind: fmt.Sprintf("%s-%d", kind, i+1), startedAt: time.Now()}
			w.pollStates = append(w.pollStates, p)
			w.pollers.Add(1)
			go w.pollLoop(p, slots, poll)
		}
	}
	if len(w.workflows) > 0 {
		start("workflow", w.wfSlots, w.pollWorkflowTask)
	}
	if len(w.activities) > 0 {
		start("activity", w.actSlots, w.pollActivityTask)
	}
}

// Run starts the worker and blocks until stop is closed (e.g. InterruptCh()), then stops gracefully.
func (w *Worker) Run(stop <-chan struct{}) {
	w.Start()
	<-stop
	w.Stop()
}

// InterruptCh returns a channel closed on SIGINT or SIGTERM.
func InterruptCh() <-chan struct{} {
	ch := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		signal.Stop(sig)
		close(ch)
	}()
	return ch
}

// Stop shuts down gracefully:
//  1. stop asking for new tasks;
//  2. give running tasks up to ShutdownGrace to finish;
//  3. cancel remaining activity work and workflow requests. Canceled workflow
//     tasks can be claimed again after their leases expire.
func (w *Worker) Stop() {
	w.shutdownMu.Lock()
	if w.stopped {
		w.shutdownMu.Unlock()
		return
	}
	w.stopped = true
	w.shutdownMu.Unlock()

	w.stopPoll()
	w.pollers.Wait()
	done := make(chan struct{})
	go func() { w.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(w.opts.ShutdownGrace):
		w.log.Info("shutdown grace over; handing back running activities")
		w.stopActs()
		<-done
	}
	w.stopActs()
	if w.cache != nil {
		w.cache.clear()
	}
}

func (w *Worker) pollLoop(p *pollerState, slots chan struct{}, poll func() bool) {
	defer w.pollers.Done()
	defer func() { p.mu.Lock(); p.stopped = true; p.mu.Unlock() }()
	backoff := 100 * time.Millisecond
	for w.pollCtx.Err() == nil {
		p.waitingForSlot(true)
		select { // wait for a free slot before asking for work
		case slots <- struct{}{}:
		case <-w.pollCtx.Done():
			return
		}
		p.waitingForSlot(false)
		// A panic in the poll itself (an SDK bug) must not end the loop or the process:
		// it counts as a failed poll and the loop goes on after a back-off.
		got, _ := w.safePoll(p, poll)
		if got {
			backoff = 100 * time.Millisecond
			continue
		}
		<-slots
		if w.pollCtx.Err() != nil {
			return
		}
		select { // poll failed: back off a little
		case <-w.pollCtx.Done():
		case <-time.After(jitterBackoff(backoff)):
		}
		backoff = min(backoff*2, 5*time.Second)
	}
}

// safePoll runs one poll, recording the outcome for Health. A poll returns true when
// the server answered (a task or an empty queue) and false on an error.
func (w *Worker) safePoll(p *pollerState, poll func() bool) (got, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			w.log.Error("panic in the Sutra SDK poll loop; continuing", "poller", p.kind, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
			got, panicked = false, true
		}
		errText := ""
		if !got {
			errText = w.lastPollError()
			if panicked {
				errText = "panic in poll"
			}
		}
		p.finished(got, errText, panicked)
	}()
	return poll(), false
}

func (w *Worker) lastPollError() string {
	s, _ := w.pollErr.Load().(string)
	return s
}

// ---- workflow tasks ----

// pollWorkflowTask returns true if it got a task (and took ownership of the slot), or if the
// queue was simply empty (slot returned by the caller). It returns false only on errors.
func (w *Worker) pollWorkflowTask() bool {
	var t api.WorkflowTask
	status, err := w.c.t.once(w.pollCtx, http.MethodPost,
		w.c.path("/queues/%s/workflow-tasks/poll", url.PathEscape(w.queue)),
		mustJSON(api.PollRequest{WorkerID: w.opts.Identity, OmitConsumedSignalPayloads: true, StickyID: w.stickyID}), &t)
	if err != nil {
		if w.pollCtx.Err() == nil {
			w.log.Warn("poll workflow task failed", "error", err)
		}
		w.pollErr.Store(err.Error())
		return false
	}
	if status == http.StatusNoContent {
		<-w.wfSlots
		return true
	}
	w.running.Add(1)
	go func() {
		defer w.running.Done()
		defer func() { <-w.wfSlots }()
		// A panic in the SDK's own code (workflow code is already protected) fails the
		// workflow task so it is retried, instead of crashing the service.
		defer w.recoverTask("running a workflow task", func(msg string) {
			w.failWorkflowTask(context.Background(), &t, &api.Error{Type: "WorkerPanic", Message: msg})
		})
		w.runWorkflowTask(&t)
	}()
	return true
}

func (w *Worker) runWorkflowTask(t *api.WorkflowTask) {
	ctx, span := tracer().Start(withTraceParent(w.actCtx, t.TraceParent), "sutra.WorkflowTask "+t.Run.WorkflowType,
		trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(attribute.String("sutra.workflow_id", t.Run.WorkflowID),
			attribute.String("sutra.run_id", t.Run.RunID), attribute.Int("sutra.task_number", t.TaskNumber), attribute.Bool("sutra.partial", t.Partial)))
	defer span.End()
	// A cached workflow is taken out of the cache for the whole task; it goes back
	// only after the server accepted the completion (see sticky.go).
	cached := w.cache.takeFor(t)
	defer func() { cached.close() }()
	stickyMode := "off"
	if w.cache != nil {
		stickyMode = "replay"
	}
	def, ok := w.workflows[t.Run.WorkflowType]
	if !ok {
		w.failWorkflowTask(ctx, t, &api.Error{Type: "UnknownWorkflowType",
			Message: fmt.Sprintf("workflow type %q is not registered on this worker", t.Run.WorkflowType)})
		return
	}
	// One heartbeat owns the lease across replay, staging, and the final save.
	// The replay timer still cuts off workflow code that does not return.
	taskCtx, cancelTask := context.WithCancelCause(ctx)
	defer cancelTask(nil)
	replayTimer := time.AfterFunc(w.opts.MaxWorkflowTaskTime, func() {
		cancelTask(context.DeadlineExceeded)
	})
	defer replayTimer.Stop()
	go func(task *api.WorkflowTask) {
		defer w.recoverTask("renewing a workflow task lease", nil)
		w.workflowTaskHeartbeats(taskCtx, task, cancelTask)
	}(t)
	finished := sync.OnceFunc(w.watchOverdue(taskCtx.Done(), &w.overdueWFs, "workflow task "+t.Run.WorkflowType))
	defer finished()
	if t.Partial && cached == nil {
		// The server sent only what is new, but this worker no longer has the run
		// (evicted, restarted): get the full journal for the same lease.
		full, err := w.fullTask(taskCtx, t)
		if err != nil {
			if !IsLeaseLost(err) && !errors.Is(context.Cause(taskCtx), errLeaseLost) {
				w.log.Warn("get the full workflow task failed; the task is retried after its lease", "workflow_id", t.Run.WorkflowID, "error", err)
			}
			return
		}
		t = full
		stickyMode = "miss"
	}
	var replayStarted time.Time
	if w.opts.ObserveWorkflowReplay != nil {
		replayStarted = time.Now()
	}
	var req *api.CompleteWorkflowTaskRequest
	var keep *replayOutcome
	var failure *api.Error
	if cached != nil {
		stickyMode = "cached"
		req, failure = cached.continueTask(t)
		out := cached.out
		cached.out = nil // this function owns the state now
		if failure == nil && !out.finished {
			keep = out
		} else {
			out.env.disp.close()
		}
	} else {
		req, keep, failure = replayKeep(def, t, w.cache != nil)
	}
	if !replayStarted.IsZero() {
		// Measured now (replay only); reported after the result is sent.
		sample := WorkflowReplayObservation{Duration: time.Since(replayStarted), Failed: failure != nil, Sticky: stickyMode, Steps: len(t.Steps)}
		defer w.observeWorkflowReplay(sample)
	}
	finished()
	defer func() {
		if keep != nil {
			keep.env.disp.close()
		}
	}()
	if !replayTimer.Stop() || taskCtx.Err() != nil {
		return // replay ran out of time, the lease was lost, or the worker stopped
	}
	if failure != nil {
		cancelTask(nil)
		tracingError(span, failure)
		w.failWorkflowTask(ctx, t, failure)
		return
	}
	if keep != nil {
		req.StickyID = w.stickyID
	}
	undo, err := w.stagePayloads(taskCtx, t, req)
	if err != nil {
		cancelTask(nil)
		tracingError(span, err)
		if !IsLeaseLost(err) && !errors.Is(context.Cause(taskCtx), errLeaseLost) {
			w.log.Warn("stage payloads failed; the task is retried after its lease", "workflow_id", t.Run.WorkflowID, "error", err)
		}
		return
	}
	if taskCtx.Err() != nil {
		return
	}
	completeCtx, stopComplete := context.WithTimeout(taskCtx, w.opts.WorkflowTaskCompletionTimeout)
	defer stopComplete()
	err = w.completeTask(completeCtx, t, req, undo)
	cancelTask(nil)
	if err != nil {
		tracingError(span, err)
		if !IsLeaseLost(err) && !errors.Is(context.Cause(taskCtx), errLeaseLost) {
			w.log.Warn("complete workflow task failed", "workflow_id", t.Run.WorkflowID, "error", err)
		}
		return
	}
	if keep != nil {
		keep.env.discardReplayData(!t.Partial)
		w.cache.put(&cachedRun{runID: t.Run.RunID, taskNumber: t.TaskNumber, out: keep})
		keep = nil // the cache now owns the replay state
	}
}

// takeFor returns the cached workflow for task t if it is exactly the state after
// task t.TaskNumber-1, else nil (and drops a stale copy). A full task always replays
// from scratch.
func (c *stickyCache) takeFor(t *api.WorkflowTask) *cachedRun {
	if c == nil {
		return nil
	}
	r := c.take(t.Run.RunID)
	if r == nil {
		return nil
	}
	if !t.Partial || r.taskNumber != t.TaskNumber-1 {
		r.close()
		return nil
	}
	return r
}

// fullTask fetches the full journal of a task this worker holds.
func (w *Worker) fullTask(ctx context.Context, t *api.WorkflowTask) (*api.WorkflowTask, error) {
	var full api.WorkflowTask
	if _, err := w.c.t.do(ctx, http.MethodPost, w.c.path("/workflow-tasks/%d/full", t.TaskID),
		api.FullWorkflowTaskRequest{LeaseToken: t.LeaseToken}, &full); err != nil {
		return nil, err
	}
	if full.Partial || full.TaskNumber != t.TaskNumber || full.LeaseToken != t.LeaseToken {
		return nil, fmt.Errorf("sutra: full workflow task does not match the task (number %d/%d)", full.TaskNumber, t.TaskNumber)
	}
	return &full, nil
}

func (w *Worker) observeWorkflowReplay(sample WorkflowReplayObservation) {
	defer w.recoverTask("observing workflow replay", nil)
	w.opts.ObserveWorkflowReplay(sample)
}

func (w *Worker) workflowTaskHeartbeats(ctx context.Context, t *api.WorkflowTask, cancel context.CancelCauseFunc) {
	tick := time.NewTicker(w.opts.WorkflowTaskHeartbeat)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		_, err := w.c.t.once(ctx, http.MethodPost, w.c.path("/workflow-tasks/%d/heartbeat", t.TaskID),
			mustJSON(api.WorkflowTaskHeartbeatRequest{LeaseToken: t.LeaseToken}), nil)
		if IsLeaseLost(err) {
			cancel(errLeaseLost)
			return
		}
	}
}

func (w *Worker) failWorkflowTask(ctx context.Context, t *api.WorkflowTask, e *api.Error) {
	w.log.Warn("workflow task failed", "workflow_id", t.Run.WorkflowID, "type", e.Type, "error", e.Message)
	_, err := w.c.t.do(ctx, http.MethodPost, w.c.path("/workflow-tasks/%d/fail", t.TaskID),
		api.FailWorkflowTaskRequest{LeaseToken: t.LeaseToken, Error: *e}, nil)
	if err != nil && !IsLeaseLost(err) {
		w.log.Warn("report workflow task failure", "error", err)
	}
}

// replayOutcome is what one replay of a workflow task produced.
type replayOutcome struct {
	env      *wfEnv
	finished bool            // the workflow function returned
	result   json.RawMessage // its result, when it returned nil error
	wfErr    error           // its error
	mismatch *nonDeterminismError
}

// The worker and the Replayer share structural checks. Only a live worker
// may advance beyond the last committed workflow task.
type replayOptions struct {
	offline     bool
	checkInputs bool // Replayer: compare the inputs the code passes with the history's
	keep        bool // sticky workers: leave the coroutines paused (the caller closes them)
}

func runReplayOpts(def workflowDef, t *api.WorkflowTask, o replayOptions) (out *replayOutcome, failure *api.Error) {
	env := newEnv(t)
	env.offline = o.offline
	env.checkInputs = o.checkInputs
	out = &replayOutcome{env: env}
	env.disp.spawn(func(co *coroutine) {
		out.result, out.wfErr = def.run(Context{env: env, co: co, sc: env.root}, t.Run.Input)
		out.finished = true
	})
	defer func() {
		if !o.keep || failure != nil || out.finished {
			env.disp.close()
		}
	}()
	mismatch := func(nd nonDeterminismError) (*replayOutcome, *api.Error) {
		out.mismatch = &nd
		return out, &api.Error{Type: "NonDeterminism", Message: nd.Error()}
	}
	rounds := env.rounds()
	for i, r := range rounds {
		if o.offline || r < env.last {
			env.info.TaskAttempt = max(1, t.Run.ReplayAttempts[r])
		} else {
			env.info.TaskAttempt = t.Attempt
		}
		env.startRound(r)
		bad := env.disp.executeUntilAllBlocked()
		if env.mismatch != nil {
			return mismatch(*env.mismatch)
		}
		if bad != nil {
			return out, panicError(bad)
		}
		// Validate before the current task can consume a new signal or return.
		// Some rounds are skipped because nothing became visible in them.
		if env.historical() {
			for _, seq := range env.cancelDue[r] {
				if env.journal[seq].CancelTask != 0 {
					return mismatch(nonDeterminismError{seq: seq, msg: fmt.Sprintf("step %d: missing workflow cancellation in task %d", seq, r)})
				}
			}
			// A cancel can originate in startRound (outside a workflow coroutine).
			// Previously accepted cancellations have already been suppressed by
			// cancelPending. Never carry a new cancellation into the live task.
			for _, c := range env.commands {
				switch c.Kind {
				case api.CmdCancelActivity, api.CmdCancelChild, api.CmdCancelTimer:
					st := env.journal[c.Seq]
					if st == nil {
						return mismatch(nonDeterminismError{kind: ReplayExtraStep, seq: c.Seq, msg: fmt.Sprintf("step %d: code cancels a step absent from the journal", c.Seq)})
					}
					return mismatch(nonDeterminismError{kind: ReplayExtraStep, seq: c.Seq, msg: fmt.Sprintf("step %d: code now cancels %s %q but the run did not cancel it", c.Seq, st.Kind, st.Name)})
				}
			}
			boundary := i+1 == len(rounds) || (!o.offline && rounds[i+1] == env.last)
			if env.nextSeq <= env.maxSeq && (boundary || out.finished) {
				st := env.journal[env.nextSeq]
				if st == nil {
					return mismatch(nonDeterminismError{kind: ReplayMissingStep, seq: env.nextSeq, msg: fmt.Sprintf("step %d: missing journal entry", env.nextSeq)})
				}
				how := "is waiting for something else"
				if out.finished {
					how = "returned first"
				}
				return mismatch(nonDeterminismError{kind: ReplayMissingStep, seq: env.nextSeq, msg: fmt.Sprintf("step %d: journal has %s %q but code did not call it (the workflow %s)", env.nextSeq, st.Kind, st.Name, how)})
			}
			if out.finished && r < env.last {
				return mismatch(nonDeterminismError{kind: ReplayOutcome, msg: fmt.Sprintf("workflow returned in historical task %d before task %d", r, env.last)})
			}
		}
		if out.finished {
			break
		}
	}
	return out, nil
}

func panicError(bad *coroutine) *api.Error {
	return &api.Error{Type: "Panic", Message: fmt.Sprintf("%v\n%s", bad.panicV, bad.stack)}
}

// replay runs a workflow task and returns the new commands plus what this
// task saw for the first time.
func replay(def workflowDef, t *api.WorkflowTask) (*api.CompleteWorkflowTaskRequest, *api.Error) {
	req, _, failure := replayKeep(def, t, false)
	return req, failure
}

// replayKeep is replay; with keep (sticky workers) it also returns the workflow with
// its coroutines still paused, unless the workflow finished or failed.
func replayKeep(def workflowDef, t *api.WorkflowTask, keep bool) (*api.CompleteWorkflowTaskRequest, *replayOutcome, *api.Error) {
	out, failure := runReplayOpts(def, t, replayOptions{keep: keep})
	if failure != nil {
		return nil, nil, failure
	}
	req := completion(out, t)
	if !keep || out.finished {
		return req, nil, nil
	}
	return req, out, nil
}

// completion builds the request that completes task t from what the code did.
func completion(out *replayOutcome, t *api.WorkflowTask) *api.CompleteWorkflowTaskRequest {
	env := out.env
	env.finalCommands()
	req := &api.CompleteWorkflowTaskRequest{LeaseToken: t.LeaseToken, TaskNumber: t.TaskNumber, Commands: env.commands}
	if out.finished {
		req.Commands = append(req.Commands, closeCommand(out, env))
	}
	for _, st := range t.Steps {
		if api.StepClosed(st.Status) && st.SeenTask == 0 {
			req.SeenSteps = append(req.SeenSteps, st.Seq)
		}
	}
	for _, sg := range t.Signals {
		if sg.SeenTask == 0 {
			req.SeenSignals = append(req.SeenSignals, sg.ID)
		}
	}
	return req
}

// closeCommand is the command that closes the run after the workflow function returned.
func closeCommand(out *replayOutcome, env *wfEnv) api.Command {
	var can *ContinueAsNewError
	switch {
	case out.wfErr == nil:
		return api.Command{Kind: api.CmdCompleteWorkflow, Output: out.result}
	case errors.As(out.wfErr, &can):
		return api.Command{Kind: api.CmdContinueAsNew, Input: can.Input}
	case IsCanceled(out.wfErr) && env.root.canceled:
		return api.Command{Kind: api.CmdCancelWorkflow, Error: toAPIError(out.wfErr)}
	default:
		return api.Command{Kind: api.CmdFailWorkflow, Error: toAPIError(out.wfErr)}
	}
}

// ---- activity tasks ----

func (w *Worker) pollActivityTask() bool {
	var t api.ActivityTask
	status, err := w.c.t.once(w.pollCtx, http.MethodPost,
		w.c.path("/queues/%s/activity-tasks/poll", url.PathEscape(w.queue)), mustJSON(api.PollRequest{WorkerID: w.opts.Identity}), &t)
	if err != nil {
		if w.pollCtx.Err() == nil {
			w.log.Warn("poll activity task failed", "error", err)
		}
		w.pollErr.Store(err.Error())
		return false
	}
	if status == http.StatusNoContent {
		<-w.actSlots
		return true
	}
	w.running.Add(1)
	go func() {
		defer w.running.Done()
		defer func() { <-w.actSlots }()
		// A panic in the SDK's own code (activity code is already protected) fails this
		// attempt so the retry policy applies, instead of crashing the service.
		defer w.recoverTask("running an activity", func(msg string) {
			w.finishActivity(context.Background(), &t, nil, &api.Error{Type: "WorkerPanic", Message: msg})
		})
		w.runActivityTask(&t)
	}()
	return true
}

func (w *Worker) runActivityTask(t *api.ActivityTask) {
	bg := context.Background()
	def, ok := w.activities[t.Name]
	if !ok {
		w.finishActivity(bg, t, nil, &api.Error{Type: "UnknownActivity",
			Message: fmt.Sprintf("activity %q is not registered on queue %q", t.Name, w.queue)})
		return
	}
	state := &activityState{prev: t.Heartbeat, info: ActivityInfo{WorkflowID: t.WorkflowID, RunID: t.RunID,
		WorkflowType: t.WorkflowType, Name: t.Name, Attempt: t.Attempt, IdempotencyKey: t.IdempotencyKey}}
	_, span := tracer().Start(withTraceParent(bg, t.TraceParent), "sutra.Activity "+t.Name, trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attribute.String("sutra.workflow_id", t.WorkflowID), attribute.String("sutra.run_id", t.RunID),
			attribute.Int("sutra.seq", t.Seq), attribute.Int("sutra.attempt", t.Attempt)))
	defer span.End()
	bg = trace.ContextWithSpan(bg, span) // result calls carry the activity's span
	ctx, cancel := context.WithCancelCause(trace.ContextWithSpan(context.WithValue(w.actCtx, activityKey{}, state), span))
	defer cancel(nil)
	if t.Deadline != nil {
		state.info.Deadline = *t.Deadline
		var c2 context.CancelFunc
		ctx, c2 = context.WithDeadline(ctx, *t.Deadline)
		defer c2()
	}

	// A leased task can spend its remaining budget downloading input or in
	// transit. Let the server record the timeout without invoking user code.
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return
	}

	// Background heartbeats: send the latest details, never block the activity.
	hbDone := make(chan struct{})
	if hb := t.Options.HeartbeatTimeout.D(); hb > 0 {
		go func() {
			// heartbeatLoop closes hbDone itself (deferred), also when it panics.
			defer w.recoverTask("sending activity heartbeats", nil)
			w.heartbeatLoop(ctx, cancel, t, state, hb, hbDone)
		}()
	} else {
		close(hbDone)
	}

	finished := w.watchOverdue(ctx.Done(), &w.overdueActs, "activity "+t.Name)
	out, err := safeRun(ctx, def, t.Input)
	finished()
	shutdownCanceled := err != nil && w.actCtx.Err() != nil
	lostLease := errors.Is(context.Cause(ctx), errLeaseLost)
	cancelRequested := errors.Is(context.Cause(ctx), errCancelRequested)
	cancel(errActivityDone)
	<-hbDone

	if shutdownCanceled && !lostLease {
		// Shutdown canceled it: hand it back so another worker starts it now.
		_, rerr := w.c.t.do(bg, http.MethodPost, w.c.path("/tasks/%d/release", t.TaskID), api.ReleaseTaskRequest{LeaseToken: t.LeaseToken}, nil)
		if rerr != nil && !IsLeaseLost(rerr) {
			w.log.Warn("release activity failed", "error", rerr)
		}
		return
	}
	if lostLease {
		w.log.Info("activity lost its lease; dropping result", "workflow_id", t.WorkflowID, "activity", t.Name)
		return
	}
	if err != nil && cancelRequested {
		w.finishActivity(bg, t, nil, &api.Error{Type: "Canceled", Message: "activity canceled by the workflow"})
		return
	}
	if err != nil {
		tracingError(span, err)
		failure := toAPIError(err)
		if t.Deadline != nil && !time.Now().Before(*t.Deadline) && errors.Is(err, context.DeadlineExceeded) {
			// The attempt ran out of time; report it as the timeout it is, so retry rules and
			// callers see the same error type as when the server detects it.
			failure = &api.Error{Type: "StartToCloseTimeout", Message: "activity attempt ran past its start-to-close timeout"}
		}
		w.finishActivity(bg, t, nil, failure)
		return
	}
	w.finishActivity(bg, t, out, nil)
}

var (
	errActivityDone    = errors.New("activity finished")
	errLeaseLost       = errors.New("lease lost")
	errCancelRequested = errors.New("workflow requested cancel")
)

func (w *Worker) heartbeatLoop(ctx context.Context, cancel context.CancelCauseFunc, t *api.ActivityTask, s *activityState, timeout time.Duration, done chan struct{}) {
	defer close(done)
	interval := min(max(timeout/3, time.Millisecond), 30*time.Second)
	tick := time.NewTicker(interval)
	defer tick.Stop()
	// The lease runs out `timeout` after the last heartbeat the server accepted. A
	// heartbeat that is slow but arrives before then still keeps the lease, so give
	// each request until then instead of cutting it off at the next tick (which, with
	// a briefly slow server, turned live workers into "timed out" ones).
	lastOK := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		details, recordedAt, ok := s.takeHeartbeat()
		if !ok || time.Since(recordedAt) >= timeout {
			continue // no fresh progress to report
		}
		wait := max(time.Until(lastOK.Add(timeout)), interval)
		hctx, hcancel := context.WithTimeout(ctx, wait)
		var resp api.HeartbeatResponse
		status, err := w.c.t.do(hctx, http.MethodPost, w.c.path("/activity-tasks/%d/heartbeat", t.TaskID),
			api.HeartbeatRequest{LeaseToken: t.LeaseToken, Details: details}, &resp)
		hcancel()
		if IsLeaseLost(err) {
			cancel(errLeaseLost)
			return
		}
		if err != nil && ctx.Err() == nil && (temporary(status, err) || errors.Is(err, context.DeadlineExceeded)) {
			s.retryHeartbeat(details, recordedAt, timeout)
		}
		if err == nil {
			lastOK = time.Now()
		}
		if err == nil && resp.CancelRequested {
			cancel(errCancelRequested)
			return
		}
	}
}

func safeRun(ctx context.Context, def activityDef, input json.RawMessage) (out json.RawMessage, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &api.Error{Type: "Panic", Message: fmt.Sprint(r)}
		}
	}()
	return def.run(ctx, input)
}

func (w *Worker) finishActivity(ctx context.Context, t *api.ActivityTask, out json.RawMessage, failure *api.Error) {
	var err error
	if failure != nil {
		_, err = w.c.t.do(ctx, http.MethodPost, w.c.path("/activity-tasks/%d/fail", t.TaskID),
			api.FailActivityRequest{LeaseToken: t.LeaseToken, Error: *failure}, nil)
	} else {
		_, err = w.c.t.do(ctx, http.MethodPost, w.c.path("/activity-tasks/%d/complete", t.TaskID),
			api.CompleteActivityRequest{LeaseToken: t.LeaseToken, Output: out}, nil)
	}
	if err != nil && !IsLeaseLost(err) {
		w.log.Warn("report activity result failed", "workflow_id", t.WorkflowID, "activity", t.Name, "error", err)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// tracingError marks a span failed with at most 256 bytes of the error text: panic
// stacks and workflow error messages can be long or carry data, and spans leave the
// process. (Spans carry sutra.workflow_id and sutra.run_id; see docs/concepts/tracing.md.)
func tracingError(span trace.Span, err error) {
	if err != nil && span.IsRecording() {
		msg := err.Error()
		if len(msg) > 256 {
			msg = msg[:256] + "…"
		}
		span.AddEvent("exception", trace.WithAttributes(attribute.String("exception.message", msg)))
		span.SetStatus(codes.Error, msg)
	}
}
