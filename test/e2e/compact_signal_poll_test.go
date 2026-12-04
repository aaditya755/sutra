//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/debrajrout/sutra/internal/payload"
	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

func TestCompactSignalPoll(t *testing.T) {
	const nsPath = "/api/v1/namespaces/default"
	const padding = 4096
	id := uniq(t)
	run := start(t, id, id, "ReceiveReplayLoadSignals", replayLoadInput{Signals: 2, Padding: padding})
	cleanupReplayRun(t, run)
	post := func(path string, req any) []byte {
		t.Helper()
		status, data := call(t, http.MethodPost, nsPath+path, adminKey, req)
		if status != http.StatusOK {
			t.Fatalf("POST %s returned %d: %s", path, status, data)
		}
		return data
	}
	poll := func(compact bool) api.WorkflowTask {
		t.Helper()
		var task api.WorkflowTask
		data := post("/queues/"+id+"/workflow-tasks/poll", api.PollRequest{WorkerID: "probe", OmitConsumedSignalPayloads: compact})
		if err := json.Unmarshal(data, &task); err != nil {
			t.Fatal(err)
		}
		return task
	}
	release := func(task api.WorkflowTask) {
		t.Helper()
		post(fmt.Sprintf("/tasks/%d/release", task.TaskID), api.ReleaseTaskRequest{LeaseToken: task.LeaseToken})
	}
	padded := strings.Repeat("x", padding)
	var wants []json.RawMessage
	send := func(name string, value any, requestID string) api.SignalRequest {
		t.Helper()
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		wants = append(wants, body)
		req := api.SignalRequest{Name: name, Payload: body, RequestID: requestID}
		post("/workflows/"+id+"/signals", req)
		return req
	}
	send(replayLoadSignalName(1), replayLoadSignal{Sequence: 1, Padding: padded}, "first")
	send("ignored", map[string]int{"x": 1}, "ignored")
	send("null-payload", nil, "null")
	first := poll(true)
	if first.TaskNumber != 1 || len(first.Signals) != 3 || len(first.Steps) != 0 {
		t.Fatalf("first poll had task number %d, %d signals, %d steps", first.TaskNumber, len(first.Signals), len(first.Steps))
	}
	signalIDs := make([]int64, len(first.Signals))
	for i, s := range first.Signals {
		signalIDs[i] = s.ID
		if s.SeenTask != 0 || s.ConsumedSeq != 0 || !bytes.Equal(s.Payload, wants[i]) {
			t.Fatalf("first poll signal %d has incorrect metadata or payload", i)
		}
	}
	post(fmt.Sprintf("/workflow-tasks/%d/complete", first.TaskID), api.CompleteWorkflowTaskRequest{
		LeaseToken: first.LeaseToken, TaskNumber: first.TaskNumber, SeenSignals: signalIDs,
		Commands: []api.Command{{Kind: api.CmdConsumeSignal, Seq: 1, Name: replayLoadSignalName(1), SignalID: signalIDs[0]}},
	})
	retry := send(replayLoadSignalName(2), replayLoadSignal{Sequence: 2, Padding: padded}, "second")
	post("/workflows/"+id+"/signals", retry)

	if mode := os.Getenv("SUTRA_POLL_TEST_GCS"); mode != "" {
		var mailbox, journal []byte
		err := db.QueryRow(t.Context(), `SELECT s.payload, j.output FROM signals s JOIN steps j
			ON j.run_id = s.run_id AND j.seq = s.consumed_seq WHERE s.run_id = $1 AND s.id = $2`, run.RunID, signalIDs[0]).Scan(&mailbox, &journal)
		if err != nil || !bytes.Equal(mailbox, journal) || payload.IsRef(mailbox) != (mode == "1") {
			t.Fatalf("expected matching persisted payloads in configured storage mode %q, query error: %v", mode, err)
		}
	}
	for _, compact := range []bool{false, true} {
		task := poll(compact)
		if task.TaskNumber != 2 || len(task.Signals) != len(wants) || len(task.Steps) != 1 {
			t.Fatalf("compact=%v: task %d has %d signals and %d steps", compact, task.TaskNumber, len(task.Signals), len(task.Steps))
		}
		step, consumed := task.Steps[0], task.Signals[0]
		if step.Kind != api.KindSignal || step.Seq != consumed.ConsumedSeq || consumed.ConsumedSeq != 1 ||
			step.SignalID != consumed.ID || consumed.ID != signalIDs[0] || !bytes.Equal(step.Output, wants[0]) {
			t.Fatalf("compact=%v: consumed signal is missing metadata or its journal output", compact)
		}
		for i, s := range task.Signals {
			if i < len(signalIDs) && (s.ID != signalIDs[i] || s.SeenTask != 1) {
				t.Fatalf("compact=%v: signal %d lost its visibility metadata", compact, i)
			}
			if i > 0 && s.ConsumedSeq != 0 {
				t.Fatalf("compact=%v: signal %d was unexpectedly consumed", compact, i)
			}
			want := wants[i]
			if compact && i == 0 {
				want = nil
			}
			if !bytes.Equal(s.Payload, want) {
				t.Fatalf("compact=%v: wrong payload for signal %d: %d bytes, want %d", compact, i, len(s.Payload), len(want))
			}
		}
		release(task)
	}
	status, data := call(t, http.MethodGet, nsPath+"/workflows/"+id+"/signals", adminKey, nil)
	var diagnostics struct{ Signals []api.Signal }
	if err := json.Unmarshal(data, &diagnostics); status != http.StatusOK || err != nil || len(diagnostics.Signals) != len(wants) {
		t.Fatalf("diagnostics returned %d with %d signals: %v", status, len(diagnostics.Signals), err)
	}
	for i, s := range diagnostics.Signals {
		if !bytes.Equal(s.Payload, wants[i]) {
			t.Fatalf("diagnostics lost the payload for signal %d", i)
		}
	}
	w := sutra.NewWorker(client, id, sutra.WorkerOptions{MaxConcurrentWorkflowTasks: 1})
	sutra.RegisterWorkflow(w, "ReceiveReplayLoadSignals", receiveReplayLoadSignals)
	w.Start()
	defer w.Stop()
	var got int
	if err := result(t, run, &got, 15*time.Second); err != nil || got != 2 {
		t.Fatalf("replacement worker result=%d, want 2, error=%v", got, err)
	}
	checkReplayLoadCounts(t, t.Context(), []string{run.RunID}, len(wants), 2, 2)
}
