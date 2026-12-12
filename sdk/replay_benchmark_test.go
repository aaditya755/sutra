package sutra

import (
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

// Each timer, activity completion, or signal wakes its own workflow task. The
// fixture describes the final wake-up, when a worker has to reconstruct all
// previous wake-ups from the poll response.
func BenchmarkWorkflowReplay(b *testing.B) {
	for _, kind := range []string{api.KindActivity, api.KindTimer, api.KindSignal} {
		for _, count := range []int{32, 256, 1024, 4096} {
			b.Run(fmt.Sprintf("%s/%d", kind, count), func(b *testing.B) {
				def, task := workflowReplayFixture(kind, count)
				body, err := json.Marshal(task)
				if err != nil {
					b.Fatal(err)
				}
				// Check that the fixture completes the workflow and reconstructs its state.
				req, failure := replay(def, task)
				wantCommands := 1
				if kind == api.KindSignal {
					wantCommands++ // consume the last signal, then finish
				}
				if failure != nil || len(req.Commands) != wantCommands {
					b.Fatalf("replay did not finish as expected: request=%+v failure=%+v", req, failure)
				}
				last := req.Commands[len(req.Commands)-1]
				if last.Kind != api.CmdCompleteWorkflow || string(last.Output) != strconv.Itoa(count*(count+1)/2) {
					b.Fatalf("unexpected replay result: %+v", last)
				}
				b.Run("replay", func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						if _, failure := replay(def, task); failure != nil {
							b.Fatal(failure)
						}
					}
				})
				b.Run("decode", func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						var decoded api.WorkflowTask
						if err := json.Unmarshal(body, &decoded); err != nil {
							b.Fatal(err)
						}
					}
					b.ReportMetric(float64(len(body)), "poll-json-B/task")
				})
			})
		}
	}
}

func workflowReplayFixture(kind string, count int) (workflowDef, *api.WorkflowTask) {
	w := &Worker{workflows: map[string]workflowDef{}}
	RegisterWorkflow(w, "replay", func(ctx Context, count int) (int, error) {
		ch := GetSignalChannel(ctx, "advance")
		total := 0
		for i := 1; i <= count; i++ {
			var value int
			switch kind {
			case api.KindActivity:
				result, err := ExecuteActivity[int](ctx, "work", i, ActivityOptions{}).Get(ctx)
				if err != nil {
					return 0, err
				}
				value = result
			case api.KindTimer:
				if err := Sleep(ctx, time.Second); err != nil {
					return 0, err
				}
				value = i
			case api.KindSignal:
				ch.Receive(ctx, &value)
			}
			total += value
		}
		return total, nil
	})
	started := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	task := &api.WorkflowTask{
		TaskID: 1, LeaseToken: "00000000-0000-0000-0000-000000000001", Attempt: 1, TaskNumber: count + 1,
		Run: api.Run{
			RunID: "00000000-0000-0000-0000-000000000002", WorkflowID: "benchmark", WorkflowType: "replay",
			Queue: "benchmark", Status: api.StatusRunning, Input: json.RawMessage(strconv.Itoa(count)),
			TaskCount: count, CreatedAt: started,
		},
		Steps: make([]api.Step, 0, count),
	}
	for seq := 1; seq <= count; seq++ {
		payload := json.RawMessage(strconv.Itoa(seq))
		scheduled := started.Add(time.Duration(seq-1) * time.Second)
		closed := scheduled.Add(time.Second)
		step := api.Step{Seq: seq, ScheduledTask: seq, Kind: kind, Status: api.StepCompleted,
			SeenTask: seq + 1, ScheduledAt: scheduled, ClosedAt: &closed}
		if seq == count {
			step.SeenTask = 0 // the latest result is visible for the first time
		}
		switch kind {
		case api.KindActivity:
			step.Name, step.Output = "work", payload
			step.Attempt, step.StartedAt = 1, &scheduled
		case api.KindTimer:
			step.Name, step.FireAt = "timer", &closed
		case api.KindSignal:
			signal := api.Signal{ID: int64(seq), Name: "advance", Payload: payload, SeenTask: step.SeenTask, ConsumedSeq: seq}
			if seq == count {
				signal.ConsumedSeq = 0 // the last signal has no journal step yet
			}
			task.Signals = append(task.Signals, signal)
			if seq == count {
				continue
			}
			step.ScheduledTask = step.SeenTask
			step.Name, step.Output, step.SignalID = signal.Name, payload, signal.ID
		}
		task.Steps = append(task.Steps, step)
	}
	return w.workflows["replay"], task
}

// All activities start together but each finishes in a separate workflow task.
// Scanning every outstanding future on every wake-up makes this quadratic.
func BenchmarkFanoutReplay(b *testing.B) {
	for _, n := range []int{256, 4096} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			_, task := workflowReplayFixture(api.KindActivity, n)
			for i := range task.Steps {
				task.Steps[i].ScheduledTask = 1
			}
			wf := def(func(ctx Context, count int) (int, error) {
				futures := make([]Future[int], count)
				for i := range count {
					futures[i] = ExecuteActivity[int](ctx, "work", i+1, ActivityOptions{})
				}
				total := 0
				for _, f := range futures {
					v, err := f.Get(ctx)
					if err != nil {
						return 0, err
					}
					total += v
				}
				return total, nil
			})
			b.ReportAllocs()
			for b.Loop() {
				req, bad := replay(wf, task)
				if bad != nil || len(req.Commands) != 1 || string(req.Commands[0].Output) != strconv.Itoa(n*(n+1)/2) {
					b.Fatalf("bad replay: %v %+v", bad, req)
				}
			}
		})
	}
}
