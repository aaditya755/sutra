"""Read-only tally of recorded beta.2 trials, excluding interrupted phases."""
from collections import Counter
import json
from pathlib import Path
import re

root = Path(__file__).resolve().parent / 'results/v0.1.0-beta.2'
totals = Counter()
events = 0
excluded = 0
for path in sorted(root.rglob('runs.json')):
    for row in json.loads(path.read_text(encoding='utf8')):
        if any(row[k] for k in ('exit', 'open', 'other', 'duplicates')) or row.get('accepted_missing'):
            excluded += 1
            continue
        totals[row['scenario']] += int(row['completed'])
        for line in row['history']:
            match = re.match(r'- event history: ([0-9]+) events', line)
            if match:
                events += int(match[1])
print('Cumulative across trials, including paced tests that missed throughput targets.')
print(f'Completed workflows: {sum(totals.values()):,} | Excluded phases: {excluded}')
print(f'History events in explicit event reports: {events:,}')
for scenario, count in sorted(totals.items()):
    print(f'{scenario}: {count:,}')
