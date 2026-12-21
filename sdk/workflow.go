package sutra

import (
	"bytes"
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	// Historical rounds restore the successful attempt (1 for legacy histories).
	// Keep retry logic outside workflow business decisions.
	TaskAttempt int
	TaskNumber  int
	// ScheduledFor is the schedule fire time this run stands for (schedule and backfill runs).
	// Use it, not the clock, to decide which day/period to process.
	ScheduledFor *time.Time
	// Deadline is when this run closes as TIMED_OUT if still open (nil = no timeout).
	Deadline *time.Time
}

func GetWorkflowInfo(ctx Context) WorkflowInfo { return ctx.env.info }

// nonDeterminismError is raised when workflow code makes a different call than the journal recorded.
type nonDeterminismError struct {
	kind string // optional classification for offline replay
	msg  string
	seq  int // the journal step it is about (0 = not about one step, e.g. a version check)
}

func (e nonDeterminismError) Error() string { return "non-deterministic workflow: " + e.msg }

// ---- cancel scopes ----

// scope is one level of cancellation. Canceling a scope cancels its children.
type scope struct {
	env      *wfEnv
	canceled bool
	pending  map[int]string // sequence to cancel command, only while unresolved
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

func (s *scope) cancel() {
	if s.canceled {
		return
	}
	s.canceled = true
	// Preserve registration order, including across parallel branches.
	seqs := make([]int, 0, len(s.pending))
	for seq := range s.pending {
		seqs = append(seqs, seq)
	}
	sort.Ints(seqs)
	for _, seq := range seqs {
		s.env.cancelPending(seq, s.pending[seq])
	}
	s.pending = nil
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
	scope *scope // only while waiting on a cancellable step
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
	mismatch       *nonDeterminismError // first violation, even if user code calls recover
	info           WorkflowInfo
	journal        map[int]*api.Step
	maxSeq         int
	pendingSignals []*api.Signal // sorted by the round when each signal becomes visible
	readySignals   map[string]*signalHeap
	wake           []stepWake    // lazily indexed results for wide fan-outs
	cancelDue      map[int][]int // expected workflow cancellations by historical task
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
	offline        bool // even the last round is historical when replaying an export
	checkInputs    bool // Replayer: compare step inputs with the history (replay_inputs.go)
}

type stepWake struct{ task, seq int }

func newEnv(t *api.WorkflowTask) *wfEnv {
	e := &wfEnv{
		info: WorkflowInfo{WorkflowID: t.Run.WorkflowID, RunID: t.Run.RunID, WorkflowType: t.Run.WorkflowType,
			Queue: t.Run.Queue, TaskAttempt: t.Attempt, TaskNumber: t.TaskNumber,
			ScheduledFor: t.Run.ScheduledFor, Deadline: t.Run.Deadline},
		journal:  make(map[int]*api.Step, len(t.Steps)),
		nextSeq:  1,
		last:     t.TaskNumber,
		disp:     &dispatcher{},
		waiting:  map[int]*future{},
		versions: map[string]int{},
		tags:     map[string]any{},
		state:    t.Run.State,
	}
	for i := range t.Steps {
		s := &t.Steps[i]
		e.journal[s.Seq] = s
		if s.CancelTask > 0 {
			if e.cancelDue == nil {
				e.cancelDue = make(map[int][]int)
			}
			e.cancelDue[s.CancelTask] = append(e.cancelDue[s.CancelTask], s.Seq)
		}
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
	// No intermediate task can be visible in the first two rounds.
	if e.last == 1 {
		return []int{1}
	}
	if e.last == 2 {
		return []int{1, 2}
	}
	// Size by recorded events, never by the largest task number. Histories
	// with long idle stretches can have very sparse round numbers.
	events := 2 + 2*len(e.journal) + len(e.pendingSignals) + len(e.cancelDue)
	rounds := make([]int, 0, events)
	rounds = append(rounds, 1, e.last)
	add := func(task int) {
		if task > 1 && task < e.last {
			rounds = append(rounds, task)
		}
	}
	for task := range e.cancelDue {
		add(task)
	}
	for _, s := range e.journal {
		add(s.ScheduledTask)
		add(s.SeenTask)
	}
	for _, s := range e.pendingSignals {
		add(s.SeenTask)
	}
	slices.Sort(rounds)
	return slices.Compact(rounds)
}

// startRound makes the results seen by task r visible and wakes what they unblock.
func (e *wfEnv) startRound(r int) {
	e.round = r
	e.info.TaskNumber = r
	// A long fan-out can finish one result per round. Index once instead
	// of repeatedly scanning all remaining futures. Short chains and sticky
	// continuations avoid the index entirely.
	if r < e.last && e.wake == nil && len(e.waiting) > 32 {
		e.wake = make([]stepWake, 0, len(e.waiting))
		for seq, s := range e.journal {
			if s.SeenTask >= r && s.SeenTask < e.last && api.StepClosed(s.Status) {
				e.wake = append(e.wake, stepWake{s.SeenTask, seq})
			}
		}
		sort.Slice(e.wake, func(i, j int) bool { return e.wake[i].task < e.wake[j].task })
	}
	if r < e.last && e.wake != nil {
		for len(e.wake) > 0 && e.wake[0].task <= r {
			e.resolve(e.wake[0].seq)
			e.wake = e.wake[1:]
		}
	} else {
		for seq := range e.waiting {
			e.resolve(seq)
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

// A live worker may emit new steps only after reconstructing the last commit.
// The offline Replayer never has a live round, including for open runs.
func (e *wfEnv) historical() bool { return e.offline || e.round < e.last }

// Workflow recover handlers must not turn a replay error into a valid commit.
func (e *wfEnv) reject(nd nonDeterminismError) {
	if e.mismatch == nil {
		e.mismatch = &nd
	}
	panic(nd)
}

// step allocates the next seq and returns the journal entry for it, if any.
// It panics with nonDeterminismError if the journal recorded a different call there.
func (e *wfEnv) step(kind, name string) (int, *api.Step) {
	seq := e.nextSeq
	e.nextSeq++
	s, ok := e.journal[seq]
	if !ok {
		// Reject before executing a new Run callback or scheduling any work.
		if e.historical() {
			e.reject(nonDeterminismError{kind: ReplayExtraStep, seq: seq, msg: fmt.Sprintf("step %d: journal has no step but code now calls %s %q", seq, kind, name)})
		}
		return seq, nil
	}
	if s.Kind != kind || s.Name != name {
		e.reject(nonDeterminismError{msg: fmt.Sprintf("step %d: journal has %s %q but code now calls %s %q", seq, s.Kind, s.Name, kind, name), seq: seq})
	}
	// A local result or signal consumption is visible in its scheduling task,
	// including in journals written before scheduled_task was added.
	scheduled := s.ScheduledTask
	if scheduled == 0 && (kind == api.KindLocal || kind == api.KindSignal) {
		scheduled = s.SeenTask
	}
	if scheduled != 0 && scheduled != e.round {
		e.reject(nonDeterminismError{seq: seq, msg: fmt.Sprintf("step %d: journal scheduled %s %q in task %d, code now calls it in task %d", seq, kind, name, scheduled, e.round)})
	}
	return seq, s
}

func (e *wfEnv) newFuture() *future { return &future{env: e} }

// pending registers an unresolved step for delivery and cancellation.
// Resolved futures belong only to code that still holds them.
func (e *wfEnv) pending(sc *scope, seq int, s *api.Step, cmdKind string) *future {
	f := e.newFuture()
	if s != nil && e.stepVisible(s) {
		f.set(stepResult(s))
		return f
	}
	if sc.pending == nil {
		sc.pending = make(map[int]string)
	}
	sc.pending[seq] = cmdKind
	f.scope = sc
	e.waiting[seq] = f
	return f
}

func (e *wfEnv) resolve(seq int) {
	f := e.waiting[seq]
	if f == nil {
		return
	} // cancellation may have won an earlier round
	if s, ok := e.journal[seq]; ok && e.stepVisible(s) {
		delete(f.scope.pending, seq)
		f.scope = nil
		delete(e.waiting, seq)
		f.set(stepResult(s))
	}
}

func (e *wfEnv) cancelPending(seq int, cmdKind string) {
	f := e.waiting[seq]
	s, inJournal := e.journal[seq]
	if s != nil && s.CancelTask != 0 && s.CancelTask == e.round {
		// Mark only the replay copy. The history stays immutable.
		copy := *s
		copy.CancelTask = 0
		e.journal[seq] = &copy
	} else {
		// Older servers delivered child cancellations without flagging the parent.
		legacyChild := e.historical() && cmdKind == api.CmdCancelChild && s != nil && s.ScheduledTask == 0
		if !legacyChild && (!inJournal || (s != nil && !s.CancelRequested && !api.StepClosed(s.Status))) {
			e.commands = append(e.commands, api.Command{Kind: cmdKind, Seq: seq})
		}
	}
	delete(e.waiting, seq)
	f.scope = nil
	f.set(nil, ErrCanceled)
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
	f := e.pending(ctx.sc, seq, s, api.CmdCancelActivity)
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
	f := e.pending(ctx.sc, seq, s, api.CmdCancelTimer)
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
	f := e.pending(ctx.sc, seq, s, api.CmdCancelChild)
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
	if minSupported > maxSupported || minSupported < DefaultVersion {
		e.reject(nonDeterminismError{msg: fmt.Sprintf("invalid version range %d..%d for %q", minSupported, maxSupported, changeID)})
	}
	if v, ok := e.versions[changeID]; ok {
		if v < minSupported || v > maxSupported {
			e.reject(nonDeterminismError{msg: fmt.Sprintf("version %d of %q is no longer supported (code supports %d..%d)", v, changeID, minSupported, maxSupported)})
		}
		return v
	}
	v := maxSupported
	if e.historical() {
		// A wait can finish a task without allocating any journal step.
		v = DefaultVersion
	} else {
		e.commands = append(e.commands, api.Command{Kind: api.CmdSetVersion, Name: changeID, Version: v})
	}
	e.versions[changeID] = v
	if v < minSupported {
		e.reject(nonDeterminismError{msg: fmt.Sprintf("run predates change %q and the old code path (DefaultVersion) was removed", changeID)})
	}
	return v
}

// ---- tags and live state ----

// SetTags adds or changes the run's search tags (see Client.ListWorkflows).
func SetTags(ctx Context, tags map[string]any) {
	// The task already carries committed tags. Only live writes may change them.
	if ctx.env.historical() {
		return
	}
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
	// Keep JSON validation during replay without replacing committed state.
	if !ctx.env.historical() {
		ctx.env.state = b
	}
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
func (c SignalChannel) available() bool {
	ready := c.env.readySignals[c.name]
	return ready != nil && ready.Len() > 0
}

// take removes the oldest visible signal immediately. A committed signal is
// never sent again on the same sticky continuation.
func (c SignalChannel) take(out any) {
	e := c.env
	seq, s := e.step(api.KindSignal, c.name)
	ready := e.readySignals[c.name]
	sig := heap.Pop(ready).(*api.Signal)
	if ready.Len() == 0 && !e.historical() {
		delete(e.readySignals, c.name)
	}
	payload := sig.Payload
	if s != nil {
		if s.SignalID != sig.ID {
			e.reject(nonDeterminismError{seq: seq, msg: fmt.Sprintf("step %d: journal consumed signal %d but replay selected %d", seq, s.SignalID, sig.ID)})
		}
		payload = s.Output
	} else {
		e.commands = append(e.commands, api.Command{Kind: api.CmdConsumeSignal, Seq: seq, Name: c.name, SignalID: sig.ID})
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
