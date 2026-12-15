"""Windows supervisor for the isolated Sutra beta.2 Docker benchmark."""
import ctypes, datetime, json, os, re, shutil, subprocess, time, traceback, statistics
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
os.chdir(ROOT)
OUT = Path.home() / 'sutra-night-beta2'
REPORT = ROOT / 'benchmarks/local/v0.1.0-beta.2'
REPORT.mkdir(parents=True, exist_ok=True)
start = time.time()
deadline = start + 10*3600
project = 'sutra-night-b2'
rows = []
def stamp():
    return datetime.datetime.now().astimezone().isoformat(timespec='seconds')
def log(*msg):
    print(stamp(),*msg,flush=True)
def cmd(*args,limit=60,strict=True):
    r=subprocess.run(list(map(str,args)),capture_output=True,encoding='utf8',errors='replace',timeout=limit)
    if strict and r.returncode:
        raise RuntimeError(str(args[:4])+r.stderr[-700:])
    return r.stdout.strip()
def docker(*args,**opts):
    return cmd('docker',*args,**opts)
def dc(*args,**opts):
    return docker('compose','-p',project,'-f','compose.release.yaml','-f','benchmarks/night.yml',*args,**opts)
def pg(query,limit=90):
    return docker('exec',project+'-postgres-1','psql','-U','sutra','-Atq','-v','ON_ERROR_STOP=1','-c',query,limit=limit)
def guard():
    if time.time()>deadline or (OUT/'STOP').exists():
        raise InterruptedError('time limit or STOP requested')
    if shutil.disk_usage(OUT).free < 45*2**30:
        raise InterruptedError('disk reserve')
    status=ctypes.create_string_buffer(12)
    if ctypes.windll.kernel32.GetSystemPowerStatus(status) and status.raw[0]==0 and status.raw[2]<40:
        raise InterruptedError('battery below 40%')
    mem=(ctypes.c_ulonglong*8)()
    mem[0]=64
    if ctypes.windll.kernel32.GlobalMemoryStatusEx(mem) and mem[2]<650*2**20:
        raise InterruptedError('Windows memory reserve')
def stack(suffix):
    global project
    guard()
    dc('stop',limit=100)
    project='sutra-night-b2-'+suffix
    if docker('volume','ls','-q','--filter','name=^'+project+'_data$'):
        raise RuntimeError('Use a fresh project name')
    dc('up','-d','--wait','--wait-timeout','100','postgres','server',limit=140)
    pg('create extension if not exists pg_stat_statements')
def pretty(v):
    return str(round(v,3)) if isinstance(v,float) else str(v)
def report(state):
    text=['# Sutra v0.1.0-beta.2 on Docker Desktop','',state+' · '+stamp(),'',
    'Local measurements on a Ryzen 5 5600H, 12 logical CPUs, 16 GB host RAM, Docker limited to 5.79 GiB. One release server and PostgreSQL, synchronous commit on. See [methodology](../../README.md).','',
    '| Phase | Workers | Driver exit | Completed | Open | Other | p50 s | p95 s | p99 s | p99.9 s | DB MiB | WAL MiB |',
    '|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|']
    for r in rows:
        text.append('| '+' | '.join(map(pretty,[r[k] for k in 'name workers exit completed open other p50 p95 p99 p999 db wal'.split()]))+' |')
    text+=['','## Paced tests','','| Phase | Target/s | Accepted | Start errors | Completed/s (second half) | Backlog | Drain s | p99 s | Within limits |','|---|---:|---:|---:|---:|---:|---:|---:|---|']
    for r in rows:
        for s in r['steps']:
            text.append('| '+r['name']+' | '+' | '.join(pretty(s[k]) for k in 'rate started start_errors throughput backlog_end drain_seconds p99 sustainable'.split())+' |')
    text+=['','## Sampled resource use','','CPU is the sum across server, database and driver (100% = one logical core). Memory is the maximum sum of simultaneous Docker samples. The pilot only has partial resource coverage.','','| Phase | Samples | Mean CPU % | Peak MiB |','|---|---:|---:|---:|']
    series=[]
    for r in rows:
        points=r['resources']
        if points:
            cpu=statistics.mean(v[1] for v in points)
            mem=max(v[2] for v in points)
            text.append(f"| {r['name']} | {len(points)} | {cpu:.1f} | {mem:.1f} |")
            if r['name'].startswith('soak'):
                series.extend(points)
    if len(series)>1:
        text+=['','### Soak memory by sample','','![Combined container memory](memory.svg)']
        coords=' '.join(f'{40+810*i/(len(series)-1):.1f},{242-v[2]/20:.2f}' for i,v in enumerate(series))
        (REPORT/'memory.svg').write_text(f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 900 280"><rect width="900" height="280" fill="#171538"/><g fill="white" font-family="sans-serif"><text x="10" y="25">Container memory (MiB)</text><text x="10" y="47">4000</text><text x="12" y="242">0</text><text x="360" y="268">Samples in time order</text></g><path d="M40 42H850 M40 142H850 M40 242H850" stroke="#555570"/><polyline points="{coords}" fill="none" stroke="#f5b23c" stroke-width="2"/></svg>')
    if REPORT.parent.name == 'v0.1.0-beta.2':
        text=[line.replace('(../../README.md)','(../../../README.md)').replace('The pilot only has partial resource coverage.', 'Short trials can have very few samples.') for line in text]
    for name,data in [('README.md','\n'.join(text)+'\n'),('runs.json',json.dumps(rows,indent=2)+'\n')]:
        tmp=REPORT/(name+'.tmp')
        tmp.write_text(data,encoding='utf8')
        for attempt in range(6):
            try:
                tmp.replace(REPORT/name)
                break
            except PermissionError:
                if attempt == 5:
                    raise
                time.sleep(0.2 * 2**attempt)
def sample(name,driver):
    names=[project+'-server-1',project+'-postgres-1',driver]
    stats=docker('stats','--no-stream','--format','{{.Name}}|{{.CPUPerc}}|{{.MemUsage}}|{{.BlockIO}}',*names,limit=25,strict=False)
    measured=stamp()
    with (OUT/'stats.txt').open('a') as f:
        for line in stats.splitlines():
            print(measured,name,line,file=f)
    available=docker('exec',names[1],'df','-Pk','/var/lib/postgresql/data',strict=False)
    if available and int(available.splitlines()[-1].split()[-3])<25*1024**2:
        raise InterruptedError('Docker disk reserve')
def resources(name):
    groups={}
    for line in (OUT/'stats.txt').read_text().splitlines():
        parts=line.split()
        if len(parts)<3 or parts[1]!=name: continue
        m=re.search(r'\|([0-9.]+)%\|([0-9.]+)([KMG]iB)',line)
        if m:
            groups.setdefault(parts[0],[]).append((float(m[1]),float(m[2])*{'GiB':1024,'MiB':1,'KiB':1/1024}[m[3]]))
    return [[t,round(sum(x for x,y in v),2),round(sum(y for x,y in v),2)] for t,v in groups.items() if len(v)==3]
def run(name,scenario,workers=4,extra=(),timeout=1800,fault=None,attach=False):
    guard()
    log('BEGIN',name,project)
    driver=project+'-driver' if attach else project+'-'+name
    t=time.time()
    baseline=0 if attach else int(pg('select wal_bytes::bigint from pg_stat_wal'))
    since="to_timestamp(0)" if attach else pg("select extract(epoch from clock_timestamp())")
    if not attach:
        since='to_timestamp('+since+')'
        docker('run','-d',*(['--cpuset-cpus',os.environ['BENCH_CPUSET']] if os.getenv('BENCH_CPUSET') else []),'--name',driver,'--network',project+'_default','--memory','1500m','--log-opt','max-size=12m','--log-opt','max-file=2',
        '-e','GOMAXPROCS='+os.getenv('BENCH_PROCS','4'),'-e','GOMEMLIMIT='+os.getenv('BENCH_HEAP','135MiB'),'-v',str(OUT)+':/results','golang:1.27.5-bookworm','/results/load',
        '-url','http://server:7233','-db','host=postgres port=5432 user=sutra password=local-only dbname=sutra sslmode=disable',
        '-worker-bin','/results/worker','-chaos','external','-stack','single','-workers',workers,'-scenario',scenario,
        '-label',name,'-json','/results/'+name+'.json','-out','/results/'+name+'.md',*extra)
    injected=None
    last=0
    try:
        while docker('inspect','-f','{{.State.Running}}',driver)=='true':
            guard()
            elapsed=time.time()-t
            if elapsed>timeout:
                log('timeout',name)
                docker('kill',driver)
                break
            if fault and elapsed>=18 and not injected:
                log('restarting',fault)
                docker('restart','-t','2',project+'-'+fault+'-1',limit=90)
                injected=round(time.time()-t,2)
            if time.time()-last>=30:
                sample(name,driver)
                last=time.time()
            time.sleep(2 if os.getenv('BENCH_PROCS') else (5 if elapsed<30 else 10))
    finally:
        if docker('inspect','-f','{{.State.Running}}',driver,strict=False)=='true':
            docker('kill',driver,strict=False)
        (OUT/(name+'.log')).write_text(docker('logs',driver,strict=False),encoding='utf8')
    code=int(docker('inspect','-f','{{.State.ExitCode}}',driver))
    data=OUT/(name+'.json')
    cap=json.loads(data.read_text()) if data.exists() else {}
    sql=f"""select count(*) filter(where status='COMPLETED'), count(*) filter(where status='RUNNING'),
    count(*) filter(where status not in ('RUNNING','COMPLETED')),
    coalesce(array_to_string(percentile_cont(array[0.5,0.95,0.99,0.999]) within group(order by extract(epoch from closed_at-created_at)) filter(where status='COMPLETED'),'|'),'0|0|0|0'),
    pg_database_size(current_database())/1048576, (select (wal_bytes::bigint-{baseline})/1048576 from pg_stat_wal),
    count(*)-count(distinct workflow_id)
    from runs where created_at >= {since}"""
    vals=list(map(float,pg(sql,180).split('|')))
    r=dict(zip('completed open other p50 p95 p99 p999 db wal duplicates'.split(),vals))
    r.update(name=name,workers=workers,exit=code,steps=cap.get('steps',[]),scenario=scenario,finished=stamp(),restart=fault,restart_return_s=injected,params=list(extra))
    if scenario=='L9':
        r['probe']=cap
    r['resources']=resources(name)
    r['history']=[line for line in (OUT/(name+'.log')).read_text(encoding='utf8').splitlines() if line.startswith(('- event history:', '- activity steps re-run', '- runs:'))]
    r['peak_target']=cap.get('max_sustainable_rate',0)
    r['accepted_missing']=cap.get('lost')
    rows.append(r)
    report('In progress')
    log('END',name,code,vals)
    return r

def main():
    pilot=run('pilot','C',attach=True)
    peak=max([s['rate'] for s in pilot['steps'] if s['sustainable']] or [10])
    log('pilot rate',peak)
    stack('bursts')
    for w in (2,4,8,8,4,2):
        run('burst'+str(len(rows)),'L1',w,['-n',2000])
    for target in ('server','postgres'):
        stack('fault'+target)
        run('restart-'+target,'L4',4,['-n',4000],timeout=1200,fault=target)
    for size in (10000,50000,100000):
        if time.time()-start>9000: break
        stack('park'+str(size))
        r=run('sleep'+str(size),'L9',8,['-open',size],timeout=2300)
        if r['open']<size*0.95: break
    stack('soak')
    rate=max(1,int(.8*peak))
    for i in range(12):
        log('soak',i+1,rate)
        r=run('soak%02d'%(i+1),'C',4,['-rates',rate,'-step','1800s'],timeout=2700)
        if not r['steps'] or r['open'] or r['exit']!=0:
            log('incomplete window, preserving database and reducing load')
            stack('retry'+str(i))
            rate=max(1,int(rate*.65))
        elif not r['steps'][0]['sustainable']:
            rate=max(1,int(rate*.8))
        elif i>=1 and r['p99']<1 and rate<int(.95*peak):
            rate+=1
        (OUT/'sql-hotspots.txt').open('a').write(stamp()+'\n'+pg("select queryid,calls,round(total_exec_time::numeric,1),shared_blks_read,shared_blks_hit from pg_stat_statements order by total_exec_time desc limit 12")+'\n')
    run('final-burst','L1',4,['-n',2000])
    stack('repeat')
    run('repeat','C',4,['-rates','10,20,30,40,50,65,80,100,130,160,200,300','-step','45s'])
    report('Finished · inspect individual results for failures')
if __name__=='__main__':
    ctypes.windll.kernel32.SetThreadExecutionState(0x80000001)
    try:
        main()
    except BaseException as exc:
        traceback.print_exc()
        report('Interrupted · '+type(exc).__name__)
    finally:
        try:
            dc('stop',strict=False,limit=100)
        finally:
            ctypes.windll.kernel32.SetThreadExecutionState(0x80000000)
            log('STOPPED')
