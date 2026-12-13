"""Summarize a successful default Docker run from stdin."""
import statistics
import sys
from collections import defaultdict

rows = defaultdict(list)
passed = False
for line in sys.stdin:
    if line.strip() == "PASS":
        passed = True
    if line.startswith("BenchmarkPollDecode/"):
        fields = line.split()
        name = fields[0].rsplit("-", 1)[0].split("/", 1)[1]
        rows[name].append((int(fields[2]), int(fields[fields.index("B/op") - 1])))
if not passed or len(rows) != 18 or any(len(v) != 5 for v in rows.values()):
    sys.exit("Expected a successful run with five samples for all 18 cases")
print("case,median_ns_per_op,median_go_bytes_per_op")
for name, samples in rows.items():
    print(name, *map(statistics.median, zip(*samples)), sep=",")
