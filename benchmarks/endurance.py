"""48-hour mixed workload following the baseline. Arguments are prior supervisor PIDs."""
import ctypes as ct
import os
import sys
import time
import traceback

import night as b

kernel = ct.windll.kernel32
kernel.OpenProcess.restype = ct.c_void_p
kernel.WaitForSingleObject.argtypes = [ct.c_void_p, ct.c_ulong]
handles = [kernel.OpenProcess(0x100000, False, int(pid)) for pid in sys.argv[1:]]
base = b.OUT
b.REPORT = b.REPORT / 'endurance'
b.REPORT.mkdir(exist_ok=True)
b.OUT = base / ('endurance-'+str(os.getpid()))
b.OUT.mkdir(exist_ok=False)
for binary in ('worker', 'load'):
    b.shutil.copyfile(base / binary, b.OUT / binary)
b.deadline = time.time() + 60*3600
original_guard = b.guard

def guard():
    original_guard()
    if (base / 'STOP').exists():
        raise InterruptedError('STOP requested')
    (b.OUT/'heartbeat.txt').write_text(b.stamp())

b.guard = guard

def summary():
    rows = b.rows
    passed = [r for r in rows if not r['exit'] and not r['duplicates'] and not r['other'] and not r['open']]
    text = ['# Mixed workload totals', '', b.stamp(), '',
            f'Completed workflows in clean phases: {int(sum(r["completed"] for r in passed)):,}',
            f'Phases with clean exits and no duplicate IDs, open or failed runs: {len(passed)} of {len(rows)}',
            '', 'Cumulative counts across separate trials. These are neither simultaneous runs nor a throughput figure.',
            '', '[Latency, resource samples and individual trials](README.md)', '',
            '| Scenario | Trials | Clean trials | Completed in clean trials |',
            '|---|---:|---:|---:|']
    for s in sorted({r['scenario'] for r in rows}):
        clean = [r for r in passed if r['scenario']==s]
        text.append(f'| {s} | {sum(r["scenario"]==s for r in rows)} | {len(clean)} | {int(sum(r["completed"] for r in clean)):,} |')
    (b.REPORT/'summary.md').write_text('\n'.join(text)+'\n',encoding='utf8')

def main():
    b.log('QUEUED',os.getpid(),sys.argv[1:])
    while any(h and kernel.WaitForSingleObject(h,0)==258 for h in handles):
        guard()
        (b.OUT/'heartbeat.txt').write_text('Waiting for previous supervisors '+b.stamp())
        time.sleep(30)
    guard()
    if b.docker('ps','-q','--filter','name=sutra-night-b2'):
        raise RuntimeError('Earlier benchmark containers still active')
    b.log('START 48h',b.stamp())
    failures = 0
    for cycle in range(1000):
        guard()
        if b.deadline-time.time()<120: break
        b.project = 'sutra-night-b2-endurance-'+str(os.getpid())+'-'+str(cycle)
        if b.project+'_data' in b.docker('volume','ls','-q').splitlines():
            raise RuntimeError('Refusing existing volume')
        workers = (8,12,4)[cycle%3]
        plan = [('L1',['-n',10000]), ('L5',[]), ('L3',[]), ('L6',[]),
                ('L2',['-timers',10000]), ('C',['-rates','25,35,45,60,80,120,180,250','-step','120s']),
                ('C',['-rates',str((25,30,35)[cycle%3]),'-step','1800s'])]
        try:
            b.dc('up','-d','--wait','--wait-timeout','120','postgres','server',limit=150)
            b.pg('create extension if not exists pg_stat_statements')
            for i,(scenario,args) in enumerate(plan):
                guard()
                if b.deadline-time.time()<120: break
                name=f'round{cycle:03d}-{i}-{scenario.lower()}'
                row=b.run(name,scenario,workers,args,timeout=3000 if scenario=='C' else 1200)
                summary()
                b.docker('rm',b.project+'-'+name,strict=False)
                if row['exit'] or row['open']:
                    b.log('review failed phase',name)
            failures=0
        except InterruptedError as exc:
            if 'memory reserve' not in str(exc): raise
            b.log('Memory pressure, cooling down',b.project)
            b.dc('stop',limit=120,strict=False)
            cooldown()
        except Exception:
            traceback.print_exc()
            failures+=1
            if failures>=3: raise
            time.sleep(30)
        finally:
            b.dc('stop',limit=120,strict=False)
    b.report('Finished')

def cooldown():
    while time.time()<b.deadline:
        time.sleep(60)
        try:
            guard()
        except InterruptedError as exc:
            if 'memory reserve' in str(exc): continue
            raise
        mem=(ct.c_ulonglong*8)()
        mem[0]=64
        if kernel.GlobalMemoryStatusEx(mem) and mem[2]>1800*2**20:
            b.log('Memory recovered')
            return
    raise InterruptedError('time limit')

if __name__=='__main__':
    kernel.SetThreadExecutionState(0x80000001)
    b.deadline=time.time()+48*3600
    try:
        main()
    except BaseException as exc:
        traceback.print_exc()
        b.report('Stopped: '+str(exc)[:80])
    finally:
        kernel.SetThreadExecutionState(0x80000000)
        b.log('STOPPED')
