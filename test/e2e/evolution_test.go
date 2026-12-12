//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

type evolutionFn func(sutra.Context, int) (string, error)

func evolutionWorker(t *testing.T, q string, fn evolutionFn) *sutra.Worker {
	t.Helper()
	w := sutra.NewWorker(client, q, sutra.WorkerOptions{})
	sutra.RegisterWorkflow(w, "Evolution", fn)
	sutra.RegisterActivity(w, "Record", func(_ context.Context, i int) (int, error) { return i, nil })
	w.Start()
	t.Cleanup(w.Stop)
	return w
}

func resumeEvolution(t *testing.T, r *sutra.WorkflowRun, want string) {
	t.Helper()
	if err := client.SignalWorkflow(bg, r.ID, "go", nil); err != nil {
		t.Fatal(err)
	}
	checkEvolution(t, r, want)
}

func checkEvolution(t *testing.T, r *sutra.WorkflowRun, want string) {
	t.Helper()
	var got string
	if err := result(t, r, &got, 15*time.Second); err != nil || got != want {
		t.Fatalf("got %q, want %q: %v", got, want, err)
	}
}

func TestEvolutionMixedWorkers(t *testing.T) {
	q := uniq(t)
	workflow := func(build int) evolutionFn {
		return func(ctx sutra.Context, _ int) (string, error) {
			version := sutra.DefaultVersion
			if build > 1 {
				version = sutra.GetVersion(ctx, "gate", sutra.DefaultVersion, 1)
			}
			sutra.SetState(ctx, "ready")
			sutra.GetSignalChannel(ctx, "go").Receive(ctx, nil)
			return fmt.Sprintf("%d/%d", build, version), nil
		}
	}
	old := evolutionWorker(t, q, workflow(1))
	var runs []*sutra.WorkflowRun
	for i := range 30 {
		runs = append(runs, start(t, q, fmt.Sprintf("%s-%d", q, i), "Evolution", 0))
	}
	for _, r := range runs {
		waitState(t, r.ID, `"ready"`, 10*time.Second)
	}
	evolutionWorker(t, q, workflow(2))
	// Both builds may poll until the old one drains. Force a V2 handoff too.
	counts := map[string]int{}
	for i, r := range runs {
		if i == 25 {
			old.Stop()
		}
		if err := client.SignalWorkflow(bg, r.ID, "go", nil); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := result(t, r, &got, 15*time.Second); err != nil || (got != "1/-1" && got != "2/-1") {
			t.Fatalf("old run changed branch: %q %v", got, err)
		}
		counts[got]++
	}
	t.Logf("build/version: %v", counts)
	fresh := start(t, q, uniq(t), "Evolution", 0)
	waitState(t, fresh.ID, `"ready"`, 10*time.Second)
	resumeEvolution(t, fresh, "2/1")
}

func TestEvolutionPinnedBuildAndRetryMetadata(t *testing.T) {
	base := uniq(t)
	queue := func(build string) string {
		q, err := sutra.BuildQueue(base, build)
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	workflow := func(build string, maxVersion int) evolutionFn {
		return func(ctx sutra.Context, _ int) (string, error) {
			info := sutra.GetWorkflowInfo(ctx)
			if info.TaskAttempt == 1 {
				panic("fail the first workflow task attempt")
			}
			v := sutra.GetVersion(ctx, "patch", sutra.DefaultVersion, maxVersion)
			sutra.SetState(ctx, "ready")
			sutra.GetSignalChannel(ctx, "go").Receive(ctx, nil)
			return fmt.Sprintf("%s/%d/%d/%d", build, v, info.TaskNumber, info.TaskAttempt), nil
		}
	}
	q := queue("first")
	old := evolutionWorker(t, q, workflow("first", 1))
	r := start(t, q, uniq(t), "Evolution", 0)
	waitState(t, r.ID, `"ready"`, 10*time.Second)
	old.Stop()
	evolutionWorker(t, queue("second"), workflow("second", 2))
	if err := client.SignalWorkflow(bg, r.ID, "go", nil); err != nil {
		t.Fatal(err)
	}
	newer := start(t, queue("second"), uniq(t), "Evolution", 0)
	waitState(t, newer.ID, `"ready"`, 10*time.Second)
	resumeEvolution(t, newer, "second/2/1/2")
	d, err := client.Describe(bg, r.ID, "")
	if err != nil || d.Status != api.StatusRunning || d.TaskCount != 1 || d.ReplayAttempts[1] != 2 || d.Versions["patch"] != 1 {
		t.Fatalf("first build lost assignment or metadata: %+v %v", d, err)
	}
	evolutionWorker(t, q, workflow("first", 2))
	checkEvolution(t, r, "first/1/1/2")
}

func TestEvolutionMissingStepRecovery(t *testing.T) {
	q := uniq(t)
	workflow := func(mode string) evolutionFn {
		return func(ctx sutra.Context, _ int) (string, error) {
			for i := range 2 {
				if i == 1 {
					switch mode {
					case "return":
						return "wrong", nil
					case "wait":
						sutra.GetSignalChannel(ctx, "other").Receive(ctx, nil)
					}
				}
				if _, err := sutra.ExecuteActivity[int](ctx, "Record", i, sutra.ActivityOptions{}).Get(ctx); err != nil {
					return "", err
				}
			}
			sutra.SetState(ctx, "ready")
			sutra.GetSignalChannel(ctx, "go").Receive(ctx, nil)
			return "ok", nil
		}
	}
	original := evolutionWorker(t, q, workflow("original"))
	r := start(t, q, uniq(t), "Evolution", 0)
	waitState(t, r.ID, `"ready"`, 10*time.Second)
	original.Stop()
	h, err := client.ExportHistory(bg, r.ID, "")
	if err != nil || len(h.Steps) != 2 || h.Steps[0].ScheduledTask != 1 || h.Steps[1].ScheduledTask != 2 {
		t.Fatalf("missing scheduling metadata: %+v %v", h, err)
	}
	for i, mode := range []string{"return", "wait"} {
		bad := evolutionWorker(t, q, workflow(mode))
		if i == 0 {
			err = client.SignalWorkflow(bg, r.ID, "go", nil)
		} else {
			err = client.RetryWorkflowTask(bg, r.ID)
		}
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(12 * time.Second)
		for {
			d, err := client.Describe(bg, r.ID, "")
			if err != nil || d.TaskCount != h.Run.TaskCount || d.Status != api.StatusRunning {
				t.Fatalf("bad commit: %+v %v", d, err)
			}
			if d.Blocked && d.TaskError != nil && strings.Contains(d.TaskError.Message, []string{"returned first", "waiting for something else"}[i]) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("no mismatch for %s: %+v", mode, d)
			}
			time.Sleep(50 * time.Millisecond)
		}
		bad.Stop()
	}
	evolutionWorker(t, q, workflow("original"))
	if err := client.RetryWorkflowTask(bg, r.ID); err != nil {
		t.Fatal(err)
	}
	checkEvolution(t, r, "ok")
	d, err := client.Describe(bg, r.ID, "")
	if err != nil || d.Blocked || d.TaskError != nil {
		t.Fatalf("did not recover: %+v %v", d, err)
	}
}

// Keep the child open on a queue with no poller until its parent closes.
func TestEvolutionCancelOpenChild(t *testing.T) {
	q := uniq(t)
	fn := func(ctx sutra.Context, _ int) (string, error) {
		child, cancel := sutra.WithCancel(ctx)
		sutra.ExecuteChildWorkflow[string](child, sutra.ChildOptions{ID: q + "-child", Queue: q + "-idle"}, "Idle", nil)
		cancel()
		sutra.SetState(ctx, "ready")
		sutra.GetSignalChannel(ctx, "go").Receive(ctx, nil)
		return "done", nil
	}
	evolutionWorker(t, q, fn)
	r := start(t, q, uniq(t), "Evolution", 0)
	waitState(t, r.ID, `"ready"`, 10*time.Second)
	h, err := client.ExportHistory(bg, r.ID, "")
	if err != nil || len(h.Steps) != 1 || !h.Steps[0].CancelRequested || h.Steps[0].ScheduledTask != 1 || h.Steps[0].CancelTask != 1 {
		t.Fatalf("missing child cancellation: %+v %v", h, err)
	}
	resumeEvolution(t, r, "done")
}

func TestEvolutionCancellationRemoved(t *testing.T) {
	q := uniq(t)
	wf := func(remove bool) evolutionFn {
		return func(ctx sutra.Context, _ int) (string, error) {
			scoped, cancel := sutra.WithCancel(ctx)
			sutra.NewTimer(scoped, time.Hour)
			sutra.SetState(ctx, "timer")
			sutra.GetSignalChannel(ctx, "stop").Receive(ctx, nil)
			if !remove {
				cancel()
			}
			sutra.SetState(ctx, "waiting")
			sutra.GetSignalChannel(ctx, "go").Receive(ctx, nil)
			return "ok", nil
		}
	}
	old := evolutionWorker(t, q, wf(false))
	r := start(t, q, uniq(t), "Evolution", 0)
	waitState(t, r.ID, `"timer"`, 10*time.Second)
	if err := client.SignalWorkflow(bg, r.ID, "stop", nil); err != nil {
		t.Fatal(err)
	}
	waitState(t, r.ID, `"waiting"`, 10*time.Second)
	old.Stop()
	h, err := client.ExportHistory(bg, r.ID, "")
	if err != nil || len(h.Steps) != 2 || h.Steps[0].CancelTask != 2 {
		t.Fatalf("missing timer cancellation: %+v %v", h, err)
	}
	rp := sutra.NewReplayer()
	sutra.RegisterWorkflow(rp, "Evolution", wf(true))
	if err := rp.ReplayHistory(h); err == nil || !strings.Contains(err.Error(), "cancellation") {
		t.Fatalf("offline accepted removal: %v", err)
	}
	bad := evolutionWorker(t, q, wf(true))
	if err := client.SignalWorkflow(bg, r.ID, "go", nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		d, err := client.Describe(bg, r.ID, "")
		if err != nil || d.Status != api.StatusRunning || d.TaskCount != h.Run.TaskCount || time.Now().After(deadline) {
			t.Fatalf("expected blocked run, got %+v %v", d, err)
		}
		if d.Blocked && strings.Contains(d.TaskError.Message, "cancellation") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	bad.Stop()
	evolutionWorker(t, q, wf(false))
	if err := client.RetryWorkflowTask(bg, r.ID); err != nil {
		t.Fatal(err)
	}
	checkEvolution(t, r, "ok")
}
