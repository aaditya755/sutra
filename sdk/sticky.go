package sutra

import (
	"container/list"
	"encoding/json"
	"sort"
	"sync"

	"github.com/debrajrout/sutra/sdk/api"
)

// Sticky workers (docs/concepts/sticky-workers.md).
//
// A worker with WorkerOptions.StickyCacheSize > 0 keeps each workflow it ran in memory
// after the task completes: the paused coroutines with all their state. Sutra then
// routes the run's next task to this worker (for SUTRA_STICKY_TIMEOUT) and sends only
// what is new: steps and signals no task has seen yet. The worker applies them and
// lets the code run on from where it paused, instead of replaying the whole journal
// from the start, so the cost of a task no longer grows with the history.
//
// Rules that keep it correct:
//   - A cached workflow is used only for the task right after the one it completed
//     (TaskNumber-1), and only after that completion was accepted (HTTP 200). A failed,
//     lost or rejected completion evicts it.
//   - It is taken out of the cache while a task uses it, so two tasks never share it.
//   - A full task (not Partial) always replays from scratch and drops any cached copy:
//     the server decides, the worker never mixes the two.
//   - A partial task the cache cannot serve (evicted, restarted, wrong task number)
//     fetches the full journal for the same lease and replays from scratch.

// stickyCache is an LRU of cached workflows, keyed by run ID.
type stickyCache struct {
	mu  sync.Mutex
	max int
	ll  *list.List
	m   map[string]*list.Element
	// closed: the worker stopped; put releases the run at once instead of caching it
	// (a task that finishes after Stop must not leave paused goroutines behind).
	closed bool
}

// cachedRun is a workflow paused after task taskNumber.
type cachedRun struct {
	runID      string
	taskNumber int
	out        *replayOutcome
}

func newStickyCache(max int) *stickyCache {
	return &stickyCache{max: max, ll: list.New(), m: map[string]*list.Element{}}
}

// take removes and returns the cached workflow of a run (nil if none).
func (c *stickyCache) take(runID string) *cachedRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.m[runID]
	if !ok {
		return nil
	}
	c.ll.Remove(el)
	delete(c.m, runID)
	return el.Value.(*cachedRun)
}

// put stores a workflow, evicting the least recently used ones over the limit.
func (c *stickyCache) put(r *cachedRun) {
	var evicted []*cachedRun
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		r.close()
		return
	}
	if old, ok := c.m[r.runID]; ok { // cannot happen (take removes it); be safe
		c.ll.Remove(old)
		evicted = append(evicted, old.Value.(*cachedRun))
	}
	c.m[r.runID] = c.ll.PushFront(r)
	for c.ll.Len() > c.max {
		el := c.ll.Back()
		c.ll.Remove(el)
		v := el.Value.(*cachedRun)
		delete(c.m, v.runID)
		evicted = append(evicted, v)
	}
	c.mu.Unlock()
	for _, v := range evicted {
		v.close()
	}
}

// len is the number of cached workflows.
func (c *stickyCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// clear drops every cached workflow (worker stopping).
func (c *stickyCache) clear() {
	c.mu.Lock()
	c.closed = true
	all := make([]*cachedRun, 0, c.ll.Len())
	for el := c.ll.Front(); el != nil; el = el.Next() {
		all = append(all, el.Value.(*cachedRun))
	}
	c.ll.Init()
	c.m = map[string]*list.Element{}
	c.mu.Unlock()
	for _, v := range all {
		v.close()
	}
}

// close ends the paused coroutines.
func (r *cachedRun) close() {
	if r != nil && r.out != nil {
		r.out.env.disp.close()
		r.out = nil
	}
}

// continueTask applies a partial task to a cached workflow and runs the code on from
// where it paused. It returns the same request a full replay of the task would.
func (r *cachedRun) continueTask(t *api.WorkflowTask) (*api.CompleteWorkflowTaskRequest, *api.Error) {
	out := r.out
	env := out.env
	env.applyPartial(t)
	env.startRound(t.TaskNumber)
	bad := env.disp.executeUntilAllBlocked()
	if env.mismatch != nil {
		out.mismatch = env.mismatch
		return nil, &api.Error{Type: "NonDeterminism", Message: env.mismatch.Error()}
	}
	if bad != nil {
		return nil, panicError(bad)
	}
	return completion(out, t), nil
}

// applyPartial adds what a partial task brings to a cached workflow: new step states
// and results, new signals, the task's number and attempt, and the run's current
// tags and state (the baseline SetTags/SetState are compared with).
func (e *wfEnv) applyPartial(t *api.WorkflowTask) {
	e.info.TaskAttempt, e.info.TaskNumber, e.info.Deadline = t.Attempt, t.TaskNumber, t.Run.Deadline
	e.last = t.TaskNumber
	e.commands = nil
	e.journal = make(map[int]api.Step, len(t.Steps))
	for _, s := range t.Steps {
		e.journal[s.Seq] = s
		e.maxSeq = max(e.maxSeq, s.Seq)
	}
	if len(t.Signals) > 0 && e.readySignals == nil {
		e.readySignals = make(map[string]*signalHeap)
	}
	var fresh []*api.Signal
	for i := range t.Signals {
		s := t.Signals[i]
		if s.SeenTask == 0 {
			fresh = append(fresh, &s)
		}
	}
	sort.Slice(fresh, func(i, j int) bool { return fresh[i].ID < fresh[j].ID })
	e.pendingSignals = append(e.pendingSignals, fresh...)
	e.tags = map[string]any{}
	for k, v := range t.Run.Tags {
		e.tags[k] = v
	}
	e.startTags, _ = json.Marshal(e.tags)
	e.state, e.startState = t.Run.State, t.Run.State
	for k, v := range t.Run.Versions {
		e.versions[k] = v
	}
}

// discardReplayData runs only after successful commit. The next partial
// response supplies every open step and every newly closed result. Pending
// futures, buffered signals and workflow-owned values stay in memory.
func (e *wfEnv) discardReplayData(full bool) {
	// The ready queues can contain pointers into a much larger poll response.
	// On full replay, detach any leftover signals from that backing array.
	if full {
		for name, h := range e.readySignals {
			if len(*h) == 0 {
				delete(e.readySignals, name)
				continue
			}
			for i, sig := range *h {
				copied := *sig
				(*h)[i] = &copied
			}
		}
	}
	e.journal = nil
	e.wake = nil
	e.cancelDue = nil
	e.pendingSignals = nil
	e.commands = nil
}
