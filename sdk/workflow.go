package sutra

import (
	"bytes"
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/sdk/api"
)

// Error is the error type for activity and workflow failures.
// Type lets callers branch on the kind of failure; NonRetryable stops retries.
type Error = api.Error

// NewError returns an error with a type. Activities return it to say what went wrong.
func NewError(errType, format string, a ...any) *Error {
	return &Error{Type: errType, Message: fmt.Sprintf(format, a...)}
}

// NewNonRetryableError returns an error that fails the activity at once, with no more attempts.
func NewNonRetryableError(errType, format string, a ...any) *Error {
	return &Error{Type: errType, Message: fmt.Sprintf(format, a...), NonRetryable: true}
}

// ErrCanceled is returned by durable calls whose context was canceled.
var ErrCanceled = &Error{Type: "Canceled", Message: "canceled"}

// IsCanceled reports whether err is (or wraps) a cancellation.
func IsCanceled(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Type == "Canceled"
}

// Context is passed to workflow code. Use it for every durable call:
// ExecuteActivity, Sleep, Run, GetSignalChannel, ExecuteChildWorkflow, Go, Now, NewUUID.
//
// Never use time.Now, time.Sleep, rand, goroutines, channels or network/disk I/O
// directly inside workflow code: they would not be the same on replay.
type Context struct {
	env *wfEnv
	co  *coroutine
	sc  *scope
}

// Err returns ErrCanceled once ctx is canceled, else nil.
func (c Context) Err() error {
	if c.sc.canceled {
		return ErrCanceled
	}
	return nil
}

// Done returns a Future that becomes ready when ctx is canceled (use it in a Selector).
func (c Context) Done() Future[struct{}] { return Future[struct{}]{c.sc.doneFuture()} }

// WorkflowInfo describes the running workflow.
type WorkflowInfo struct {
	WorkflowID   string
	RunID        string
	WorkflowType string
	Queue        string
	TaskAttempt  int
	TaskNumber   int
	// ScheduledFor is the schedule fire time this run stands for (schedule and backfill runs).
	// Use it, not the clock, to decide which day/period to process.
	ScheduledFor *time.Time
	// Deadline is when this run closes as TIMED_OUT if still open (nil = no timeout).
	Deadline *time.Time
}

func GetWorkflowInfo(ctx Context) WorkflowInfo { return ctx.env.info }

// nonDeterminismError is raised when workflow code makes a different call than the journal recorded.
type nonDeterminismError struct {
	msg   string
	seq   int  // the journal step it is about (0 = not about one step, e.g. a version check)
	input bool // the step matches but its input differs (Replayer input check only)
}

func (e nonDeterminismError) Error() string { return "non-deterministic workflow: " + e.msg }

// ---- cancel scopes ----

// scope is one level of cancellation. Canceling a scope cancels its children.
type scope struct {
	env      *wfEnv
	canceled bool
	handlers []func()
	children []*scope
	done     *future
}

func newScope(env *wfEnv, parent *scope) *scope {
	s := &scope{env: env}
	if parent != nil {
		parent.children = append(parent.children, s)
		s.canceled = parent.canceled
	}
	return s
}

func (s *scope) onCancel(fn func()) {
	if s.canceled {
		fn()
		return
	}
	s.handlers = append(s.handlers, fn)
}

func (s *scope) cancel() {
	if s.canceled {
		return
	}
	s.canceled = true
	for _, h := range s.handlers {
		h()
	}
	s.handlers = nil
	if s.done != nil && !s.done.ready {
		s.done.set(nil, nil)
	}
	for _, c := range s.children {
		c.cancel()
	}
	s.env.disp.progress++
}

func (s *scope) doneFuture() *future {
	if s.done == nil {
		s.done = s.env.newFuture()
		if s.canceled {
			s.done.set(nil, nil)
		}
	}
	return s.done
}

// CancelFunc cancels a context made by WithCancel.
type CancelFunc func()

// WithCancel returns a child context and a function that cancels it. Canceling it
// cancels the activities, timers and child workflows started with it.
func WithCancel(ctx Context) (Context, CancelFunc) {
	sc := newScope(ctx.env, ctx.sc)
	return Context{env: ctx.env, co: ctx.co, sc: sc}, sc.cancel
}

// NewDisconnectedContext returns a context that is not canceled when ctx is.
// Use it for cleanup work after the workflow was asked to cancel.
func NewDisconnectedContext(ctx Context) Context {
	return Context{env: ctx.env, co: ctx.co, sc: newScope(ctx.env, nil)}
}

// ---- futures ----

type future struct {
	ready bool
	out   json.RawMessage
	err   error
	env   *wfEnv
}

func (f *future) set(out json.RawMessage, err error) {
	if f.ready {
		return
	}
	f.ready, f.out, f.err = true, out, err
	f.env.disp.progress++
}

// Future is the result of a durable call that may finish later.
type Future[T any] struct{ f *future }

// Get blocks the workflow until the result is ready, then decodes it.
func (f Future[T]) Get(ctx Context) (T, error) {
	var v T
	for !f.f.ready {
		ctx.co.yield()
	}
	ctx.env.disp.progress++ // this coroutine moved on; others may now be unblocked
	if f.f.err != nil {
		return v, f.f.err
	}
	if len(f.f.out) > 0 && string(f.f.out) != "null" {
		if err := json.Unmarshal(f.f.out, &v); err != nil {
			return v, fmt.Errorf("sutra: decode result: %w", err)
		}
	}
	return v, nil
}

// IsReady reports whether Get would return without waiting.
func (f Future[T]) IsReady() bool { return f.f.ready }

func (f Future[T]) base() *future { return f.f }

// ---- the replay environment of one workflow task ----

// Replay runs the workflow code once per past workflow task ("round"), showing it
// only the results that task had seen. So the code takes exactly the same path it
// took the first time, even with several coroutines or Selectors racing.
type wfEnv struct {
	info           WorkflowInfo
	journal        map[int]api.Step
	maxSeq         int
	pendingSignals []*api.Signal // sorted by the round when each signal becomes visible
	readySignals   map[string]*signalHeap
	taken          map[int64]bool
	nextSeq        int
	round, last    int
	commands       []api.Command
	disp           *dispatcher
	waiting        map[int]*future // activity / timer / child steps not yet resolved
	versions       map[string]int
	tags           map[string]any
	startTags      []byte
	state          json.RawMessage
	startState     []byte
	root           *scope
	cancelSeen     bool
	historyClosed  bool // replaying a closed run's history (Replayer): there is no "later"
	checkInputs    bool // Replayer: compare step inputs with the history (replay_inputs.go)
}

func newEnv(t *api.WorkflowTask) *wfEnv {
	e := &wfEnv{
		info: WorkflowInfo{WorkflowID: t.Run.WorkflowID, RunID: t.Run.RunID, WorkflowType: t.Run.WorkflowType,
			Queue: t.Run.Queue, TaskAttempt: t.Attempt, TaskNumber: t.TaskNumber,
			ScheduledFor: t.Run.ScheduledFor, Deadline: t.Run.Deadline},
		journal:  make(map[int]api.Step, len(t.Steps)),
		taken:    map[int64]bool{},
		nextSeq:  1,
		last:     t.TaskNumber,
		disp:     &dispatcher{},
		waiting:  map[int]*future{},
		versions: map[string]int{},
		tags:     map[string]any{},
		state:    t.Run.State,
	}
	for _, s := range t.Steps {
		e.journal[s.Seq] = s
		e.maxSeq = max(e.maxSeq, s.Seq)
	}
	if len(t.Signals) > 0 {
		e.readySignals = make(map[string]*signalHeap)
		e.pendingSignals = make([]*api.Signal, 0, len(t.Signals))
		for i := range t.Signals {
			s := &t.Signals[i]
			if s.SeenTask >= 0 && s.SeenTask <= e.last {
				e.pendingSignals = append(e.pendingSignals, s)
			}
		}
		sort.Slice(e.pendingSignals, func(i, j int) bool {
			a, b := e.pendingSignals[i].SeenTask, e.pendingSignals[j].SeenTask
			if a == 0 {
				a = e.last
			}
			if b == 0 {
				b = e.last
			}
			return a < b
		})
	}
	for k, v := range t.Run.Versions {
		e.versions[k] = v
	}
	for k, v := range t.Run.Tags {
		e.tags[k] = v
	}
	e.startTags, _ = json.Marshal(e.tags)
	e.startState = t.Run.State
	e.root = newScope(e, nil)
	return e
}

func (e *wfEnv) seen(task int) bool {
	return (task > 0 && task <= e.round) || (task == 0 && e.round == e.last)
}

func (e *wfEnv) stepVisible(s *api.Step) bool { return api.StepClosed(s.Status) && e.seen(s.SeenTask) }

// rounds returns the past task numbers at which something new became visible, plus the current one.
func (e *wfEnv) rounds() []int {
	set := map[int]bool{1: true, e.last: true}
	for _, s := range e.journal {
		if s.SeenTask > 0 && s.SeenTask < e.last {
			set[s.SeenTask] = true
		}
	}
	for _, s := range e.pendingSignals {
		if s.SeenTask > 0 && s.SeenTask < e.last {
			set[s.SeenTask] = true
		}
	}
	out := make([]int, 0, len(set))
	for r := range set {
		out = append(out, r)
	}
	sort.Ints(out)
	return out
}

// startRound makes the results seen by task r visible and wakes what they unblock.
func (e *wfEnv) startRound(r int) {
	e.round = r
	for seq, f := range e.waiting {
		if s, ok := e.journal[seq]; ok && e.stepVisible(&s) {
			f.set(stepResult(&s))
			delete(e.waiting, seq)
		}
	}
	for len(e.pendingSignals) > 0 && e.seen(e.pendingSignals[0].SeenTask) {
		s := e.pendingSignals[0]
		e.pendingSignals = e.pendingSignals[1:]
		ready := e.readySignals[s.Name]
		if ready == nil {
			ready = &signalHeap{}
			e.readySignals[s.Name] = ready
		}
		heap.Push(ready, s)
		if s.Name == api.CancelSignal && !e.cancelSeen {
			e.cancelSeen = true
			e.root.cancel()
		}
	}
}

// step allocates the next seq and returns the journal entry for it, if any.
// It panics with nonDeterminismError if the journal recorded a different call there.
func (e *wfEnv) step(kind, name string) (int, *api.Step) {
	seq := e.nextSeq
	e.nextSeq++
	s, ok := e.journal[seq]
	if !ok {
		return seq, nil
	}
	if s.Kind != kind || s.Name != name {
		panic(nonDeterminismError{msg: fmt.Sprintf("step %d: journal has %s %q but code now calls %s %q", seq, s.Kind, s.Name, kind, name), seq: seq})
	}
	return seq, &s
}

func (e *wfEnv) newFuture() *future { return &future{env: e} }

// pending registers a future for an activity/timer/child step and resolves it if its result is visible.
func (e *wfEnv) pending(seq int, s *api.Step) *future {
	f := e.newFuture()
	if s != nil && e.stepVisible(s) {
		f.set(stepResult(s))
	} else {
		e.waiting[seq] = f
	}
	return f
}

// cancelPending sets up what happens when sc is canceled while the step is pending:
// the future fails with ErrCanceled and (unless already done) a cancel command is sent.
func (e *wfEnv) cancelPending(sc *scope, seq int, f *future, cmdKind string) {
	sc.onCancel(func() {
		if f.ready {
			return
		}
		s, inJournal := e.journal[seq]
		if !inJournal || (!s.CancelRequested && !api.StepClosed(s.Status)) {
			e.commands = append(e.commands, api.Command{Kind: cmdKind, Seq: seq})
		}
		delete(e.waiting, seq)
		f.set(nil, ErrCanceled)
	})
}

func stepResult(s *api.Step) (json.RawMessage, error) {
	if s.Status == api.StepFailed || s.Status == api.StepCanceled {
		if s.Error != nil {
			return nil, s.Error
		}
		return nil, &Error{Type: "Unknown", Message: "step failed"}
	}
	return s.Output, nil
}

// ---- durable calls ----

// ActivityOptions configure one activity call. Queue and StartToClose (or HeartbeatTimeout) are the important ones.
type ActivityOptions struct {
	// Queue whose workers run the activity. Default: the workflow's own queue.
	Queue string
	// StartToClose is the max time for one attempt. Default 10m if HeartbeatTimeout is also unset.
	StartToClose time.Duration
	// HeartbeatTimeout is the max silence between heartbeats before the attempt counts as dead.
	// Set it for long activities and call RecordHeartbeat regularly. It is also how fast a
	// running activity learns it was canceled.
	HeartbeatTimeout time.Duration
	// ScheduleToClose is the max time for all attempts together. 0 = no limit.
	ScheduleToClose time.Duration
	// RetryPolicy: nil = retry forever with 1s, 2s, 4s ... up to 100s between attempts.
	RetryPolicy *RetryPolicy
}

// RetryPolicy decides if and when a failed activity runs again.
type RetryPolicy struct {
	InitialInterval    time.Duration
	BackoffCoefficient float64
	MaxInterval        time.Duration
	MaxAttempts        int // 0 = unlimited
	NonRetryableTypes  []string
}

func (o ActivityOptions) toAPI(defaultQueue string) *api.ActivityOptions {
	q := o.Queue
	if q == "" {
		q = defaultQueue
	}
	out := &api.ActivityOptions{Queue: q, StartToClose: api.Duration(o.StartToClose),
		HeartbeatTimeout: api.Duration(o.HeartbeatTimeout), ScheduleToClose: api.Duration(o.ScheduleToClose)}
	if p := o.RetryPolicy; p != nil {
		out.RetryPolicy = &api.RetryPolicy{InitialInterval: api.Duration(p.InitialInterval), BackoffCoefficient: p.BackoffCoefficient,
			MaxInterval: api.Duration(p.MaxInterval), MaxAttempts: p.MaxAttempts, NonRetryableTypes: p.NonRetryableTypes}
	}
	return out
}

// ExecuteActivity schedules the activity registered as name and returns a Future for its result.
// The activity runs at least once on some worker; it is retried per the options until it succeeds
// or the retry policy gives up, in which case Get returns a *sutra.Error.
// If ctx is canceled first, Get returns ErrCanceled and the activity is canceled.
func ExecuteActivity[T any](ctx Context, name string, input any, opts ActivityOptions) Future[T] {
	e := ctx.env
	if ctx.sc.canceled {
		f := e.newFuture()
		f.set(nil, ErrCanceled)
		return Future[T]{f}
	}
	seq, s := e.step(api.KindActivity, name)
	e.checkInput(seq, s, input)
	if s == nil {
		in, err := json.Marshal(input)
		if err != nil {
			panic(fmt.Errorf("sutra: encode activity input: %w", err))
		}
		e.commands = append(e.commands, api.Command{Kind: api.CmdScheduleActivity, Seq: seq, Name: name, Input: in,
			Activity: opts.toAPI(e.info.Queue)})
	}
	f := e.pending(seq, s)
	e.cancelPending(ctx.sc, seq, f, api.CmdCancelActivity)
	return Future[T]{f}
}

// NewTimer returns a Future that becomes ready after d. It survives restarts and deploys.
// If ctx is canceled first, the timer is canceled and Get returns ErrCanceled.
func NewTimer(ctx Context, d time.Duration) Future[struct{}] {
	e := ctx.env
	if ctx.sc.canceled {
		f := e.newFuture()
		f.set(nil, ErrCanceled)
		return Future[struct{}]{f}
	}
	seq, s := e.step(api.KindTimer, "timer")
	if s == nil {
		e.commands = append(e.commands, api.Command{Kind: api.CmdStartTimer, Seq: seq, Name: "timer", Duration: api.Duration(d)})
	}
	f := e.pending(seq, s)
	e.cancelPending(ctx.sc, seq, f, api.CmdCancelTimer)
	return Future[struct{}]{f}
}

// Sleep pauses the workflow for d (seconds to months). The workflow is not kept in
// memory meanwhile. Returns ErrCanceled if ctx is canceled first.
func Sleep(ctx Context, d time.Duration) error {
	_, err := NewTimer(ctx, d).Get(ctx)
	return err
}

// Run runs fn once, inline, and saves its result in the journal. On replay the saved
// result is returned and fn is not run again. Use it for short, quick work
// (a DB read, an ID) — not for slow calls (use an activity). If the worker crashes
// before the result is saved, fn runs again, so it should be safe to repeat.
func Run[T any](ctx Context, name string, fn func() (T, error)) (T, error) {
	e := ctx.env
	seq, s := e.step(api.KindLocal, name)
	f := e.newFuture()
	if s != nil {
		f.set(stepResult(s))
		return Future[T]{f}.Get(ctx)
	}
	v, err := fn()
	cmd := api.Command{Kind: api.CmdRecordLocal, Seq: seq, Name: name}
	if err != nil {
		cmd.Error = toAPIError(err)
		f.set(nil, cmd.Error)
	} else {
		out, merr := json.Marshal(v)
		if merr != nil {
			panic(fmt.Errorf("sutra: encode result of %q: %w", name, merr))
		}
		cmd.Output = out
		f.set(out, nil)
	}
	e.commands = append(e.commands, cmd)
	return Future[T]{f}.Get(ctx)
}

// Now returns the current time, saved in the journal so replays see the same value.
func Now(ctx Context) time.Time {
	t, _ := Run(ctx, "sutra.now", func() (time.Time, error) { return time.Now().UTC(), nil })
	return t
}

// NewUUID returns a random UUID, saved in the journal so replays see the same value.
func NewUUID(ctx Context) string {
	id, _ := Run(ctx, "sutra.uuid", func() (string, error) { return uuid.NewString(), nil })
	return id
}

// Await blocks until cond returns true. cond may only read workflow variables
// (changed by other coroutines, signal handlers, etc.).
func Await(ctx Context, cond func() bool) {
	for !cond() {
		ctx.co.yield()
	}
	ctx.env.disp.progress++
}

// Go starts fn as a workflow coroutine (the deterministic version of a goroutine).
func Go(ctx Context, fn func(ctx Context)) {
	e := ctx.env
	sc := ctx.sc
	e.disp.spawn(func(co *coroutine) { fn(Context{env: e, co: co, sc: sc}) })
}

// ---- child workflows ----

// ChildOptions configure a child workflow.
type ChildOptions struct {
	// ID of the child workflow. Required.
	ID string
	// Queue of the child. Default: the parent's queue.
	Queue string
	// ParentClosePolicy: what happens to the child if the parent closes first.
	// api.ParentCloseTerminate (default), api.ParentCloseRequestCancel or api.ParentCloseAbandon.
	ParentClosePolicy string
	Tags              map[string]any
	// ExecutionTimeout limits the child's whole workflow (across continue-as-new); RunTimeout one run.
	// A child that passes it closes as TIMED_OUT and this future fails. 0 = none.
	ExecutionTimeout time.Duration
	RunTimeout       time.Duration
}

// ExecuteChildWorkflow starts a child workflow and returns a Future for its result.
// If the ID is already running, Get returns an error of type ChildAlreadyStarted.
// If ctx is canceled first, the child is asked to cancel and Get returns ErrCanceled.
func ExecuteChildWorkflow[T any](ctx Context, opts ChildOptions, workflowType string, input any) Future[T] {
	e := ctx.env
	if ctx.sc.canceled {
		f := e.newFuture()
		f.set(nil, ErrCanceled)
		return Future[T]{f}
	}
	seq, s := e.step(api.KindChild, workflowType)
	e.checkInput(seq, s, input)
	if s == nil {
		in, err := json.Marshal(input)
		if err != nil {
			panic(fmt.Errorf("sutra: encode child input: %w", err))
		}
		e.commands = append(e.commands, api.Command{Kind: api.CmdStartChild, Seq: seq, Name: workflowType, Input: in,
			Child: &api.ChildOptions{WorkflowID: opts.ID, Queue: opts.Queue, ParentClosePolicy: opts.ParentClosePolicy, Tags: opts.Tags,
				ExecutionTimeout: api.Duration(opts.ExecutionTimeout), RunTimeout: api.Duration(opts.RunTimeout)}})
	}
	f := e.pending(seq, s)
	e.cancelPending(ctx.sc, seq, f, api.CmdCancelChild)
	return Future[T]{f}
}

// ---- continue-as-new ----

// ContinueAsNewError, returned from a workflow, closes this run and starts a fresh
// run of the same workflow (same ID) with a new input. Use it to keep very long
// loops from growing a huge journal.
type ContinueAsNewError struct{ Input json.RawMessage }

func (e *ContinueAsNewError) Error() string { return "continue as new" }

func NewContinueAsNewError(ctx Context, input any) error {
	b, err := json.Marshal(input)
	if err != nil {
		panic(fmt.Errorf("sutra: encode continue-as-new input: %w", err))
	}
	return &ContinueAsNewError{Input: b}
}

// ---- versioning ----

// DefaultVersion is what GetVersion returns for runs that passed this point before the change existed.
const DefaultVersion = -1

// GetVersion lets you change workflow code safely while runs are in flight.
// New runs get maxSupported; runs that already passed this point with the old code
// get DefaultVersion. Branch on the result:
//
//	if sutra.GetVersion(ctx, "add-fraud-check", sutra.DefaultVersion, 1) == 1 { ... new step ... }
func GetVersion(ctx Context, changeID string, minSupported, maxSupported int) int {
	e := ctx.env
	if v, ok := e.versions[changeID]; ok {
		if v < minSupported || v > maxSupported {
			panic(nonDeterminismError{msg: fmt.Sprintf("version %d of %q is no longer supported (code supports %d..%d)", v, changeID, minSupported, maxSupported)})
		}
		return v
	}
	v := maxSupported
	if e.maxSeq >= e.nextSeq || e.historyClosed {
		// This run already went past here with the old code (or, for a closed run's
		// history, closed without ever reaching this point).
		v = DefaultVersion
	} else {
		e.commands = append(e.commands, api.Command{Kind: api.CmdSetVersion, Name: changeID, Version: v})
	}
	e.versions[changeID] = v
	if v < minSupported {
		panic(nonDeterminismError{msg: fmt.Sprintf("run predates change %q and the old code path (DefaultVersion) was removed", changeID)})
	}
	return v
}

// ---- tags and live state ----

// SetTags adds or changes the run's search tags (see Client.ListWorkflows).
func SetTags(ctx Context, tags map[string]any) {
	for k, v := range tags {
		ctx.env.tags[k] = v
	}
}

// SetState publishes the workflow's current state (e.g. progress). Read it with
// Client.Describe — it works even when no worker is running. Keep it small.
func SetState(ctx Context, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Errorf("sutra: encode state: %w", err))
	}
	ctx.env.state = b
}

// finalCommands adds tag/state updates when they changed during this task.
func (e *wfEnv) finalCommands() {
	if b, _ := json.Marshal(e.tags); !bytes.Equal(b, e.startTags) {
		e.commands = append(e.commands, api.Command{Kind: api.CmdSetTags, Tags: e.tags})
	}
	if !bytes.Equal(e.state, e.startState) {
		e.commands = append(e.commands, api.Command{Kind: api.CmdSetState, Output: e.state})
	}
}

// ---- signals ----

// SignalChannel receives signals of one name, in the order they were sent.
type SignalChannel struct {
	env  *wfEnv
	name string
}

// Visibility follows workflow-task order, which can differ from signal ID order.
// A channel always receives the oldest signal among those already visible.
type signalHeap []*api.Signal

func (h signalHeap) Len() int           { return len(h) }
func (h signalHeap) Less(i, j int) bool { return h[i].ID < h[j].ID }
func (h signalHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *signalHeap) Push(v any)        { *h = append(*h, v.(*api.Signal)) }
func (h *signalHeap) Pop() any {
	i := len(*h) - 1
	s := (*h)[i]
	(*h)[i] = nil
	*h = (*h)[:i]
	return s
}

// GetSignalChannel returns the channel for signals called name.
func GetSignalChannel(ctx Context, name string) SignalChannel {
	return SignalChannel{env: ctx.env, name: name}
}

// available reports whether a signal can be received now.
func (c SignalChannel) available() bool { return c.next() != nil }

func (c SignalChannel) next() *api.Signal {
	ready := c.env.readySignals[c.name]
	if ready == nil {
		return nil
	}
	for ready.Len() > 0 {
		s := (*ready)[0]
		if !c.env.taken[s.ID] {
			return s
		}
		heap.Pop(ready)
	}
	return nil
}

// take receives the next available signal (the caller checked available).
func (c SignalChannel) take(out any) {
	e := c.env
	seq, s := e.step(api.KindSignal, c.name)
	var payload json.RawMessage
	if s != nil {
		payload = s.Output
		e.taken[s.SignalID] = true
	} else if sig := c.next(); sig != nil {
		e.taken[sig.ID] = true
		e.commands = append(e.commands, api.Command{Kind: api.CmdConsumeSignal, Seq: seq, Name: c.name, SignalID: sig.ID})
		payload = sig.Payload
	}
	e.disp.progress++
	if out != nil && len(payload) > 0 && string(payload) != "null" {
		if err := json.Unmarshal(payload, out); err != nil {
			panic(fmt.Errorf("sutra: decode signal %q: %w", c.name, err))
		}
	}
}

// Receive waits for the next signal on this channel and decodes its payload into out (may be nil).
// Each signal is received exactly once.
func (c SignalChannel) Receive(ctx Context, out any) {
	for !c.available() {
		ctx.co.yield()
	}
	c.take(out)
}

// ReceiveAsync receives a signal if one is waiting, without blocking.
func (c SignalChannel) ReceiveAsync(out any) bool {
	if !c.available() {
		return false
	}
	c.take(out)
	return true
}

// ---- selector ----

type readyFuture interface{ base() *future }

type selCase struct {
	f        *future
	onFuture func()
	ch       *SignalChannel
	onSignal func(SignalChannel)
}

// Selector waits for the first of several futures or signal channels.
// When several are ready at once, the one added first wins (the same on every replay).
type Selector struct{ cases []selCase }

func NewSelector(ctx Context) *Selector { return &Selector{} }

// AddFuture adds a case that fires when f is ready; fn should call f.Get.
func (s *Selector) AddFuture(f readyFuture, fn func()) *Selector {
	s.cases = append(s.cases, selCase{f: f.base(), onFuture: fn})
	return s
}

// AddReceive adds a case that fires when ch has a signal; fn must call ch.Receive to take it.
func (s *Selector) AddReceive(ch SignalChannel, fn func(ch SignalChannel)) *Selector {
	c := ch
	s.cases = append(s.cases, selCase{ch: &c, onSignal: fn})
	return s
}

// Select blocks until one case is ready and runs its function.
func (s *Selector) Select(ctx Context) {
	for {
		for _, c := range s.cases {
			if c.f != nil && c.f.ready {
				ctx.env.disp.progress++
				c.onFuture()
				return
			}
			if c.ch != nil && c.ch.available() {
				ctx.env.disp.progress++
				c.onSignal(*c.ch)
				return
			}
		}
		ctx.co.yield()
	}
}

func toAPIError(err error) *api.Error {
	var e *api.Error
	if errors.As(err, &e) {
		return e
	}
	return &api.Error{Type: "Error", Message: err.Error()}
}
