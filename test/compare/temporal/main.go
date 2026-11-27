// Command temporal-compare runs the same workflows on a real Temporal dev server and
// on Sutra, and compares the operator diagnostics each one shows: pending activities,
// event history, and action counts. It exits non-zero on any difference that is not
// in the fixed list of expected differences (compare.go).
//
//	make compare-temporal        (starts Temporal in Docker, then runs this)
//
// The Sutra stack must already be running (make e2e's compose files) on :7233.
// See docs/testing/results/2026-11-26-temporal-diagnostics-compare.md.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

var (
	temporalAddr = flag.String("temporal", envOr("TEMPORAL_ADDRESS", "localhost:17233"), "Temporal frontend host:port")
	sutraURL     = flag.String("sutra", envOr("SUTRA_URL", "http://localhost:7233"), "Sutra URL")
	sutraKey     = flag.String("key", envOr("SUTRA_API_KEY", "sutra_local_dev_admin_key"), "Sutra admin key (namespace *)")
	sutraNS      = flag.String("ns", "default", "Sutra namespace for scenarios a-e, g (f uses a fresh one)")
	temporalNS   = flag.String("temporal-ns", "default", "Temporal namespace")
	only         = flag.String("only", "", "comma-separated scenario ids to run (default all)")
	reportPath   = flag.String("report", "", "write the markdown result tables here")
	attemptCap   = flag.Int("sutra-attempt-event-cap", 5, "SUTRA_HISTORY_MAX_ATTEMPT_EVENTS of the Sutra stack (5 in the e2e compose file)")

	// worker-process mode (used for the SIGKILL scenario)
	workerMode = flag.Bool("worker", false, "run as an activity worker process")
	wEngine    = flag.String("engine", "", "worker mode: temporal|sutra")
	wQueue     = flag.String("queue", "", "worker mode: queue")
	wIdentity  = flag.String("identity", "", "worker mode: identity")
)

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	flag.Parse()
	if *workerMode {
		runWorkerProcess()
		return
	}
	ctx := context.Background()
	t, err := newTemporal(*temporalAddr, *temporalNS)
	if err != nil {
		fatal("connect to Temporal at %s: %v (start it with make compare-temporal)", *temporalAddr, err)
	}
	s, err := newSutra(*sutraURL, *sutraKey, *sutraNS)
	if err != nil {
		fatal("sutra client: %v", err)
	}
	h := &harness{ctx: ctx, t: t, s: s, prefix: fmt.Sprintf("cmp-%d", time.Now().Unix())}

	all := []struct {
		id, title string
		fn        func(*Scenario)
	}{
		{"a", "Webhook retry forever (pending activity while it backs off)", h.scenarioA},
		{"b", "Heartbeating activity while it runs", h.scenarioB},
		{"c", "No worker on the activity queue", h.scenarioC},
		{"d", "Worker killed mid-heartbeat, new worker finishes", h.scenarioD},
		{"e", "Max attempts (3) reached", h.scenarioE},
		{"f", "Activity + timer + signal + child + complete: history and actions", h.scenarioF},
		{"g", "Cancel while an activity runs", h.scenarioG},
		{"h", "Signal-With-Start", h.scenarioH},
		{"i", "Workflow timeouts (run, execution across continue-as-new, child)", h.scenarioI},
		{"j", "Schedule backfill", h.scenarioJ},
	}
	var done []*Scenario
	bad := 0
	for _, sc := range all {
		if *only != "" && !strings.Contains(","+*only+",", ","+sc.id+",") {
			continue
		}
		res := &Scenario{ID: sc.id, Title: sc.title}
		fmt.Fprintf(os.Stderr, "=== scenario %s: %s\n", sc.id, sc.title)
		start := time.Now()
		func() {
			defer func() {
				if r := recover(); r != nil {
					res.Err = fmt.Errorf("%v", r)
				}
			}()
			sc.fn(res)
		}()
		printScenario(res, time.Since(start))
		bad += res.mismatches()
		done = append(done, res)
	}
	header := fmt.Sprintf("# Temporal vs Sutra diagnostics: raw harness output\n\nRun %s. Temporal %s (namespace %s), Sutra %s.\n",
		time.Now().UTC().Format(time.RFC3339), *temporalAddr, *temporalNS, *sutraURL)
	md := markdown(done, header)
	if *reportPath != "" {
		if err := os.WriteFile(*reportPath, []byte(md), 0o644); err != nil {
			fatal("write report: %v", err)
		}
		fmt.Fprintf(os.Stderr, "report written to %s\n", *reportPath)
	}
	if bad > 0 {
		fmt.Fprintf(os.Stderr, "\nFAIL: %d mismatch(es)\n", bad)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "\nOK: no mismatches (only PASS and expected differences)")
}

func printScenario(s *Scenario, took time.Duration) {
	if s.Err != nil {
		fmt.Fprintf(os.Stderr, "  ERROR: %v\n", s.Err)
	}
	for _, r := range s.Rows {
		fmt.Fprintf(os.Stderr, "  %-14s %-34s T=%-40s S=%-40s %s\n", r.Verdict, r.Field, trunc(r.Temporal), trunc(r.Sutra), r.Note)
	}
	for _, n := range s.Notes {
		fmt.Fprintf(os.Stderr, "  note: %s\n", n)
	}
	fmt.Fprintf(os.Stderr, "  (%s, %.1fs)\n", s.ID, took.Seconds())
}

func trunc(s string) string {
	if len(s) > 160 {
		return s[:157] + "..."
	}
	return s
}

func fatal(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "temporal-compare: "+f+"\n", a...)
	os.Exit(2)
}

// ---- worker processes (so the SIGKILL scenario kills a real process) ----

func runWorkerProcess() {
	var stop func()
	var err error
	switch *wEngine {
	case "temporal":
		var t *temporalEngine
		if t, err = newTemporal(*temporalAddr, *temporalNS); err == nil {
			stop, err = t.StartActivityWorker(*wQueue, *wIdentity)
		}
	case "sutra":
		var s *sutraEngine
		if s, err = newSutra(*sutraURL, *sutraKey, *sutraNS); err == nil {
			stop, err = s.StartActivityWorker(*wQueue, *wIdentity)
		}
	default:
		err = fmt.Errorf("unknown engine %q", *wEngine)
	}
	if err != nil {
		fatal("worker: %v", err)
	}
	defer stop()
	fmt.Println("ready")
	select {} // runs until killed
}

type proc struct{ cmd *exec.Cmd }

func spawnWorker(engine, queue, identity string) (*proc, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(self, "-worker", "-engine", engine, "-queue", queue, "-identity", identity,
		"-temporal", *temporalAddr, "-temporal-ns", *temporalNS, "-sutra", *sutraURL, "-key", *sutraKey, "-ns", *sutraNS)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ready := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			if sc.Text() == "ready" {
				close(ready)
			}
		}
	}()
	select {
	case <-ready:
		return &proc{cmd}, nil
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		return nil, fmt.Errorf("worker %s/%s did not start", engine, identity)
	}
}

// kill is a crash: SIGKILL, no cleanup.
func (p *proc) kill() {
	_ = p.cmd.Process.Kill()
	_ = p.cmd.Wait()
}
