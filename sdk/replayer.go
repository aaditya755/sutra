package sutra

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/debrajrout/sutra/sdk/api"
)

// Replayer checks workflow code against histories of real runs, with no server.
// It runs the same replay engine a Worker runs for every workflow task, so a code
// change that would make live runs BLOCKED fails here first, in a unit test or CI.
//
//	r := sutra.NewReplayer()
//	sutra.RegisterWorkflow(r, "Order", OrderWorkflow)
//	if err := r.ReplayHistoryDir("testdata/histories"); err != nil {
//		t.Fatal(err)
//	}
//
// Get histories with Client.ExportHistory or the sutra-history command
// (docs/guides/replay-testing.md). A Replayer is safe for concurrent use once
// every workflow is registered.
type Replayer struct {
	workflows map[string]workflowDef
	opts      ReplayerOptions
}

// ReplayerOptions change what the Replayer checks.
type ReplayerOptions struct {
	// IgnoreInputs turns off the input check: by default the Replayer also compares the
	// input the code passes to each activity and child workflow with the history's
	// (as JSON values; see docs/guides/replay-testing.md#inputs). A live worker never
	// checks inputs.
	IgnoreInputs bool
}

// NewReplayer returns an empty Replayer that also checks inputs. Register workflows
// with RegisterWorkflow.
func NewReplayer() *Replayer { return NewReplayerWithOptions(ReplayerOptions{}) }

// NewReplayerWithOptions returns an empty Replayer with options.
func NewReplayerWithOptions(o ReplayerOptions) *Replayer {
	return &Replayer{workflows: map[string]workflowDef{}, opts: o}
}

func (r *Replayer) addWorkflow(name string, def workflowDef) { r.workflows[name] = def }

// Replay error kinds (ReplayError.Kind).
const (
	// ReplayMismatch: the code called a different step than the history has at that seq
	// (the same check that makes a live run BLOCKED), or a GetVersion range no longer fits.
	ReplayMismatch = "mismatch"
	// ReplayInputMismatch: the code calls the same step but with a different input
	// (Replayer only; a live run does not block on it). See ReplayerOptions.IgnoreInputs.
	ReplayInputMismatch = "input_mismatch"
	// ReplayExtraStep: the code made a call the history has no step for.
	ReplayExtraStep = "extra_step"
	// ReplayMissingStep: the history has a step the code never called.
	ReplayMissingStep = "missing_step"
	// ReplayOutcome: the run ended differently (for example the history completed
	// but the code now fails, or the code finishes where the run was still waiting).
	ReplayOutcome = "outcome"
	// ReplayPanic: the workflow code panicked.
	ReplayPanic = "panic"
	// ReplayUnknownType: no workflow is registered for the history's workflow type.
	ReplayUnknownType = "unknown_type"
	// ReplayBadHistory: the file is not a history this SDK can read.
	ReplayBadHistory = "bad_history"
)

// ReplayError says why a history did not replay. Message uses the same words as the
// task error of a BLOCKED run, e.g.
//
//	step 4: journal has activity "RcAdvance" but code now calls timer "timer"
type ReplayError struct {
	File         string // set by ReplayHistoryFile and ReplayHistoryDir
	WorkflowID   string
	RunID        string
	WorkflowType string
	Kind         string // ReplayMismatch, ReplayExtraStep, ...
	Seq          int    // the journal step it is about (0 = not about one step)
	Message      string
}

func (e *ReplayError) Error() string {
	var b strings.Builder
	b.WriteString("replay")
	if e.File != "" {
		fmt.Fprintf(&b, " %s", e.File)
	}
	if e.WorkflowID != "" {
		fmt.Fprintf(&b, " (workflow %q run %s, type %s)", e.WorkflowID, e.RunID, e.WorkflowType)
	}
	b.WriteString(": ")
	b.WriteString(e.Message)
	return b.String()
}

// ReplayHistory replays one history. It returns nil when the code makes exactly the
// calls the history recorded, in the same order, and ends the same way; a run that was
// still open when exported passes when the code is waiting where the history ends.
// Otherwise it returns a *ReplayError naming the first difference.
func (r *Replayer) ReplayHistory(doc *api.HistoryDocument) error {
	if doc == nil {
		return &ReplayError{Kind: ReplayBadHistory, Message: "no history"}
	}
	fail := func(kind string, seq int, format string, a ...any) error {
		return &ReplayError{WorkflowID: doc.Run.WorkflowID, RunID: doc.Run.RunID, WorkflowType: doc.Run.WorkflowType,
			Kind: kind, Seq: seq, Message: fmt.Sprintf(format, a...)}
	}
	if doc.Format != api.HistoryFormat || doc.Version < 1 || doc.Version > api.HistoryFormatVersion {
		return fail(ReplayBadHistory, 0, "not a %s v%d document (format %q version %d); update the SDK to read newer versions",
			api.HistoryFormat, api.HistoryFormatVersion, doc.Format, doc.Version)
	}
	def, ok := r.workflows[doc.Run.WorkflowType]
	if !ok {
		return fail(ReplayUnknownType, 0, "workflow type %q is not registered on the replayer", doc.Run.WorkflowType)
	}
	task := taskFromHistory(doc)
	if task.TaskNumber == 0 {
		return nil // no workflow task finished yet: nothing was recorded to compare against
	}
	closed := historyClosed(doc.Run.Status)
	out, failure := runReplayOpts(def, task, replayOptions{historyClosed: closed, checkInputs: !r.opts.IgnoreInputs})
	if failure != nil {
		if out.mismatch != nil {
			kind := ReplayMismatch
			if out.mismatch.input {
				kind = ReplayInputMismatch
			}
			return fail(kind, out.mismatch.seq, "%s", out.mismatch.msg)
		}
		return fail(ReplayPanic, 0, "workflow code panicked: %s", failure.Message)
	}
	env := out.env
	// Every call the code made must already be in the journal: the replay stops at the
	// last workflow task that finished, and that task's calls were all recorded.
	for _, c := range env.commands {
		switch c.Kind {
		case api.CmdScheduleActivity, api.CmdStartTimer, api.CmdStartChild, api.CmdRecordLocal, api.CmdConsumeSignal:
			return fail(ReplayExtraStep, c.Seq, "step %d: journal has no step but code now calls %s %q", c.Seq, commandStep(c.Kind), c.Name)
		case api.CmdCancelActivity, api.CmdCancelTimer, api.CmdCancelChild:
			// Fine when the run canceled it too: the step is CANCELED, or flagged, or it
			// closed after the last task (its cancel may have been in that task).
			s, ok := originalStep(doc, c.Seq)
			if ok && !s.CancelRequested && s.Status != api.StepCanceled && !(api.StepClosed(s.Status) && s.SeenTask == 0) {
				return fail(ReplayExtraStep, c.Seq, "step %d: code now cancels %s %q but the run did not cancel it", c.Seq, s.Kind, s.Name)
			}
		}
	}
	// Every step in the journal must have been called by the code.
	if called := env.nextSeq - 1; called < env.maxSeq {
		seqs := make([]int, 0, len(env.journal))
		for seq := range env.journal {
			if seq > called {
				seqs = append(seqs, seq)
			}
		}
		sort.Ints(seqs)
		s := env.journal[seqs[0]]
		how := "is waiting for something else"
		if out.finished {
			how = "returned first"
		}
		return fail(ReplayMissingStep, s.Seq, "step %d: journal has %s %q but code did not call it (the workflow %s)", s.Seq, s.Kind, s.Name, how)
	}
	// The run must end the same way.
	got := "still waiting"
	if out.finished {
		got = closeCommand(out, env).Kind
	}
	want := map[string]string{api.StatusCompleted: api.CmdCompleteWorkflow, api.StatusFailed: api.CmdFailWorkflow,
		api.StatusCanceled: api.CmdCancelWorkflow, api.StatusContinuedAsNew: api.CmdContinueAsNew}[doc.Run.Status]
	if want == "" {
		want = "still waiting" // open, or closed from outside (terminated, timed out) while waiting
	}
	if got != want {
		return fail(ReplayOutcome, 0, "the run ended with status %s but the code now %s", doc.Run.Status, outcomeText(got, out))
	}
	return nil
}

func originalStep(doc *api.HistoryDocument, seq int) (api.Step, bool) {
	for _, s := range doc.Steps {
		if s.Seq == seq {
			return s, true
		}
	}
	return api.Step{}, false
}

func historyClosed(status string) bool {
	return status != api.StatusRunning && status != api.StatusQueued
}

// taskFromHistory builds the workflow task the replay engine runs: the last workflow
// task that finished (number run.task_count). Results and signals that arrived after
// it (seen_task 0) are hidden, because no task had shown them to the code yet.
func taskFromHistory(doc *api.HistoryDocument) *api.WorkflowTask {
	t := &api.WorkflowTask{TaskNumber: doc.Run.TaskCount, Run: doc.Run, Steps: make([]api.Step, 0, len(doc.Steps))}
	for _, s := range doc.Steps {
		if api.StepClosed(s.Status) && s.SeenTask == 0 {
			s.Status, s.Output, s.Error = api.StepStarted, nil, nil // arrived after the last task
		}
		t.Steps = append(t.Steps, s)
	}
	for _, s := range doc.Signals {
		if s.SeenTask > 0 {
			t.Signals = append(t.Signals, s)
		}
	}
	return t
}

func commandStep(kind string) string {
	switch kind {
	case api.CmdScheduleActivity:
		return api.KindActivity
	case api.CmdStartTimer:
		return api.KindTimer
	case api.CmdStartChild:
		return api.KindChild
	case api.CmdRecordLocal:
		return api.KindLocal
	case api.CmdConsumeSignal:
		return api.KindSignal
	}
	return kind
}

func outcomeText(got string, out *replayOutcome) string {
	switch got {
	case "still waiting":
		return "is still waiting at the end of the history"
	case api.CmdCompleteWorkflow:
		return "completes"
	case api.CmdContinueAsNew:
		return "continues as new"
	case api.CmdCancelWorkflow:
		return "closes as canceled"
	default:
		return fmt.Sprintf("fails (%v)", out.wfErr)
	}
}

// ReplayHistoryJSON replays a history given as JSON (the export format).
func (r *Replayer) ReplayHistoryJSON(b []byte) error {
	var doc api.HistoryDocument
	if err := json.Unmarshal(b, &doc); err != nil {
		return &ReplayError{Kind: ReplayBadHistory, Message: "decode history: " + err.Error()}
	}
	return r.ReplayHistory(&doc)
}

// ReplayHistoryFile replays the history in one JSON file.
func (r *Replayer) ReplayHistoryFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return &ReplayError{File: path, Kind: ReplayBadHistory, Message: err.Error()}
	}
	err = r.ReplayHistoryJSON(b)
	var re *ReplayError
	if errors.As(err, &re) {
		re.File = path
	}
	return err
}

// ReplayHistoryDir replays every *.json file under dir (sub-folders too) and returns
// every failure joined together (errors.Join), or nil when all pass. An empty folder
// is an error, so a CI job with a wrong path does not pass by accident.
func (r *Replayer) ReplayHistoryDir(dir string) error {
	files, err := HistoryFiles(dir)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("replay: no *.json histories under %s", dir)
	}
	var errs []error
	for _, f := range files {
		if err := r.ReplayHistoryFile(f); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// HistoryFiles lists the *.json files under dir, sorted, for one t.Run per history.
func HistoryFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".json") {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}
