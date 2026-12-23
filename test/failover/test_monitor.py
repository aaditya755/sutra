"""Offline audit checks with synthetic rows. No Docker calls."""
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import monitor


class AuditTest(unittest.TestCase):
    def test_reconcile(self):
        with tempfile.TemporaryDirectory() as d:
            starts = Path(d) / 'starts.tsv'
            starts.write_text(''.join(f'ha-{i:06d}\t{monitor.UUID(int=i)}\t0\t5\n' for i in range(1, 18001)))
            runs = '\n'.join(f'ha-{i:06d}|{monitor.UUID(int=i)}|COMPLETED' for i in range(1, 18001))
            for name, records, steps in [
                ('pass', runs, '54000|3'),
                ('missing', runs.split('\n', 1)[1], '54000|3'),
                ('duplicate', runs.replace('ha-000002', 'ha-000001'), '54000|3'),
                ('wrong run', runs.replace(str(monitor.UUID(int=1)), str(monitor.UUID(int=3))), '54000|3'),
                ('stuck', runs.replace('COMPLETED', 'RUNNING', 1), '54000|3'),
                ('missing step', runs, '53999|3'),
            ]:
                with self.subTest(name=name), patch.object(monitor, 'starts', starts), \
                     patch.object(monitor, 'db', 'standby'), patch.object(monitor, 'event') as event, \
                     patch.object(monitor, 'database_rows', return_value=(r.split('|') for r in records.splitlines())), \
                     patch.object(monitor, 'sql', return_value=steps):
                    if name == 'pass':
                        monitor.audit()
                        self.assertEqual(event.call_args.args[0], 'passed')
                    else:
                        with self.assertRaises(RuntimeError):
                            monitor.audit()

    def test_no_promotion_with_primary_running(self):
        with patch.object(monitor, 'sample', return_value=(20, 15, 5)), \
             patch.object(monitor, 'sql', return_value='sync') as sql, \
             patch.object(monitor, 'event'), \
             patch.object(monitor, 'compose', side_effect=['', 'primary\nstandby']):
            with self.assertRaisesRegex(RuntimeError, 'primary still running'):
                monitor.fault('primary')
            self.assertEqual(sql.call_count, 1)

    def test_endurance(self):
        schedule = monitor.schedule_for(172800)
        self.assertEqual(len(schedule), 9)
        self.assertEqual(schedule[4], (86400, 'primary'))
        self.assertEqual(monitor.slot('ha-1728000', 1728000), 1727999)
        with self.assertRaises(ValueError):
            monitor.slot('ha-1728001', 1728000)
        with self.assertRaises(ValueError):
            monitor.schedule_for(999)

    def test_sample_counts_only_new_runs(self):
        a, b = str(monitor.UUID(int=7)), str(monitor.UUID(int=9))
        usage = monitor.shutil._ntuple_diskusage(0, 0, 50*1024**3)
        with patch.object(monitor, 'counted', 0), patch.object(monitor, 'counted_to', str(monitor.UUID(int=0))), \
             patch.object(monitor, 'event'), patch.object(monitor.shutil, 'disk_usage', return_value=usage), \
             patch.object(monitor, 'compose', return_value=f'fs 1 1 {40*1024**2} 1% /'), \
             patch.object(monitor, 'sql', side_effect=[f'90|{a}|100|6|0|1000', f'50|{b}|60|7|1|1000']) as sql:
            self.assertEqual(monitor.sample(), (100, 94, 6))
            self.assertEqual(monitor.sample(), (150, 142, 7))
            self.assertIn(a, sql.call_args.args[0])

    def test_all_servers_behind_load_balancer(self):
        conf = (Path(monitor.__file__).parent / 'nginx.conf').read_text()
        for i in (1, 2, 3):
            self.assertIn(f'server sutra-{i}:7233', conf)
