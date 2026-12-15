"""Unpaced burst workload. Only successful disposable projects are recycled."""
import os, sys, time, uuid, traceback
import night as b

base=b.OUT
lane=int(sys.argv[1])
b.deadline=float(sys.argv[2])
large='--large' in sys.argv[3:]
tag=('large-' if large else 'burst-')+str(lane)+'-'+uuid.uuid4().hex[:10]
b.OUT=base/tag
b.OUT.mkdir()
b.REPORT=b.REPORT/tag
b.REPORT.mkdir()
for f in ('load','worker'):
    b.shutil.copyfile(base/f,b.OUT/f)
tuned=lane==12
if tuned:
    os.environ.update(BENCH_PROCS='12',BENCH_HEAP='256MiB')
    compose=b.dc
    b.dc=lambda *args,**kwargs: compose('-f','benchmarks/capacity.yml',*args,**kwargs)
original=b.guard
def guard():
    original()
    if (base/'STOP').exists(): raise InterruptedError('STOP')
    (b.OUT/'heartbeat.txt').write_text(b.stamp())
b.guard=guard

def main():
    if b.docker('ps','-q','--filter','name=sutra-night-b2'):
        raise RuntimeError('Other benchmark active')
    b.log(tag,'deadline',b.datetime.datetime.fromtimestamp(b.deadline))
    failures=0
    pools=[32,20,12,44]
    times={k:[] for k in pools}
    for i in range(1000):
        guard()
        if b.deadline-time.time()<600: break
        mem=(b.ctypes.c_ulonglong*8)()
        mem[0]=64
        while b.ctypes.windll.kernel32.GlobalMemoryStatusEx(mem) and mem[2]<1550*2**20:
            time.sleep(60)
            guard()
        b.project='sutra-night-b2-'+tag+'-'+str(i)
        if b.project+'_data' in b.docker('volume','ls','-q').splitlines():
            raise RuntimeError('Existing volume')
        if tuned:
            # Compare complete, identical cycles including teardown and startup.
            if i<4:
                pool=pools[i]
            elif i%8==7:
                pool=pools[(i//8)%4]
            else:
                pool=min(pools,key=lambda k:b.statistics.mean(times[k][-3:]) if times[k] else float('inf'))
            os.environ['BENCH_POOL']=str(pool)
            b.log('pool',pool)
            cycle_start=time.monotonic()
        clean=False
        try:
            b.dc('up','-d','--wait','--wait-timeout','120','postgres','server',limit=150)
            b.pg('create extension if not exists pg_stat_statements')
            plan=[('L2',['-timers',10000]),('L1',['-n',5000]),('L5',[]),('L2',['-timers',10000])]
            if large:
                plan=[('L2',['-timers',20000]),('L1',['-n',10000]),('L5',[]),('L2',['-timers',20000])]
            if i==0 and not tuned: plan.insert(0,('L1',['-n',2000]))
            if tuned:
                assert b.pg('show synchronous_commit')=='on' and b.pg('show fsync')=='on'
            for j,(scenario,args) in enumerate(plan):
                guard()
                name=f'b{i:03d}-{j}-{scenario.lower()}'
                workers=4 if tuned else (4,8,2)[i%3]
                if large and scenario=='L2':
                    workers=6
                r=b.run(name,scenario,workers,args,timeout=1800)
                if tuned:
                    lines=(b.OUT/(name+'.log')).read_text(encoding='utf8').splitlines()
                    r.update(pool=pool,driver_procs=12,shared_buffers_mb=768,throughput_line=next((v for v in lines if 'throughput:' in v),None))
                    b.report('In progress')
                    b.log(r['throughput_line'])
                if r['exit'] or r['open'] or r['other'] or r['duplicates'] or r['completed']!=(args[-1] if args else 200):
                    raise RuntimeError('Unclean trial '+name)
                b.docker('rm',b.project+'-'+name)
            clean=True
            failures=0
        except InterruptedError as exc:
            if 'memory reserve' not in str(exc): raise
            b.log('Cooling down',exc)
        except Exception:
            traceback.print_exc()
            failures+=1
            if failures>=3: raise
        finally:
            if clean:
                b.dc('down','--volumes',limit=120)
            else:
                b.dc('stop',limit=120)
        if clean and tuned:
            times[pool].append(time.monotonic()-cycle_start)
            b.log('cycle durations',times)
        if not clean: time.sleep(90)

if __name__=='__main__':
    b.ctypes.windll.kernel32.SetThreadExecutionState(0x80000001)
    try:
        main()
        b.report('Finished')
    except BaseException as exc:
        b.report('Stopped '+str(exc)[:90])
        raise
    finally:
        b.ctypes.windll.kernel32.SetThreadExecutionState(0x80000000)
