//go:build e2e

package e2e

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/payloadgc"
	"github.com/debrajrout/sutra/internal/store"
)

// PR1: a real point-in-time restore while payload cleanup runs in "on" mode.
//
//  1. A source Postgres with WAL archiving; a base backup.
//  2. Runs with big payloads (references) are written; cleanup passes run in "on" mode
//     with a grace period longer than the restore window, as SUTRA_PAYLOAD_GC_GRACE
//     >= SUTRA_PITR_WINDOW + 24h guarantees in production.
//  3. Target time T. After T: runs are deleted (their objects become orphans), new
//     runs are written, and cleanup keeps passing in "on" mode.
//  4. A second Postgres is restored from the base backup + WAL to T.
//  5. scripts/restore-drill.sh on the restored database: every reference resolves.
//
// A control pass then proves the drill can fail: with a too-short grace the cleanup
// deletes the after-T orphans, and the drill reports them missing.
func TestPR1_PITRDrillZeroMissing(t *testing.T) {
	if testing.Short() {
		t.Skip("docker restore drill")
	}
	const (
		bucket  = "sutra-e2e-pitr" // its own bucket: cleanup "on" never touches other tests' objects
		src     = "sutra-pitr-src"
		dst     = "sutra-pitr-restore"
		volume  = "sutra-pitr-archive"
		srcPort = "5434"
		dstPort = "5435"
		img     = "postgres:17-alpine"
	)
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	cleanup := func() {
		exec.Command("docker", "rm", "-f", src, dst).Run()         //nolint:errcheck
		exec.Command("docker", "volume", "rm", "-f", volume).Run() //nolint:errcheck
	}
	cleanup()
	t.Cleanup(cleanup)

	// 1. Source with WAL archiving into a shared volume; base backup.
	docker("run", "-d", "--name", src, "-p", srcPort+":5432", "-v", volume+":/archive",
		"-e", "POSTGRES_USER=sutra", "-e", "POSTGRES_PASSWORD=sutra", "-e", "POSTGRES_DB=sutra",
		img, "postgres", "-c", "wal_level=replica", "-c", "archive_mode=on",
		"-c", "archive_command=test ! -f /archive/wal/%f && cp %p /archive/wal/%f", "-c", "archive_timeout=1")
	srcURL := "host=localhost port=" + srcPort + " user=sutra password=sutra dbname=sutra sslmode=disable"
	srcDB := waitPG(t, src, srcURL)
	defer srcDB.Close()
	docker("exec", src, "sh", "-c", "mkdir -p /archive/wal && chown postgres /archive /archive/wal")
	sdb := &store.DB{Pool: srcDB}
	if _, err := sdb.Migrate(bg); err != nil {
		t.Fatal(err)
	}
	docker("exec", "-u", "postgres", src, "pg_basebackup", "-U", "sutra", "-D", "/archive/base", "-Fp", "-X", "stream", "-c", "fast")

	s := pitrStore(t, bucket)
	ns := fmt.Sprintf("pitr-%d", time.Now().UnixNano()%1_000_000)
	insert := func(tag string) (string, string) {
		t.Helper()
		ref, err := s.Put(bg, ns, bigPayload(tag))
		if err != nil {
			t.Fatal(err)
		}
		var id string
		if err := srcDB.QueryRow(bg, `INSERT INTO runs (run_id, ns, workflow_id, workflow_type, queue, status, input)
			VALUES (gen_random_uuid(), $1, 'pitr-' || gen_random_uuid(), 'T', 'nobody', 'COMPLETED', $2) RETURNING run_id::text`, ns, ref).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id, objOf(t, ref)
	}
	const grace = 40 * time.Second // > the time from T to the restore + drill below
	job := &payloadgc.Job{DB: sdb, Objects: s, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Config: payloadgc.Config{Mode: payloadgc.ModeOn, Grace: grace, Interval: time.Second, Slice: time.Minute, Page: 50}}
	pass := func() {
		t.Helper()
		if _, err := job.Pass(bg, payloadgc.ModeOn); err != nil {
			t.Fatal(err)
		}
	}

	// 2. Before T: 30 runs, one deleted (an orphan before T may be deleted: fine).
	var before []string
	for i := 0; i < 30; i++ {
		id, _ := insert(fmt.Sprint("before", i))
		before = append(before, id)
	}
	pass()

	// 3. T, then work after T that a restore to T must undo.
	var target string
	if err := srcDB.QueryRow(bg, `SELECT to_char(clock_timestamp() AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS.US') || '+00'`).Scan(&target); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := srcDB.Exec(bg, `DELETE FROM runs WHERE run_id = ANY($1::uuid[])`, before[:20]); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		insert(fmt.Sprint("after", i))
	}
	for i := 0; i < 3; i++ { // cleanup in "on" mode keeps running after T
		pass()
		time.Sleep(time.Second)
	}
	pass()
	waitArchived(t, srcDB)
	orphansAfterT := countOrphans(t, srcDB)
	t.Logf("target %s; %d orphans marked so far (objects younger than the grace are not even marked; grace %s)", target, orphansAfterT, grace)

	// 4. Restore a second server from the base backup + archived WAL, to T.
	restoreStart := time.Now()
	docker("run", "-d", "--name", dst, "-p", dstPort+":5432", "-v", volume+":/archive", "-u", "postgres", "--entrypoint", "sh", img, "-c",
		`set -e; D=/var/lib/postgresql/data/pg; mkdir -p $D; cp -a /archive/base/. $D/; touch $D/recovery.signal; `+
			`chmod 700 $D; exec postgres -D $D `+
			`-c "restore_command=cp /archive/wal/%f %p" -c "recovery_target_time=`+target+`" -c recovery_target_action=promote -c archive_mode=off`)
	dstURL := "host=localhost port=" + dstPort + " user=sutra password=sutra dbname=sutra sslmode=disable"
	dstDB := waitPG(t, dst, dstURL)
	defer dstDB.Close()
	for i := 0; ; i++ { // wait for promotion
		var rec bool
		if err := dstDB.QueryRow(bg, `SELECT pg_is_in_recovery()`).Scan(&rec); err == nil && !rec {
			break
		}
		if i > 120 {
			t.Fatalf("restored server never left recovery:\n%s", docker("logs", dst))
		}
		time.Sleep(500 * time.Millisecond)
	}
	var restored int
	dstDB.QueryRow(bg, `SELECT count(*) FROM runs WHERE ns = $1`, ns).Scan(&restored) //nolint:errcheck
	if restored != 30 {
		t.Fatalf("restored database has %d runs of the namespace, want the 30 from before T", restored)
	}
	t.Logf("restore to T took %s", time.Since(restoreStart).Round(time.Millisecond))

	// 5. The drill on the restored database.
	report := filepath.Join(t.TempDir(), "drill.json")
	code, out := runDrill(t, dstURL, bucket, ns, report)
	if code != 0 {
		t.Fatalf("restore drill failed (exit %d):\n%s", code, out)
	}
	t.Logf("drill: %s", strings.TrimSpace(out))
	if time.Since(restoreStart) > grace/2 {
		t.Logf("warning: the drill took longer than half the grace period")
	}

	// Control: a cleanup with a too-short grace on the source deletes the after-T
	// orphans; the same drill on the same restored database now finds them missing.
	job.Config.Grace = time.Second
	for i := 0; i < 4; i++ { // mark, wait the grace, delete
		pass()
		time.Sleep(1100 * time.Millisecond)
	}
	if code, out := runDrill(t, dstURL, bucket, ns, report); code != 1 || !strings.Contains(out, "MISSING") {
		t.Fatalf("control: want exit 1 with missing objects, got %d:\n%s", code, out)
	}
	missing, _ := os.ReadFile(report)
	if n := strings.Count(string(missing), `"Object"`); n != 20 {
		t.Fatalf("control: %d missing references, want the 20 runs deleted after T", n)
	}
}

func pitrStore(t *testing.T, bucket string) *payload.Store {
	t.Helper()
	t.Setenv("STORAGE_EMULATOR_HOST", "localhost:4443")
	resp, err := http.Post("http://localhost:4443/storage/v1/b?project=e2e", "application/json", strings.NewReader(`{"name":"`+bucket+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	s, err := payload.New(bg, bucket, 1024, 10<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func waitPG(t *testing.T, container, url string) *pgxpool.Pool {
	t.Helper()
	for i := 0; i < 120; i++ {
		p, err := pgxpool.New(bg, url)
		if err == nil {
			if err = p.Ping(bg); err == nil {
				return p
			}
			p.Close()
		}
		time.Sleep(500 * time.Millisecond)
	}
	logs, _ := exec.Command("docker", "logs", "--tail", "40", container).CombinedOutput()
	t.Fatalf("postgres at %s never came up:\n%s", url, logs)
	return nil
}

func waitArchived(t *testing.T, p *pgxpool.Pool) {
	t.Helper()
	var want string
	// The segment holding everything written so far; switching closes it for archiving.
	if err := p.QueryRow(bg, `SELECT pg_walfile_name(pg_current_wal_lsn())`).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(bg, `SELECT pg_switch_wal()`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		var last *string
		p.QueryRow(bg, `SELECT last_archived_wal FROM pg_stat_archiver`).Scan(&last) //nolint:errcheck
		if last != nil && *last >= want {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("WAL was not archived in time")
}

func countOrphans(t *testing.T, p *pgxpool.Pool) int {
	var n int
	p.QueryRow(bg, `SELECT count(*) FROM payload_orphans`).Scan(&n) //nolint:errcheck
	return n
}

func runDrill(t *testing.T, dbURL, bucket, ns, report string) (int, string) {
	t.Helper()
	cmd := exec.Command("bash", "scripts/restore-drill.sh", "-ns", ns, "-out", report)
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "SUTRA_DATABASE_URL="+dbURL, "SUTRA_GCS_BUCKET="+bucket,
		"STORAGE_EMULATOR_HOST=localhost:4443", "SUTRA_BIN=go run ./cmd/sutra")
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(report)
	return code, string(out) + string(b)
}
