"""Loopback-only reader for the Sutra Docker failover lab."""
import argparse
import csv
import datetime as dt
import io
import json
import os
import re
import subprocess
import threading
import time
from collections import Counter, defaultdict
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

HERE = Path(__file__).resolve().parent
TERMINAL = {'passed', 'failed', 'error', 'stopped'}
ASSETS = {'/': ('index.html', 'text/html'), '/app.js': ('app.js', 'text/javascript'),
          '/style.css': ('style.css', 'text/css'), '/mark.svg': ('mark.svg', 'image/svg+xml')}
ZONE = dt.timezone(dt.timedelta(hours=5, minutes=30))


def stamp(ts):
    return dt.datetime.fromtimestamp(ts, ZONE).strftime('%Y-%m-%d %H:%M:%S IST')


def percentile(hist, p):
    n = sum(hist.values())
    count = 0
    for ms in sorted(hist):
        count += hist[ms]
        if count*100 >= n*p:
            return ms


def mib(raw):
    value, unit = re.fullmatch(r'([\d.]+)([KMGT]?i?B)', raw.split('/')[0].strip(), re.I).groups()
    power = 'BKMGT'.index(unit[0].upper())
    return float(value)*(1024 if 'i' in unit else 1000)**power/1048576


def resources(row, name):
    containers = []
    for item in row['stats']:
        service = item['Name'].removeprefix(name+'-').removesuffix('-1')
        cpu = float(item['CPUPerc'].strip('%'))/100
        containers.append([service, round(cpu, 4), round(mib(item['MemUsage']), 2)])
    return dict(t=round(row['elapsed'], 2), cpu=round(sum(c[1] for c in containers), 4),
                mem=round(sum(c[2] for c in containers), 2), containers=containers)


def probe(project, promoted):
    service = 'standby' if promoted else 'primary'
    query = """SELECT pg_is_in_recovery(), coalesce(state,'none'),coalesce(sync_state,'none'),
      coalesce(pg_wal_lsn_diff(pg_current_wal_lsn(),replay_lsn)::bigint,-1)
      FROM (SELECT 1) head LEFT JOIN pg_stat_replication ON true LIMIT 1"""
    cmd = ['docker','exec',project+'-'+service+'-1','psql','-XAt','-U','postgres','-d','lab','-c',query]
    try:
        row = subprocess.check_output(cmd, stderr=subprocess.DEVNULL, text=True, timeout=5)
        recovery, state, sync, lag = row.strip().split('|')
        return dict(at=time.time(), service=service, state=state, sync=sync,
                    lag=int(lag), writable=recovery=='f')
    except (OSError, subprocess.SubprocessError, ValueError):
        return dict(at=time.time(), service=service, state='unavailable')


class Reader:
    def __init__(self, root):
        self.root = root
        self.folder = root/'out'
        self.project = root.name.lower()
        self.duration = int((root/'duration').read_text()) if (root/'duration').exists() else 1800
        if self.duration not in (1800, 172800):
            raise ValueError('Unexpected duration')
        self.revision = (root/'revision').read_text().strip()[:12]
        self.reset()

    def reset(self):
        self.events, self.metrics, self.positions = [], [], {}
        self.bins = defaultdict(Counter)
        self.hist = Counter()
        self.unknown = self.invalid = 0
        self.first = self.last = None
        self.replica = {}

    def consume(self, name, line):
        if name == 'starts.tsv':
            _, rid, ts, latency = line.split()
            t, ms = int(ts)/1000, int(latency)
            if self.first is None:
                self.first = t
            self.last = max(self.last or t, t)
            if rid == 'UNKNOWN':
                self.unknown += 1
            else:
                self.hist[ms] += 1
                self.bins[int((t-self.first)//60)][ms] += 1
        elif name == 'events.jsonl':
            event = json.loads(line)
            if event['event'] != 'sample' and event['event'] not in TERMINAL | {'interrupt','restarted','promoted','new_work_completed','stats_unavailable'}:
                return
            self.events.append({k:v for k,v in event.items() if k not in ('reason', 'time')})
        else:
            self.metrics.append(resources(json.loads(line), self.project))

    def read(self, live=False):
        for name, (inode, pos) in self.positions.items():
            stat = (self.folder/name).stat()
            if stat.st_ino != inode or stat.st_size < pos:
                self.reset()
                break
        for name in ('starts.tsv','events.jsonl','resources.jsonl'):
            path = self.folder/name
            if not path.is_file():
                continue
            with path.open('rb') as f:
                f.seek(self.positions.get(name, (0,0))[1])
                pos = f.tell()
                for line in f:
                    if not line.endswith(b'\n'):
                        break
                    try:
                        self.consume(name, line.decode())
                    except (KeyError, ValueError, TypeError, IndexError, AttributeError):
                        self.invalid += 1
                    pos += len(line)
                self.positions[name] = (os.fstat(f.fileno()).st_ino, pos)
        if not self.first or not self.events:
            raise ValueError('Waiting for trial data')
        samples = [x for x in self.events if x['event']=='sample']
        if not samples:
            raise ValueError('Waiting for first sample')
        events = [x for x in self.events if x['event']!='sample']
        final = next((x for x in reversed(events) if x['event'] in TERMINAL), None)
        audit = next((x for x in reversed(events) if 'mismatches' in x), None)
        promoted = any(x['event']=='promoted' for x in events)
        now = time.time()
        if live and not final and (now-self.replica.get('at',0)>30 or
                (promoted and self.replica.get('service')=='primary')):
            self.replica = probe(self.project, promoted)
            now = time.time()
        series = []
        for i, row in enumerate(samples):
            t = row['elapsed']
            prev = samples[i-1]
            gap = t-prev['elapsed']
            rate = round((row['completed']-prev['completed'])/gap, 3) if 0 < gap < 180 else None
            series.append([t,row['completed'],row['running'],row['other'],row['bytes'],rate])
        latency = [[minute*60,percentile(h,50),percentile(h,99),sum(h.values())]
                   for minute,h in sorted(self.bins.items())]
        return dict(start=self.first, now=now, duration=self.duration, revision=self.revision,
                    target=10*self.duration, samples=series, latency=latency,
                    resources=self.metrics, events=events, final=final, audit=audit,
                    starts=sum(self.hist.values())+self.unknown, unknown=self.unknown,
                    p50=percentile(self.hist,50), p99=percentile(self.hist,99),
                    invalid=self.invalid, replication=self.replica, promoted=promoted,
                    lastStart=self.last, lastEvent=self.first+self.events[-1]['elapsed'])


def report(s):
    last, final = s['samples'][-1], s['final']
    audit = s['audit'] or {}
    result = final['event'] if final else ('stale' if s['now']-s['lastEvent']>150 else 'in progress')
    completed = audit.get('completed', last[1])
    lines = ['# Sutra reliability report', '', f"**{result.upper()}** · {s['duration']//60} minutes planned · revision {s['revision']}",
             '', 'Started '+stamp(s['start']), '  ', 'Last event '+stamp(s['lastEvent']), '',
             '| Measurement | Value |','|---|---:|']
    for label, value in [('Target workflows',s['target']),('Client records',s['starts']),
        ('Completed workflows',completed),('Running at last sample',last[2]),('Other states at last sample',last[3]),
        ('Unknown start outcomes',s['unknown']),('Run ID mismatches',audit.get('mismatches','Not audited')),
        ('Completed activities',audit.get('steps','Not audited')),('Extra attempts',audit.get('retries','Not audited')),
        ('Start latency p50 / p99 (ms)',f"{s['p50']} / {s['p99']}"),('Database at last sample (MiB)',round(last[4]/1048576,1)),
        ('Unreadable records',s['invalid'])]:
        lines.append(f'| {label} | {value} |')
    if s['resources']:
        for key,label in [('cpu','Peak CPU (cores)'),('mem','Peak container memory (MiB)')]:
            lines.append(f"| {label} | {max(m[key] for m in s['resources']):.2f} |")
    lines += ['', '## Fault timeline', '', '| Time (IST) | Event | Service | Seconds since interruption |','|---|---|---|']
    faults = {}
    for e in s['events']:
        kind, service = e['event'],e.get('service','primary')
        if kind in TERMINAL or kind=='stats_unavailable':
            continue
        if kind=='interrupt':
            faults[service]=e['elapsed']
        sec = e.get('seconds',round(e['elapsed']-faults.get(service,e['elapsed']),2))
        lines.append(f"| {stamp(s['start']+e['elapsed'])} | {kind} | {service} | {sec} |")
    lines += ['', '## Method', '', 'One Docker host, three Sutra servers, two workers and PostgreSQL 17. '
              'The driver targets 10 workflows/s with three simulated activities per workflow. '
              'The supervisor explicitly promotes the standby. Restart times include a deliberate eight-second pause. '
              'The first new completion includes polling and workflow execution. '
              'Start latency includes client retries and excludes unknown outcomes. Resource peaks are sampled. '
              'Only the final audit compares every run ID. This test does not establish production uptime or exactly-once external effects.','']
    return '\n'.join(lines)


def export_csv(s):
    f = io.StringIO()
    writer = csv.writer(f)
    writer.writerow(['elapsed_s','completed','running','other','database_bytes','completed_per_second'])
    writer.writerows(s['samples'])
    return f.getvalue()


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.headers.get('Host') not in {f'{host}:{self.server.server_port}' for host in ('localhost','127.0.0.1')}:
            return self.send_error(403)
        path = self.path.partition('?')[0]
        if path in ASSETS:
            filename, typ = ASSETS[path]
            body = (HERE/filename).read_bytes()
        elif path in ('/data','/report.md','/samples.csv'):
            snapshot = self.server.snapshot
            if snapshot is None:
                return self.send_error(503)
            typ,body = snapshot[path]
        else:
            return self.send_error(404)
        self.send_response(200)
        self.send_header('Content-Type',typ+'; charset=utf-8')
        self.send_header('Content-Length',str(len(body)))
        self.send_header('Cache-Control','no-store')
        self.send_header('X-Content-Type-Options','nosniff')
        self.send_header('Content-Security-Policy',"default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
        if path in ('/report.md','/samples.csv'):
            self.send_header('Content-Disposition','attachment; filename="sutra-'+path[1:]+'"')
        self.end_headers()
        self.wfile.write(body)

    def log_message(self,*args):
        pass


def refresh(server, reader, live, destination):
    while True:
        try:
            data = reader.read(live)
            md = report(data).encode()
            server.snapshot = {'/data':('application/json',json.dumps(data,separators=(',',':')).encode()),
                               '/report.md':('text/markdown',md), '/samples.csv':('text/csv',export_csv(data).encode())}
            if data['final']:
                tmp = destination.with_suffix('.tmp')
                tmp.write_bytes(md)
                tmp.replace(destination)
                return
        except (OSError,ValueError,KeyError) as exc:
            print(type(exc).__name__, 'waiting for readable logs',flush=True)
        time.sleep(10)


if __name__=='__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('root',type=Path)
    parser.add_argument('--port',type=int,default=18763)
    parser.add_argument('--replication',action='store_true')
    args = parser.parse_args()
    reader = Reader(args.root.resolve())
    if not re.fullmatch(r'sutra-ha-[a-z0-9]{8}',reader.project):
        parser.error('Choose a private Sutra lab directory')
    server = ThreadingHTTPServer(('127.0.0.1',args.port),Handler)
    server.snapshot = None
    threading.Thread(target=refresh,args=(server,reader,args.replication,reader.folder/'reliability-report.md'),daemon=True).start()
    server.serve_forever()
