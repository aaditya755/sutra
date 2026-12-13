//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

type replayLoadSignal struct {
	Sequence int    `json:"sequence"`
	Padding  string `json:"padding"`
}

type replayLoadInput struct {
	Signals int `json:"signals"`
	Padding int `json:"padding"`
}

var replayLoadSignalNames = [...]string{
	"signal-00", "signal-01", "signal-02", "signal-03", "signal-04", "signal-05", "signal-06", "signal-07",
	"signal-08", "signal-09", "signal-10", "signal-11", "signal-12", "signal-13", "signal-14", "signal-15",
}

func replayLoadSignalName(sequence int) string {
	return replayLoadSignalNames[sequence%len(replayLoadSignalNames)]
}

func receiveReplayLoadSignals(ctx sutra.Context, input replayLoadInput) (int, error) {
	padding := strings.Repeat("x", input.Padding)
	for sequence := 1; sequence <= input.Signals; sequence++ {
		var signal replayLoadSignal
		sutra.GetSignalChannel(ctx, replayLoadSignalName(sequence)).Receive(ctx, &signal)
		if signal.Sequence != sequence || signal.Padding != padding {
			return 0, fmt.Errorf("unexpected signal at step %d: sequence=%d padding length=%d", sequence, signal.Sequence, len(signal.Padding))
		}
	}
	return input.Signals, nil
}

func TestReplayProfile(t *testing.T) {
	if os.Getenv("SUTRA_REPLAY_LOAD") != "1" {
		t.Skip("set SUTRA_REPLAY_LOAD=1 for profiling")
	}
	runs, err := strconv.Atoi(getenv("SUTRA_PROFILE_LANES", "8"))
	if err != nil || runs < 1 || runs > 64 {
		t.Fatal("SUTRA_PROFILE_LANES must be 1..64")
	}
	replayDeepRuns(t, runs, 256, 128, 128, os.Getenv("SUTRA_PROFILE_STICKY") == "1")
}

// TestMixedReplay overlaps payload-heavy cold replay with sticky cache hits
// and replacement workers. Keep the comparison profile separate and stable.
func TestMixedReplay(t *testing.T) {
	if os.Getenv("SUTRA_REPLAY_LOAD") != "1" {
		t.Skip("requires isolated replay load stack")
	}
	t.Run("large", func(t *testing.T) { t.Parallel(); replayDeepRuns(t, 4, 64, 32, 4096, false) })
	t.Run("sticky", func(t *testing.T) { t.Parallel(); replayDeepRuns(t, 4, 128, 64, 192, true) })
}

func TestReplayConcurrentLoad(t *testing.T) {
	if os.Getenv("SUTRA_REPLAY_LOAD") != "1" {
		t.Skip("set SUTRA_REPLAY_LOAD=1 to run the replay load benchmark")
	}
	t.Run("deep-runs", func(t *testing.T) { replayDeepRuns(t, 24, 512, 192, 128, false) })
	t.Run("very-deep-runs", func(t *testing.T) { replayDeepRuns(t, 12, 2048, 128, 64, false) })
	t.Run("payload-heavy", func(t *testing.T) { replayDeepRuns(t, 8, 128, 64, 4096, false) })
	t.Run("queued-burst", replayQueuedBurst)
}

type replayLane struct {
	makeWorker func() *sutra.Worker
	worker     *sutra.Worker
	run        *sutra.WorkflowRun
	transport  *replayLoadTransport
}

type replayLoadObservations struct {
	completed atomic.Int64
	failed    atomic.Int64
	nanos     atomic.Int64
	cached    atomic.Int64
	misses    atomic.Int64
}

func (o *replayLoadObservations) observe(sample sutra.WorkflowReplayObservation) {
	o.completed.Add(1)
	o.nanos.Add(int64(sample.Duration))
	switch sample.Sticky {
	case "cached":
		o.cached.Add(1)
	case "miss":
		o.misses.Add(1)
	}
	if sample.Failed {
		o.failed.Add(1)
	}
}

func (o *replayLoadObservations) check(t *testing.T, want int) {
	t.Helper()
	completed, failed, nanos := o.completed.Load(), o.failed.Load(), o.nanos.Load()
	if completed != int64(want) || failed != 0 || nanos <= 0 {
		t.Fatalf("SDK replay samples=%d, want %d, failed=%d, total=%dns", completed, want, failed, nanos)
	}
	t.Logf("SDK replay samples=%d failed=%d mean=%s", completed, failed, (time.Duration(nanos / completed)).Round(time.Microsecond))
	t.Logf("cached=%d misses=%d", o.cached.Load(), o.misses.Load())
}

func replayDeepRuns(t *testing.T, runs, prefill, measured, padBytes int, sticky bool) {
	total := prefill + measured + 1 // one extra wake-up on a replacement worker
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.MaxIdleConnsPerHost = 2 * runs
	t.Cleanup(base.CloseIdleConnections)
	lanes := make([]replayLane, runs)
	var observations replayLoadObservations
	prefix := uniq(t)
	cache := 0
	if sticky {
		cache = 1
	}
	for i := range lanes {
		lane := &lanes[i]
		id := fmt.Sprintf("%s-%d", prefix, i)
		lane.transport = &replayLoadTransport{base: base, completed: make(chan replayCompletion, 1), done: ctx.Done()}
		c, err := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey,
			HTTPClient: &http.Client{Transport: lane.transport}, RetryFor: 5 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		lane.makeWorker = func() *sutra.Worker {
			w := sutra.NewWorker(c, id, sutra.WorkerOptions{
				MaxConcurrentWorkflowTasks: 1, ObserveWorkflowReplay: observations.observe,
				StickyCacheSize: cache,
			})
			sutra.RegisterWorkflow(w, "ReceiveReplayLoadSignals", receiveReplayLoadSignals)
			w.Start()
			return w
		}
		lane.worker = lane.makeWorker()
		t.Cleanup(func() { lane.worker.Stop() })
		lane.run, err = client.StartWorkflow(ctx, sutra.StartOptions{ID: id, Queue: id}, "ReceiveReplayLoadSignals",
			replayLoadInput{Signals: total, Padding: padBytes})
		if err != nil {
			t.Fatal(err)
		}
		cleanupReplayRun(t, lane.run)
		if _, err := replayLoadCommit(ctx, lane.transport); err != nil {
			t.Fatal(err)
		}
	}
	padding := strings.Repeat("x", padBytes)
	send := func(ctx context.Context, lane *replayLane, sequence int) error {
		return client.SignalWorkflow(ctx, lane.run.ID, replayLoadSignalName(sequence), replayLoadSignal{Sequence: sequence, Padding: padding})
	}
	replayParallel(t, ctx, runs, func(ctx context.Context, i int) error {
		lane := &lanes[i]
		for sequence := 1; sequence <= prefill; sequence++ {
			if err := send(ctx, lane, sequence); err != nil {
				return fmt.Errorf("prefill signal %d: %w", sequence, err)
			}
			if _, err := replayLoadCommit(ctx, lane.transport); err != nil {
				return fmt.Errorf("prefill signal %d: %w", sequence, err)
			}
		}
		return nil
	})

	latencies := make([]time.Duration, runs*measured)
	pollBytes := make([]int64, runs)
	recovery := make([]time.Duration, runs)
	// Start all lanes at an established history depth. Half the lanes have a
	// replacement before the measured phase, while the others use the old worker.
	for i := 0; i < runs/2; i++ {
		lanes[i].worker.Stop()
		lanes[i].worker = lanes[i].makeWorker()
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	cpuStart := replayLoadCPU(t)
	start := time.Now()
	replayParallel(t, ctx, runs, func(ctx context.Context, i int) error {
		lane := &lanes[i]
		for j := range measured {
			start := time.Now()
			sequence := prefill + j + 1
			if err := send(ctx, lane, sequence); err != nil {
				return fmt.Errorf("measured signal %d: %w", sequence, err)
			}
			sample, err := replayLoadCommit(ctx, lane.transport)
			if err != nil {
				return fmt.Errorf("measured signal %d: %w", sequence, err)
			}
			latencies[i*measured+j] = sample.at.Sub(start)
			pollBytes[i] += int64(sample.pollBytes)
		}
		return nil
	})
	elapsed := time.Since(start)
	cpu := replayLoadCPU(t) - cpuStart
	runtime.ReadMemStats(&after)
	t.Logf("GC cycles=%d pause=%s", after.NumGC-before.NumGC, time.Duration(after.PauseTotalNs-before.PauseTotalNs))
	var bytes int64
	for _, n := range pollBytes {
		bytes += n
	}
	t.Logf("deep runs=%d prior-signals=%d..%d commits=%d elapsed=%s commits/s=%.1f %s poll-json-B/commit=%.0f driver+SDK-CPU-ms/commit=%.2f driver+SDK-alloc-B/commit=%d",
		runs, prefill, prefill+measured-1, len(latencies), elapsed.Round(time.Millisecond), float64(len(latencies))/elapsed.Seconds(), replayLatency(latencies),
		float64(bytes)/float64(len(latencies)), float64(cpu)/float64(time.Millisecond)/float64(len(latencies)), (after.TotalAlloc-before.TotalAlloc)/uint64(len(latencies)))

	for i := range lanes {
		lanes[i].worker.Stop()
	}
	replayParallel(t, ctx, runs, func(ctx context.Context, i int) error {
		lane := &lanes[i]
		if err := send(ctx, lane, total); err != nil {
			return err
		}
		start := time.Now()
		lane.worker = lane.makeWorker()
		sample, err := replayLoadCommit(ctx, lane.transport)
		if err != nil {
			return err
		}
		recovery[i] = sample.at.Sub(start)
		var got int
		if err := lane.run.Get(ctx, &got); err != nil || got != total {
			return fmt.Errorf("result=%d want=%d error=%v", got, total, err)
		}
		return nil
	})
	t.Logf("replacement runs=%d prior-signals=%d queued while workers stopped %s", runs, total-1, replayLatency(recovery))
	ids := make([]string, runs)
	for i := range lanes {
		lanes[i].worker.Stop()
		ids[i] = lanes[i].run.RunID
	}
	checkReplayLoadCounts(t, ctx, ids, total, total, total+1)
	observations.check(t, runs*(total+1))
	if sticky && observations.cached.Load() == 0 {
		t.Fatal("sticky profile did not exercise the cache")
	}
}

func replayQueuedBurst(t *testing.T) {
	const runs, signals, padBytes = 32, 512, 1024
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	queue := uniq(t)
	workflows := make([]*sutra.WorkflowRun, runs)
	padding := strings.Repeat("x", padBytes)
	replayParallel(t, ctx, runs, func(ctx context.Context, i int) error {
		id := fmt.Sprintf("%s-%d", queue, i)
		run, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: id, Queue: queue}, "ReceiveReplayLoadSignals",
			replayLoadInput{Signals: signals, Padding: padBytes})
		if err != nil {
			return err
		}
		workflows[i] = run
		cleanupReplayRun(t, run)
		if err := client.SignalWorkflow(ctx, id, "unhandled", nil); err != nil {
			return err
		}
		// Queue one channel at a time. The workflow consumes the channels in
		// rotation and validates the order within each channel.
		for first := 1; first <= len(replayLoadSignalNames); first++ {
			for seq := first; seq <= signals; seq += len(replayLoadSignalNames) {
				if err := client.SignalWorkflow(ctx, id, replayLoadSignalName(seq), replayLoadSignal{Sequence: seq, Padding: padding}); err != nil {
					return fmt.Errorf("queue signal %d: %w", seq, err)
				}
			}
		}
		return nil
	})
	base := http.DefaultTransport.(*http.Transport).Clone()
	defer base.CloseIdleConnections()
	transport := &replayBurstTransport{base: base, committed: make(chan time.Time, runs), done: ctx.Done()}
	c, err := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey, HTTPClient: &http.Client{Transport: transport}})
	if err != nil {
		t.Fatal(err)
	}
	workers := make([]*sutra.Worker, 4)
	var observations replayLoadObservations
	for i := range workers {
		w := sutra.NewWorker(c, queue, sutra.WorkerOptions{
			MaxConcurrentWorkflowTasks: 4, ObserveWorkflowReplay: observations.observe,
		})
		sutra.RegisterWorkflow(w, "ReceiveReplayLoadSignals", receiveReplayLoadSignals)
		defer w.Stop()
		workers[i] = w
	}
	latencies := make([]time.Duration, 0, runs)
	cpuStart := replayLoadCPU(t)
	start := time.Now()
	// All runs have a full backlog at the first workflow task. Multiple workers
	// drain the same queue. Every run validates every payload and its FIFO order.
	for _, w := range workers {
		w.Start()
	}
	var elapsed time.Duration
	for range runs {
		select {
		case at := <-transport.committed:
			latency := at.Sub(start)
			latencies = append(latencies, latency)
			elapsed = max(elapsed, latency)
		case <-ctx.Done():
			t.Fatalf("got %d/%d task commits: %v", len(latencies), runs, ctx.Err())
		}
	}
	cpu := replayLoadCPU(t) - cpuStart
	replayParallel(t, ctx, runs, func(ctx context.Context, i int) error {
		var got int
		err := workflows[i].Get(ctx, &got)
		if err != nil || got != signals {
			return fmt.Errorf("result=%d want=%d error=%v", got, signals, err)
		}
		return nil
	})
	ids := make([]string, runs)
	for i, run := range workflows {
		ids[i] = run.RunID
	}
	checkReplayLoadCounts(t, ctx, ids, signals+1, signals, 1)
	for _, w := range workers {
		w.Stop()
	}
	observations.check(t, runs)
	t.Logf("burst runs=%d queued-signals=%d elapsed=%s signals/s=%.1f %s driver+SDK-CPU-ms/run=%.2f",
		runs, runs*signals, elapsed.Round(time.Millisecond), float64(runs*signals)/elapsed.Seconds(), replayLatency(latencies),
		float64(cpu)/float64(time.Millisecond)/runs)
}

type replayBurstTransport struct {
	base      http.RoundTripper
	committed chan time.Time
	done      <-chan struct{}
}

func (t *replayBurstTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 && strings.HasSuffix(req.URL.Path, "/complete") {
		select {
		case t.committed <- time.Now():
		case <-t.done:
		}
	}
	return resp, err
}

func checkReplayLoadCounts(t *testing.T, ctx context.Context, runIDs []string, received, consumed, tasks int) {
	t.Helper()
	var matches int
	err := db.QueryRow(ctx, `SELECT count(*) FROM (
		SELECT r.run_id FROM runs r JOIN signals s USING (run_id)
		WHERE r.run_id::text = ANY($1) AND r.status = 'COMPLETED' AND r.task_count = $2
		GROUP BY r.run_id HAVING count(*) = $3 AND count(s.consumed_seq) = $4
	) verified`, runIDs, tasks, received, consumed).Scan(&matches)
	if err != nil || matches != len(runIDs) {
		t.Fatalf("verified run, signal, and task counts for %d/%d runs: %v", matches, len(runIDs), err)
	}
}

func replayParallel(t *testing.T, ctx context.Context, count int, fn func(context.Context, int) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var group sync.WaitGroup
	firstError := make(chan error, 1)
	for i := range count {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := fn(ctx, i); err != nil {
				select {
				case firstError <- fmt.Errorf("run %d: %w", i, err):
					cancel()
				default:
				}
			}
		}()
	}
	group.Wait()
	select {
	case err := <-firstError:
		t.Fatal(err)
	default:
	}
}

func replayLoadCommit(ctx context.Context, transport *replayLoadTransport) (replayCompletion, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	select {
	case sample := <-transport.completed:
		if sample.failed || sample.pollBytes <= 0 {
			return sample, fmt.Errorf("invalid task completion: %+v", sample)
		}
		return sample, nil
	case <-ctx.Done():
		return replayCompletion{}, ctx.Err()
	}
}

func cleanupReplayRun(t *testing.T, run *sutra.WorkflowRun) {
	t.Cleanup(func() {
		if t.Failed() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = client.TerminateWorkflow(ctx, run.ID, "replay load benchmark stopped")
		}
	})
}

func replayLatency(samples []time.Duration) string {
	slices.Sort(samples)
	quantile := func(p int) time.Duration { return samples[(p*len(samples)+99)/100-1].Round(time.Microsecond) }
	return fmt.Sprintf("p50=%s p95=%s p99=%s max=%s", quantile(50), quantile(95), quantile(99), quantile(100))
}

func replayLoadCPU(t *testing.T) time.Duration {
	t.Helper()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		t.Fatal(err)
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}
