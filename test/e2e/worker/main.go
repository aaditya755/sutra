// Command worker is the test worker used by the end-to-end tests. The tests run
// it as a separate process so they can kill (SIGKILL), freeze (SIGSTOP) or
// stop it gracefully (SIGTERM) in the middle of work.
//
// Every activity writes a row to the e2e_ledger table, so tests can check
// exactly what ran, how many times, on which worker.
//
// Env: SUTRA_URL, LEDGER_DB, QUEUE, WORKER_NAME, VARIANT (for the non-determinism test),
// SHUTDOWN_GRACE, STICKY_CACHE (0 = sticky off), STAGE_OVER (staging threshold bytes),
// OTEL_EXPORTER_OTLP_ENDPOINT (send spans).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	sutra "github.com/debrajrout/sutra/sdk"
)

var (
	ledger *pgxpool.Pool
	name   = env("WORKER_NAME", "w")
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// record writes a ledger row, retrying for up to 60s (the ledger shares the
// Postgres that some tests restart).
func record(ctx context.Context, wid, step string, attempt int, note string) {
	if ledger == nil {
		return
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		_, err := ledger.Exec(context.WithoutCancel(ctx), `INSERT INTO e2e_ledger (workflow_id, step, attempt, worker, note) VALUES ($1,$2,$3,$4,$5)`,
			wid, step, attempt, name, note)
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			slog.Error("ledger write failed", "error", err)
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// ---- activities ----

type StepIn struct {
	Step     string `json:"step"`
	SleepMS  int    `json:"sleep_ms"`
	NoLedger bool   `json:"no_ledger"` // load tests: skip the ledger so it doesn't skew numbers
}

// Step records itself, sleeps, and returns which worker ran it.
func Step(ctx context.Context, in StepIn) (string, error) {
	info := sutra.GetActivityInfo(ctx)
	if !in.NoLedger {
		record(ctx, info.WorkflowID, in.Step, info.Attempt, "start")
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(time.Duration(in.SleepMS) * time.Millisecond):
	}
	if !in.NoLedger {
		record(ctx, info.WorkflowID, in.Step, info.Attempt, "done")
	}
	return name, nil
}

type LongIn struct {
	Seconds int  `json:"seconds"`
	NoBeat  bool `json:"no_beat"` // never heartbeat (to test heartbeat timeout)
}

// Long works for Seconds, heartbeating progress every 200ms; resumes from the last progress.
func Long(ctx context.Context, in LongIn) (string, error) {
	info := sutra.GetActivityInfo(ctx)
	var done int
	sutra.HeartbeatDetails(ctx, &done)
	record(ctx, info.WorkflowID, "long", info.Attempt, fmt.Sprintf("start from %d", done))
	ticks := in.Seconds * 5
	for done < ticks {
		select {
		case <-ctx.Done():
			record(ctx, info.WorkflowID, "long", info.Attempt, "canceled")
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		done++
		if !in.NoBeat {
			sutra.RecordHeartbeat(ctx, done)
		}
	}
	record(ctx, info.WorkflowID, "long", info.Attempt, "done")
	return name, nil
}

type FailIn struct {
	Type         string `json:"type"`
	NonRetryable bool   `json:"non_retryable"`
}

func Fail(ctx context.Context, in FailIn) (string, error) {
	info := sutra.GetActivityInfo(ctx)
	record(ctx, info.WorkflowID, "fail", info.Attempt, in.Type)
	if in.NonRetryable {
		return "", sutra.NewNonRetryableError(in.Type, "always fails")
	}
	return "", sutra.NewError(in.Type, "always fails")
}

// ---- workflows ----

type ThreeIn struct {
	SleepMS  int  `json:"sleep_ms"`
	NoLedger bool `json:"no_ledger"`
}

// ThreeStep runs three activities in a row and returns the workers that ran them.
func ThreeStep(ctx sutra.Context, in ThreeIn) ([]string, error) {
	opts := sutra.ActivityOptions{StartToClose: 30 * time.Second,
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: 200 * time.Millisecond, MaxInterval: 2 * time.Second}}
	var out []string
	for _, s := range []string{"a", "b", "c"} {
		w, err := sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: s, SleepMS: in.SleepMS, NoLedger: in.NoLedger}, opts).Get(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
}

type LongWFIn struct {
	TotalMS       int    `json:"total_ms"`
	ActivityQueue string `json:"activity_queue"`
	Seconds       int    `json:"seconds"`
	HBTimeout     int    `json:"hb_timeout_ms"`
	NoBeat        bool   `json:"no_beat"`
	MaxTries      int    `json:"max_tries"`
}

func LongWF(ctx sutra.Context, in LongWFIn) (string, error) {
	return sutra.ExecuteActivity[string](ctx, "Long", LongIn{Seconds: in.Seconds, NoBeat: in.NoBeat}, sutra.ActivityOptions{
		Queue: in.ActivityQueue, ScheduleToClose: time.Duration(in.TotalMS) * time.Millisecond, StartToClose: 2 * time.Minute, HeartbeatTimeout: time.Duration(in.HBTimeout) * time.Millisecond,
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: 100 * time.Millisecond, MaxAttempts: in.MaxTries},
	}).Get(ctx)
}

type TimeoutIn struct {
	SleepMS int `json:"sleep_ms"`
	STCMS   int `json:"stc_ms"`
	Tries   int `json:"tries"`
}

func TimeoutWF(ctx sutra.Context, in TimeoutIn) (string, error) {
	return sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: "slow", SleepMS: in.SleepMS}, sutra.ActivityOptions{
		StartToClose: time.Duration(in.STCMS) * time.Millisecond,
		RetryPolicy:  &sutra.RetryPolicy{InitialInterval: 100 * time.Millisecond, MaxAttempts: in.Tries},
	}).Get(ctx)
}

func FailWF(ctx sutra.Context, in FailIn) (string, error) {
	return sutra.ExecuteActivity[string](ctx, "Fail", in, sutra.ActivityOptions{StartToClose: 10 * time.Second,
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: 100 * time.Millisecond, MaxAttempts: 3}}).Get(ctx)
}

type SleepIn struct {
	SleepMS  int  `json:"sleep_ms"`
	NoLedger bool `json:"no_ledger"`
}

func SleepWF(ctx sutra.Context, in SleepIn) (string, error) {
	sutra.Sleep(ctx, time.Duration(in.SleepMS)*time.Millisecond)
	return sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: "after-sleep", NoLedger: in.NoLedger}, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(ctx)
}

type SignalIn struct {
	Count int `json:"count"`
}

// SignalWF receives Count "item" signals and returns them in the order received.
func SignalWF(ctx sutra.Context, in SignalIn) ([]int, error) {
	ch := sutra.GetSignalChannel(ctx, "item")
	var got []int
	for range in.Count {
		var v int
		ch.Receive(ctx, &v)
		got = append(got, v)
	}
	return got, nil
}

// WebhookIn mirrors import-service's webhook workflow: an init step, then a POST
// that keeps failing and retries (by default forever, like Temporal's unlimited policy).
type WebhookIn struct {
	InitialMS int    `json:"initial_ms"`
	MaxMS     int    `json:"max_ms"`
	MaxTries  int    `json:"max_tries"`
	Queue     string `json:"queue"` // "" = the workflow's queue
}

func WebhookWF(ctx sutra.Context, in WebhookIn) (string, error) {
	if _, err := sutra.ExecuteActivity[string](ctx, "InitWebhook", StepIn{Step: "init-webhook"}, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(ctx); err != nil {
		return "", err
	}
	return sutra.ExecuteActivity[string](ctx, "PostWebhookData", FailIn{Type: "WebhookDown"}, sutra.ActivityOptions{
		Queue: in.Queue, StartToClose: 10 * time.Second,
		RetryPolicy: &sutra.RetryPolicy{InitialInterval: time.Duration(in.InitialMS) * time.Millisecond, BackoffCoefficient: 2,
			MaxInterval: time.Duration(in.MaxMS) * time.Millisecond, MaxAttempts: in.MaxTries},
	}).Get(ctx)
}

// PanicTwiceWF panics in its first two workflow-task attempts, then works.
func PanicTwiceWF(ctx sutra.Context, _ struct{}) (string, error) {
	if info := sutra.GetWorkflowInfo(ctx); info.TaskAttempt <= 2 {
		panic(fmt.Sprintf("boom on task attempt %d", info.TaskAttempt))
	}
	return "survived", nil
}

// ReportWF is a scheduled report: it records which fire time it processes
// (GetWorkflowInfo.ScheduledFor), works for SleepMS, and returns the time.
func ReportWF(ctx sutra.Context, in SleepIn) (string, error) {
	info := sutra.GetWorkflowInfo(ctx)
	if info.ScheduledFor == nil {
		return "", sutra.NewNonRetryableError("NoScheduledFor", "run has no scheduled_for")
	}
	day := info.ScheduledFor.UTC().Format(time.RFC3339)
	if _, err := sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: "report " + day, SleepMS: in.SleepMS},
		sutra.ActivityOptions{StartToClose: time.Minute}).Get(ctx); err != nil {
		return "", err
	}
	return day, nil
}

// LoopWF continues as new forever: each run sleeps SleepMS, then continues.
// Used to test that the execution timeout spans continue-as-new runs.
func LoopWF(ctx sutra.Context, in SleepIn) (string, error) {
	sutra.Sleep(ctx, time.Duration(in.SleepMS)*time.Millisecond) //nolint:errcheck
	return "", sutra.NewContinueAsNewError(ctx, in)
}

type TimeoutParentIn struct {
	ChildID      string `json:"child_id"`
	ChildSleepMS int    `json:"child_sleep_ms"`
	ChildRunTOms int    `json:"child_run_timeout_ms"`
}

// TimeoutParentWF starts a sleeping child with a run timeout and reports how the child ended.
func TimeoutParentWF(ctx sutra.Context, in TimeoutParentIn) (string, error) {
	_, err := sutra.ExecuteChildWorkflow[string](ctx, sutra.ChildOptions{ID: in.ChildID,
		RunTimeout: time.Duration(in.ChildRunTOms) * time.Millisecond}, "SleepWF", SleepIn{SleepMS: in.ChildSleepMS}).Get(ctx)
	if err != nil {
		return "child failed: " + err.Error(), nil
	}
	return "child completed", nil
}

// FanOutIn: start Count activities at once (one workflow task schedules them all).
// Every Every-th activity goes to Queue2 (if set), to test fan-out across queues.
type FanOutIn struct {
	Count   int    `json:"count"`
	Pad     int    `json:"pad"` // bytes added to each activity input (over the inline limit = stored in GCS)
	SleepMS int    `json:"sleep_ms"`
	Queue2  string `json:"queue2"`
	Every   int    `json:"every"`
	Timer   bool   `json:"timer"` // also start a timer in the same workflow task
}

// FanOutWF schedules Count activities in one workflow task, then waits for all of them.
// It returns the number of distinct results, which must equal Count.
func FanOutWF(ctx sutra.Context, in FanOutIn) (int, error) {
	futures := make([]sutra.Future[string], in.Count)
	for i := range in.Count {
		opts := sutra.ActivityOptions{StartToClose: time.Minute, RetryPolicy: &sutra.RetryPolicy{InitialInterval: 100 * time.Millisecond}}
		if in.Queue2 != "" && in.Every > 0 && i%in.Every == 0 {
			opts.Queue = in.Queue2
		}
		futures[i] = sutra.ExecuteActivity[string](ctx, "Echo", fanOutItem(i, in.Pad), opts)
	}
	var timer sutra.Future[struct{}]
	if in.Timer {
		timer = sutra.NewTimer(ctx, 200*time.Millisecond)
	}
	seen := map[string]bool{}
	for i, f := range futures {
		v, err := f.Get(ctx)
		if err != nil {
			return 0, err
		}
		if v != fanOutItem(i, in.Pad) {
			return 0, sutra.NewNonRetryableError("WrongResult", "activity %d returned %q", i, v)
		}
		seen[fmt.Sprintf("item-%d", i)] = true
	}
	if in.Timer {
		if _, err := timer.Get(ctx); err != nil {
			return 0, err
		}
	}
	return len(seen), nil
}

func fanOutItem(i, pad int) string { return fmt.Sprintf("item-%d", i) + strings.Repeat("x", pad) }

type ParallelLongIn struct {
	Count     int `json:"count"`
	Seconds   int `json:"seconds"`
	HBTimeout int `json:"hb_timeout_ms"`
}

// ParallelLongWF runs Count heartbeating activities at once (to test many leases
// expiring together when a worker dies).
func ParallelLongWF(ctx sutra.Context, in ParallelLongIn) (int, error) {
	futures := make([]sutra.Future[string], in.Count)
	for i := range in.Count {
		futures[i] = sutra.ExecuteActivity[string](ctx, "Long", LongIn{Seconds: in.Seconds}, sutra.ActivityOptions{
			StartToClose: 10 * time.Minute, HeartbeatTimeout: time.Duration(in.HBTimeout) * time.Millisecond,
			RetryPolicy: &sutra.RetryPolicy{InitialInterval: 100 * time.Millisecond}})
	}
	for _, f := range futures {
		if _, err := f.Get(ctx); err != nil {
			return 0, err
		}
	}
	return in.Count, nil
}

// VersionWF: variant "b" adds a Sleep before the activity, which does not match runs started by variant "a".
func VersionWF(ctx sutra.Context, _ struct{}) (string, error) {
	opts := sutra.ActivityOptions{StartToClose: 10 * time.Second}
	switch env("VARIANT", "a") {
	case "b":
		sutra.Sleep(ctx, time.Millisecond) // new code adds a step before the activity: incompatible
	case "c":
		// The same change done safely with GetVersion: old runs keep the old path.
		if sutra.GetVersion(ctx, "add-sleep", sutra.DefaultVersion, 1) == 1 {
			sutra.Sleep(ctx, time.Millisecond) //nolint:errcheck
		}
	}
	if _, err := sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: "a"}, opts).Get(ctx); err != nil {
		return "", err
	}
	var s string
	sutra.GetSignalChannel(ctx, "go").Receive(ctx, &s)
	return "done:" + s, nil
}

// SlowTaskWF blocks inside workflow code (only for the test that kills a worker mid workflow task).
func SlowTaskWF(ctx sutra.Context, in SleepIn) (string, error) {
	if info := sutra.GetWorkflowInfo(ctx); info.TaskNumber == 1 && info.TaskAttempt == 1 {
		time.Sleep(time.Duration(in.SleepMS) * time.Millisecond) // deliberately breaks the rules to hold the task
	}
	return sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: "x"}, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(ctx)
}

// ---- Phase 2 workflows ----

// ParallelWF runs two branches whose activities finish in the opposite order to
// how they were started; replay must still match.
func ParallelWF(ctx sutra.Context, in ThreeIn) ([]string, error) {
	opts := sutra.ActivityOptions{StartToClose: 30 * time.Second}
	var order []string
	done := 0
	branch := func(name string, firstMS int) {
		sutra.Go(ctx, func(ctx sutra.Context) {
			sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: name + "1", SleepMS: firstMS, NoLedger: true}, opts).Get(ctx) //nolint:errcheck
			order = append(order, name+"1")
			sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: name + "2", SleepMS: 10, NoLedger: true}, opts).Get(ctx) //nolint:errcheck
			order = append(order, name+"2")
			done++
		})
	}
	branch("slow", 1200)
	branch("fast", 50)
	sutra.Await(ctx, func() bool { return done == 2 })
	return order, nil
}

// PauseWF is the import-service pattern: run a long activity, and on a "pause" signal
// cancel it; on "resume" start it again (it continues from its heartbeat progress).
func PauseWF(ctx sutra.Context, in LongWFIn) (string, error) {
	pauseCh := sutra.GetSignalChannel(ctx, "pause")
	resumeCh := sutra.GetSignalChannel(ctx, "resume")
	opts := sutra.ActivityOptions{StartToClose: time.Minute, HeartbeatTimeout: time.Duration(in.HBTimeout) * time.Millisecond}
	for {
		actCtx, cancel := sutra.WithCancel(ctx)
		f := sutra.ExecuteActivity[string](actCtx, "Long", LongIn{Seconds: in.Seconds}, opts)
		var result string
		var err error
		paused := false
		sutra.NewSelector(ctx).
			AddFuture(f, func() { result, err = f.Get(ctx) }).
			AddReceive(pauseCh, func(ch sutra.SignalChannel) { ch.Receive(ctx, nil); paused = true }).
			Select(ctx)
		if !paused {
			cancel()
			return result, err
		}
		cancel()
		if _, err := f.Get(ctx); !sutra.IsCanceled(err) {
			return "", fmt.Errorf("expected canceled, got %v", err)
		}
		sutra.SetState(ctx, "paused")
		resumeCh.Receive(ctx, nil)
		sutra.SetState(ctx, "running")
	}
}

// TimerRaceWF waits for a "go" signal or a 1h timer, whichever comes first.
func TimerRaceWF(ctx sutra.Context, _ struct{}) (string, error) {
	tctx, cancel := sutra.WithCancel(ctx)
	timer := sutra.NewTimer(tctx, time.Hour)
	out := ""
	sutra.NewSelector(ctx).
		AddFuture(timer, func() { out = "timer" }).
		AddReceive(sutra.GetSignalChannel(ctx, "go"), func(ch sutra.SignalChannel) { ch.Receive(ctx, nil); out = "signal" }).
		Select(ctx)
	cancel()
	return out, nil
}

type ParentIn struct {
	ChildID   string `json:"child_id"`
	ChildType string `json:"child_type"`
	Policy    string `json:"policy"`
	ChildIn   any    `json:"child_in"`
}

func ParentWF(ctx sutra.Context, in ParentIn) (any, error) {
	var out any
	out, err := sutra.ExecuteChildWorkflow[any](ctx, sutra.ChildOptions{ID: in.ChildID, ParentClosePolicy: in.Policy}, in.ChildType, in.ChildIn).Get(ctx)
	return out, err
}

// CancelableWF runs a long activity; when asked to cancel it runs a cleanup step and closes as CANCELED.
func CancelableWF(ctx sutra.Context, in LongWFIn) (string, error) {
	_, err := sutra.ExecuteActivity[string](ctx, "Long", LongIn{Seconds: in.Seconds}, sutra.ActivityOptions{
		StartToClose: time.Minute, HeartbeatTimeout: time.Duration(in.HBTimeout) * time.Millisecond}).Get(ctx)
	if sutra.IsCanceled(err) {
		dctx := sutra.NewDisconnectedContext(ctx)
		sutra.ExecuteActivity[string](dctx, "Step", StepIn{Step: "cleanup"}, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(dctx) //nolint:errcheck
		return "", err
	}
	return "finished", err
}

// CounterWF continues as new until n reaches Max, collecting "add" signals on the way.
type CounterIn struct {
	N     int `json:"n"`
	Max   int `json:"max"`
	Total int `json:"total"`
}

func CounterWF(ctx sutra.Context, in CounterIn) (CounterIn, error) {
	sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: fmt.Sprint("n", in.N), SleepMS: 200}, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(ctx) //nolint:errcheck
	var v int
	for sutra.GetSignalChannel(ctx, "add").ReceiveAsync(&v) {
		in.Total += v
	}
	if in.N < in.Max {
		in.N++
		return in, sutra.NewContinueAsNewError(ctx, in)
	}
	return in, nil
}

// TagsWF sets tags and state, then waits for "done".
func TagsWF(ctx sutra.Context, in map[string]string) (string, error) {
	tags := map[string]any{}
	for k, v := range in {
		tags[k] = v
	}
	sutra.SetTags(ctx, tags)
	sutra.SetState(ctx, map[string]int{"progress": 42})
	sutra.GetSignalChannel(ctx, "done").Receive(ctx, nil)
	sutra.SetTags(ctx, map[string]any{"stage": "finished"})
	return "ok", nil
}

// SlowCodeWF holds its first workflow task for SleepMS of real time (longer than the lease).
func SlowCodeWF(ctx sutra.Context, in SleepIn) (int, error) {
	info := sutra.GetWorkflowInfo(ctx)
	if info.TaskNumber == 1 {
		time.Sleep(time.Duration(in.SleepMS) * time.Millisecond)
	}
	sutra.ExecuteActivity[string](ctx, "Step", StepIn{Step: "after-slow"}, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(ctx) //nolint:errcheck
	return info.TaskAttempt, nil
}

// Echo returns its input (used to move big payloads through activities).
func Echo(ctx context.Context, in string) (string, error) { return in, nil }

// ChainWF runs N activities one after another, then waits for a "go" signal when
// Wait is set (a long history for the sticky worker tests and L20).
func ChainWF(ctx sutra.Context, in ChainIn) (int, error) {
	opts := sutra.ActivityOptions{StartToClose: time.Minute, RetryPolicy: &sutra.RetryPolicy{InitialInterval: 100 * time.Millisecond}}
	total := 0
	for i := range in.N {
		v, err := sutra.ExecuteActivity[string](ctx, "Echo", fmt.Sprintf("c%d-%s", i, strings.Repeat("x", in.Pad)), opts).Get(ctx)
		if err != nil {
			return 0, err
		}
		total += len(v)
		if in.WaitAt > 0 && i+1 == in.WaitAt {
			var x int
			sutra.GetSignalChannel(ctx, "go").Receive(ctx, &x)
			total += x
		}
	}
	if in.ContinueTimes > 0 {
		return 0, sutra.NewContinueAsNewError(ctx, ChainIn{N: in.N, Pad: in.Pad, ContinueTimes: in.ContinueTimes - 1})
	}
	return total, nil
}

type ChainIn struct {
	N             int `json:"n"`
	Pad           int `json:"pad,omitempty"`
	WaitAt        int `json:"wait_at,omitempty"`        // wait for signal "go" after this many steps
	ContinueTimes int `json:"continue_times,omitempty"` // continue-as-new this many times
}

// replay stats per sticky mode, served at HEALTH_ADDR/replay-stats (tests read them).
var replayStats sync.Map // mode -> *[2]atomic.Int64 {tasks, nanos}

func observeReplay(o sutra.WorkflowReplayObservation) {
	v, _ := replayStats.LoadOrStore(o.Sticky, new([2]atomic.Int64))
	p := v.(*[2]atomic.Int64)
	p[0].Add(1)
	p[1].Add(int64(o.Duration))
}

func replayStatsHandler(w http.ResponseWriter, _ *http.Request) {
	out := map[string]map[string]int64{}
	replayStats.Range(func(k, v any) bool {
		p := v.(*[2]atomic.Int64)
		out[k.(string)] = map[string]int64{"tasks": p[0].Load(), "nanos": p[1].Load()}
		return true
	})
	json.NewEncoder(w).Encode(out) //nolint:errcheck
}

// BigWF moves big payloads through input, an activity, a signal and the result.
func BigWF(ctx sutra.Context, in string) (string, error) {
	out, err := sutra.ExecuteActivity[string](ctx, "Echo", in, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(ctx)
	if err != nil {
		return "", err
	}
	var sig string
	sutra.GetSignalChannel(ctx, "big").Receive(ctx, &sig)
	return out + sig, nil
}

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	var err error
	// LEDGER_DB=off: no ledger (e.g. load tests against a shared cluster).
	if l := env("LEDGER_DB", "host=localhost port=5433 user=sutra password=sutra dbname=sutra sslmode=disable"); l != "off" {
		if ledger, err = pgxpool.New(context.Background(), l); err != nil {
			panic(err)
		}
	}
	c, err := sutra.NewClient(sutra.ClientOptions{URL: env("SUTRA_URL", "http://localhost:7233"), Namespace: env("SUTRA_NAMESPACE", "default"),
		APIKey: env("SUTRA_API_KEY", "sutra_local_dev_admin_key")})
	if err != nil {
		panic(err)
	}
	grace, _ := time.ParseDuration(env("SHUTDOWN_GRACE", "1s"))
	// STICKY_CACHE: workflows kept in memory between tasks (0 = sticky off).
	cache, _ := strconv.Atoi(env("STICKY_CACHE", "1000"))
	stageOver, _ := strconv.Atoi(env("STAGE_OVER", "0"))
	stageConc, _ := strconv.Atoi(env("STAGE_CONCURRENCY", "0"))
	// OTEL_EXPORTER_OTLP_ENDPOINT set: send spans (what a service using tracing does).
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" {
		shutdown := setupTracing()
		defer shutdown()
	}
	w := sutra.NewWorker(c, env("QUEUE", "e2e"), sutra.WorkerOptions{Identity: name, ShutdownGrace: grace, MaxConcurrentActivities: 200, MaxConcurrentWorkflowTasks: 50,
		WorkflowTaskHeartbeat: time.Second, StickyCacheSize: cache, StagePayloadsOver: stageOver, StageConcurrency: stageConc, ObserveWorkflowReplay: observeReplay})
	sutra.RegisterWorkflow(w, "ChainWF", ChainWF)
	sutra.RegisterActivity(w, "Step", Step)
	sutra.RegisterActivity(w, "Long", Long)
	sutra.RegisterActivity(w, "Fail", Fail)
	sutra.RegisterWorkflow(w, "ThreeStep", ThreeStep)
	sutra.RegisterWorkflow(w, "LongWF", LongWF)
	sutra.RegisterWorkflow(w, "TimeoutWF", TimeoutWF)
	sutra.RegisterWorkflow(w, "FailWF", FailWF)
	sutra.RegisterWorkflow(w, "SleepWF", SleepWF)
	sutra.RegisterWorkflow(w, "SignalWF", SignalWF)
	sutra.RegisterWorkflow(w, "VersionWF", VersionWF)
	sutra.RegisterWorkflow(w, "SlowTaskWF", SlowTaskWF)
	sutra.RegisterWorkflow(w, "ParallelWF", ParallelWF)
	sutra.RegisterWorkflow(w, "PauseWF", PauseWF)
	sutra.RegisterWorkflow(w, "TimerRaceWF", TimerRaceWF)
	sutra.RegisterWorkflow(w, "ParentWF", ParentWF)
	sutra.RegisterWorkflow(w, "CancelableWF", CancelableWF)
	sutra.RegisterWorkflow(w, "CounterWF", CounterWF)
	sutra.RegisterWorkflow(w, "TagsWF", TagsWF)
	sutra.RegisterWorkflow(w, "SlowCodeWF", SlowCodeWF)
	sutra.RegisterWorkflow(w, "BigWF", BigWF)
	sutra.RegisterActivity(w, "Echo", Echo)
	sutra.RegisterActivity(w, "InitWebhook", Step)
	sutra.RegisterActivity(w, "PostWebhookData", Fail)
	sutra.RegisterWorkflow(w, "WebhookWF", WebhookWF)
	sutra.RegisterWorkflow(w, "PanicTwiceWF", PanicTwiceWF)
	sutra.RegisterWorkflow(w, "ReportWF", ReportWF)
	sutra.RegisterWorkflow(w, "LoopWF", LoopWF)
	sutra.RegisterWorkflow(w, "TimeoutParentWF", TimeoutParentWF)
	sutra.RegisterWorkflow(w, "FanOutWF", FanOutWF)
	sutra.RegisterWorkflow(w, "ParallelLongWF", ParallelLongWF)
	// HEALTH_ADDR: serve the worker's health (what a service would mount at /health/sutra).
	if addr := env("HEALTH_ADDR", ""); addr != "" {
		mux := http.NewServeMux()
		mux.Handle("/health", w.HealthHandler())
		mux.HandleFunc("/replay-stats", replayStatsHandler)
		go http.ListenAndServe(addr, mux) //nolint:errcheck // test helper
	}
	fmt.Println("ready")
	w.Run(sutra.InterruptCh())
}
