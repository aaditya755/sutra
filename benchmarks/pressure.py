"""Run a fixed-rate sweep around the observed knee after the main suite exits."""
import ctypes
import json
import os
import time
import traceback

import night as bench


def pressure():
    source = bench.REPORT / 'runs.json'
    bench.rows[:] = json.loads(source.read_text(encoding='utf-8'))
    if bench.rows[-1]['name'] != 'repeat':
        raise RuntimeError('A completed baseline sweep is required')
    rates = [r['peak_target'] for r in bench.rows if r['name'] in ('pilot', 'repeat')]
    if not min(rates):
        raise RuntimeError('No successful capacity step')
    knee = min(rates)
    bench.project = 'sutra-night-b2-repeat'
    for workers in (4, 8, 2):
        if time.time() + 1800 > bench.deadline:
            break
        bench.stack('pressure' + str(workers))
        targets = sorted({max(1, round(knee * m)) for m in (0.9, 1, 1.1, 1.2, 1.4, 1.7, 2.1, 2.6)})
        bench.run('pressure' + str(workers), 'C', workers,
                  ['-rates', ','.join(map(str, targets)), '-step', '300s'], timeout=3300)
    bench.report('Finished · inspect failed steps, start errors and driver exits before comparing rates')


if __name__ == '__main__':
    bench.deadline = float(os.environ.get('SUTRA_BENCH_DEADLINE', bench.deadline))
    # Allow the overnight supervisor to finish without running competing workloads.
    import sys
    if '--wait' in sys.argv:
        while time.time() < bench.deadline:
            progress = (bench.OUT / 'progress.log').read_text(encoding='utf-8')
            if 'STOPPED' in progress:
                break
            if (bench.OUT / 'STOP').exists():
                sys.exit(0)
            time.sleep(15)
        else:
            sys.exit('Baseline did not finish in time')
    if not (bench.REPORT / 'README.md').read_text(encoding='utf-8').splitlines()[2].startswith('Finished'):
        sys.exit('Incomplete baseline, skipping pressure tests')
    ctypes.windll.kernel32.SetThreadExecutionState(0x80000001)
    try:
        pressure()
    except Exception as error:
        traceback.print_exc()
        if bench.rows:
            bench.report('Pressure suite interrupted · ' + type(error).__name__)
        raise
    finally:
        if bench.project.startswith('sutra-night-b2-pressure'):
            bench.dc('stop', strict=False, limit=100)
        ctypes.windll.kernel32.SetThreadExecutionState(0x80000000)
        bench.log('STOPPED')
