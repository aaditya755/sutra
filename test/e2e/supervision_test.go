//go:build e2e

// Health and supervision: background loops that panic, hang or keep crashing, a panic
// in a side goroutine, starting while the database is down, and the SDK worker's
// health endpoint. Faults are injected into a separate server (sutra-fault, port 7239,
// deploy/compose/docker-compose.e2e.yml), never into the two replicas other tests use.
package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const faultURL = "http://localhost:7239"

type loopStatus struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Healthy  bool   `json:"healthy"`
	Reason   string `json:"reason"`
	Restarts int    `json:"restarts"`
}

type healthResp struct {
	Status string       `json:"status"`
	Loops  []loopStatus `json:"loops"`
}

func (h healthResp) loop(name string) loopStatus {
	for _, l := range h.Loops {
		if l.Name == name {
			return l
		}
	}
	return loopStatus{}
}

func faultCompose(t *testing.T, env []string, args ...string) {
	t.Helper()
	base := []string{"compose", "-f", "deploy/compose/docker-compose.yml", "-f", "deploy/compose/docker-compose.e2e.yml", "--profile", "fault"}
	cmd := exec.Command("docker", append(base, args...)...)
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("docker %v: %v\n%s", args, err, out)
	}
}

// startFault (re)creates sutra-fault with the given fault settings and removes it at the end.
func startFault(t *testing.T, env ...string) {
	t.Helper()
	faultCompose(t, nil, "rm", "-sf", "sutra-fault")
	faultCompose(t, env, "up", "-d", "--no-deps", "--force-recreate", "sutra-fault")
	t.Cleanup(func() { faultCompose(t, nil, "rm", "-sf", "sutra-fault") })
}

func getHealth(path string) (int, healthResp, string) {
	resp, err := http.Get(faultURL + path)
	if err != nil {
		return 0, healthResp{}, err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var h healthResp
	_ = json.Unmarshal(b, &h)
	return resp.StatusCode, h, string(b)
}

func waitHealth(t *testing.T, what string, timeout time.Duration, fn func(code int, h healthResp) bool) healthResp {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		code, h, body := getHealth("/healthz")
		last = fmt.Sprintf("%d %s", code, body)
		if fn(code, h) {
			return h
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("%s: not within %v; last /healthz: %s", what, timeout, last)
	return healthResp{}
}

// Match the Compose project used by faultCompose, including isolated test stacks.
func composeContainer(service string) string {
	return getenv("COMPOSE_PROJECT_NAME", "sutra") + "-" + service + "-1"
}

func faultContainerState(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("docker", "inspect", "-f", "{{.State.Status}} {{.State.ExitCode}}", composeContainer("sutra-fault")).Output()
	if err != nil {
		return "gone"
	}
	return strings.TrimSpace(string(out))
}

func metricsText(t *testing.T) string {
	t.Helper()
	resp, err := http.Get(faultURL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

var allLoops = []string{"archiver", "bulk-operations", "delayed-wakeups", "metrics", "namespace-deletion", "payload-gc", "reaper",
	"scheduler", "storage", "task-listener", "task-recheck", "timers", "usage-flush"}

func TestSV1_HealthReportsEveryLoop(t *testing.T) {
	startFault(t)
	h := waitHealth(t, "healthy and ready", 60*time.Second, func(code int, h healthResp) bool { return code == 200 && h.Status == "ok" })
	if len(h.Loops) != len(allLoops) {
		t.Fatalf("loops: %+v", h.Loops)
	}
	for _, name := range allLoops {
		if l := h.loop(name); !l.Healthy || l.Restarts != 0 || l.State == "" {
			t.Fatalf("loop %s: %+v", name, l)
		}
	}
	if code, _, _ := getHealth("/readyz"); code != 200 {
		t.Fatalf("/readyz %d", code)
	}
	time.Sleep(6 * time.Second) // the health watcher sets the gauges every 5s
	m := metricsText(t)
	for _, name := range allLoops {
		if !strings.Contains(m, fmt.Sprintf(`sutra_loop_healthy{loop=%q} 1`, name)) {
			t.Fatalf("no healthy gauge for %s", name)
		}
	}
}

// A loop that panics once is restarted after a pause and stays healthy.
func TestSV2_PanicOnceRestarts(t *testing.T) {
	startFault(t, "SUTRA_TEST_FAULT=timers:panic-once,scheduler:exit-once")
	h := waitHealth(t, "timers and scheduler restarted once", 60*time.Second, func(code int, h healthResp) bool {
		return code == 200 && h.loop("timers").Restarts == 1 && h.loop("scheduler").Restarts == 1 &&
			h.loop("timers").State == "running" && h.loop("scheduler").State == "running"
	})
	if !h.loop("timers").Healthy || !h.loop("scheduler").Healthy || h.Status != "ok" {
		t.Fatalf("after one restart: %+v", h)
	}
	m := metricsText(t)
	if !strings.Contains(m, `sutra_loop_restarts_total{loop="timers"} 1`) || !strings.Contains(m, `sutra_loop_restarts_total{loop="scheduler"} 1`) {
		t.Fatal("restart counters missing")
	}
	if st := faultContainerState(t); !strings.HasPrefix(st, "running") {
		t.Fatalf("process should keep running: %s", st)
	}
}

// A loop that crashes every time: unhealthy after SUTRA_LOOP_DOWN_AFTER (8s here),
// then the process exits after SUTRA_LOOP_FATAL_AFTER (8s more) so it is restarted.
func TestSV3_CrashLoopUnhealthyThenExit(t *testing.T) {
	start := time.Now()
	startFault(t, "SUTRA_TEST_FAULT=reaper:panic")
	h := waitHealth(t, "reaper unhealthy", 45*time.Second, func(code int, h healthResp) bool { return code == 503 })
	if l := h.loop("reaper"); l.Healthy || !strings.Contains(l.Reason, "crashing") || l.Restarts < 2 {
		t.Fatalf("reaper: %+v", l)
	}
	if l := h.loop("timers"); !l.Healthy {
		t.Fatalf("other loops must stay healthy: %+v", l)
	}
	unhealthyAt := time.Since(start)
	deadline := time.Now().Add(45 * time.Second)
	for faultContainerState(t) != "exited 1" {
		if time.Now().After(deadline) {
			t.Fatalf("process did not exit; state %s", faultContainerState(t))
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Logf("unhealthy after %v, exited after %v", unhealthyAt.Round(time.Second), time.Since(start).Round(time.Second))
	out, _ := exec.Command("docker", "logs", composeContainer("sutra-fault")).CombinedOutput()
	if !strings.Contains(string(out), `stayed unhealthy`) {
		t.Fatal("exit reason not logged")
	}
}

// A loop that hangs (no heartbeat) is reported stuck; with SUTRA_LOOP_FATAL_EXIT=false
// the process keeps running and keeps reporting it.
func TestSV4_StuckLoopDetected(t *testing.T) {
	startFault(t, "SUTRA_TEST_FAULT=scheduler:stuck", "SUTRA_TEST_STALL_AFTER=4s", "SUTRA_LOOP_FATAL_EXIT=false")
	h := waitHealth(t, "scheduler stuck", 45*time.Second, func(code int, h healthResp) bool { return code == 503 })
	l := h.loop("scheduler")
	if l.Healthy || !strings.Contains(l.Reason, "no progress") || l.State != "running" {
		t.Fatalf("scheduler: %+v", l)
	}
	for _, name := range allLoops {
		if name != "scheduler" && !h.loop(name).Healthy {
			t.Fatalf("%s should be healthy: %+v", name, h.loop(name))
		}
	}
	time.Sleep(20 * time.Second) // past DownAfter + FatalAfter
	if st := faultContainerState(t); !strings.HasPrefix(st, "running") {
		t.Fatalf("with fatal exit off the process must keep running: %s", st)
	}
	if code, _, _ := getHealth("/healthz"); code != 503 {
		t.Fatalf("still stuck, /healthz %d", code)
	}
}

// A panic in a side goroutine (safego) is logged and counted; the server keeps serving.
func TestSV5_SideGoroutinePanicContained(t *testing.T) {
	startFault(t, "SUTRA_TEST_PANIC=auth-touch-key")
	waitHealth(t, "ready", 60*time.Second, func(code int, h healthResp) bool { return code == 200 && h.Status == "ok" })
	for range 3 {
		req, _ := http.NewRequest(http.MethodGet, faultURL+"/api/v1/whoami", nil)
		req.Header.Set("Authorization", "Bearer "+adminKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("whoami: %v %v", resp, err)
		}
		resp.Body.Close()
		time.Sleep(1200 * time.Millisecond) // past the 1s key cache, so the touch runs again
	}
	if m := metricsText(t); !strings.Contains(m, `sutra_panics_total{where="auth-touch-key"}`) {
		t.Fatal("panic not counted")
	}
	if st := faultContainerState(t); !strings.HasPrefix(st, "running") {
		t.Fatalf("server died: %s", st)
	}
}

// Starting while the database is down: alive (/healthz 200 "starting"), not ready
// (/readyz 503, API 503), then ready as soon as the database is back.
func TestSV6_StartWhileDatabaseDown(t *testing.T) {
	compose(t, "stop", "postgres")
	restored := false
	t.Cleanup(func() {
		if !restored {
			compose(t, "start", "postgres")
		}
	})
	startFault(t)
	waitHealth(t, "alive while starting", 30*time.Second, func(code int, h healthResp) bool { return code == 200 && h.Status == "starting" })
	if code, _, _ := getHealth("/readyz"); code != 503 {
		t.Fatalf("/readyz while starting: %d", code)
	}
	if code, _, body := getHealth("/api/v1/whoami"); code != 503 || !strings.Contains(body, "starting") {
		t.Fatalf("API while starting: %d %s", code, body)
	}
	time.Sleep(5 * time.Second)
	if st := faultContainerState(t); !strings.HasPrefix(st, "running") {
		t.Fatalf("must keep waiting for the database, not exit: %s", st)
	}
	compose(t, "start", "postgres")
	restored = true
	waitHealth(t, "ready after the database is back", 90*time.Second, func(code int, h healthResp) bool { return code == 200 && h.Status == "ok" })
	deadline := time.Now().Add(30 * time.Second)
	for {
		if code, _, _ := getHealth("/readyz"); code == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("/readyz never 200")
		}
		time.Sleep(500 * time.Millisecond)
	}
	waitReady(t, 60*time.Second) // the main replicas recover too
}

// The SDK worker's health: healthy while polling; degraded but still healthy while no
// Sutra server answers (a restart of the service would not help); recovers after.
func TestSV7_WorkerHealthEndpoint(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "sv7-worker", "HEALTH_ADDR=127.0.0.1:17301")
	type wh struct {
		Healthy  bool   `json:"healthy"`
		Degraded bool   `json:"degraded"`
		Reason   string `json:"reason"`
	}
	read := func() (int, wh) {
		resp, err := http.Get("http://127.0.0.1:17301/health")
		if err != nil {
			return 0, wh{}
		}
		defer resp.Body.Close()
		var h wh
		_ = json.NewDecoder(resp.Body).Decode(&h)
		return resp.StatusCode, h
	}
	wait := func(what string, fn func(int, wh) bool) wh {
		deadline := time.Now().Add(60 * time.Second)
		for {
			code, h := read()
			if fn(code, h) {
				return h
			}
			if time.Now().After(deadline) {
				t.Fatalf("worker health %s: last %d %+v", what, code, h)
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	wait("healthy", func(c int, h wh) bool { return c == 200 && h.Healthy && !h.Degraded })
	compose(t, "stop", "sutra-1", "sutra-2")
	stopped := true
	t.Cleanup(func() {
		if stopped {
			compose(t, "start", "sutra-1", "sutra-2")
		}
	})
	h := wait("degraded", func(c int, h wh) bool { return h.Degraded })
	if !h.Healthy || !strings.Contains(h.Reason, "cannot reach the Sutra server") {
		t.Fatalf("server down: %+v", h)
	}
	if c, _ := read(); c != 200 {
		t.Fatalf("a server outage must not fail the service's health: %d", c)
	}
	compose(t, "start", "sutra-1", "sutra-2")
	stopped = false
	waitReady(t, 60*time.Second)
	wait("recovered", func(c int, h wh) bool { return c == 200 && h.Healthy && !h.Degraded })
}

// A loop that is truly hung (ignores shutdown too): the fatal exit must still end the
// process. Waiting forever for the hung loop would leave a dead server running (Docker
// restarts only exited containers).
func TestSV8_HungLoopFatalExitStillExits(t *testing.T) {
	start := time.Now()
	startFault(t, "SUTRA_TEST_FAULT=scheduler:hang", "SUTRA_TEST_STALL_AFTER=4s")
	waitHealth(t, "scheduler stuck", 45*time.Second, func(code int, h healthResp) bool { return code == 503 })
	deadline := time.Now().Add(60 * time.Second)
	for faultContainerState(t) != "exited 1" {
		if time.Now().After(deadline) {
			t.Fatalf("process did not exit with a hung loop; state %s", faultContainerState(t))
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Logf("exited %v after start", time.Since(start).Round(time.Second))
	out, _ := exec.Command("docker", "logs", composeContainer("sutra-fault")).CombinedOutput()
	if !strings.Contains(string(out), "stayed unhealthy") {
		t.Fatal("exit reason not logged")
	}
}

// SIGTERM (a deploy) while a loop is hung: the server still shuts down on its own,
// in time, and writes the final usage counts; it is not killed by the runtime.
func TestSV9_ShutdownWithHungLoop(t *testing.T) {
	startFault(t, "SUTRA_TEST_FAULT=scheduler:hang", "SUTRA_LOOP_FATAL_EXIT=false")
	waitHealth(t, "ready", 60*time.Second, func(code int, h healthResp) bool { return code == 200 || code == 503 })
	time.Sleep(2 * time.Second)
	t0 := time.Now()
	cmd := exec.Command("docker", "stop", "-t", "30", composeContainer("sutra-fault"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("docker stop: %v %s", err, out)
	}
	took := time.Since(t0)
	st := faultContainerState(t)
	t.Logf("stopped in %v, state %s", took.Round(100*time.Millisecond), st)
	if st == "exited 137" || took > 25*time.Second {
		t.Fatalf("server did not shut down by itself (killed after %v): %s", took, st)
	}
	out, _ := exec.Command("docker", "logs", composeContainer("sutra-fault")).CombinedOutput()
	if strings.Contains(string(out), "final usage flush failed") {
		t.Fatal("final usage flush failed")
	}
}

// The database freezes (connections hang, nothing answers: like a failover or a network
// black hole) for longer than every loop's stall limit. Liveness must stay 200 the
// whole time on every server (restarting pods cannot fix a database), readiness goes
// 503, nothing exits, and everything works again once the database is back.
func TestSV10_DatabaseFrozenLivenessStaysUp(t *testing.T) {
	if os.Getenv("SV_LONG") == "" {
		t.Skip("takes ~6 minutes; set SV_LONG=1")
	}
	startFault(t)
	waitHealth(t, "ready", 60*time.Second, func(code int, h healthResp) bool { return code == 200 && h.Status == "ok" })
	q := uniq(t)
	startWorker(t, q, "sv10-worker")
	compose(t, "pause", "postgres")
	paused := true
	t.Cleanup(func() {
		if paused {
			compose(t, "unpause", "postgres")
		}
	})
	freeze := 4 * time.Minute
	end := time.Now().Add(freeze)
	readyDown := false
	samples := 0
	for time.Now().Before(end) {
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Get(faultURL + "/healthz")
		if err != nil {
			t.Fatalf("fault server /healthz during the freeze: %v", err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("fault server /healthz %d during the freeze (after %v): %s", resp.StatusCode, freeze-time.Until(end), b)
		}
		// The replicas are probed directly, like a kubelet does: through nginx, requests
		// hanging on the frozen database make nginx mark them down (a proxy effect).
		for _, r := range []string{"sutra-1", "sutra-2"} {
			out, err := exec.Command("docker", "exec", composeContainer("lb"), "curl", "-s", "-m", "5", "-o", "/dev/null", "-w", "%{http_code}",
				"http://"+r+":7233/healthz").Output()
			if err != nil || string(out) != "200" {
				t.Fatalf("%s /healthz %q during the freeze (after %v): %v", r, out, freeze-time.Until(end), err)
			}
		}
		samples += 3
		if code, _, _ := getHealth("/readyz"); code == 503 {
			readyDown = true
		}
		time.Sleep(2 * time.Second)
	}
	if !readyDown {
		t.Fatal("/readyz never reported the frozen database")
	}
	if st := faultContainerState(t); !strings.HasPrefix(st, "running") {
		t.Fatalf("server exited during the freeze: %s", st)
	}
	compose(t, "unpause", "postgres")
	paused = false
	waitReady(t, 90*time.Second)
	deadline := time.Now().Add(90 * time.Second)
	for {
		if code, _, _ := getHealth("/readyz"); code == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fault server /readyz never 200 after the freeze")
		}
		time.Sleep(time.Second)
	}
	_, h, _ := getHealth("/healthz")
	for _, l := range h.Loops {
		if l.Restarts != 0 || !l.Healthy {
			t.Fatalf("loop %s after the freeze: %+v", l.Name, l)
		}
	}
	id := uniq(t)
	r := start(t, q, id, "SleepWF", map[string]int{"sleep_ms": 10})
	var out string
	if err := result(t, r, &out, 60*time.Second); err != nil {
		t.Fatalf("workflow after the freeze: %v", err)
	}
	t.Logf("%d liveness samples, all 200", samples)
}
