//go:build e2e

// Per-namespace limits with backpressure (docs/concepts/namespace-limits.md): each
// limit, what is never limited, request-ID retries, live set/clear on both replicas,
// the SDK's Retry-After handling, and an exact open-run counter through starts,
// closes, continue-as-new, children, terminate, bulk terminate and namespace deletion.
package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// limitsCacheTTL matches SUTRA_LIMITS_CACHE_TTL in docker-compose.e2e.yml: how long a
// replica may use limits it read before a change.
const limitsCacheTTL = time.Second

func limitsNS(t *testing.T, retryFor time.Duration) (*sutra.Client, string) {
	t.Helper()
	ns := fmt.Sprintf("lim-%d", time.Now().UnixNano()%10_000_000_000)
	c, err := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey, Namespace: ns, RetryFor: retryFor})
	if err != nil {
		t.Fatal(err)
	}
	return c, ns
}

func setLimits(t *testing.T, c *sutra.Client, l api.NamespaceLimits) {
	t.Helper()
	if _, err := c.SetNamespaceLimits(bg, l); err != nil {
		t.Fatal(err)
	}
	time.Sleep(limitsCacheTTL + 200*time.Millisecond) // the other replica picks it up
}

func f64(v float64) *float64 { return &v }
func i64(v int64) *int64     { return &v }

// rawStart starts a run with no SDK retries and returns the HTTP status, error body and Retry-After.
func rawStart(t *testing.T, ns, wid, requestID string) (int, api.APIError) {
	t.Helper()
	code, body := call(t, "POST", "/api/v1/namespaces/"+ns+"/workflows", adminKey,
		api.StartWorkflowRequest{WorkflowID: wid, WorkflowType: "SleepWF", Queue: "nobody", RequestID: requestID, Input: json.RawMessage(`{"sleep_ms":600000}`)})
	var e api.APIError
	json.Unmarshal(body, &e) //nolint:errcheck
	return code, e
}

// rawStartHeader is rawStart that also returns the Retry-After header.
func rawStartHeader(t *testing.T, ns, wid string) (int, api.APIError, string) {
	t.Helper()
	b, _ := json.Marshal(api.StartWorkflowRequest{WorkflowID: wid, WorkflowType: "SleepWF", Queue: "nobody", Input: json.RawMessage(`{"sleep_ms":600000}`)})
	req, _ := http.NewRequest("POST", sutraURL+"/api/v1/namespaces/"+ns+"/workflows", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+adminKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var e api.APIError
	json.NewDecoder(resp.Body).Decode(&e) //nolint:errcheck
	return resp.StatusCode, e, resp.Header.Get("Retry-After")
}

func limitStatus(t *testing.T, c *sutra.Client) *api.NamespaceLimitsStatus {
	t.Helper()
	st, err := c.NamespaceLimits(bg)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// checkNoDrift: the open-run counter equals the runs table for ns.
func checkNoDrift(t *testing.T, ns string) int64 {
	t.Helper()
	var counted, real int64
	if err := db.QueryRow(bg, `SELECT (SELECT coalesce(sum(n), 0)::bigint FROM namespace_open_runs WHERE ns = $1),
		(SELECT count(*) FROM runs WHERE ns = $1 AND status IN ('RUNNING', 'QUEUED'))`, ns).Scan(&counted, &real); err != nil {
		t.Fatal(err)
	}
	if counted != real {
		t.Fatalf("open-run counter %d, runs table %d", counted, real)
	}
	return real
}

// NL1: the open-run cap refuses external starts with 429 + code + Retry-After, while
// everything else on the namespace keeps working, and frees up when runs close.
func TestNL1_OpenRunsLimit(t *testing.T) {
	c, ns := limitsNS(t, time.Millisecond) // no SDK retries
	for i := 0; i < 3; i++ {
		if code, e := rawStart(t, ns, fmt.Sprint("r", i), ""); code != 200 {
			t.Fatalf("start %d: %d %+v", i, code, e)
		}
	}
	setLimits(t, c, api.NamespaceLimits{MaxOpenRuns: i64(3)})
	for i := 0; i < 4; i++ { // both replicas
		code, e, retry := rawStartHeader(t, ns, fmt.Sprint("over", i))
		if code != 429 || e.Code != api.CodeNamespaceOpenRunsLimit || retry != "1" || e.RetryAfterMS != 1000 {
			t.Fatalf("over the cap: %d %+v Retry-After=%q", code, e, retry)
		}
	}
	// The SDK returns a typed error once RetryFor is used up.
	_, err := c.StartWorkflow(bg, sutra.StartOptions{ID: "sdk", Queue: "nobody"}, "SleepWF", map[string]int{"sleep_ms": 1})
	var le *sutra.NamespaceLimitError
	if !errors.As(err, &le) || le.Code != api.CodeNamespaceOpenRunsLimit || !sutra.IsNamespaceLimited(err) || le.RetryAfter != time.Second {
		t.Fatalf("SDK error: %#v", err)
	}
	var apiErr *sutra.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 429 {
		t.Fatalf("NamespaceLimitError must unwrap to *APIError: %v", err)
	}
	// Never limited: signals to open runs, reads, search, terminate.
	if err := c.SignalWorkflow(bg, "r0", "x", 1); err != nil {
		t.Fatalf("signal to an open run: %v", err)
	}
	if _, err := c.Describe(bg, "r0", ""); err != nil {
		t.Fatalf("read: %v", err)
	}
	if _, err := c.ListWorkflows(bg, sutra.ListOptions{}); err != nil {
		t.Fatalf("list: %v", err)
	}
	// Starting an ID that is already running is ALREADY_STARTED, not a 429.
	if code, e := rawStart(t, ns, "r1", ""); code != 409 || e.Code != "ALREADY_STARTED" {
		t.Fatalf("running ID over the cap: %d %+v", code, e)
	}
	deadline := time.Now().Add(10 * time.Second) // usage counters are flushed every second
	for {
		st := limitStatus(t, c)
		if st.OpenRuns == 3 && st.Limits.MaxOpenRuns != nil && *st.Limits.MaxOpenRuns == 3 && st.StartsRejectedToday[api.CodeNamespaceOpenRunsLimit] >= 5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status: %+v", st)
		}
		time.Sleep(300 * time.Millisecond)
	}
	if err := c.TerminateWorkflow(bg, "r2", "make room"); err != nil {
		t.Fatalf("terminate while full: %v", err)
	}
	// With RetryFor, the SDK waits (Retry-After) and gets through once a run closed.
	c2, _ := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey, Namespace: ns, RetryFor: 10 * time.Second})
	if _, err := c2.StartWorkflow(bg, sutra.StartOptions{ID: "after-close", Queue: "nobody"}, "SleepWF", map[string]int{"sleep_ms": 600000}); err != nil {
		t.Fatalf("start after a run closed: %v", err)
	}
	if code, _ := rawStart(t, ns, "full-again", ""); code != 429 {
		t.Fatalf("full again: %d", code)
	}
	// Clearing the limit applies on every replica within the cache TTL.
	setLimits(t, c, api.NamespaceLimits{})
	for i := 0; i < 4; i++ {
		if code, e := rawStart(t, ns, fmt.Sprint("cleared", i), ""); code != 200 {
			t.Fatalf("after clear: %d %+v", code, e)
		}
	}
	checkNoDrift(t, ns)
}

// NL2: a retry of a start that already succeeded returns its run (200), never 429,
// even when the namespace is now full or out of rate.
func TestNL2_RequestIDRetryNotLimited(t *testing.T) {
	c, ns := limitsNS(t, time.Millisecond)
	setLimits(t, c, api.NamespaceLimits{MaxOpenRuns: i64(1)})
	code, _ := rawStart(t, ns, "w", "req-1")
	if code != 200 {
		t.Fatalf("first: %d", code)
	}
	var first api.StartWorkflowResponse
	_, body := call(t, "POST", "/api/v1/namespaces/"+ns+"/workflows", adminKey,
		api.StartWorkflowRequest{WorkflowID: "w", WorkflowType: "SleepWF", Queue: "nobody", RequestID: "req-1"})
	json.Unmarshal(body, &first) //nolint:errcheck
	if first.RunID == "" || first.Started {
		t.Fatalf("retry with the same request ID must return the run, not start one: %s", body)
	}
	if code, e := rawStart(t, ns, "other", "req-2"); code != 429 || e.Code != api.CodeNamespaceOpenRunsLimit {
		t.Fatalf("a new start must be limited: %d %+v", code, e)
	}
	// Close it: a later retry of req-1 still gets the (now closed) run back while
	// the cap is full of other runs.
	c.TerminateWorkflow(bg, "w", "x") //nolint:errcheck
	setLimits(t, c, api.NamespaceLimits{MaxOpenRuns: i64(0)})
	var again api.StartWorkflowResponse
	code, body = call(t, "POST", "/api/v1/namespaces/"+ns+"/workflows", adminKey,
		api.StartWorkflowRequest{WorkflowID: "w", WorkflowType: "SleepWF", Queue: "nobody", RequestID: "req-1"})
	json.Unmarshal(body, &again) //nolint:errcheck
	if code != 200 || again.RunID != first.RunID {
		t.Fatalf("retry of a closed run's request: %d %s", code, body)
	}
	// Same for signal-with-start.
	setLimits(t, c, api.NamespaceLimits{})
	sws := api.SignalWithStartRequest{WorkflowType: "SleepWF", Queue: "nobody", SignalName: "s", RequestID: "sws-1", Input: json.RawMessage(`{"sleep_ms":600000}`)}
	code, body = call(t, "POST", "/api/v1/namespaces/"+ns+"/workflows/sws/signal-with-start", adminKey, sws)
	var swsFirst api.SignalWithStartResponse
	json.Unmarshal(body, &swsFirst) //nolint:errcheck
	if code != 200 || !swsFirst.Started {
		t.Fatalf("signal-with-start: %d %s", code, body)
	}
	c.TerminateWorkflow(bg, "sws", "x") //nolint:errcheck
	setLimits(t, c, api.NamespaceLimits{MaxOpenRuns: i64(0)})
	code, body = call(t, "POST", "/api/v1/namespaces/"+ns+"/workflows/sws/signal-with-start", adminKey, sws)
	var swsAgain api.SignalWithStartResponse
	json.Unmarshal(body, &swsAgain) //nolint:errcheck
	if code != 200 || swsAgain.RunID != swsFirst.RunID {
		t.Fatalf("signal-with-start retry: %d %s", code, body)
	}
	sws.RequestID = "sws-2"
	if code, body := call(t, "POST", "/api/v1/namespaces/"+ns+"/workflows/sws2/signal-with-start", adminKey, sws); code != 429 {
		t.Fatalf("new signal-with-start must be limited: %d %s", code, body)
	}
	checkNoDrift(t, ns)
}

// NL3: signal-with-start is limited only when it would start a run.
func TestNL3_SignalWithStartOnlyLimitedWhenStarting(t *testing.T) {
	c, ns := limitsNS(t, time.Millisecond)
	if _, err := c.SignalWithStart(bg, sutra.StartOptions{ID: "open", Queue: "nobody"}, "SleepWF", map[string]int{"sleep_ms": 600000}, "s", 1); err != nil {
		t.Fatal(err)
	}
	setLimits(t, c, api.NamespaceLimits{MaxOpenRuns: i64(1)})
	if _, err := c.SignalWithStart(bg, sutra.StartOptions{ID: "open", Queue: "nobody"}, "SleepWF", map[string]int{"sleep_ms": 600000}, "s", 2); err != nil {
		t.Fatalf("signal to the open run: %v", err)
	}
	_, err := c.SignalWithStart(bg, sutra.StartOptions{ID: "new", Queue: "nobody"}, "SleepWF", map[string]int{"sleep_ms": 600000}, "s", 1)
	if !sutra.IsNamespaceLimited(err) {
		t.Fatalf("signal-with-start of a new run: %v", err)
	}
	checkNoDrift(t, ns)
}

// NL4: internal starts (children, continue-as-new, schedule triggers and backfills)
// are not limited but are counted; continue-as-new does not add an open run.
func TestNL4_InternalStartsExemptButCounted(t *testing.T) {
	c, ns := limitsNS(t, time.Millisecond)
	q := uniq(t)
	startWorker(t, q, "nl4", "SUTRA_NAMESPACE="+ns)
	parent, err := c.StartWorkflow(bg, sutra.StartOptions{ID: "parent", Queue: q}, "ParentWF",
		map[string]any{"child_id": "child", "child_type": "SignalWF", "child_in": map[string]int{"count": 1}})
	if err != nil {
		t.Fatal(err)
	}
	counter, err := c.StartWorkflow(bg, sutra.StartOptions{ID: "counter", Queue: q}, "SignalWF", map[string]int{"count": 1})
	if err != nil {
		t.Fatal(err)
	}
	_ = counter
	setLimits(t, c, api.NamespaceLimits{MaxOpenRuns: i64(2)}) // parent + counter: full
	// The child starts although the namespace is full, and counts.
	deadline := time.Now().Add(20 * time.Second)
	for limitStatus(t, c).OpenRuns != 3 {
		if time.Now().After(deadline) {
			t.Fatalf("child was not started in a full namespace: open %d", limitStatus(t, c).OpenRuns)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if code, _ := rawStart(t, ns, "external", ""); code != 429 {
		t.Fatalf("external start while over the cap: %d", code)
	}
	// Continue-as-new in a full namespace: allowed, and the count stays the same.
	cw, err := c.StartWorkflow(bg, sutra.StartOptions{ID: "cw", Queue: q}, "CounterWF", map[string]int{"max": 3})
	if err == nil {
		t.Fatalf("external start must be refused while full, started %s", cw.RunID)
	}
	setLimits(t, c, api.NamespaceLimits{})
	cw, err = c.StartWorkflow(bg, sutra.StartOptions{ID: "cw", Queue: q}, "CounterWF", map[string]int{"max": 3})
	if err != nil {
		t.Fatal(err)
	}
	setLimits(t, c, api.NamespaceLimits{MaxOpenRuns: i64(1)})
	var out map[string]int
	if err := result(t, cw, &out, 30*time.Second); err != nil || out["n"] != 3 {
		t.Fatalf("continue-as-new chain in a full namespace: %v %v", out, err)
	}
	if n := checkNoDrift(t, ns); n != 3 {
		t.Fatalf("after the chain: want 3 open (parent, child, counter), got %d", n)
	}
	// Schedule trigger and backfill: internal starts, not limited.
	if _, err := c.CreateSchedule(bg, api.Schedule{ID: "s", Paused: true, Spec: api.ScheduleSpec{Cron: "* * * * *"},
		Action: api.ScheduleAction{WorkflowType: "SignalWF", Queue: q, Input: json.RawMessage(`{"count":1}`)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TriggerSchedule(bg, "s"); err != nil {
		t.Fatalf("schedule trigger in a full namespace: %v", err)
	}
	if n := checkNoDrift(t, ns); n != 4 {
		t.Fatalf("after trigger: want 4 open, got %d", n)
	}
	// Close everything: the child ends with its signal, the parent with it.
	c.SignalWorkflow(bg, "child", "item", 1)   //nolint:errcheck
	c.SignalWorkflow(bg, "counter", "item", 1) //nolint:errcheck
	var pout any
	if err := result(t, parent, &pout, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	runs, _ := c.ListWorkflows(bg, sutra.ListOptions{Status: api.StatusRunning})
	for _, r := range runs {
		c.SignalWorkflow(bg, r.WorkflowID, "item", 1) //nolint:errcheck
	}
	deadline = time.Now().Add(20 * time.Second)
	for checkNoDrift(t, ns) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("runs did not close")
		}
		time.Sleep(200 * time.Millisecond)
	}
	if st := limitStatus(t, c); st.OpenRuns != 0 {
		t.Fatalf("status after all closed: %+v", st)
	}
}

// NL5: the start rate holds across both replicas (one shared bucket), rejections carry
// Retry-After, and the SDK paces itself through it.
func TestNL5_StartRateAcrossReplicas(t *testing.T) {
	c, ns := limitsNS(t, time.Millisecond)
	rate, burst := 20.0, 10
	setLimits(t, c, api.NamespaceLimits{MaxStartRate: f64(rate), StartBurst: &burst})
	var ok, limited, other atomic.Int64
	var maxRetry atomic.Int64
	began := time.Now()
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; time.Since(began) < 3*time.Second; i++ {
				code, e, retry := rawStartHeader(t, ns, fmt.Sprintf("g%d-%d", g, i))
				switch {
				case code == 200:
					ok.Add(1)
				case code == 429 && e.Code == api.CodeNamespaceStartRateLimited && retry != "":
					limited.Add(1)
					if n, _ := strconv.ParseInt(retry, 10, 64); n > maxRetry.Load() {
						maxRetry.Store(n)
					}
				default:
					other.Add(1)
					t.Errorf("unexpected: %d %+v", code, e)
				}
			}
		}(g)
	}
	wg.Wait()
	elapsed := time.Since(began).Seconds()
	// Each replica may hold one batch (50ms of rate, at least 1) it took but did not use.
	maxAllowed := float64(burst) + rate*elapsed + 2
	t.Logf("%.1fs: %d started, %d limited (max Retry-After %ds), limit %.0f", elapsed, ok.Load(), limited.Load(), maxRetry.Load(), maxAllowed)
	if float64(ok.Load()) > maxAllowed {
		t.Fatalf("started %d, more than burst + rate x time = %.0f", ok.Load(), maxAllowed)
	}
	if float64(ok.Load()) < rate*elapsed*0.7 {
		t.Fatalf("started %d, far below the rate (%.0f)", ok.Load(), rate*elapsed)
	}
	if limited.Load() == 0 || maxRetry.Load() > 1 {
		t.Fatalf("limited %d, max Retry-After %d", limited.Load(), maxRetry.Load())
	}
	// The SDK retries with Retry-After within RetryFor: 30 sequential starts at 20/s all succeed.
	time.Sleep(time.Second)
	c2, _ := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey, Namespace: ns, RetryFor: 30 * time.Second})
	sdkBegan := time.Now()
	for i := 0; i < 30; i++ {
		if _, err := c2.StartWorkflow(bg, sutra.StartOptions{ID: fmt.Sprint("sdk-", i), Queue: "nobody"}, "SleepWF", map[string]int{"sleep_ms": 600000}); err != nil {
			t.Fatalf("SDK start %d: %v", i, err)
		}
	}
	if took := time.Since(sdkBegan); took < 800*time.Millisecond {
		t.Fatalf("30 starts at 20/s (burst 10) took %s: the rate was not applied", took)
	}
	// Rate limited: reads, signals and terminate are not.
	for i := 0; i < 50; i++ {
		if err := c.SignalWorkflow(bg, "sdk-0", "x", i); err != nil {
			t.Fatalf("signal under rate limit: %v", err)
		}
	}
	checkNoDrift(t, ns)
}

// NL6: the storage limit uses the hourly measurement (soft), and only a global admin
// can change limits.
func TestNL6_StorageLimitAndAuth(t *testing.T) {
	c, ns := limitsNS(t, time.Millisecond)
	if code, _ := rawStart(t, ns, "a", ""); code != 200 {
		t.Fatal("first start")
	}
	setLimits(t, c, api.NamespaceLimits{MaxStorageBytes: i64(1 << 40)})
	if code, _ := rawStart(t, ns, "b", ""); code != 200 {
		t.Fatal("under the storage limit")
	}
	// Go over the limit for real: a 1-byte limit, then wait for the next storage
	// measurement (every 3s on the e2e stack) to see the namespace's real bytes. (A
	// simulated measurement row would be overwritten by that loop.)
	setLimits(t, c, api.NamespaceLimits{MaxStorageBytes: i64(1)})
	deadline := time.Now().Add(20 * time.Second)
	var code int
	var e api.APIError
	var retry string
	for n := 0; ; n++ {
		code, e, retry = rawStartHeader(t, ns, fmt.Sprintf("c%d", n))
		if code != 200 || time.Now().After(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond) // not measured yet: soft limit, starts still pass
	}
	if code != 429 || e.Code != api.CodeNamespaceStorageLimit || retry != "60" {
		t.Fatalf("over storage: %d %+v %q", code, e, retry)
	}
	st := limitStatus(t, c)
	if st.StorageBytes == nil || *st.StorageBytes <= 1 || st.StorageMeasuredAt == nil {
		t.Fatalf("status storage: %+v", st)
	}
	// Permissions: a namespace admin can read the limits but not change them.
	_, nsAdmin := newKey(t, ns, api.RoleAdmin)
	if code, _ := call(t, "GET", "/api/v1/namespaces/"+ns+"/limits", nsAdmin, nil); code != 200 {
		t.Fatalf("namespace admin read: %d", code)
	}
	if code, _ := call(t, "PUT", "/api/v1/namespaces/"+ns+"/limits", nsAdmin, api.NamespaceLimits{}); code != 403 {
		t.Fatalf("namespace admin change: want 403, got %d", code)
	}
	if code, _ := call(t, "POST", "/api/v1/namespaces/"+ns+"/limits/recount", nsAdmin, struct{}{}); code != 403 {
		t.Fatalf("namespace admin recount: want 403, got %d", code)
	}
	_, reader := newKey(t, ns, api.RoleClient)
	if code, _ := call(t, "PUT", "/api/v1/namespaces/"+ns+"/limits", reader, api.NamespaceLimits{}); code != 403 {
		t.Fatalf("client-role change: want 403, got %d", code)
	}
	for name, body := range map[string]string{
		"zero rate":          `{"max_start_rate":0}`,
		"burst without rate": `{"start_burst":5}`,
		"negative open":      `{"max_open_runs":-1}`,
		"negative storage":   `{"max_storage_bytes":-5}`,
	} {
		var raw json.RawMessage = []byte(body)
		if code, b := call(t, "PUT", "/api/v1/namespaces/"+ns+"/limits", adminKey, raw); code != 400 {
			t.Errorf("%s: want 400, got %d %s", name, code, b)
		}
	}
	setLimits(t, c, api.NamespaceLimits{})
	if code, _ := rawStart(t, ns, "d", ""); code != 200 {
		t.Fatal("after clearing the storage limit")
	}
	// Recount (global admin) is a no-op when there is no drift.
	rc, err := c.RecountOpenRuns(bg)
	if want := checkNoDrift(t, ns); err != nil || rc.Before != rc.After || rc.After != want || want < 3 {
		t.Fatalf("recount: %+v %v", rc, err)
	}
}

// NL7: the counter stays exact through bulk terminate and namespace deletion, and
// deletion removes the namespace's counter and bucket rows.
func TestNL7_CounterThroughBulkAndDeletion(t *testing.T) {
	c, ns := limitsNS(t, time.Minute)
	rate := 1000.0
	setLimits(t, c, api.NamespaceLimits{MaxStartRate: &rate, MaxOpenRuns: i64(1000)})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				if _, err := c.StartWorkflow(bg, sutra.StartOptions{ID: fmt.Sprintf("b%d-%d", g, i), Queue: "nobody"}, "SleepWF", map[string]int{"sleep_ms": 600000}); err != nil {
					t.Errorf("start: %v", err)
				}
			}
		}(g)
	}
	wg.Wait()
	if n := checkNoDrift(t, ns); n != 200 {
		t.Fatalf("want 200 open, got %d", n)
	}
	res, err := c.StartBulkOperation(bg, api.CreateBulkOperationRequest{Action: "terminate", Filter: &api.RunFilter{Statuses: []string{api.StatusRunning}},
		ExpectedCount: intp(200), Reason: "test", RequestID: "bulk-1"})
	if err != nil {
		t.Fatal(err)
	}
	waitBulk(t, c, res.Operation.ID, 60*time.Second)
	if n := checkNoDrift(t, ns); n != 0 {
		t.Fatalf("after bulk terminate: %d open", n)
	}
	allowImmediateDeletion(t, ns)
	if code, b := call(t, "DELETE", "/api/v1/namespaces/"+ns, adminKey, map[string]string{"confirm": ns}); code != 202 {
		t.Fatalf("delete: %d %s", code, b)
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		var done bool
		if db.QueryRow(bg, "SELECT deleted_at IS NOT NULL FROM namespaces WHERE name=$1", ns).Scan(&done) == nil && done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("namespace deletion did not finish")
		}
		time.Sleep(300 * time.Millisecond)
	}
	for _, tbl := range []string{"namespace_open_runs", "namespace_start_buckets"} {
		var n int
		if err := db.QueryRow(bg, "SELECT count(*) FROM "+tbl+" WHERE ns=$1", ns).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s rows left after deletion: %d %v", tbl, n, err)
		}
	}
}

// NL8: no drift anywhere: the whole e2e database (every namespace other tests used).
func TestNL8_NoDriftAnywhere(t *testing.T) {
	rows, err := db.Query(bg, `SELECT coalesce(c.ns, r.ns), coalesce(c.n, 0), coalesce(r.n, 0)
		FROM (SELECT ns, sum(n)::bigint AS n FROM namespace_open_runs GROUP BY ns) c
		FULL JOIN (SELECT ns, count(*) AS n FROM runs WHERE status IN ('RUNNING', 'QUEUED') GROUP BY ns) r ON r.ns = c.ns
		WHERE coalesce(c.n, 0) <> coalesce(r.n, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var ns string
		var counted, real int64
		rows.Scan(&ns, &counted, &real) //nolint:errcheck
		t.Errorf("namespace %s: counter %d, runs table %d", ns, counted, real)
	}
}
