"""Run from repository root with Docker Compose 2.24.4+ and a local sutra:dev image."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
import subprocess as sp
import sys
import tempfile
import threading
import time
import uuid
from pathlib import Path

sys.stdout.reconfigure(errors="backslashreplace")
parser = argparse.ArgumentParser()
parser.add_argument("--load-only", action="store_true", help="exercise the current SDK and sample resource usage")
parser.add_argument("--validate", action="store_true", help="run recovery checks and short workflows after the comparison")
parser.add_argument("--workflows", type=int, default=5000)
parser.add_argument("--start-rate", type=int, default=0, help="target L1 starts per second across clients (0 = burst)")
parser.add_argument("--buffers", action="store_true")
parser.add_argument("--image", default="sutra:dev")
parser.add_argument("--batch-notify", action="store_true")
parser.add_argument("--rounds", type=int, default=1, help="repeat L1 without resetting the database")
parser.add_argument("--single", action="store_true", help="stop replica two for the load test")
parser.add_argument("--wal-compression", action="store_true", help="test Postgres full-page compression")
parser.add_argument("--outages", action="store_true", help="exercise isolated database and network failures")
parser.add_argument("--upgrade-from", help="run L1 on this local image first, then upgrade in place")
parser.add_argument("--standard-storage", action="store_true",
                    help="use the normal hourly storage interval instead of the accelerated 3s E2E interval")
args = parser.parse_args()
if args.rounds < 1 or (args.single or args.outages or args.upgrade_from or args.rounds > 1) and not args.load_only:
    parser.error("use positive rounds and --load-only for replica, outage and repeat tests")
if not 0 <= args.start_rate <= 1_000_000_000:
    parser.error("--start-rate must be between 0 and 1000000000")
if args.workflows < 1:
    parser.error("--workflows must be positive")
root = Path.cwd()
out = Path(tempfile.mkdtemp(prefix="sutra-profile-"))
print(out, flush=True)
project = "sperf" + uuid.uuid4().hex[:10]
override = out / "bench.yml"
compose = ["docker", "compose", "-p", project, "-f", "deploy/compose/docker-compose.yml",
           "-f", "deploy/compose/docker-compose.e2e.yml", "-f", str(override)]
os.environ.update(E2E_TRACING="off", E2E_STICKY="on")
driver = ["docker", "run", "--rm", "--network", project + "_default",
          # The read-only host checkout can belong to a different UID in CI.
          "-e", "GOFLAGS=-buildvcs=false", "-e", "CGO_ENABLED=0", "-e", "SUTRA_URL=http://lb:7233",
          "-e", "LEDGER_DB=host=postgres port=5432 user=sutra password=sutra dbname=sutra sslmode=disable",
          "-e", "SUTRA_REPLAY_LOAD=1", "-e", "SUTRA_E2E_DIRECT_METRICS=1",
          "-v", f"{root}:/src:ro", "-v", f"{out}:/results",
          "-v", "sutra-bench-mod:/go/pkg/mod", "-v", "sutra-bench-build:/root/.cache/go-build",
          "-w", "/src", "golang:1.27.5-bookworm"]


def run(args, log=None, *, separate_stderr=False):
    # Docker platform warnings belong on stderr, outside machine-readable output.
    stderr = None if separate_stderr else sp.STDOUT
    proc = sp.run(args, stdout=sp.PIPE, stderr=stderr, text=True, encoding="utf8", errors="replace")
    if log:
        (out / log).write_text(proc.stdout, encoding="utf8")
    if proc.returncode or log:
        print(proc.stdout[-1800:], flush=True)
    proc.check_returncode()
    return proc.stdout


def start(pool, image=None):
    override.write_text(f"""services:
  postgres:
    ports: !reset []
    command: [postgres, -c, max_connections=300, -c, shared_buffers=256MB, -c, shared_preload_libraries=pg_stat_statements, -c, track_io_timing=on, -c, synchronous_commit=on, -c, wal_compression={'pglz' if args.wal_compression else 'off'}]
  fake-gcs:
    ports: !reset []
  lb:
    ports: !reset []
  sutra-1: &server
    image: {json.dumps(image or args.image)}
    environment:
      SUTRA_BATCH_NOTIFY: "{'on' if args.batch_notify else 'off'}"
      SUTRA_DB_MAX_CONNS: "{pool}"
      SUTRA_STORAGE_INTERVAL: "{'1h' if args.standard_storage else '3s'}"
  sutra-2: *server
""")
    run(compose + ["up", "-d", "--no-build", "--wait", "lb", "sutra-1", "sutra-2", "postgres", "fake-gcs"])
    sql("CREATE EXTENSION IF NOT EXISTS pg_stat_statements")


def sql(query):
    return run(compose + ["exec", "-T", "postgres", "psql", "-U", "sutra", "-At", "-v", "ON_ERROR_STOP=1", "-c", query])


def observe_load(stop, label):
    with (out / (label + "-stats.txt")).open("w", encoding="utf8") as log:
        while not stop.wait(10):
            print(sql("""SELECT now(),wait_event_type,wait_event,count(*) FROM pg_stat_activity
                         WHERE state='active' AND pid<>pg_backend_pid() GROUP BY 2,3;
                         SELECT 'ready',kind,count(*),extract(epoch FROM now()-min(ready_at))
                         FROM tasks WHERE lease_token IS NULL AND ready_at <= now()
                         AND kind IN ('workflow','activity') GROUP BY kind;
                         SELECT 'notify_lock_waiters',count(*) FROM pg_locks
                         WHERE locktype='object' AND classid='pg_database'::regclass
                         AND objid=0 AND objsubid=0 AND mode='AccessExclusiveLock' AND NOT granted;
                         SELECT wal_bytes,wal_write,wal_sync FROM pg_stat_wal"""), file=log)
            print(run(compose + ["stats", "--no-stream", "--format", "{{.Name}} {{.MemUsage}} {{.CPUPerc}} {{.BlockIO}}"]),
                  file=log, flush=True)


def sample(name, variant, lanes=8, sticky=0, profile=False):
    print(name, flush=True)
    sql("SELECT pg_stat_statements_reset()")
    sql("SELECT pg_stat_reset()")
    args = driver + ["env", f"SUTRA_PROFILE_LANES={lanes}", f"SUTRA_PROFILE_STICKY={sticky}",
                     "SUTRA_E2E_WORKER_BIN=/results/worker", "/results/" + variant,
                     "-test.run=^TestReplayProfile$", "-test.v", "-test.timeout=10m"]
    if profile:
        args += ["-test.cpuprofile=/results/cpu", "-test.memprofile=/results/mem"]
    result = run(args, name + ".log")
    if "failed=0" not in result or "PASS" not in result:
        raise RuntimeError("missing replay checks")
    stats = sql("""SELECT calls,round(total_exec_time::numeric,1),shared_blks_read,
        shared_blks_dirtied,wal_bytes,round(shared_blk_read_time::numeric,2),
        left(regexp_replace(query,'[[:space:]]+', ' ', 'g'),150)
        FROM pg_stat_statements ORDER BY total_exec_time DESC LIMIT 15""")
    stats += sql("""SELECT 'database',deadlocks,temp_bytes,blk_read_time,blk_write_time
                    FROM pg_stat_database WHERE datname=current_database()""")
    (out / (name + ".sql.txt")).write_text(stats, encoding="utf8")


def notify_lock_summary(samples):
    # A short run can finish before the first snapshot. Zero waiters and
    # no observations mean different things when comparing delivery modes.
    counts = [int(line.split("|")[1]) for line in samples.splitlines()
              if line.startswith("notify_lock_waiters|")]
    peak = max(counts, default="n/a")
    return f"notify_lock_samples|{len(counts)}\nnotify_lock_peak_sampled|{peak}\n"


def load(index=1):
    label = "load" if index == 1 else f"load-{index}"
    before = int(sql("SELECT wal_bytes FROM pg_stat_wal"))
    sql("SELECT pg_stat_statements_reset()")
    sql("SELECT pg_stat_reset()")
    stop = threading.Event()
    replicas = 1 if args.single and index else 2
    initial = replica_counts(replicas)
    interval = "1h" if args.standard_storage else "3s"
    stack = f"{replicas} server(s) + nginx + PostgreSQL 17, Docker, round {index}, storage interval {interval}"
    if args.start_rate:
        stack += f", target {args.start_rate} starts/s"
    with ThreadPoolExecutor(max_workers=1) as pool:
        monitor = pool.submit(observe_load, stop, label)
        try:
            result = run(driver + ["go", "run", "./test/load", "-scenario", "L1", "-n", str(args.workflows),
                                   "-l1-rate", str(args.start_rate),
                                   "-stack", stack, "-url", "http://lb:7233", "-worker-bin", "/results/worker",
                                   "-db", "host=postgres port=5432 user=sutra password=sutra dbname=sutra sslmode=disable"],
                         label + ".log")
            if "LOAD TEST PASSED" not in result:
                raise RuntimeError("missing load test results")
        finally:
            stop.set()
        monitor.result()
    final = replica_counts(replicas)
    counts = {name: {key: value - initial[name][key] for key, value in values.items()}
              for name, values in final.items()}
    (out / (label + ".replicas.json")).write_text(json.dumps(counts, indent=2))
    print(label, counts, flush=True)
    # L1 has three activities and four workflow tasks per completed run.
    if sum(row["tasks_claimed"] for row in counts.values()) < 7 * args.workflows:
        raise RuntimeError(f"incomplete task counters for {label}")
    stats = sql("""SELECT 'notify_statements',coalesce(sum(calls),0) FROM pg_stat_statements
                   WHERE query LIKE 'SELECT pg_notify%';
                   SELECT 'deadlocks',deadlocks FROM pg_stat_database WHERE datname=current_database();
                   SELECT 'key_touches',coalesce(sum(calls),0) FROM pg_stat_statements
                   WHERE query LIKE 'UPDATE api_keys SET last_used_at%';
                   SELECT 'storage_chunks',coalesce(sum(calls),0),round(coalesce(sum(total_exec_time),0)::numeric,1)
                   FROM pg_stat_statements WHERE query LIKE 'SELECT r.run_id, r.ns, r.closed_at IS NULL%';
                   SELECT calls,round(total_exec_time::numeric,1),left(regexp_replace(query,'[[:space:]]+', ' ', 'g'),130)
                   FROM pg_stat_statements ORDER BY total_exec_time DESC LIMIT 15;
                   SELECT 'dispatch_io',sum(calls),sum(shared_blks_hit),sum(shared_blks_read),
                          sum(shared_blks_dirtied),sum(wal_bytes),sum(temp_blks_written)
                   FROM pg_stat_statements WHERE query LIKE 'WITH %'
                   AND query LIKE '%UPDATE tasks t SET lease_token%';
                   SELECT 'dispatch_cost',sum(calls),sum(rows),
                          round(sum(total_exec_time)::numeric / nullif(sum(calls),0),4),
                          round(sum(total_exec_time)::numeric / nullif(sum(rows),0),4),
                          round(sum(shared_blks_hit + shared_blks_read) / nullif(sum(rows),0),2)
                   FROM pg_stat_statements WHERE query LIKE 'WITH %'
                   AND query LIKE '%UPDATE tasks t SET lease_token%'""")
    delta = int(sql("SELECT wal_bytes FROM pg_stat_wal")) - before
    stats += f"wal_bytes_delta|{delta}\n"
    samples = (out / (label + "-stats.txt")).read_text(encoding="utf8")
    stats += notify_lock_summary(samples)
    (out / (label + ".sql.txt")).write_text(stats, encoding="utf8")
    print(*stats.splitlines()[:4], f"wal_bytes_delta|{delta}", flush=True)
    for line in stats.splitlines():
        if line.startswith(("dispatch_cost|", "notify_lock_")):
            print(line, flush=True)
    if stats.splitlines()[1] != "deadlocks|0":
        raise RuntimeError("database deadlock during load")


def replica_counts(replicas):
    counts = {}
    for index in range(1, replicas + 1):
        name = f"sutra-{index}"
        data = run(compose + ["exec", "-T", name, "wget", "-qO-", "http://localhost:7233/metrics"])
        counts[name] = {
            metric: sum(int(float(line.rsplit("}", 1)[1].split()[0])) for line in data.splitlines()
                        if line.startswith(f"sutra_{metric}_total" + "{"))
            for metric in ("http_requests", "tasks_claimed")
        }
    return counts


def check_notifications():
    for replica in ("sutra-1", "sutra-2"):
        result = run(compose + ["exec", "-T", replica, "wget", "-qO-", "http://localhost:7233/metrics"])
        values = {line.split()[0]: float(line.split()[1]) for line in result.splitlines()
                  if line.startswith("sutra_notify_")}
        (out / (replica + "-notifications.json")).write_text(json.dumps(values, indent=2))
        if (values["sutra_notify_overflow_total"] or values['sutra_notify_batches_total{result="error"}']
                or not values["sutra_notify_sent_total"]):
            raise RuntimeError(f"unexpected notification metrics for {replica}: {values}")


def validate(binary):
    checks = run(driver + ["env", "SUTRA_E2E_WORKER_BIN=/results/worker", binary,
                  "-test.run=^(TestA1_AuthAndRoles|TestScopedRoles|TestScopedActivityQueues|TestHappyPath|TestF(1|2|3|7|8|9|11|12)_.*|TestSK[1-4]_.*|TestCompactSignalPoll|TestExpiredLeaseBeforeReaper|TestP8_BlockedAndRetry|TestP11_QueueLimits|TestP13_BigPayloadsInGCS|TestBU1_FanOutTwoQueuesAndTimer|TestScheduleToClose|TestSC1_BigFanOutStaged)$",
                  "-test.v", "-test.timeout=10m"], "recovery.log")
    if sum(line.startswith("--- PASS: Test") for line in checks.splitlines()) != 24 or "--- SKIP" in checks:
        raise RuntimeError("incomplete recovery checks")


def restore():
    # Restore into a separate database on this disposable PostgreSQL instance.
    run(compose + ["exec", "-T", "postgres", "sh", "-ec",
                   "pg_dump -U sutra -Fc -f /tmp/backup sutra && createdb -U sutra restored && "
                   "pg_restore --exit-on-error -U sutra -d restored /tmp/backup"])
    result = run(["docker", "run", "--rm", "--network", project + "_default",
                  "-e", "SUTRA_DATABASE_URL=postgres://sutra:sutra@postgres/restored?sslmode=disable",
                  "-e", "SUTRA_GCS_BUCKET=sutra-e2e", "-e", "STORAGE_EMULATOR_HOST=fake-gcs:4443",
                  args.image, "verify-payloads", "-json"], "restore.json", separate_stderr=True)
    report = json.loads(result)
    if report["Errors"] or report["Missing"] or report["Refs"] < 1:
        raise RuntimeError("restored payload check was incomplete")


def outages():
    # Only the host controls Docker. Each test starts live workflows first.
    for fault in ("postgres", "network", "replica"):
        directory = out / fault
        directory.mkdir()
        name = project + "-" + fault + "-driver"
        cmd = driver[:2] + ["--name", name] + driver[2:] + [
            "env", "SUTRA_E2E_WORKER_BIN=/results/worker", "SUTRA_OUTAGE_DIR=/results/" + fault,
            "/results/checks", "-test.run=^TestIsolatedOutage$", "-test.v", "-test.timeout=4m"]
        log = out / (fault + ".log")
        with log.open("wb") as stream:
            proc = sp.Popen(cmd, stdout=stream, stderr=sp.STDOUT)
            try:
                deadline = time.monotonic() + 45
                while not (directory / "ready").exists():
                    if proc.poll() is not None or time.monotonic() > deadline:
                        raise RuntimeError(f"{fault} setup failed, see {log}")
                    time.sleep(0.1)
                if fault == "postgres":
                    run(compose + ["restart", "-t", "2", "postgres"])
                elif fault == "network":
                    network = project + "_default"
                    run(["docker", "network", "disconnect", network, name])
                    time.sleep(5)
                    run(["docker", "network", "connect", network, name])
                else:
                    run(compose + ["kill", "sutra-1"])
                    time.sleep(3)
                    # Keep the peer down through new starts and history checks.
                (directory / "restored").touch()
                if proc.wait(timeout=200) or "--- PASS: TestIsolatedOutage" not in log.read_text(encoding="utf8"):
                    raise RuntimeError(f"{fault} recovery failed, see {log}")
                if fault == "replica":
                    run(compose + ["start", "--wait", "sutra-1"])
                print(f"{fault} recovery passed", flush=True)
            finally:
                if proc.poll() is None:
                    run(["docker", "rm", "-f", name])
                    proc.wait(timeout=15)


try:
    start(40, args.upgrade_from)
    run(driver + ["go", "build", "-o", "/results/worker", "./test/e2e/worker"])
    if args.upgrade_from:
        load(0)
        snapshot = """SELECT count(*),md5(string_agg(md5(row_to_json(e)::text),'' ORDER BY id))
                      FROM run_events e"""
        before = sql(snapshot)
        if int(before.split("|")[0]) != 12 * args.workflows:
            raise RuntimeError("unexpected source history size")
        run(compose + ["stop", "sutra-1", "sutra-2"])
        start(40)
        if sql(snapshot) != before:
            raise RuntimeError("event history changed across upgrade")
        print("upgrade history preserved", before, flush=True)
    if args.load_only:
        if args.single:
            run(compose + ["stop", "sutra-2"])
        for index in range(1, args.rounds + 1):
            load(index)
        if args.batch_notify and not args.single:
            check_notifications()
        if args.single:
            run(compose + ["start", "--wait", "sutra-2"])
        if args.validate or args.outages:
            run(driver + ["go", "test", "-c", "-tags=e2e", "-o", "/results/checks", "./test/e2e"])
            if args.validate:
                validate("/results/checks")
                mixed = run(driver + ["env", "SUTRA_E2E_WORKER_BIN=/results/worker", "/results/checks", "-test.run=^TestMixedReplay$", "-test.v",
                                      "-test.parallel=2", "-test.timeout=10m"], "mixed.log")
                if mixed.count("failed=0") != 2 or "--- SKIP" in mixed:
                    raise RuntimeError("missing mixed replay results")
            if args.outages:
                outages()
                if args.validate:
                    restore()
        raise SystemExit(0)
    source = (root / "sdk/transport.go").read_text()
    call = "return resp.StatusCode, json.Unmarshal(data, out)"
    if source.count(call) != 1:
        raise RuntimeError("review the SDK decoder call before benchmarking")
    begin = source.index("\tif task, ok := out.(*api.WorkflowTask);")
    end = source.index("\tdata, err := io.ReadAll(resp.Body)", begin)
    baseline = source[:begin] + source[end:]
    (out / "original.go").write_text(baseline, encoding="utf8")
    (out / "original.json").write_text(json.dumps({"Replace": {
        "/src/sdk/transport.go": "/results/original.go",
    }}))
    (out / "transport.go").write_text(baseline.replace(call, "return resp.StatusCode, decodeResponse(data, out)"), encoding="utf8")
    (out / "overlay.json").write_text(json.dumps({"Replace": {
        "/src/sdk/transport.go": "/results/transport.go",
        "/src/sdk/candidate.go": "/src/test/replayperf/candidate.go.in",
    }}))
    for variant in ["original", "candidate"]:
        opts = ["-overlay=/results/original.json"]
        if variant == "candidate":
            opts = [] if args.buffers else ["-overlay=/results/overlay.json"]
        run(driver + ["go", "test", "-c", "-tags=e2e", *opts, "-o", "/results/" + variant, "./test/e2e"])
    for i, variant in enumerate(["original", "candidate", "candidate", "original"]):
        sample(str(i) + variant, variant)
    sample("profile", "candidate" if args.buffers else "original", profile=True)
    if args.validate:
        validate("/results/candidate" if args.buffers else "/results/original")
        load()
    if args.buffers:
        raise SystemExit(0)
    sample("sticky", "original", sticky=1)
    sample("workers16", "original", lanes=16)
    start(10)
    sample("pool10", "original", lanes=16)
finally:
    run(compose + ["down", "--volumes", "--timeout", "5"])
