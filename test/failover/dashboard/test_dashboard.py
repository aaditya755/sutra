import json
from pathlib import Path
from tempfile import TemporaryDirectory
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import server


class DashboardTests(unittest.TestCase):
    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        (root/'revision').write_text('abcd')
        self.out = root/'out'
        self.out.mkdir()
        self.events = self.out/'events.jsonl'
        self.events.write_text('{"event":"sample","elapsed":1,"completed":0,"running":1,"other":0,"bytes":100}\n')
        self.starts = self.out/'starts.tsv'
        self.starts.write_bytes(b'one\tid\t100000\t3\ntwo\tid\t103000\t')
        self.r = server.Reader(root)

    def test_split_and_repeated_reads(self):
        self.assertEqual(self.r.read()['starts'],1)
        with self.starts.open('ab') as f:
            f.write(b'8\nthree\tUNKNOWN\t104000\t5000\n')
        with self.events.open('a') as f:
            f.write('{"event":"sample","elapsed":3,"completed":2,"running":1,"other":0,"bytes":200}\n')
        for _ in range(2):
            s = self.r.read()
            self.assertEqual((s['starts'],s['unknown'],s['p50'],s['p99']),(3,1,3,8))
            self.assertEqual(s['samples'][-1][-1],1)
        self.starts.write_bytes(b'one\tid\t100000\t4\n')
        self.assertEqual(self.r.read()['starts'],1)

    def test_audit_error_retains_failure(self):
        with self.events.open('a') as f:
            f.write('{"event":"failed","elapsed":1801,"completed":17999,"mismatches":1}\n')
            f.write('{"event":"error","elapsed":1802,"reason":"private"}\n')
        target=self.out/'report.md'
        with patch.object(server,'probe',side_effect=AssertionError):
            server.refresh(SimpleNamespace(),self.r,True,target)
        body=target.read_text()
        self.assertIn('Run ID mismatches | 1',body)
        self.assertNotIn('private',body)
        self.assertIn('ERROR',body)

    def test_units(self):
        self.assertEqual(server.mib('1.5GiB / 2GiB'),1536)
        self.assertEqual(server.mib('512KiB / 1GiB'),0.5)
