package main

// Capacity scenarios (see test/capacity/run.sh):
//
//	C   step load: start workflows at a fixed rate that goes up step by step, until
//	    Sutra cannot keep up. Finds the highest rate it sustains with full reliability.
//	L9  many open runs: park N sleeping workflows, then measure the same work again,
//	    to see whether a big database slows Sutra down.
//
// Both write machine-readable results to -json (used by the report).

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

var (
	rates    = flag.String("rates", "25,50,100,150,200,300,400,600,800", "C: workflows/s per step")
	stepDur  = flag.Duration("step", 30*time.Second, "C: length of each step")
	openRuns = flag.Int("open", 100000, "L9: sleeping workflows to park")
	jsonOut  = flag.String("json", "", "write capacity results (JSON) to this file")
	label    = flag.String("label", os.Getenv("CAP_LABEL"), "name of the configuration under test")
)

// Step is one load step of scenario C.
type Step struct {
	Rate           int                `json:"rate"`             // target workflows/s
	Started        int                `json:"started"`          // starts accepted
	StartErrors    int                `json:"start_errors"`     // starts that failed after SDK retries
	StartRate      float64            `json:"start_rate"`       // achieved starts/s
	Throughput     float64            `json:"throughput"`       // completions/s in the 2nd half of the step
	BacklogEnd     int                `json:"backlog_end"`      // runs still open when the step ended
	P50            float64            `json:"p50"`              // start→done seconds (after drain)
	P95s           float64            `json:"p95"`              //
	P99s           float64            `json:"p99"`              //
	DrainSeconds   float64            `json:"drain_seconds"`    // time to finish the backlog after the step
	CPU            map[string]float64 `json:"cpu"`              // container → CPU % (100 = 1 core), avg of samples
	MemMB          map[string]float64 `json:"mem_mb"`           // container → MB, max of samples
	Sustainable    bool               `json:"sustainable"`      // kept up, with good latency, no errors
	Reason         string             `json:"reason,omitempty"` // why not sustainable
	TasksPerSecond float64            `json:"tasks_per_second"` // throughput x 7 (ThreeStep = 4 workflow + 3 activity tasks)
}

// CapResult is everything the report needs for one configuration.
type CapResult struct {
	Label        string  `json:"label"`
	When         string  `json:"when"`
	Steps        []Step  `json:"steps,omitempty"`
	MaxRate      int     `json:"max_sustainable_rate,omitempty"`
	Lost         int     `json:"lost"`
	Stuck        int     `json:"stuck"`
	Failed       int     `json:"failed"`
	DupRuns      int     `json:"duplicate_runs"`
	TotalRuns    int     `json:"total_runs"`
	OpenRuns     int     `json:"open_runs,omitempty"`
	OpenStartPS  float64 `json:"open_start_rate,omitempty"`
	DBSizeMB     float64 `json:"db_size_mb,omitempty"`
	DBBefore     float64 `json:"db_size_before_mb,omitempty"`
	ProbeRate    int     `json:"probe_rate,omitempty"`
	ProbeEmpty   *Step   `json:"probe_empty,omitempty"`
	ProbeWithBig *Step   `json:"probe_with_open_runs,omitempty"`
}

var capResult = CapResult{}

// Sustainable means: every start accepted, starts and completions keep pace with the
// target rate, the backlog does not pile up, and p99 latency stays under 10s.
func judge(s *Step) {
	switch {
	case s.StartErrors > 0:
		s.Reason = fmt.Sprintf("%d start errors", s.StartErrors)
	case s.StartRate < 0.95*float64(s.Rate):
		s.Reason = fmt.Sprintf("could only start %.0f/s", s.StartRate)
	case s.Throughput < 0.9*float64(s.Rate):
		s.Reason = fmt.Sprintf("completed only %.0f/s", s.Throughput)
	case s.BacklogEnd > s.Rate*5:
		s.Reason = fmt.Sprintf("backlog grew to %d", s.BacklogEnd)
	case s.P99s > 10:
		s.Reason = fmt.Sprintf("p99 %.1fs over 10s", s.P99s)
	default:
		s.Sustainable = true
	}
}

// capacity is scenario C.
func capacity(ctx context.Context) bool {
	q := fmt.Sprintf("cap-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	capResult.Label, capResult.When = *label, time.Now().Format("2006-01-02 15:04")
	failsInRow := 0
	for _, rs := range strings.Split(*rates, ",") {
		r, err := strconv.Atoi(strings.TrimSpace(rs))
		if err != nil || r <= 0 {
			continue
		}
		fmt.Printf("\n--- step %d workflows/s for %v ---\n", r, *stepDur)
		s := runStep(ctx, q, fmt.Sprintf("%s-r%d-", q, r), r, *stepDur)
		judge(&s)
		capResult.Steps = append(capResult.Steps, s)
		fmt.Printf("  step %d/s: started %.0f/s, done %.0f/s, backlog %d, p99 %.2fs, sustainable=%v %s\n",
			r, s.StartRate, s.Throughput, s.BacklogEnd, s.P99s, s.Sustainable, s.Reason)
		if s.Sustainable {
			capResult.MaxRate = r
			failsInRow = 0
		} else if failsInRow++; failsInRow >= 2 || s.DrainSeconds < 0 {
			break
		}
	}
	// Every run of every step must finish: overload may slow Sutra down, never lose work.
	pass := waitDone(ctx, q+"-", countPrefix(ctx, q+"-"), 20*time.Minute)
	ok := reliability(ctx, q+"-", pass)
	fmt.Fprintf(&report, "### C step load (%s)\n\n| target/s | started/s | done/s | tasks/s | backlog | p50 | p95 | p99 | result |\n|---|---|---|---|---|---|---|---|---|\n", *label)
	for _, s := range capResult.Steps {
		res := "OK"
		if !s.Sustainable {
			res = "over capacity: " + s.Reason
		}
		fmt.Fprintf(&report, "| %d | %.0f | %.0f | %.0f | %d | %.2fs | %.2fs | %.2fs | %s |\n", s.Rate, s.StartRate, s.Throughput, s.TasksPerSecond, s.BacklogEnd, s.P50, s.P95s, s.P99s, res)
	}
	fmt.Fprintf(&report, "\n- **max sustainable: %d workflows/s (~%d tasks/s)**\n- after overload, all %d runs finished: lost %d, stuck %d, failed %d, duplicate runs %d\n\n",
		capResult.MaxRate, capResult.MaxRate*7, capResult.TotalRuns, capResult.Lost, capResult.Stuck, capResult.Failed, capResult.DupRuns)
	writeCapJSON()
	return ok
}

// runStep starts `rate` ThreeStep workflows per second for d, then waits for them to finish.
func runStep(ctx context.Context, q, prefix string, rate int, d time.Duration) Step {
	s := Step{Rate: rate}
	total := int(float64(rate) * d.Seconds())
	jobs := make(chan int, total)
	var started, errs atomic.Int64
	var wg sync.WaitGroup
	for range min(256, max(16, rate/2)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range jobs {
				_, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, k), Queue: q}, "ThreeStep", map[string]any{"no_ledger": true})
				if err != nil && !sutra.IsAlreadyStarted(err) {
					errs.Add(1)
					fmt.Println("  start:", err)
				} else {
					started.Add(1)
				}
			}
		}()
	}
	stats := newStatsSampler()
	t0 := time.Now()
	// Pace: release the starts in 20ms slices so the rate is even across the step.
	slice := 20 * time.Millisecond
	tick := time.NewTicker(slice)
	sent := 0
	for sent < total {
		<-tick.C
		due := min(total, int(float64(rate)*time.Since(t0).Seconds()))
		for ; sent < due; sent++ {
			jobs <- sent
		}
	}
	tick.Stop()
	close(jobs)
	wg.Wait()
	startSecs := time.Since(t0).Seconds()
	stepEnd := time.Now()
	stats.stop()
	s.Started, s.StartErrors = int(started.Load()), int(errs.Load())
	s.StartRate = float64(s.Started) / startSecs
	s.CPU, s.MemMB = stats.result()

	half := t0.Add(d / 2)
	var doneHalf, open int
	retryQuery(ctx, func() error {
		return db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE closed_at BETWEEN $2 AND $3), count(*) FILTER (WHERE status = 'RUNNING' OR closed_at > $3)
			FROM runs WHERE workflow_id LIKE $1`, prefix+"%", half, stepEnd).Scan(&doneHalf, &open)
	})
	s.Throughput = float64(doneHalf) / stepEnd.Sub(half).Seconds()
	s.TasksPerSecond = s.Throughput * 7
	s.BacklogEnd = open

	// Drain before the next step (bounded), so steps do not overlap.
	drainStart := time.Now()
	s.DrainSeconds = -1
	for time.Since(drainStart) < 3*time.Minute {
		var still int
		retryQuery(ctx, func() error {
			return db.QueryRow(ctx, `SELECT count(*) FROM runs WHERE workflow_id LIKE $1 AND status = 'RUNNING'`, prefix+"%").Scan(&still)
		})
		if still == 0 {
			s.DrainSeconds = time.Since(drainStart).Seconds()
			break
		}
		time.Sleep(time.Second)
	}
	retryQuery(ctx, func() error {
		return db.QueryRow(ctx, `SELECT coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY x), 0), coalesce(percentile_cont(0.95) WITHIN GROUP (ORDER BY x), 0),
			coalesce(percentile_cont(0.99) WITHIN GROUP (ORDER BY x), 0)
			FROM (SELECT extract(epoch FROM closed_at - created_at) x FROM runs WHERE workflow_id LIKE $1 AND closed_at IS NOT NULL) t`, prefix+"%").Scan(&s.P50, &s.P95s, &s.P99s)
	})
	if s.DrainSeconds < 0 {
		s.P99s = max(s.P99s, 999) // never drained: certainly not sustainable
	}
	return s
}

// openRunsScenario is L9: probe, park N sleeping runs, probe again.
func openRunsScenario(ctx context.Context) bool {
	q := fmt.Sprintf("open-%d", time.Now().Unix())
	ws := startWorkers(q, *workers)
	defer stopAll(ws)
	capResult.Label, capResult.When = *label, time.Now().Format("2006-01-02 15:04")
	probe := 100
	if capResult.MaxRate > 0 {
		probe = capResult.MaxRate / 2
	}
	capResult.ProbeRate = probe
	capResult.DBBefore = dbSizeMB(ctx)
	fmt.Printf("\n--- probe %d/s on a near-empty database ---\n", probe)
	before := runStep(ctx, q, q+"-pa-", probe, 20*time.Second)
	judge(&before)
	capResult.ProbeEmpty = &before

	fmt.Printf("\n--- parking %d sleeping workflows (sleep 6h) ---\n", *openRuns)
	t0 := time.Now()
	var n atomic.Int64
	parallel(64, *openRuns, func(k int) {
		if _, err := client.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s-park-%d", q, k), Queue: q}, "SleepWF",
			map[string]any{"sleep_ms": int((6 * time.Hour).Milliseconds()), "no_ledger": true}); err != nil && !sutra.IsAlreadyStarted(err) {
			fmt.Println("  park:", err)
		}
		if c := n.Add(1); c%20000 == 0 {
			fmt.Printf("  parked %d (%.0f/s)\n", c, float64(c)/time.Since(t0).Seconds())
		}
	})
	capResult.OpenStartPS = float64(*openRuns) / time.Since(t0).Seconds()
	// Wait until every parked run has run its first workflow task and is sleeping.
	for {
		var pending int
		retryQuery(ctx, func() error {
			return db.QueryRow(ctx, `SELECT count(*) FROM tasks t JOIN runs r USING (run_id) WHERE r.workflow_id LIKE $1 AND t.kind = 'workflow'`, q+"-park-%").Scan(&pending)
		})
		fmt.Printf("  parked runs still waiting for their first task: %d\n", pending)
		if pending == 0 {
			break
		}
		time.Sleep(3 * time.Second)
	}
	var open int
	retryQuery(ctx, func() error {
		return db.QueryRow(ctx, `SELECT count(*) FROM runs WHERE status = 'RUNNING'`).Scan(&open)
	})
	capResult.OpenRuns = open
	capResult.DBSizeMB = dbSizeMB(ctx)

	fmt.Printf("\n--- probe %d/s with %d open runs ---\n", probe, open)
	after := runStep(ctx, q, q+"-pb-", probe, 20*time.Second)
	judge(&after)
	capResult.ProbeWithBig = &after

	fmt.Fprintf(&report, "### L9 %d open runs (%s)\n\n- parked %d sleeping workflows at %.0f starts/s\n- database: %.0f MB before, %.0f MB with them (~%.1f KB per open run)\n- probe at %d workflows/s: p99 %.2fs on an empty DB → %.2fs with %d open runs; done/s %.0f → %.0f\n\n",
		*openRuns, *label, *openRuns, capResult.OpenStartPS, capResult.DBBefore, capResult.DBSizeMB,
		(capResult.DBSizeMB-capResult.DBBefore)*1024/float64(max(1, *openRuns)), probe, before.P99s, after.P99s, open, before.Throughput, after.Throughput)
	writeCapJSON()
	return before.Sustainable && after.Sustainable && before.StartErrors == 0 && after.StartErrors == 0
}

// reliability fills lost/stuck/failed/duplicate counts for all runs under prefix.
func reliability(ctx context.Context, prefix string, finished bool) bool {
	retryQuery(ctx, func() error {
		return db.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status = 'RUNNING'), count(*) FILTER (WHERE status NOT IN ('COMPLETED','RUNNING'))
			FROM runs WHERE workflow_id LIKE $1`, prefix+"%").Scan(&capResult.TotalRuns, &capResult.Stuck, &capResult.Failed)
	})
	retryQuery(ctx, func() error {
		return db.QueryRow(ctx, `SELECT count(*) FROM (SELECT workflow_id FROM runs WHERE workflow_id LIKE $1 GROUP BY workflow_id HAVING count(*) > 1) x`, prefix+"%").Scan(&capResult.DupRuns)
	})
	accepted := 0
	for _, s := range capResult.Steps {
		accepted += s.Started
	}
	capResult.Lost = max(0, accepted-capResult.TotalRuns)
	return finished && capResult.Lost == 0 && capResult.Stuck == 0 && capResult.Failed == 0 && capResult.DupRuns == 0
}

func countPrefix(ctx context.Context, prefix string) int {
	var c int
	retryQuery(ctx, func() error {
		return db.QueryRow(ctx, `SELECT count(*) FROM runs WHERE workflow_id LIKE $1`, prefix+"%").Scan(&c)
	})
	return c
}

func dbSizeMB(ctx context.Context) float64 {
	var b int64
	retryQuery(ctx, func() error { return db.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&b) })
	return float64(b) / (1 << 20)
}

func retryQuery(ctx context.Context, fn func() error) {
	for i := 0; ; i++ {
		err := fn()
		if err == nil || i >= 30 || ctx.Err() != nil {
			must(err)
			return
		}
		time.Sleep(time.Second)
	}
}

func writeCapJSON() {
	if *jsonOut == "" {
		return
	}
	b, _ := json.MarshalIndent(capResult, "", "  ")
	must(os.WriteFile(*jsonOut, b, 0o644))
}

// ---- container CPU/memory sampling (docker stats) ----

type statsSampler struct {
	mu   sync.Mutex
	cpu  map[string][]float64
	mem  map[string]float64
	done chan struct{}
	wg   sync.WaitGroup
}

func newStatsSampler() *statsSampler {
	s := &statsSampler{cpu: map[string][]float64{}, mem: map[string]float64{}, done: make(chan struct{})}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		time.Sleep(3 * time.Second) // skip the ramp-up
		for {
			s.sample()
			select {
			case <-s.done:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
	return s
}

func (s *statsSampler) sample() {
	out, err := exec.Command("docker", "stats", "--no-stream", "--format", "{{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}").Output()
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 3 || !strings.HasPrefix(f[0], "sutra-") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(f[0], "sutra-"), "-1")
		if cpu, err := strconv.ParseFloat(strings.TrimSuffix(f[1], "%"), 64); err == nil {
			s.cpu[name] = append(s.cpu[name], cpu)
		}
		if mb := parseMem(strings.TrimSpace(strings.Split(f[2], "/")[0])); mb > s.mem[name] {
			s.mem[name] = mb
		}
	}
}

func (s *statsSampler) stop() { close(s.done); s.wg.Wait() }

func (s *statsSampler) result() (map[string]float64, map[string]float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	avg := map[string]float64{}
	for k, v := range s.cpu {
		sort.Float64s(v)
		sum := 0.0
		for _, x := range v {
			sum += x
		}
		avg[k] = sum / float64(len(v))
	}
	return avg, s.mem
}

func parseMem(v string) float64 {
	for _, u := range []struct {
		suf string
		mul float64
	}{{"GiB", 1024}, {"MiB", 1}, {"KiB", 1.0 / 1024}, {"GB", 1000}, {"MB", 1}, {"kB", 1.0 / 1000}, {"B", 1.0 / (1 << 20)}} {
		if strings.HasSuffix(v, u.suf) {
			f, err := strconv.ParseFloat(strings.TrimSuffix(v, u.suf), 64)
			if err != nil {
				return 0
			}
			return f * u.mul
		}
	}
	return 0
}
