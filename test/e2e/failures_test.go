//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// Basic: three activities in a row on one worker.
func TestHappyPath(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	var out []string
	if err := result(t, start(t, q, id, "ThreeStep", map[string]int{"sleep_ms": 10}), &out, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if strings.Join(out, ",") != "w1,w1,w1" {
		t.Fatalf("got %v", out)
	}
	rows := ledger(t, id)
	if n := count(rows, func(r ledgerRow) bool { return r.Note == "done" }); n != 3 {
		t.Fatalf("want 3 done steps, got %d: %+v", n, rows)
	}
}

// F1: a worker crashes in the middle of a long activity. The heartbeat stops, the
// lease expires, and another worker runs the next attempt, resuming from the last progress.
func TestF1_KillWorkerMidActivity(t *testing.T) {
	q := uniq(t)
	w1 := startWorker(t, q, "w1")
	id := uniq(t)
	run := start(t, q, id, "LongWF", map[string]any{"seconds": 4, "hb_timeout_ms": 1500})
	waitLedger(t, id, 15*time.Second, func(r ledgerRow) bool { return r.Worker == "w1" && strings.HasPrefix(r.Note, "start") })
	time.Sleep(1200 * time.Millisecond) // let it make and heartbeat some progress
	w1.kill()
	killedAt := time.Now()
	startWorker(t, q, "w2")

	var who string
	if err := result(t, run, &who, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if who != "w2" {
		t.Fatalf("expected w2 to finish, got %q", who)
	}
	r2 := waitLedger(t, id, time.Second, func(r ledgerRow) bool { return r.Worker == "w2" && strings.HasPrefix(r.Note, "start") })
	if r2.Attempt != 2 {
		t.Errorf("w2 should run attempt 2, ran %d", r2.Attempt)
	}
	if r2.Note == "start from 0" {
		t.Errorf("attempt 2 should resume from heartbeat progress, got %q", r2.Note)
	}
	if took := r2.At.Sub(killedAt); took > 6*time.Second {
		t.Errorf("handover took %v; expected about the heartbeat timeout (1.5s) + reaper", took)
	}
}

// F2: a worker crashes while holding a workflow task. The task lease (5s in e2e)
// expires and another worker replays the workflow.
func TestF2_KillWorkerMidWorkflowTask(t *testing.T) {
	q := uniq(t)
	w1 := startWorker(t, q, "w1")
	id := uniq(t)
	run := start(t, q, id, "SlowTaskWF", map[string]int{"sleep_ms": 60000})
	time.Sleep(1500 * time.Millisecond) // w1 is now stuck inside the workflow task
	w1.kill()
	startWorker(t, q, "w2")
	var who string
	if err := result(t, run, &who, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if who != "w2" {
		t.Fatalf("got %q", who)
	}
	if n := len(ledger(t, id)); n != 2 { // one start + one done of step x
		t.Fatalf("step x should run exactly once, ledger: %+v", ledger(t, id))
	}
}

// F3: a worker freezes (zombie), its lease expires, another worker finishes the
// activity, then the zombie wakes up and reports late. The late result must be rejected.
func TestF3_ZombieWorkerLateResult(t *testing.T) {
	q := uniq(t)
	w1 := startWorker(t, q, "w1")
	id := uniq(t)
	run := start(t, q, id, "LongWF", map[string]any{"seconds": 3, "hb_timeout_ms": 1000})
	waitLedger(t, id, 15*time.Second, func(r ledgerRow) bool { return r.Worker == "w1" })
	w1.signal(syscall.SIGSTOP) // freeze: no heartbeats, no progress
	startWorker(t, q, "w2")

	var who string
	if err := result(t, run, &who, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	w1.signal(syscall.SIGCONT) // wake the zombie; it will try to finish attempt 1
	time.Sleep(4 * time.Second)

	h, err := client.History(context.Background(), id, "")
	if err != nil {
		t.Fatal(err)
	}
	if who != "w2" || string(h.Run.Result) != `"w2"` {
		t.Fatalf("result must stay w2's; got result=%s who=%s", h.Run.Result, who)
	}
	if h.Run.Status != api.StatusCompleted || len(h.Steps) != 1 || string(h.Steps[0].Output) != `"w2"` {
		t.Fatalf("journal changed after zombie woke: %+v", h.Steps)
	}
}

// F4: one server replica is killed while work is flowing. Everything still completes.
func TestF4_KillServerReplica(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	startWorker(t, q, "w2")
	runs := startMany(t, q, "ThreeStep", 40, map[string]int{"sleep_ms": 300})
	time.Sleep(time.Second)
	compose(t, "kill", "sutra-1")
	time.Sleep(3 * time.Second)
	compose(t, "start", "sutra-1")
	waitAll(t, runs, 60*time.Second)
}

// F5: all server replicas are down for a while. Workers keep their results and
// retry; nothing is lost once the servers return.
func TestF5_AllServersDown(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	runs := startMany(t, q, "ThreeStep", 20, map[string]int{"sleep_ms": 1500})
	time.Sleep(800 * time.Millisecond)
	compose(t, "stop", "-t", "1", "sutra-1", "sutra-2")
	time.Sleep(15 * time.Second)
	compose(t, "start", "sutra-1", "sutra-2")
	waitReady(t, 60*time.Second)
	waitAll(t, runs, 90*time.Second)
}

// F6: Postgres restarts. Short errors, then everything resumes.
func TestF6_PostgresRestart(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	runs := startMany(t, q, "ThreeStep", 20, map[string]int{"sleep_ms": 500})
	time.Sleep(time.Second)
	compose(t, "restart", "-t", "2", "postgres")
	waitReady(t, 60*time.Second)
	waitAll(t, runs, 90*time.Second)
}

// TestIsolatedOutage coordinates with stack.py using files on a private
// mount. The worker and test runner never need access to the Docker socket.
func TestIsolatedOutage(t *testing.T) {
	dir := os.Getenv("SUTRA_OUTAGE_DIR")
	if dir == "" {
		t.Skip("requires the isolated --outages driver")
	}
	q := uniq(t)
	startWorker(t, q, "outage")
	runs := startMany(t, q, "ThreeStep", 20, map[string]int{"sleep_ms": 2000})
	if err := os.WriteFile(dir+"/ready", []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute)
	for {
		if _, err := os.Stat(dir + "/restored"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("outage driver did not recover")
		}
		time.Sleep(100 * time.Millisecond)
	}
	waitReady(t, 60*time.Second)
	// Finishing old leases alone doesn't prove new starts can make progress.
	fresh := startMany(t, q, "ThreeStep", 5, map[string]int{"sleep_ms": 10})
	all := append(runs, fresh...)
	waitAll(t, all, 90*time.Second)
	for _, r := range all {
		evs := assertConsistent(t, r.ID, r.RunID)
		if countType(evs, api.EventWorkflowCompleted) != 1 || countType(evs, api.EventActivityCompleted) != 3 {
			t.Fatalf("unexpected recovery history for %s: %v", r.RunID, eventTypes(evs))
		}
	}
	t.Logf("verified %d existing and %d fresh runs", len(runs), len(fresh))
}

// F7: duplicate calls have one effect.
func TestF7_Duplicates(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	ctx := context.Background()
	id := uniq(t)

	// Same start request twice (a client retry) -> the same run, started once.
	opts := sutra.StartOptions{ID: id, Queue: q, RequestID: "req-1"}
	r1, err := client.StartWorkflow(ctx, opts, "SignalWF", map[string]int{"count": 2})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := client.StartWorkflow(ctx, opts, "SignalWF", map[string]int{"count": 2})
	if err != nil || r2.RunID != r1.RunID || r2.Started {
		t.Fatalf("retried start should return the same run: %+v %v", r2, err)
	}
	// A different start for the same running ID -> ALREADY_STARTED.
	if _, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: id, Queue: q}, "SignalWF", nil); !sutra.IsAlreadyStarted(err) {
		t.Fatalf("want ALREADY_STARTED, got %v", err)
	}
	// The same signal request sent 3 times -> received once.
	for range 3 {
		rawSignal(t, id, api.SignalRequest{Name: "item", Payload: json.RawMessage("1"), RequestID: "sig-1"})
	}
	rawSignal(t, id, api.SignalRequest{Name: "item", Payload: json.RawMessage("2"), RequestID: "sig-2"})
	var got []int
	if err := result(t, r1, &got, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != "[1 2]" {
		t.Fatalf("want [1 2], got %v", got)
	}
}

// F8: activity timeouts follow the retry policy and fail cleanly.
func TestF8_Timeouts(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	t.Run("start-to-close", func(t *testing.T) {
		id := uniq(t)
		err := result(t, start(t, q, id, "TimeoutWF", map[string]int{"sleep_ms": 3000, "stc_ms": 500, "tries": 2}), nil, 30*time.Second)
		assertFailType(t, err, "StartToCloseTimeout")
		if n := count(ledger(t, id), func(r ledgerRow) bool { return r.Note == "start" }); n != 2 {
			t.Errorf("want 2 attempts, got %d", n)
		}
	})
	t.Run("heartbeat", func(t *testing.T) {
		id := uniq(t)
		err := result(t, start(t, q, id, "LongWF", map[string]any{"seconds": 5, "hb_timeout_ms": 800, "no_beat": true, "max_tries": 2}), nil, 30*time.Second)
		assertFailType(t, err, "HeartbeatTimeout")
	})
}

// F9: a non-retryable error fails at once, with no retries.
func TestF9_NonRetryable(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	err := result(t, start(t, q, id, "FailWF", map[string]any{"type": "BadInput", "non_retryable": true}), nil, 20*time.Second)
	assertFailType(t, err, "BadInput")
	if n := len(ledger(t, id)); n != 1 {
		t.Fatalf("want exactly 1 attempt, got %d", n)
	}
	// And a retryable one uses all 3 attempts.
	id2 := uniq(t)
	err = result(t, start(t, q, id2, "FailWF", map[string]any{"type": "Flaky"}), nil, 20*time.Second)
	assertFailType(t, err, "Flaky")
	if n := len(ledger(t, id2)); n != 3 {
		t.Fatalf("want 3 attempts, got %d", n)
	}
}

// F10: a timer comes due while every server is down. It fires right after they return.
func TestF10_TimerDueWhileServersDown(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	run := start(t, q, id, "SleepWF", map[string]int{"sleep_ms": 3000})
	time.Sleep(1500 * time.Millisecond) // timer is now stored
	compose(t, "stop", "-t", "1", "sutra-1", "sutra-2")
	time.Sleep(6 * time.Second) // timer comes due during the outage
	compose(t, "start", "sutra-1", "sutra-2")
	back := time.Now()
	var who string
	if err := result(t, run, &who, 60*time.Second); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(back); took > 20*time.Second {
		t.Errorf("timer fired %v after servers returned", took)
	}
}

// F11: a rolling deploy (SIGTERM) hands a long activity to another worker in
// seconds, not after the heartbeat timeout.
func TestF11_GracefulHandover(t *testing.T) {
	q := uniq(t)
	w1 := startWorker(t, q, "w1", "SHUTDOWN_GRACE=500ms")
	id := uniq(t)
	run := start(t, q, id, "LongWF", map[string]any{"seconds": 6, "hb_timeout_ms": 20000})
	waitLedger(t, id, 15*time.Second, func(r ledgerRow) bool { return r.Worker == "w1" })
	startWorker(t, q, "w2")
	termAt := time.Now()
	w1.term(10 * time.Second)

	r2 := waitLedger(t, id, 15*time.Second, func(r ledgerRow) bool { return r.Worker == "w2" })
	if took := r2.At.Sub(termAt); took > 5*time.Second {
		t.Errorf("handover took %v; the heartbeat timeout is 20s, release should make it ~1s", took)
	}
	var who string
	if err := result(t, run, &who, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if who != "w2" {
		t.Fatalf("got %q", who)
	}
}

// F12: new code that does not match a running workflow's journal does not corrupt it.
// The run stays RUNNING with a task error; when the right code runs again, it finishes.
func TestF12_NonDeterminism(t *testing.T) {
	q := uniq(t)
	wa := startWorker(t, q, "wa", "VARIANT=a")
	id := uniq(t)
	run := start(t, q, id, "VersionWF", nil)
	waitLedger(t, id, 10*time.Second, func(r ledgerRow) bool { return r.Note == "done" }) // step a done; now waiting for the signal
	time.Sleep(500 * time.Millisecond)
	wa.kill()

	wb := startWorker(t, q, "wb", "VARIANT=b") // incompatible code
	if err := client.SignalWorkflow(context.Background(), id, "go", "now"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		r, err := client.Describe(context.Background(), id, "")
		if err != nil {
			t.Fatal(err)
		}
		if r.TaskError != nil {
			if r.TaskError.Type != "NonDeterminism" || r.Status != api.StatusRunning {
				t.Fatalf("want RUNNING + NonDeterminism task error, got %s %+v", r.Status, r.TaskError)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no task error recorded")
		}
		time.Sleep(200 * time.Millisecond)
	}
	// Deploy the fix: the bad worker is replaced by compatible code.
	// (Retries back off 1s, 2s, 4s ... up to 1 minute, so this takes at most about a minute.)
	wb.kill()
	startWorker(t, q, "wa2", "VARIANT=a")
	var out string
	if err := result(t, run, &out, 90*time.Second); err != nil { // backoff grows 1s,2s,4s...
		t.Fatal(err)
	}
	if out != "done:now" {
		t.Fatalf("got %q", out)
	}
}

// Signals arrive in order and each is received once, even in a burst.
func TestSignalsInOrder(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	const n = 50
	run := start(t, q, id, "SignalWF", map[string]int{"count": n})
	for i := 1; i <= n; i++ {
		if err := client.SignalWorkflow(context.Background(), id, "item", i); err != nil {
			t.Fatal(err)
		}
	}
	var got []int
	if err := result(t, run, &got, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	for i, v := range got {
		if v != i+1 {
			t.Fatalf("out of order at %d: %v", i, got)
		}
	}
	if len(got) != n {
		t.Fatalf("got %d signals", len(got))
	}
}

// Terminate stops a run; its running activity loses its lease.
func TestTerminate(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w1")
	id := uniq(t)
	run := start(t, q, id, "LongWF", map[string]any{"seconds": 30, "hb_timeout_ms": 2000})
	waitLedger(t, id, 10*time.Second, func(r ledgerRow) bool { return r.Note == "start from 0" })
	if err := client.TerminateWorkflow(context.Background(), id, "test"); err != nil {
		t.Fatal(err)
	}
	err := result(t, run, nil, 10*time.Second)
	var wf *sutra.WorkflowFailedError
	if !errors.As(err, &wf) || wf.Status != api.StatusTerminated {
		t.Fatalf("want TERMINATED, got %v", err)
	}
	waitLedger(t, id, 10*time.Second, func(r ledgerRow) bool { return r.Note == "canceled" })
}

// ---- helpers ----

func startMany(t *testing.T, q, wfType string, n int, input any) []*sutra.WorkflowRun {
	t.Helper()
	runs := make([]*sutra.WorkflowRun, n)
	for i := range runs {
		runs[i] = start(t, q, fmt.Sprintf("%s-%d", uniq(t), i), wfType, input)
	}
	return runs
}

func waitAll(t *testing.T, runs []*sutra.WorkflowRun, timeout time.Duration) {
	t.Helper()
	var wg sync.WaitGroup
	errs := make(chan error, len(runs))
	for _, r := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			var out []string
			if err := r.Get(ctx, &out); err != nil {
				errs <- fmt.Errorf("%s: %w", r.ID, err)
			} else if len(out) != 3 {
				errs <- fmt.Errorf("%s: got %v", r.ID, out)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	// Every step done exactly once per run (activities are at-least-once, so a step may
	// *start* twice after a crash, but each run must have a/b/c done).
	for _, r := range runs {
		rows := ledger(t, r.ID)
		for _, s := range []string{"a", "b", "c"} {
			if count(rows, func(x ledgerRow) bool { return x.Step == s && x.Note == "done" }) < 1 {
				t.Errorf("%s: step %s never finished", r.ID, s)
			}
		}
	}
}

func assertFailType(t *testing.T, err error, typ string) {
	t.Helper()
	var wf *sutra.WorkflowFailedError
	if !errors.As(err, &wf) || wf.Err == nil || wf.Err.Type != typ {
		t.Fatalf("want workflow failed with %s, got %v", typ, err)
	}
}

func rawSignal(t *testing.T, wid string, req api.SignalRequest) {
	t.Helper()
	b, _ := json.Marshal(req)
	req2, _ := http.NewRequest(http.MethodPost, sutraURL+"/api/v1/namespaces/default/workflows/"+wid+"/signals", strings.NewReader(string(b)))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Authorization", "Bearer "+adminKey)
	resp, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("signal: %d", resp.StatusCode)
	}
}
