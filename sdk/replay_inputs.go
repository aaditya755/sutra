package sutra

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/debrajrout/sutra/sdk/api"
)

// Input checks of the replay checker (docs/guides/replay-testing.md#inputs).
//
// A live worker validates historical calls and their order without comparing inputs.
// The Replayer also compares the
// input the code passes to each activity and child workflow with the input the
// history recorded, because a changed input usually means changed behaviour that a
// reviewer should see. Turn it off with ReplayerOptions.IgnoreInputs.
//
// The comparison is on JSON values, not bytes: object key order, whitespace, HTML
// escaping (< vs <) and number spelling (1, 1.0, 1e0) do not count as changes.
// Steps whose input the history does not have are skipped (histories exported before
// inputs were added, or exported with inputs=false).

// checkInput panics with a nonDeterminismError when the code's input differs.
func (e *wfEnv) checkInput(seq int, s *api.Step, input any) {
	if !e.checkInputs || s == nil || s.Input == nil {
		return
	}
	now, err := json.Marshal(input)
	if err != nil {
		e.reject(nonDeterminismError{seq: seq, kind: ReplayInputMismatch, msg: fmt.Sprintf("step %d: cannot encode %s %q input: %v", seq, s.Kind, s.Name, err)})
	}
	if diffs := JSONDiff(s.Input, now, 5); len(diffs) > 0 {
		e.reject(nonDeterminismError{seq: seq, kind: ReplayInputMismatch, msg: fmt.Sprintf("step %d: %s %q input differs from history: %s",
			seq, s.Kind, s.Name, strings.Join(diffs, "; "))})
	}
}

// JSONDiff compares two JSON documents as values and describes up to max differences,
// each as "<path>: history <a>, code <b>" (or "missing in ..."). Paths look like
// $.items[2].sku. Invalid JSON is compared byte for byte.
func JSONDiff(history, code []byte, max int) []string {
	var a, b any
	da := json.NewDecoder(bytes.NewReader(history))
	da.UseNumber()
	db := json.NewDecoder(bytes.NewReader(code))
	db.UseNumber()
	if da.Decode(&a) != nil || db.Decode(&b) != nil {
		if bytes.Equal(bytes.TrimSpace(history), bytes.TrimSpace(code)) {
			return nil
		}
		return []string{fmt.Sprintf("$: history %s, code %s", short(history), short(code))}
	}
	var out []string
	diffValue("$", a, b, &out, max)
	return out
}

func diffValue(path string, a, b any, out *[]string, max int) {
	if len(*out) >= max {
		return
	}
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok {
			break
		}
		keys := make([]string, 0, len(av)+len(bv))
		for k := range av {
			keys = append(keys, k)
		}
		for k := range bv {
			if _, dup := av[k]; !dup {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			x, inA := av[k]
			y, inB := bv[k]
			p := path + "." + k
			if strings.ContainsAny(k, ".[]\" ") || k == "" {
				p = path + "[" + strconv.Quote(k) + "]"
			}
			switch {
			case !inB:
				*out = append(*out, fmt.Sprintf("%s: missing in code (history %s)", p, shortValue(x)))
			case !inA:
				*out = append(*out, fmt.Sprintf("%s: missing in history (code %s)", p, shortValue(y)))
			default:
				diffValue(p, x, y, out, max)
			}
			if len(*out) >= max {
				return
			}
		}
		return
	case []any:
		bv, ok := b.([]any)
		if !ok {
			break
		}
		for i := 0; i < len(av) || i < len(bv); i++ {
			p := fmt.Sprintf("%s[%d]", path, i)
			switch {
			case i >= len(bv):
				*out = append(*out, fmt.Sprintf("%s: missing in code (history %s)", p, shortValue(av[i])))
			case i >= len(av):
				*out = append(*out, fmt.Sprintf("%s: missing in history (code %s)", p, shortValue(bv[i])))
			default:
				diffValue(p, av[i], bv[i], out, max)
			}
			if len(*out) >= max {
				return
			}
		}
		return
	case json.Number:
		if bn, ok := b.(json.Number); ok && sameNumber(av, bn) {
			return
		}
	default:
		if a == b { // string, bool, nil
			return
		}
	}
	*out = append(*out, fmt.Sprintf("%s: history %s, code %s", path, shortValue(a), shortValue(b)))
}

// sameNumber compares JSON numbers exactly (1 == 1.0 == 1e0; 0.1 != 0.1000001).
func sameNumber(a, b json.Number) bool {
	if a == b {
		return true
	}
	x, ok1 := new(big.Rat).SetString(string(a))
	y, ok2 := new(big.Rat).SetString(string(b))
	return ok1 && ok2 && x.Cmp(y) == 0
}

func shortValue(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return short(b)
}

func short(b []byte) string {
	const n = 60
	s := string(bytes.TrimSpace(b))
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// HistoryDiff is one difference between two histories of the same workflow
// (DiffHistories), e.g. a run recorded with old code and one recorded with new code.
type HistoryDiff struct {
	Seq     int    // the step (0 = about the run)
	Message string // e.g. `step 3: activity "Charge" input: $.amount: history 100, code 250`
}

// DiffOptions change what DiffHistories compares.
type DiffOptions struct {
	IgnoreInputs bool // compare only step kinds and names
	Max          int  // most differences to return (default 50)
}

// DiffHistories compares two exported histories step by step: kind, name and (unless
// IgnoreInputs) input of every step, then the run's status. "a" is called the history
// and "b" the code in messages, matching the Replayer's words.
func DiffHistories(a, b *api.HistoryDocument, o DiffOptions) []HistoryDiff {
	if o.Max <= 0 {
		o.Max = 50
	}
	var out []HistoryDiff
	add := func(seq int, format string, args ...any) bool {
		out = append(out, HistoryDiff{Seq: seq, Message: fmt.Sprintf(format, args...)})
		return len(out) >= o.Max
	}
	if a.Run.WorkflowType != b.Run.WorkflowType {
		add(0, "workflow type: history %q, code %q", a.Run.WorkflowType, b.Run.WorkflowType)
	}
	byA, byB := map[int]api.Step{}, map[int]api.Step{}
	maxSeq := 0
	for _, s := range a.Steps {
		byA[s.Seq] = s
		maxSeq = max(maxSeq, s.Seq)
	}
	for _, s := range b.Steps {
		byB[s.Seq] = s
		maxSeq = max(maxSeq, s.Seq)
	}
	for seq := 1; seq <= maxSeq; seq++ {
		x, inA := byA[seq]
		y, inB := byB[seq]
		var stop bool
		switch {
		case !inA && !inB:
			continue
		case !inB:
			stop = add(seq, "step %d: history has %s %q, code has no step", seq, x.Kind, x.Name)
		case !inA:
			stop = add(seq, "step %d: history has no step, code has %s %q", seq, y.Kind, y.Name)
		case x.Kind != y.Kind || x.Name != y.Name:
			stop = add(seq, "step %d: history has %s %q, code has %s %q", seq, x.Kind, x.Name, y.Kind, y.Name)
		case !o.IgnoreInputs && x.Input != nil && y.Input != nil:
			for _, d := range JSONDiff(x.Input, y.Input, 5) {
				if stop = add(seq, "step %d: %s %q input: %s", seq, x.Kind, x.Name, d); stop {
					break
				}
			}
		}
		if stop {
			return out
		}
	}
	if a.Run.Status != b.Run.Status {
		add(0, "run status: history %s, code %s", a.Run.Status, b.Run.Status)
	}
	return out
}
