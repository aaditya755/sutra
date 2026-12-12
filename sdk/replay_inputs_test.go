package sutra

import (
	"strings"
	"testing"

	"github.com/debrajrout/sutra/sdk/api"
)

func TestJSONDiffIgnoresEncodingDetails(t *testing.T) {
	for _, c := range []struct{ a, b string }{
		{`{"a":1,"b":[1,2]}`, `{"b":[1,2],"a":1}`},                         // key order
		{`{"a": 1}`, "{\n  \"a\":1\n}"},                                    // whitespace
		{`{"n":1}`, `{"n":1.0}`},                                           // number spelling
		{`{"n":100}`, `{"n":1e2}`},                                         //
		{`{"n":-0}`, `{"n":0}`},                                            //
		{`"<a&b>"`, `"<a&b>"`},                                             // HTML escaping (Go's json.Marshal)
		{`{"big":12345678901234567890}`, `{"big":12345678901234567890.0}`}, // beyond float64 precision
		{`null`, `null`},
	} {
		if d := JSONDiff([]byte(c.a), []byte(c.b), 5); len(d) != 0 {
			t.Errorf("%s vs %s: %v", c.a, c.b, d)
		}
	}
}

func TestJSONDiffReportsPaths(t *testing.T) {
	d := JSONDiff([]byte(`{"amount":100,"items":[{"sku":"a"},{"sku":"b"}],"x":1,"meta":{"k.y":true}}`),
		[]byte(`{"amount":250,"items":[{"sku":"a"}],"y":2,"meta":{"k.y":false}}`), 10)
	want := []string{
		`$.amount: history 100, code 250`,
		`$.items[1]: missing in code (history {"sku":"b"})`,
		`$.meta["k.y"]: history true, code false`,
		`$.x: missing in code (history 1)`,
		`$.y: missing in history (code 2)`,
	}
	if strings.Join(d, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(d, "\n"), strings.Join(want, "\n"))
	}
	if d := JSONDiff([]byte(`{"n":0.1}`), []byte(`{"n":0.1000001}`), 5); len(d) != 1 {
		t.Fatalf("close floats must differ: %v", d)
	}
	if d := JSONDiff([]byte(`[1,2,3,4,5,6,7]`), []byte(`[0,0,0,0,0,0,0]`), 3); len(d) != 3 {
		t.Fatalf("max not applied: %v", d)
	}
	if d := JSONDiff([]byte(`"1"`), []byte(`1`), 5); len(d) != 1 {
		t.Fatalf("string vs number must differ: %v", d)
	}
}

func chargeV1(ctx Context, amount int) (string, error) {
	return ExecuteActivity[string](ctx, "Charge", map[string]any{"amount": amount, "currency": "INR"}, ActivityOptions{Queue: "q"}).Get(ctx)
}

func chargeV2(ctx Context, amount int) (string, error) { // charges a different amount
	return ExecuteActivity[string](ctx, "Charge", map[string]any{"currency": "INR", "amount": amount * 2}, ActivityOptions{Queue: "q"}).Get(ctx)
}

func chargeHistory(t *testing.T) *api.HistoryDocument {
	s := newSim(t, "Charge", def(chargeV1), 100)
	s.task()
	s.complete(1, "ok")
	s.task()
	doc := s.history()
	doc.Inputs = true
	return doc
}

func TestReplayerChecksInputsByDefault(t *testing.T) {
	doc := chargeHistory(t)
	if err := replayWith(t, doc, chargeV1); err != nil {
		t.Fatalf("same code: %v", err)
	}
	err := replayWith(t, doc, chargeV2)
	wantReplayError(t, err, ReplayInputMismatch, 1, `step 1: activity "Charge" input differs from history: $.amount: history 100, code 200`)

	r := NewReplayerWithOptions(ReplayerOptions{IgnoreInputs: true})
	RegisterWorkflow(r, "Charge", chargeV2)
	if err := r.ReplayHistory(doc); err != nil {
		t.Fatalf("IgnoreInputs: %v", err)
	}
	// A history without inputs (exported before inputs, or inputs=false) skips the check.
	for i := range doc.Steps {
		doc.Steps[i].Input = nil
	}
	if err := replayWith(t, doc, chargeV2); err != nil {
		t.Fatalf("no inputs in the history: %v", err)
	}
}

// A live worker never blocks a run because an input changed.
func TestWorkerDoesNotCheckInputs(t *testing.T) {
	doc := chargeHistory(t)
	task := taskFromHistory(doc)
	// Deliver the activity result for the first time on the live task.
	task.Run.Status, task.Run.TaskCount, task.Run.Result = api.StatusRunning, 1, nil
	task.Steps[0].SeenTask = 0
	if _, failure := replay(def(chargeV2), task); failure != nil {
		t.Fatalf("worker replay must ignore inputs: %+v", failure)
	}
}

func TestDiffHistories(t *testing.T) {
	a := chargeHistory(t)
	s := newSim(t, "Charge", def(chargeV2), 100)
	s.task()
	s.complete(1, "ok")
	s.task()
	b := s.history()
	d := DiffHistories(a, b, DiffOptions{})
	if len(d) != 1 || d[0].Seq != 1 || d[0].Message != `step 1: activity "Charge" input: $.amount: history 100, code 200` {
		t.Fatalf("got %+v", d)
	}
	if d := DiffHistories(a, b, DiffOptions{IgnoreInputs: true}); len(d) != 0 {
		t.Fatalf("IgnoreInputs: %+v", d)
	}
	b.Steps[0].Name = "Refund"
	b.Run.Status = api.StatusFailed
	d = DiffHistories(a, b, DiffOptions{})
	if len(d) != 2 || !strings.Contains(d[0].Message, `history has activity "Charge", code has activity "Refund"`) ||
		d[1].Message != "run status: history COMPLETED, code FAILED" {
		t.Fatalf("got %+v", d)
	}
}
