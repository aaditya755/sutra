package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// attemptCapFlag must match SUTRA_HISTORY_MAX_ATTEMPT_EVENTS of the stack under test
// (5 in deploy/compose/docker-compose.e2e.yml; the server default is 50).
var attemptCapFlag = flag.Int("attempt-cap", 5, "L10: the server's SUTRA_HISTORY_MAX_ATTEMPT_EVENTS")

// recordedFailures is how many ActivityAttemptFailed events the server keeps for f failed attempts.
func recordedFailures(f int) int {
	n := min(f, *attemptCapFlag)
	for a := 100; a <= f; a += 100 {
		if a > *attemptCapFlag {
			n++
		}
	}
	return n
}

// L10: retry storm. Many activities fail fast and retry forever for a while, in their
// own namespace. Checks: the history cap holds for every step, history matches state,
// pending-activity reads stay fast, and usage counts exactly match the attempts made.
func l10(ctx context.Context) bool {
	ns := scenarioNS(fmt.Sprintf("load-l10-%d", time.Now().Unix()))
	c, err := sutra.NewClient(sutra.ClientOptions{URL: *url, APIKey: *apiKey, Namespace: ns})
	must(err)
	q := fmt.Sprintf("storm-%d", time.Now().Unix())
	// In a shared namespace other scenarios' counts are in usage too: compare before/after.
	var base *api.UsageResponse
	if *nsFlag != "" {
		time.Sleep(12 * time.Second) // earlier scenarios' counts reach usage_daily (10s flush)
		var err error
		base, err = c.Usage(ctx, "", "")
		must(err)
	}
	ws := make([]*proc, *workers)
	for i := range ws {
		ws[i] = startWorker(q, fmt.Sprintf("w%d", i), "SUTRA_NAMESPACE="+ns)
	}
	const runs = 1000
	const stormFor = 45 * time.Second
	prefix := q + "-"
	var started atomic.Int64
	parallel(64, runs, func(k int) {
		if _, err := c.StartWorkflow(ctx, sutra.StartOptions{ID: fmt.Sprintf("%s%d", prefix, k), Queue: q}, "WebhookWF",
			map[string]int{"initial_ms": 50, "max_ms": 400}); err != nil {
			fmt.Println("start:", err)
			return
		}
		started.Add(1)
	})
	t0 := time.Now()
	// While the storm runs, time the namespace-wide pending view and a run summary.
	var worstList, worstSummary time.Duration
	for time.Since(t0) < stormFor {
		s := time.Now()
		if _, err := pendingList(ctx, ns); err != nil {
			fmt.Println("pending list:", err)
		}
		worstList = max(worstList, time.Since(s))
		s = time.Now()
		if _, err := c.RunSummary(ctx, prefix+"0", ""); err != nil {
			fmt.Println("summary:", err)
		}
		worstSummary = max(worstSummary, time.Since(s))
		time.Sleep(2 * time.Second)
	}
	// Stop workers first so attempt counts stop moving, then terminate every run.
	stopAll(ws)
	parallel(64, runs, func(k int) { _ = c.TerminateWorkflow(ctx, fmt.Sprintf("%s%d", prefix, k), "storm over") })
	span := time.Since(t0)

	// Per step: recorded failed-attempt events must equal the cap formula for the
	// failed attempts. A step terminated mid-attempt has attempt-1 failures, otherwise attempt.
	rows, err := db.Query(ctx, `SELECT s.attempt, (SELECT count(*) FROM run_events e WHERE e.run_id = s.run_id AND e.seq = s.seq
			AND e.type = 'ActivityAttemptFailed')
		FROM steps s JOIN runs r USING (run_id) WHERE r.ns = $1 AND r.workflow_id LIKE $2 AND s.kind = 'activity' AND s.name = 'PostWebhookData'`, ns, prefix+"%")
	must(err)
	var steps, badCap, maxAttempt, totalAttempts, totalEvents int
	for rows.Next() {
		var attempt, recorded int
		must(rows.Scan(&attempt, &recorded))
		steps++
		totalAttempts += attempt
		totalEvents += recorded
		maxAttempt = max(maxAttempt, attempt)
		if recorded != recordedFailures(attempt) && recorded != recordedFailures(attempt-1) {
			badCap++
		}
	}
	rows.Close()

	// Usage: activity attempts counted == attempts started (steps.attempt summed, plus 1 InitWebhook per run).
	var wantAttempts int64
	must(db.QueryRow(ctx, `SELECT coalesce(sum(s.attempt), 0) FROM steps s JOIN runs r USING (run_id) WHERE r.ns = $1 AND r.workflow_id LIKE $2 AND s.kind = 'activity'`,
		ns, prefix+"%").Scan(&wantAttempts))
	var u *api.UsageResponse
	attempts := func() int64 { return u.Totals[api.UsageActivityAttempts] - base.Totals[api.UsageActivityAttempts] }
	starts := func() int64 { return u.Totals[api.UsageWorkflowsStarted] - base.Totals[api.UsageWorkflowsStarted] }
	if base == nil {
		base = &api.UsageResponse{Totals: map[string]int64{}}
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		u, err = c.Usage(ctx, "", "")
		must(err)
		if attempts() == wantAttempts && starts() == runs || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Second)
	}
	usageOK := attempts() == wantAttempts && starts() == runs
	hok := historyConsistent(ctx, prefix)
	ok := started.Load() == runs && steps == runs && badCap == 0 && usageOK && hok
	status := map[bool]string{true: "PASS", false: "FAIL"}[ok]
	fmt.Fprintf(&report, "### L10 retry storm (%d runs retrying forever for %.0fs) — %s\n\n", runs, span.Seconds(), status)
	fmt.Fprintf(&report, "- failed attempts handled: %d (%.0f/s), highest attempt %d\n", totalAttempts-steps, float64(totalAttempts-steps)/span.Seconds(), maxAttempt)
	fmt.Fprintf(&report, "- ActivityAttemptFailed events kept: %d (cap %d per step, then every 100th); steps breaking the cap: **%d**\n", totalEvents, *attemptCapFlag, badCap)
	fmt.Fprintf(&report, "- usage: activity_attempts %d (want %d), workflows_started %d (want %d)\n",
		attempts(), wantAttempts, starts(), runs)
	fmt.Fprintf(&report, "- slowest read during the storm: namespace pending list %v, run summary %v\n\n", worstList.Round(time.Millisecond), worstSummary.Round(time.Millisecond))
	return ok
}

func pendingList(ctx context.Context, ns string) (int, error) {
	req := fmt.Sprintf("%s/api/v1/namespaces/%s/pending-activities?state=RETRY_WAIT&limit=100", *url, ns)
	return httpGet(ctx, req)
}

func httpGet(ctx context.Context, u string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+*apiKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != 200 {
		return resp.StatusCode, fmt.Errorf("GET %s: %d", u, resp.StatusCode)
	}
	return resp.StatusCode, nil
}
