"""Monitor one disposable Compose trial and reconcile every run ID."""
import datetime as dt
import json
import os
from pathlib import Path
import re
import shutil
from collections import Counter
from uuid import UUID
import subprocess as sp
import time

root = Path(__file__).resolve().parent
project = root.name.lower()
out = root/'out'
starts = out / 'starts.tsv'
t0 = 0.0
db = 'primary'
duration = 1800
counted = 0
counted_to = str(UUID(int=0))


def schedule_for(seconds):
    if seconds == 1800:
        return [(180,'worker-a'),(360,'sutra-2'),(600,'primary'),(1200,'worker-b'),(1440,'sutra-3')]
    if seconds != 172800:
        raise ValueError('unknown duration')
    services = ['worker-a','sutra-2','worker-b','sutra-3','worker-a','sutra-1','worker-b','sutra-2']
    return sorted([(hour*3600, service) for hour,service in zip(
        [1, 6, 12, 18, 30, 36, 42, 47], services)] + [(86400,'primary')])



def compose(*args):
    return sp.check_output(['docker', 'compose', '-p', project, *args],
                           text=True, timeout=40).strip()


def sql(query, service=None):
    return compose('exec', '-T', service or db, 'psql', '-XAt', '-v',
                   'ON_ERROR_STOP=1', '-U', 'postgres', 'lab', '-c', query)


def event(name, **values):
    row = dict(time=dt.datetime.now().astimezone().isoformat(), event=name,
               elapsed=round(time.time()-t0, 2), **values)
    print(json.dumps(row), flush=True)
    (out/'current.tmp').write_text(json.dumps(row, indent=2))
    (out/'current.tmp').replace(out/'status.json')


def check():
    if Path('STOP').exists():
        raise InterruptedError('STOP requested')
    if time.time()-t0 > duration + 900:
        raise TimeoutError('trial exceeded drain window')


def sample():
    global counted, counted_to
    # A full count of runs every minute adds load of its own. Run IDs are ordered by
    # time, so count only the new ones. The last 10 seconds are counted again next time,
    # because a run can commit after one with a later ID.
    row = sql(f"""WITH fresh AS MATERIALIZED (SELECT run_id, created_at FROM runs WHERE run_id > '{counted_to}'),
        settled AS (SELECT run_id FROM fresh WHERE created_at < now() - interval '10 seconds')
        SELECT (SELECT count(*) FROM settled),
          coalesce((SELECT run_id FROM settled ORDER BY run_id DESC LIMIT 1), '{counted_to}'),
          (SELECT count(*) FROM fresh),
          (SELECT count(*) FROM runs WHERE status IN ('RUNNING','QUEUED') AND status='RUNNING'),
          (SELECT count(*) FROM runs WHERE ns='default'
            AND status IN ('QUEUED','FAILED','CANCELED','TERMINATED','CONTINUED_AS_NEW','TIMED_OUT')),
          pg_database_size('lab')""").split('|')
    total = counted + int(row[2])
    counted, counted_to = counted + int(row[0]), row[1]
    active, other, size = map(int, row[3:])
    done = total - active - other
    free = shutil.disk_usage(root).free
    docker_free = int(compose('exec','-T',db,'df','-Pk','/var/lib/postgresql/data').splitlines()[-1].split()[-3])*1024
    event('sample', database=db, total=total, completed=done, running=active,
          target=duration*10, host_free=free, docker_free=docker_free,
          other=other, bytes=size)
    if min(free, docker_free) < 15*1024**3:
        raise RuntimeError('low disk space')
    if size > (24 if duration == 172800 else 4)*1024**3:
        raise RuntimeError('database size cap')
    return total, done, active


def fault(service):
    global db
    if db == 'primary' and sql("select sync_state from pg_stat_replication where state='streaming'") != 'sync':
        raise RuntimeError('standby is not synchronous')
    if not sample()[2]:
        raise RuntimeError('no active workflows')
    before = time.time()
    event('interrupt', service=service)
    compose('kill','-s','SIGKILL',service)
    if service == 'primary':
        if 'primary' in compose('ps','--status','running','--services').splitlines():
            raise RuntimeError('primary still running')
        if sql('select pg_is_in_recovery()', 'standby') != 't':
            raise RuntimeError('wrong standby role')
        if sql('select pg_promote(true, 20)', 'standby') != 't':
            raise RuntimeError('promotion failed')
        db = 'standby'
        event('promoted', seconds=round(time.time()-before,3))
        while sql("select count(*) from runs where status='COMPLETED' and created_at>to_timestamp(%f)" % before) == '0':
            check()
            if time.time()-before > 90:
                raise TimeoutError('no new completion')
            time.sleep(.5)
        event('new_work_completed', seconds=round(time.time()-before,3))
    else:
        time.sleep(8)
        compose('start',service)
        event('restarted', service=service)


def database_rows():
    # Stream the final snapshot rather than collecting millions of Python strings.
    command = ['docker','compose','-p',project,'exec','-T',db,'psql','-XAt',
               '-v','ON_ERROR_STOP=1','-U','postgres','lab','-c',
               "COPY (SELECT workflow_id,run_id,status FROM runs) TO STDOUT WITH (DELIMITER '|')"]
    with sp.Popen(command, stdout=sp.PIPE, text=True) as proc:
        for line in proc.stdout:
            yield line.rstrip().split('|')
        if proc.wait():
            raise RuntimeError('could not export runs')


def slot(wid, count):
    i = int(wid.removeprefix('ha-'))
    if not 1 <= i <= count or wid != f'ha-{i:06d}':
        raise ValueError('unexpected workflow ID')
    return i-1


def audit():
    count = duration*10
    ids = bytearray(count*16)
    state = bytearray(count)
    times = Counter()
    submitted = runs = done = mismatch = 0
    with starts.open() as stream:
        for line in stream:
            wid, rid, _, latency = line.split()
            i = slot(wid, count)
            submitted += 1
            times[int(latency)] += 1
            if state[i] or rid == 'UNKNOWN':
                mismatch += 1
                continue
            state[i] = 1
            ids[i*16:i*16+16] = UUID(rid).bytes
    for wid,rid,status in database_rows():
        runs += 1
        i = slot(wid, count)
        if status == 'COMPLETED':
            done += 1
        if state[i] != 1 or ids[i*16:i*16+16] != UUID(rid).bytes:
            mismatch += 1
        state[i] = 2
    mismatch += count-state.count(2)
    steps, retries = map(int, sql("""select count(*),coalesce(sum(greatest(attempt-1,0)),0)
      from steps where status='COMPLETED' and kind='activity'""").split('|'))
    ok = (submitted == runs == done == count and not mismatch
          and steps == count*3 and db == 'standby')
    def percentile(p):
        acc = 0
        for ms in sorted(times):
            acc += times[ms]
            if acc*100 >= submitted*p:
                return ms
    event('passed' if ok else 'failed', starts=submitted, runs=runs,
          completed=done, mismatches=mismatch, steps=steps, retries=retries,
          start_p50_ms=percentile(50),start_p99_ms=percentile(99))
    if not ok:
        raise RuntimeError('audit mismatch')


def main():
    global t0, duration
    os.chdir(root)
    if not re.fullmatch(r'sutra-ha-[a-z0-9]{8}', project) or not Path('revision').is_file():
        raise SystemExit('Run only from the private lab directory')
    with starts.open() as stream:
        t0 = int(stream.readline().split()[2]) / 1000
    with (root/'monitor.lock').open('x') as lock:
        lock.write(str(os.getpid()))
    try:
        duration = int(Path('duration').read_text())
        schedule = schedule_for(duration)
        next_stats = 0
        next_sample = 0
        while True:
            check()
            elapsed = time.time()-t0
            if schedule and elapsed >= schedule[0][0]:
                fault(schedule.pop(0)[1])
            if elapsed >= next_sample:
                total, done, active = sample()
                next_sample = elapsed + (60 if duration > 1800 and elapsed > 120 else 15)
                if elapsed < duration-5 and 'driver' not in compose('ps','--status','running','--services').splitlines():
                    raise RuntimeError('load driver exited early')
                if elapsed >= next_stats:
                    next_stats = elapsed+300
                    try:
                        metrics = compose('stats','--no-stream','--format','json')
                        stats = json.loads(metrics) if metrics.startswith('[') else [json.loads(line) for line in metrics.splitlines()]
                        with (out/'resources.jsonl').open('a') as log:
                            print(json.dumps(dict(elapsed=elapsed, stats=stats)),file=log)
                    except (ValueError, sp.SubprocessError):
                        print(json.dumps(dict(event='stats_unavailable',elapsed=elapsed)), flush=True)
                if elapsed >= duration and not active and 'driver' not in compose('ps','--status','running','--services').splitlines():
                    audit()
                    break
            time.sleep(1)
    except InterruptedError:
        event('stopped')
    except Exception as exc:
        event('error', reason=str(exc))
        raise
    finally:
        compose('stop','-t','6')


if __name__ == '__main__':
    main()
