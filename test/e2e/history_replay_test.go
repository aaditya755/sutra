//go:build e2e

// Workflow replay checker (docs/guides/replay-testing.md): history export of open,
// closed, continued-as-new and archived runs, and replay of those histories against
// the same code (pass) and changed code (fails, naming the first mismatch).
package e2e

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
	"github.com/debrajrout/sutra/sdk/api"
)

// The workflow code below is a copy of test/e2e/worker (same names, same steps), as a
// service's replay test would register its own workflow functions.

type rpStepIn struct {
	Step     string `json:"step"`
	SleepMS  int    `json:"sleep_ms"`
	NoLedger bool   `json:"no_ledger"`
}

func rpVersionSame(ctx sutra.Context, _ struct{}) (string, error) {
	if _, err := sutra.ExecuteActivity[string](ctx, "Step", rpStepIn{Step: "a"}, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(ctx); err != nil {
		return "", err
	}
	var s string
	sutra.GetSignalChannel(ctx, "go").Receive(ctx, &s)
	return "done:" + s, nil
}

// Changed without GetVersion: a timer before the activity.
func rpVersionChanged(ctx sutra.Context, _ struct{}) (string, error) {
	sutra.Sleep(ctx, time.Millisecond) //nolint:errcheck
	return rpVersionSame(ctx, struct{}{})
}

// The same change behind GetVersion: old runs keep the old path, so it replays.
func rpVersionGuarded(ctx sutra.Context, _ struct{}) (string, error) {
	if sutra.GetVersion(ctx, "add-sleep", sutra.DefaultVersion, 1) == 1 {
		sutra.Sleep(ctx, time.Millisecond) //nolint:errcheck
	}
	return rpVersionSame(ctx, struct{}{})
}

type rpThreeIn struct {
	SleepMS  int  `json:"sleep_ms"`
	NoLedger bool `json:"no_ledger"`
}

func rpThreeStep(steps ...string) func(sutra.Context, rpThreeIn) ([]string, error) {
	return func(ctx sutra.Context, in rpThreeIn) ([]string, error) {
		opts := sutra.ActivityOptions{StartToClose: 30 * time.Second,
			RetryPolicy: &sutra.RetryPolicy{InitialInterval: 200 * time.Millisecond, MaxInterval: 2 * time.Second}}
		var out []string
		for _, s := range steps {
			w, err := sutra.ExecuteActivity[string](ctx, "Step", rpStepIn{Step: s, SleepMS: in.SleepMS, NoLedger: in.NoLedger}, opts).Get(ctx)
			if err != nil {
				return nil, err
			}
			out = append(out, w)
		}
		return out, nil
	}
}

type rpCounterIn struct {
	N     int `json:"n"`
	Max   int `json:"max"`
	Total int `json:"total"`
}

func rpCounter(ctx sutra.Context, in rpCounterIn) (rpCounterIn, error) {
	sutra.ExecuteActivity[string](ctx, "Step", rpStepIn{Step: fmt.Sprint("n", in.N), SleepMS: 200}, sutra.ActivityOptions{StartToClose: 10 * time.Second}).Get(ctx) //nolint:errcheck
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

func replayers() (same, changed, guarded *sutra.Replayer) {
	same, changed, guarded = sutra.NewReplayer(), sutra.NewReplayer(), sutra.NewReplayer()
	sutra.RegisterWorkflow(same, "VersionWF", rpVersionSame)
	sutra.RegisterWorkflow(changed, "VersionWF", rpVersionChanged)
	sutra.RegisterWorkflow(guarded, "VersionWF", rpVersionGuarded)
	sutra.RegisterWorkflow(same, "ThreeStep", rpThreeStep("a", "b", "c"))
	sutra.RegisterWorkflow(changed, "ThreeStep", rpThreeStep("a", "b")) // the last step was removed
	sutra.RegisterWorkflow(guarded, "ThreeStep", rpThreeStep("a", "b", "c"))
	sutra.RegisterWorkflow(same, "CounterWF", rpCounter)
	return
}

func wantReplayError(t *testing.T, err error, kind, contains string) {
	t.Helper()
	var re *sutra.ReplayError
	if !errors.As(err, &re) {
		t.Fatalf("want a *ReplayError (%s), got %v", kind, err)
	}
	if re.Kind != kind || !strings.Contains(re.Error(), contains) {
		t.Fatalf("want kind %s containing %q, got kind %s: %s", kind, contains, re.Kind, re.Error())
	}
}

// RP1: an open run (waiting for a signal) and then the same run closed.
func TestRP1_ExportAndReplayOpenAndClosed(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "rp1")
	id := uniq(t)
	run := start(t, q, id, "VersionWF", struct{}{})
	same, changed, guarded := replayers()

	// Open: wait until the activity is done and the run waits for "go".
	var doc *api.HistoryDocument
	deadline := time.Now().Add(20 * time.Second)
	for {
		var err error
		doc, err = client.ExportHistory(bg, id, "")
		if err != nil {
			t.Fatal(err)
		}
		if doc.Run.TaskCount >= 2 && len(doc.Steps) == 1 && doc.Steps[0].Status == api.StepCompleted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run did not reach the signal wait: %+v", doc.Run)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if doc.Format != api.HistoryFormat || doc.Version != api.HistoryFormatVersion || doc.Source != api.HistorySourceLive || doc.Run.Status != api.StatusRunning {
		t.Fatalf("open export header: %s v%d %s %s", doc.Format, doc.Version, doc.Source, doc.Run.Status)
	}
	if err := same.ReplayHistory(doc); err != nil {
		t.Fatalf("same code, open run: %v", err)
	}
	if err := guarded.ReplayHistory(doc); err != nil {
		t.Fatalf("GetVersion-guarded change, open run: %v", err)
	}
	wantReplayError(t, changed.ReplayHistory(doc), sutra.ReplayMismatch, `step 1: journal has activity "Step" but code now calls timer`)

	// Closed.
	if err := client.SignalWorkflow(bg, id, "go", "x"); err != nil {
		t.Fatal(err)
	}
	var out string
	if err := result(t, run, &out, 30*time.Second); err != nil || out != "done:x" {
		t.Fatalf("result %q %v", out, err)
	}
	closed, err := client.ExportHistory(bg, id, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if closed.Run.Status != api.StatusCompleted || len(closed.Signals) != 1 {
		t.Fatalf("closed export: %s signals=%d", closed.Run.Status, len(closed.Signals))
	}
	if err := same.ReplayHistory(closed); err != nil {
		t.Fatalf("same code, closed run: %v", err)
	}
	if err := guarded.ReplayHistory(closed); err != nil {
		t.Fatalf("GetVersion-guarded change, closed run: %v", err)
	}
	wantReplayError(t, changed.ReplayHistory(closed), sutra.ReplayMismatch, "step 1")

	// A type the replayer does not know is reported, not skipped.
	wantReplayError(t, sutra.NewReplayer().ReplayHistory(closed), sutra.ReplayUnknownType, "VersionWF")

	// Unknown run: 404.
	if _, err := client.ExportHistory(bg, "no-such-"+id, ""); !sutra.IsNotFound(err) {
		t.Fatalf("missing run: want not found, got %v", err)
	}
}

// RP2: a run that continued as new replays as "continued as new"; the next run replays too.
func TestRP2_ReplayContinueAsNew(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "rp2")
	id := uniq(t)
	first := start(t, q, id, "CounterWF", rpCounterIn{Max: 1})
	firstRunID := first.RunID // Get follows the chain and moves RunID to the last run
	var out rpCounterIn
	if err := result(t, first, &out, 30*time.Second); err != nil || out.N != 1 {
		t.Fatalf("result %+v %v", out, err)
	}
	same, _, _ := replayers()
	can, err := client.ExportHistory(bg, id, firstRunID)
	if err != nil {
		t.Fatal(err)
	}
	if can.Run.Status != api.StatusContinuedAsNew {
		t.Fatalf("first run status %s", can.Run.Status)
	}
	if err := same.ReplayHistory(can); err != nil {
		t.Fatalf("continued-as-new run: %v", err)
	}
	last, err := client.ExportHistory(bg, id, "")
	if err != nil || last.Run.RunID == firstRunID || last.Run.Status != api.StatusCompleted {
		t.Fatalf("latest run: %+v %v", last.Run, err)
	}
	if err := same.ReplayHistory(last); err != nil {
		t.Fatalf("last run of the chain: %v", err)
	}
}

// RP3: an archived run (rows gone from Postgres) is exported from GCS, matches the live
// export, and replays.
func TestRP3_ExportArchivedRun(t *testing.T) {
	ns := fmt.Sprintf("rp-arch-%d", time.Now().UnixNano()%10_000_000_000)
	if code, b := call(t, "PUT", "/api/v1/namespaces/"+ns, adminKey, api.Namespace{RetentionDays: 1}); code != 200 {
		t.Fatalf("set retention: %d %s", code, b)
	}
	nc, err := sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey, Namespace: ns})
	if err != nil {
		t.Fatal(err)
	}
	q := uniq(t)
	startWorker(t, q, "rp3", "SUTRA_NAMESPACE="+ns)
	id := uniq(t)
	run, err := nc.StartWorkflow(bg, sutra.StartOptions{ID: id, Queue: q}, "ThreeStep", rpThreeIn{NoLedger: true})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	if err := result(t, run, &out, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	live, err := nc.ExportHistory(bg, id, run.RunID)
	if err != nil || live.Source != api.HistorySourceLive {
		t.Fatalf("live export: %v", err)
	}
	if _, err := db.Exec(bg, `UPDATE runs SET closed_at = now() - interval '2 days' WHERE run_id = $1`, run.RunID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		var gone bool
		if err := db.QueryRow(bg, `SELECT EXISTS (SELECT 1 FROM archived_runs WHERE run_id = $1) AND NOT EXISTS (SELECT 1 FROM runs WHERE run_id = $1)`, run.RunID).Scan(&gone); err != nil {
			t.Fatal(err)
		}
		if gone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run was not archived")
		}
		time.Sleep(500 * time.Millisecond)
	}
	arch, err := nc.ExportHistory(bg, id, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if arch.Source != api.HistorySourceArchive || arch.Run.Status != api.StatusCompleted || len(arch.Steps) != len(live.Steps) {
		t.Fatalf("archived export: source %s status %s steps %d (live %d)", arch.Source, arch.Run.Status, len(arch.Steps), len(live.Steps))
	}
	for i := range arch.Steps {
		a, l := arch.Steps[i], live.Steps[i]
		if a.Seq != l.Seq || a.Kind != l.Kind || a.Name != l.Name || a.Status != l.Status || string(a.Output) != string(l.Output) {
			t.Fatalf("step %d differs: archived %+v live %+v", i, a, l)
		}
	}
	same, changed, _ := replayers()
	if err := same.ReplayHistory(arch); err != nil {
		t.Fatalf("archived, same code: %v", err)
	}
	wantReplayError(t, changed.ReplayHistory(arch), sutra.ReplayMissingStep, `step 3: journal has activity "Step" but code did not call it`)
	// Without a run id the archived run is found too (no live run left).
	if latest, err := nc.ExportHistory(bg, id, ""); err != nil || latest.Run.RunID != run.RunID {
		t.Fatalf("archived without run id: %v", err)
	}
}

// RP4: download recent histories by search filter into a folder and replay the folder,
// as a service's CI would (docs/guides/replay-testing.md).
func TestRP4_DownloadAndReplayDir(t *testing.T) {
	q := uniq(t)
	startWorker(t, q, "rp4")
	prefix := uniq(t)
	for i := 0; i < 4; i++ {
		r := start(t, q, fmt.Sprintf("%s-%d", prefix, i), "ThreeStep", rpThreeIn{NoLedger: true})
		var out []string
		if err := result(t, r, &out, 30*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	res, err := sutra.DownloadHistories(bg, client, sutra.DownloadOptions{Dir: dir, PerType: 3,
		Search: sutra.ListOptions{WorkflowType: "ThreeStep", SearchOptions: sutra.SearchOptions{IDPrefix: prefix}}})
	if err != nil {
		t.Fatal(err)
	}
	files, _ := sutra.HistoryFiles(dir)
	if len(files) != 3 {
		t.Fatalf("want 3 histories (PerType), got %d: %+v", len(files), res)
	}
	same, changed, _ := replayers()
	if err := same.ReplayHistoryDir(dir); err != nil {
		t.Fatalf("same code: %v", err)
	}
	err = changed.ReplayHistoryDir(dir)
	var re *sutra.ReplayError
	if !errors.As(err, &re) || re.File == "" || filepath.Dir(re.File) != filepath.Dir(files[0]) {
		t.Fatalf("changed code must fail and name the file: %v", err)
	}
	// A broken file is a clear error, not a pass.
	if err := os.WriteFile(filepath.Join(dir, "ThreeStep", "broken.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantReplayError(t, same.ReplayHistoryDir(dir), sutra.ReplayBadHistory, "broken.json")
}
