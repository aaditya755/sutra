//go:build e2e

// End-to-end tests. They need the Docker stack with e2e settings:
//
//	make e2e      (starts the stack and runs these tests)
//
// Each test uses its own task queue so tests can't steal each other's work.
package e2e

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	sutra "github.com/debrajrout/sutra/sdk"
)

var (
	sutraURL  = getenv("SUTRA_URL", "http://localhost:7233")
	dbURL     = getenv("LEDGER_DB", "host=localhost port=5433 user=sutra password=sutra dbname=sutra sslmode=disable")
	adminKey  = getenv("SUTRA_API_KEY", "sutra_local_dev_admin_key")
	workerBin string
	client    *sutra.Client
	db        *pgxpool.Pool
	repoRoot  string
)

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func TestMain(m *testing.M) {
	_, file, _, _ := runtime.Caller(0)
	repoRoot = filepath.Join(filepath.Dir(file), "..", "..")
	var dir string
	var err error
	workerBin = os.Getenv("SUTRA_E2E_WORKER_BIN")
	if workerBin == "" {
		dir, err = os.MkdirTemp("", "sutra-e2e")
		if err != nil {
			panic(err)
		}
		workerBin = filepath.Join(dir, "worker")
		build := exec.Command("go", "build", "-o", workerBin, "./test/e2e/worker")
		build.Dir, build.Stdout, build.Stderr = repoRoot, os.Stdout, os.Stderr
		if err := build.Run(); err != nil {
			panic("build worker: " + err.Error())
		}
	}
	ctx := context.Background()
	if db, err = pgxpool.New(ctx, dbURL); err != nil {
		panic(err)
	}
	if _, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS e2e_ledger (id bigserial primary key, workflow_id text, step text,
		attempt int, worker text, note text, at timestamptz default clock_timestamp())`); err != nil {
		panic(err)
	}
	if client, err = sutra.NewClient(sutra.ClientOptions{URL: sutraURL, APIKey: adminKey}); err != nil {
		panic(err)
	}
	code := m.Run()
	if dir != "" {
		os.RemoveAll(dir)
	}
	os.Exit(code)
}

// ---- worker processes ----

type proc struct {
	t    *testing.T
	name string
	cmd  *exec.Cmd
	done chan struct{}
}

// startWorker runs the test worker as its own process and waits until it is polling.
func startWorker(t *testing.T, queue, name string, extraEnv ...string) *proc {
	t.Helper()
	cmd := exec.Command(workerBin)
	cmd.Env = append(os.Environ(), "SUTRA_URL="+sutraURL, "LEDGER_DB="+dbURL, "QUEUE="+queue, "WORKER_NAME="+name)
	cmd.Env = append(cmd.Env, extraEnv...)
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = &prefixWriter{prefix: "[" + name + "] "}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &proc{t: t, name: name, cmd: cmd, done: make(chan struct{})}
	ready := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			if sc.Text() == "ready" {
				close(ready)
			}
		}
	}()
	go func() { cmd.Wait(); close(p.done) }() //nolint:errcheck
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		t.Fatalf("worker %s did not start", name)
	}
	t.Cleanup(p.kill)
	return p
}

func (p *proc) signal(s syscall.Signal) { _ = p.cmd.Process.Signal(s) }

// kill is a crash: no cleanup, no lease release.
func (p *proc) kill() {
	p.signal(syscall.SIGKILL)
	<-p.done
}

// term is a graceful shutdown (what Kubernetes sends on a rolling deploy).
func (p *proc) term(timeout time.Duration) {
	p.signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(timeout):
		p.t.Errorf("worker %s did not stop within %v", p.name, timeout)
		p.kill()
	}
}

type prefixWriter struct{ prefix string }

func (w *prefixWriter) Write(b []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		fmt.Fprintln(os.Stderr, w.prefix+line)
	}
	return len(b), nil
}

// ---- docker ----

func compose(t *testing.T, args ...string) {
	t.Helper()
	base := []string{"compose", "-f", "deploy/compose/docker-compose.yml", "-f", "deploy/compose/docker-compose.e2e.yml"}
	if os.Getenv("COMPOSE_FILE") != "" { // capacity runs add pod-size limits (test/capacity/run.sh)
		base = []string{"compose"}
	}
	cmd := exec.Command("docker", append(base, args...)...)
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("docker %v: %v\n%s", args, err, out)
	}
}

// waitReady waits until the server answers through the load balancer.
func waitReady(t *testing.T, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := client.Describe(ctx, "readiness-probe", "")
		cancel()
		if err == nil || sutra.IsNotFound(err) {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("server not ready")
}

// ---- workflows ----

func uniq(t *testing.T) string {
	return fmt.Sprintf("%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), time.Now().UnixNano())
}

func start(t *testing.T, queue, id, wfType string, input any) *sutra.WorkflowRun {
	t.Helper()
	run, err := client.StartWorkflow(context.Background(), sutra.StartOptions{ID: id, Queue: queue}, wfType, input)
	if err != nil {
		t.Fatalf("start %s: %v", id, err)
	}
	return run
}

func result(t *testing.T, run *sutra.WorkflowRun, out any, timeout time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := run.Get(ctx, out)
	if ctx.Err() != nil {
		t.Fatalf("workflow %s did not finish within %v", run.ID, timeout)
	}
	return err
}

type ledgerRow struct {
	Step, Worker, Note string
	Attempt            int
	At                 time.Time
}

func ledger(t *testing.T, wid string) []ledgerRow {
	t.Helper()
	rows, err := db.Query(context.Background(), `SELECT step, attempt, worker, note, at FROM e2e_ledger WHERE workflow_id = $1 ORDER BY id`, wid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []ledgerRow
	for rows.Next() {
		var r ledgerRow
		if err := rows.Scan(&r.Step, &r.Attempt, &r.Worker, &r.Note, &r.At); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

// waitLedger waits until the ledger has a row matching fn.
func waitLedger(t *testing.T, wid string, timeout time.Duration, fn func(ledgerRow) bool) ledgerRow {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, r := range ledger(t, wid) {
			if fn(r) {
				return r
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("ledger for %s: no matching row within %v; have %+v", wid, timeout, ledger(t, wid))
	return ledgerRow{}
}

func count(rows []ledgerRow, fn func(ledgerRow) bool) int {
	n := 0
	for _, r := range rows {
		if fn(r) {
			n++
		}
	}
	return n
}
