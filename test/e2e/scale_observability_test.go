//go:build e2e

// End-to-end tests for big fan-outs (staged payloads), sticky workers, tracing and the
// replay checker's input check (docs/testing/results/2026-12-10-scale-observability.md).
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// ---- helpers ----

// raw calls the server API directly (for the edge cases the SDK never sends).
func raw(t *testing.T, method, path string, body any, out any) (int, string) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, sutraURL+"/api/v1/namespaces/default"+path, r)
	req.Header.Set("Authorization", "Bearer "+adminKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode == 200 {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("decode %s: %v", b, err)
		}
	}
	return resp.StatusCode, string(b)
}

// pollTask takes a workflow task from a queue no worker polls, as a worker would.
func pollTask(t *testing.T, queue, stickyID string) *api.WorkflowTask {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		var task api.WorkflowTask
		code, body := raw(t, "POST", "/queues/"+queue+"/workflow-tasks/poll", api.PollRequest{WorkerID: "raw", StickyID: stickyID}, &task)
		if code == 200 && task.TaskID != 0 {
			return &task
		}
		if code != 200 && code != 204 {
			t.Fatalf("poll: %d %s", code, body)
		}
	}
	t.Fatal("no workflow task")
	return nil
}

// serverMetric sums a metric (all label sets matching the filter) over both replicas.
func serverMetric(t *testing.T, name, filter string) float64 {
	t.Helper()
	total := 0.0
	for _, svc := range []string{"sutra-1", "sutra-2"} {
		out, err := replicaMetrics(t.Context(), svc)
		if err != nil {
			t.Fatalf("metrics of %s: %v", svc, err)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, name) && strings.Contains(line, filter) {
				f := strings.Fields(line)
				v, _ := strconv.ParseFloat(f[len(f)-1], 64)
				total += v
			}
		}
	}
	return total
}

// A driver inside the Compose network can read each replica directly without
// mounting the host Docker socket.
func replicaMetrics(ctx context.Context, svc string) ([]byte, error) {
	if os.Getenv("SUTRA_E2E_DIRECT_METRICS") != "1" {
		return exec.CommandContext(ctx, "docker", "compose", "-f", filepath.Join(repoRoot, "deploy/compose/docker-compose.yml"),
			"exec", "-T", svc, "wget", "-qO-", "http://localhost:7233/metrics").Output()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+svc+":7233/metrics", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("metrics returned %s", resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// needServer skips a test that needs a server feature the stack runs without
// (E2E_STICKY=off or E2E_TRACING=off).
func needServer(t *testing.T, metric string) {
	t.Helper()
	if serverMetric(t, metric, "") < 2 {
		t.Skipf("the servers run with %s = 0 (E2E_STICKY / E2E_TRACING off)", metric)
	}
}

type replayStat struct{ Tasks, Nanos int64 }

func workerReplayStats(t *testing.T, addr string) map[string]replayStat {
	t.Helper()
	resp, err := http.Get("http://" + addr + "/replay-stats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw map[string]map[string]int64
	json.NewDecoder(resp.Body).Decode(&raw) //nolint:errcheck
	out := map[string]replayStat{}
	for k, v := range raw {
		out[k] = replayStat{v["tasks"], v["nanos"]}
	}
	return out
}

// ---- big fan-outs (staged payloads) ----

// SC1: one workflow task schedules 2,000 activities with 20 KB inputs (40 MB, four
// times the old ~10 MB completion limit). The worker stages the payloads; the
// completion carries references; every activity gets its exact input.
func TestSC1_BigFanOutStaged(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w-sc1")
	id := uniq(t)
	before := serverMetric(t, "sutra_payloads_staged_total", `result="uploaded"`)
	began := time.Now()
	// A gate activity queue no worker polls keeps the run open, so its rows can be
	// checked before the archiver removes them.
	run := start(t, q, id, "FanOutWF", map[string]any{"count": 2000, "pad": 20_000, "queue2": q + "-gate", "every": 2000})
	var refs, steps, tracked int
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		if err := db.QueryRow(bg, `SELECT count(*) FILTER (WHERE get_byte(s.input, 0) = 0 AND position('sutra-ref:'::bytea IN s.input) = 2), count(*)
			FROM steps s JOIN runs r USING (run_id) WHERE r.workflow_id = $1`, id).Scan(&refs, &steps); err != nil {
			t.Fatal(err)
		}
		if steps == 2000 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if steps != 2000 || refs != 2000 {
		t.Fatalf("steps %d, inputs stored as references %d", steps, refs)
	}
	db.QueryRow(bg, `SELECT count(*) FROM payload_refs p JOIN runs r ON p.src = 4 AND p.key LIKE r.run_id::text || '/%' WHERE r.workflow_id = $1`, id).Scan(&tracked) //nolint:errcheck
	if tracked < 2000 {
		t.Fatalf("payload_refs has %d rows for the run, want >= 2000 (cleanup must know the staged objects are used)", tracked)
	}
	scheduled := time.Since(began)
	startWorker(t, q+"-gate", "w-sc1-gate")
	var n int
	if err := result(t, run, &n, 5*time.Minute); err != nil || n != 2000 {
		t.Fatalf("fan-out: %d, %v", n, err)
	}
	staged := serverMetric(t, "sutra_payloads_staged_total", `result="uploaded"`) - before
	if staged < 2000 {
		t.Fatalf("only %.0f payloads were staged", staged)
	}
	t.Logf("2000 activities scheduled in one task after %s", scheduled.Round(time.Millisecond))
	t.Logf("2000 x 20 KB fan-out done in %s; %.0f payloads staged", time.Since(began).Round(time.Millisecond), staged)
}

// SC2: the server refuses references it did not hand out for this namespace, the
// mixed form, staging without a live lease, and payloads over the limit. A refused
// completion changes nothing; the same task then completes with good references.
func TestSC2_StagedRefEdgeCases(t *testing.T) {
	q := uniq(t)
	id := uniq(t)
	start(t, q, id, "ThreeStep", "x")
	task := pollTask(t, q, "")
	big := json.RawMessage(`"` + strings.Repeat("s", 5000) + `"`)

	// Staging with a wrong lease token: refused.
	code, body := raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/payloads", task.TaskID),
		api.StagePayloadsRequest{LeaseToken: "00000000-0000-4000-8000-000000000000", Payloads: []json.RawMessage{big}}, nil)
	if code != 409 || !strings.Contains(body, "LEASE") {
		t.Fatalf("stage with a wrong lease: %d %s", code, body)
	}
	// Over the payload limit (10 MiB in e2e): 413, nothing uploaded.
	huge := json.RawMessage(`"` + strings.Repeat("h", 10<<20+10) + `"`)
	code, body = raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/payloads", task.TaskID),
		api.StagePayloadsRequest{LeaseToken: task.LeaseToken, Payloads: []json.RawMessage{huge}}, nil)
	if code != 413 {
		t.Fatalf("stage over the limit: %d %.200s", code, body)
	}
	// Good staging: one big (uploaded) and one small (stays inline: no ref).
	var staged api.StagePayloadsResponse
	code, body = raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/payloads", task.TaskID),
		api.StagePayloadsRequest{LeaseToken: task.LeaseToken, Payloads: []json.RawMessage{big, json.RawMessage(`"tiny"`)}}, &staged)
	if code != 200 || len(staged.Payloads) != 2 || staged.Payloads[0].Ref == "" || staged.Payloads[1].Ref != "" {
		t.Fatalf("stage: %d %s %+v", code, body, staged)
	}
	good := staged.Payloads[0].Ref
	today := time.Now().UTC()
	complete := func(c api.Command) (int, string) {
		return raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/complete-staged", task.TaskID), api.CompleteWorkflowTaskRequest{
			LeaseToken: task.LeaseToken, TaskNumber: task.TaskNumber, Commands: []api.Command{c}}, nil)
	}
	act := func(ref string, input json.RawMessage) api.Command {
		size := 0
		if ref != "" {
			size = staged.Payloads[0].Size
		}
		return api.Command{Kind: api.CmdScheduleActivity, Seq: 1, Name: "Step", InputRef: ref, InputSize: size, Input: input,
			Activity: &api.ActivityOptions{Queue: q, StartToClose: api.Duration(10 * time.Second)}}
	}
	// References on the plain /complete route (the one old servers have): refused.
	if code, body := raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/complete", task.TaskID), api.CompleteWorkflowTaskRequest{
		LeaseToken: task.LeaseToken, TaskNumber: task.TaskNumber, Commands: []api.Command{act(good, nil)}}, nil); code != 400 {
		t.Fatalf("refs on /complete: want 400, got %d %s", code, body)
	}
	// /complete-staged refuses unknown fields (a field this server does not know is
	// never dropped silently).
	if code, body := raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/complete-staged", task.TaskID),
		map[string]any{"lease_token": task.LeaseToken, "task_number": task.TaskNumber, "commands": []any{}, "input_refs_v2": 1}, nil); code != 400 {
		t.Fatalf("unknown field: want 400, got %d %s", code, body)
	}
	// A sticky ID that is not a UUID: refused (it would be stored and sent in NOTIFY).
	if code, _ := raw(t, "POST", "/queues/"+q+"-none/workflow-tasks/poll", api.PollRequest{WorkerID: "raw", StickyID: strings.Repeat("x", 9000)}, nil); code != 400 {
		t.Fatalf("bad sticky id on poll: %d", code)
	}
	for name, c := range map[string]api.Command{
		"other namespace": act(strings.Replace(good, "payloads/default/", "payloads/other/", 1), nil),
		"old date":        act(regexp.MustCompile(`/\d{4}-\d{2}-\d{2}/`).ReplaceAllString(good, "/"+today.AddDate(0, 0, -3).Format("2006-01-02")+"/"), nil),
		"not a payload":   act("archive/default/x.parquet", nil),
		"path trick":      act("payloads/default/"+today.Format("2006-01-02")+"/../../other/x", nil),
		"both forms":      act(good, json.RawMessage(`"x"`)),
		"zero size":       {Kind: api.CmdScheduleActivity, Seq: 1, Name: "Step", InputRef: good, Activity: &api.ActivityOptions{Queue: q}},
	} {
		if code, body := complete(c); code != 400 {
			t.Fatalf("%s: want 400, got %d %s", name, code, body)
		}
	}
	var steps int
	db.QueryRow(bg, `SELECT count(*) FROM steps s JOIN runs r USING (run_id) WHERE r.workflow_id = $1`, id).Scan(&steps) //nolint:errcheck
	if steps != 0 {
		t.Fatalf("a refused completion wrote %d steps", steps)
	}
	if code, body := complete(act(good, nil)); code != 200 {
		t.Fatalf("good staged ref: %d %s", code, body)
	}
	var input []byte
	db.QueryRow(bg, `SELECT s.input FROM steps s JOIN runs r USING (run_id) WHERE r.workflow_id = $1 AND s.seq = 1`, id).Scan(&input) //nolint:errcheck
	if !bytes.HasSuffix(input, []byte(good)) {
		t.Fatalf("stored input %q is not the staged reference", input)
	}
	// After the completion the lease is gone: staging again is refused.
	if code, _ := raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/payloads", task.TaskID),
		api.StagePayloadsRequest{LeaseToken: task.LeaseToken, Payloads: []json.RawMessage{big}}, nil); code != 409 {
		t.Fatalf("stage after completion: %d", code)
	}
}

// SC3: a worker stages payloads and dies before completing. The lease runs out, a
// real worker takes the task, stages again and completes the run once. The first
// attempt's objects are never referenced (left for cleanup); nothing is applied twice.
func TestSC3_CrashAfterStaging(t *testing.T) {
	q := uniq(t)
	id := uniq(t)
	run := start(t, q, id, "FanOutWF", map[string]any{"count": 50, "pad": 5000})
	task := pollTask(t, q, "")
	var staged api.StagePayloadsResponse
	big := json.RawMessage(`"` + strings.Repeat("d", 5000) + `"`)
	if code, body := raw(t, "POST", fmt.Sprintf("/workflow-tasks/%d/payloads", task.TaskID),
		api.StagePayloadsRequest{LeaseToken: task.LeaseToken, Payloads: []json.RawMessage{big, big}}, &staged); code != 200 {
		t.Fatalf("stage: %d %s", code, body)
	}
	// "Crash": no completion. The 5s lease runs out; a real worker (staging every
	// completion) takes over.
	startWorker(t, q, "w-sc3", "STAGE_OVER=1")
	var n int
	if err := result(t, run, &n, time.Minute); err != nil || n != 50 {
		t.Fatalf("after the crash: %d %v", n, err)
	}
	var used int
	db.QueryRow(bg, `SELECT count(*) FROM payload_refs WHERE object = ANY($1)`,
		[]string{staged.Payloads[0].Ref, staged.Payloads[1].Ref}).Scan(&used) //nolint:errcheck
	if used != 0 {
		t.Fatalf("the crashed attempt's staged objects are referenced (%d)", used)
	}
}

// ---- sticky workers ----

// SK1: a long chain on one sticky worker: tasks after the first run from the cache
// (only the new events are sent), and the result is right.
func TestSK1_StickyCacheUsed(t *testing.T) {
	needServer(t, "sutra_sticky_enabled")
	q := uniq(t)
	startWorker(t, q, "w-sk1", "HEALTH_ADDR=127.0.0.1:7381")
	run := start(t, q, uniq(t), "ChainWF", map[string]any{"n": 40, "pad": 100})
	var total int
	if err := result(t, run, &total, time.Minute); err != nil {
		t.Fatal(err)
	}
	if want := chainTotal(40, 100); total != want {
		t.Fatalf("total %d, want %d", total, want)
	}
	st := workerReplayStats(t, "127.0.0.1:7381")
	if st["cached"].Tasks < 30 {
		t.Fatalf("cached tasks %d of ~41: %+v", st["cached"].Tasks, st)
	}
	t.Logf("replay stats: %+v", st)
}

func chainTotal(n, pad int) int {
	t := 0
	for i := 0; i < n; i++ {
		t += len(fmt.Sprintf("c%d-", i)) + pad
	}
	return t
}

// SK2: the cache owner crashes while its run waits for a signal. The next task goes
// to the owner first; after the sticky timeout (2s in e2e) another worker takes it
// with the full history, and the run completes once.
func TestSK2_StickyOwnerCrash(t *testing.T) {
	needServer(t, "sutra_sticky_enabled")
	q := uniq(t)
	a := startWorker(t, q, "w-sk2a")
	id := uniq(t)
	run := start(t, q, id, "ChainWF", map[string]any{"n": 10, "wait_at": 5})
	time.Sleep(3 * time.Second) // five Echo steps, then the run waits for "go" (cached on a)
	a.kill()
	startWorker(t, q, "w-sk2b", "HEALTH_ADDR=127.0.0.1:7382")
	sent := time.Now()
	if err := client.SignalWorkflow(bg, id, "go", 7); err != nil {
		t.Fatal(err)
	}
	var total int
	if err := result(t, run, &total, time.Minute); err != nil || total != chainTotal(10, 0)+7 {
		t.Fatalf("total %d %v", total, err)
	}
	took := time.Since(sent)
	if took < 1500*time.Millisecond || took > 20*time.Second {
		t.Fatalf("finished %s after the signal; want about the 2s sticky timeout plus the work", took)
	}
	st := workerReplayStats(t, "127.0.0.1:7382")
	if st["replay"].Tasks < 1 {
		t.Fatalf("the new worker must have replayed the full history once: %+v", st)
	}
	t.Logf("crash fallback: done %s after the signal; %+v", took.Round(time.Millisecond), st)
}

// SK3: two sticky workers, a cache of 3 (constant eviction), 30 chains with
// continue-as-new and signals at once: every run completes with the right result.
func TestSK3_TwoWorkersEvictionContinueAsNew(t *testing.T) {
	needServer(t, "sutra_sticky_enabled")
	q := uniq(t)
	startWorker(t, q, "w-sk3a", "STICKY_CACHE=3", "HEALTH_ADDR=127.0.0.1:7383")
	startWorker(t, q, "w-sk3b", "STICKY_CACHE=3", "HEALTH_ADDR=127.0.0.1:7384")
	var wg sync.WaitGroup
	errs := make(chan error, 30)
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("%s-%d", uniq(t), i)
			run, err := client.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q}, "ChainWF",
				map[string]any{"n": 8, "wait_at": 3, "continue_times": i % 3})
			if err != nil {
				errs <- err
				return
			}
			time.Sleep(time.Duration(i%5) * 100 * time.Millisecond)
			for {
				if err := client.SignalWorkflow(bg, id, "go", 1); err == nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			ctx, cancel := context.WithTimeout(bg, 2*time.Minute)
			defer cancel()
			var total int
			if err := run.Get(ctx, &total); err != nil {
				errs <- fmt.Errorf("%s: %w", id, err)
				return
			}
			// With continue-as-new the "go" signal reaches the first run only.
			if want := chainTotal(8, 0); total != want && total != want+1 {
				errs <- fmt.Errorf("%s: total %d", id, total)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	a, b := workerReplayStats(t, "127.0.0.1:7383"), workerReplayStats(t, "127.0.0.1:7384")
	if a["cached"].Tasks+b["cached"].Tasks == 0 || a["miss"].Tasks+b["miss"].Tasks+a["replay"].Tasks+b["replay"].Tasks == 0 {
		t.Fatalf("want both cached and full replays: %+v %+v", a, b)
	}
	t.Logf("worker A %+v, worker B %+v", a, b)
}

// SK4: a worker with the cache off (old SDK behaviour) on a sticky server: works.
func TestSK4_NonStickyWorkerOnStickyServer(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w-sk4", "STICKY_CACHE=0", "HEALTH_ADDR=127.0.0.1:7385")
	run := start(t, q, uniq(t), "ChainWF", map[string]any{"n": 10})
	var total int
	if err := result(t, run, &total, time.Minute); err != nil || total != chainTotal(10, 0) {
		t.Fatalf("%d %v", total, err)
	}
	if st := workerReplayStats(t, "127.0.0.1:7385"); st["off"].Tasks < 10 || st["cached"].Tasks != 0 {
		t.Fatalf("%+v", st)
	}
}

// Non-determinism with sticky workers on is covered by TestP8_BlockedAndRetry (the
// whole e2e suite runs with SUTRA_STICKY=on): a task error clears the run's cache owner.

// ---- tracing ----

// TR1: one trace from the client through the server, the workflow task on the worker
// and the activity on the worker. Needs jaeger (compose profile "tracing").
func TestTR1_ConnectedTrace(t *testing.T) {
	needServer(t, "sutra_tracing_enabled")
	compose(t, "--profile", "tracing", "up", "-d", "jaeger")
	waitHTTP(t, "http://localhost:16686/", 60*time.Second)
	exp, err := otlptracehttp.New(bg, otlptracehttp.WithEndpoint("localhost:4318"), otlptracehttp.WithInsecure())
	if err != nil {
		t.Fatal(err)
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp), sdktrace.WithResource(resource.NewSchemaless(semconv.ServiceName("e2e-client"))))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	defer tp.Shutdown(bg) //nolint:errcheck

	q := uniq(t)
	startWorker(t, q, "w-tr1", "OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318")
	ctx, root := tp.Tracer("e2e").Start(bg, "e2e-root")
	traceID := root.SpanContext().TraceID().String()
	run, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: uniq(t), Queue: q}, "ChainWF", map[string]any{"n": 2})
	if err != nil {
		t.Fatal(err)
	}
	root.End()
	var total int
	if err := result(t, run, &total, time.Minute); err != nil {
		t.Fatal(err)
	}
	// Wait for the batches of the servers (200ms) and worker (200ms).
	var trace struct {
		Data []struct {
			Spans []struct {
				SpanID        string `json:"spanID"`
				OperationName string `json:"operationName"`
				ProcessID     string `json:"processID"`
				References    []struct {
					RefType string `json:"refType"`
					SpanID  string `json:"spanID"`
				} `json:"references"`
			} `json:"spans"`
			Processes map[string]struct {
				ServiceName string `json:"serviceName"`
			} `json:"processes"`
		} `json:"data"`
	}
	want := []string{"e2e-root", "sutra.StartWorkflow ChainWF", "sutra.WorkflowTask ChainWF", "sutra.Activity Echo"}
	var names map[string]int
	var services map[string]bool
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := http.Get("http://localhost:16686/api/traces/" + traceID)
		if err == nil {
			json.NewDecoder(resp.Body).Decode(&trace) //nolint:errcheck
			resp.Body.Close()
		}
		names, services = map[string]int{}, map[string]bool{}
		ok := len(trace.Data) == 1
		if ok {
			d := trace.Data[0]
			ids := map[string]bool{}
			for _, s := range d.Spans {
				ids[s.SpanID] = true
			}
			for _, s := range d.Spans {
				names[s.OperationName]++
				services[d.Processes[s.ProcessID].ServiceName] = true
				for _, r := range s.References { // connected: every parent is in the trace
					if r.RefType == "CHILD_OF" && !ids[r.SpanID] {
						ok = false
					}
				}
			}
			for _, w := range want {
				if names[w] == 0 {
					ok = false
				}
			}
			ok = ok && services["sutra"] && services["e2e-worker-w-tr1"] && services["e2e-client"] &&
				names["POST /api/v1/namespaces/{ns}/workflow-tasks/{id}/complete"] > 0
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("trace %s not connected/complete: spans %v services %v", traceID, names, services)
		}
		time.Sleep(time.Second)
	}
	if names["sutra.Activity Echo"] != 2 || names["sutra.WorkflowTask ChainWF"] < 3 {
		t.Fatalf("spans: %v", names)
	}
	t.Logf("trace %s: %d spans over %d services: %v", traceID, len(trace.Data[0].Spans), len(services), names)
}

func waitHTTP(t *testing.T, url string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if resp, err := http.Get(url); err == nil {
			resp.Body.Close()
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("%s not up", url)
}

// ---- replay checker inputs ----

// RI1: exported histories carry inputs; the Replayer passes with the same code; the
// history diff shows an input change as a JSON path; -no-inputs leaves inputs out.
func TestRI1_ReplayInputsExport(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "w-ri1")
	ids := []string{uniq(t), uniq(t)}
	for i, id := range ids {
		var n int
		if err := result(t, start(t, q, id, "ChainWF", map[string]any{"n": 3, "pad": 2000 * i}), &n, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	a, err := client.ExportHistory(bg, ids[0], "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := client.ExportHistory(bg, ids[1], "")
	if err != nil {
		t.Fatal(err)
	}
	if !b.Inputs || len(b.Steps) != 3 || !strings.Contains(string(b.Steps[0].Input), strings.Repeat("x", 2000)) {
		t.Fatalf("export without resolved inputs: inputs=%v %d", b.Inputs, len(b.Steps))
	}
	d := sutra.DiffHistories(a, b, sutra.DiffOptions{})
	if len(d) != 3 || !strings.Contains(d[0].Message, `step 1: activity "Echo" input: $: history "c0-", code "c0-xxxx`) {
		t.Fatalf("diff: %+v", d)
	}
	none, err := client.ExportHistoryWithOptions(bg, ids[1], "", sutra.ExportOptions{NoInputs: true})
	if err != nil || none.Inputs || none.Steps[0].Input != nil {
		t.Fatalf("no-inputs export: %v %v", err, none.Inputs)
	}
	// The CLI diff.
	dir := t.TempDir()
	sutra.SaveHistory(filepath.Join(dir, "a.json"), a) //nolint:errcheck
	sutra.SaveHistory(filepath.Join(dir, "b.json"), b) //nolint:errcheck
	cmd := exec.Command("go", "run", "./cmd/sutra-history", "-diff", filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json"))
	cmd.Dir = filepath.Join(repoRoot, "sdk")
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 || !strings.Contains(string(out), "3 difference(s)") {
		t.Fatalf("cli diff: %v\n%s", err, out)
	}
	cmd = exec.Command("go", "run", "./cmd/sutra-history", "-diff", "-ignore-inputs", filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json"))
	cmd.Dir = filepath.Join(repoRoot, "sdk")
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "same:") {
		t.Fatalf("cli diff -ignore-inputs: %v\n%s", err, out)
	}
}
