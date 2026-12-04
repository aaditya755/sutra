//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

// A single run receives one signal per workflow task. Wait for each task's
// completion response before sending the next signal to prevent coalescing.
func TestReplayWakeupLoad(t *testing.T) {
	if os.Getenv("SUTRA_REPLAY_LOAD") != "1" {
		t.Skip("set SUTRA_REPLAY_LOAD=1 to run the replay load benchmark")
	}
	const steadySamples = 100
	const replacementSamples = 10
	depths := []int{32, 256, 1024, 2048}
	total := depths[len(depths)-1] + steadySamples + replacementSamples

	ctx := t.Context()
	id := uniq(t)
	transport := &replayLoadTransport{
		base:      http.DefaultTransport.(*http.Transport).Clone(),
		completed: make(chan replayCompletion, 1),
		done:      ctx.Done(),
	}
	t.Cleanup(transport.base.CloseIdleConnections)
	workerClient, err := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey,
		HTTPClient: &http.Client{Transport: transport}, RetryFor: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	newWorker := func() *sutra.Worker {
		w := sutra.NewWorker(workerClient, id, sutra.WorkerOptions{MaxConcurrentWorkflowTasks: 1})
		sutra.RegisterWorkflow(w, "ReplayWakeups", replayWakeups)
		w.Start()
		return w
	}
	w := newWorker()
	t.Cleanup(func() { w.Stop() })
	run, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: id, Queue: id}, "ReplayWakeups", total)
	if err != nil {
		t.Fatal(err)
	}
	finished := false
	t.Cleanup(func() {
		if !finished {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = client.TerminateWorkflow(ctx, id, "replay benchmark stopped")
		}
	})

	completed := func(ctx context.Context) replayCompletion {
		t.Helper()
		select {
		case sample := <-transport.completed:
			if sample.pollBytes <= 0 || sample.failed {
				t.Fatalf("invalid workflow task completion: %+v", sample)
			}
			return sample
		case <-ctx.Done():
			t.Fatalf("waiting for workflow task completion: %v", ctx.Err())
			return replayCompletion{}
		}
	}
	startCtx, cancelStart := context.WithTimeout(ctx, 15*time.Second)
	completed(startCtx)
	cancelStart()

	sent := 0
	wakeup := func() (time.Duration, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		sent++
		start := time.Now()
		if err := client.SignalWorkflow(ctx, run.ID, "advance", sent); err != nil {
			t.Fatalf("send signal %d: %v", sent, err)
		}
		sample := completed(ctx)
		return sample.at.Sub(start), sample.pollBytes
	}

	for _, depth := range depths {
		for sent < depth {
			wakeup()
		}
		measure := func(label string, count int, replaceWorker bool) {
			first := sent
			latencies := make([]time.Duration, 0, count)
			var firstBytes, lastBytes int
			for i := range count {
				if replaceWorker {
					w.Stop()
					w = newWorker()
				}
				latency, size := wakeup()
				if i == 0 {
					firstBytes = size
				}
				lastBytes = size
				latencies = append(latencies, latency)
			}
			slices.Sort(latencies)
			tail := fmt.Sprintf("p99=%s", latencies[(99*count+99)/100-1].Round(time.Microsecond))
			if replaceWorker {
				tail = fmt.Sprintf("max=%s", latencies[count-1].Round(time.Microsecond))
			}
			t.Logf("%s prior-signals=%d..%d n=%d poll-json-B=%d..%d p50=%s %s",
				label, first, sent-1, count, firstBytes, lastBytes, latencies[(count-1)/2].Round(time.Microsecond), tail)
		}
		measure("steady", steadySamples, false)
		measure("replacement", replacementSamples, true)
	}
	var got int
	if err := result(t, run, &got, 15*time.Second); err != nil || got != total {
		t.Fatalf("workflow result=%d, want %d, error=%v", got, total, err)
	}
	finished = true
}

func replayWakeups(ctx sutra.Context, total int) (int, error) {
	ch := sutra.GetSignalChannel(ctx, "advance")
	for next := 1; next <= total; next++ {
		var value int
		ch.Receive(ctx, &value)
		if value != next {
			return 0, fmt.Errorf("signal value=%d, want %d", value, next)
		}
	}
	return total, nil
}

type replayCompletion struct {
	at        time.Time
	pollBytes int
	failed    bool
}

// The worker uses one workflow slot, so the last decoded poll body belongs to
// the task being completed. Measure uncompressed response-body bytes.
type replayLoadTransport struct {
	base      *http.Transport
	completed chan replayCompletion
	done      <-chan struct{}
	pollBytes atomic.Int64
}

func (t *replayLoadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, err
	}
	path := req.URL.Path
	switch {
	case strings.HasSuffix(path, "/workflow-tasks/poll") && resp.StatusCode == http.StatusOK:
		resp.Body = &replayPollBody{ReadCloser: resp.Body, bytes: &t.pollBytes}
	case strings.HasSuffix(path, "/complete"), strings.HasSuffix(path, "/fail"):
		sample := replayCompletion{at: time.Now(), pollBytes: int(t.pollBytes.Swap(0)), failed: strings.HasSuffix(path, "/fail")}
		select {
		case t.completed <- sample:
		case <-t.done:
		}
	}
	return resp, nil
}

type replayPollBody struct {
	io.ReadCloser
	bytes *atomic.Int64
	read  int
}

func (r *replayPollBody) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.read += n
	return n, err
}

func (r *replayPollBody) Close() error {
	r.bytes.Store(int64(r.read))
	return r.ReadCloser.Close()
}
