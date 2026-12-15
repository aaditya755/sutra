"""Recount the 14–15 December 2026 snapshot using only Python's standard library."""
import csv
from collections import Counter
from pathlib import Path
from statistics import median

root = Path(__file__).resolve().parent / "results"


def rows(path):
    with (root / path).open(encoding="utf-8", newline="") as source:
        return list(csv.DictReader(source))


def check(label, actual, expected):
    if actual != expected:
        raise ValueError(f"{label}: got {actual}, expected {expected}")


def total(records, column):
    return sum(int(row[column].removesuffix(".0")) for row in records)


mac = rows("2026-12-14-15/mac.csv")
windows = [r for r in rows("v0.1.0-beta.2/phases.csv") if r["included"] == "True"]
check("distinct Mac phases", len({r["phase"] for r in mac}), len(mac))
check("distinct Windows phases", len({(r["suite"], r["name"]) for r in windows}), len(windows))
for row in mac:
    for key in ("ids", "expected"):
        check(row["phase"], row[key], row["runs"])
    check(row["phase"], int(row["completed"]) + int(row["timed_out"]), int(row["runs"]))
    for key in ("unfinished", "bad_histories", "bad_activities"):
        check(row["phase"], int(row[key]), 0)
for key in ("open", "other", "duplicates", "exit"):
    check(key, total(windows, key), 0)
# Only some Windows scenarios record the accepted-but-missing counter.
check("reported missing", total([r for r in windows if r["accepted_missing"]], "accepted_missing"), 0)

daily = Counter()
for name, records, expected in (
    ("Mac", mac, (482, 5253000, 67553746, 482)),
    ("Windows", windows, (679, 5352650, 49697418, 510)),
    ("Combined", mac + windows, (1161, 10605650, 117251164, 992)),
):
    n = len(records)
    done = total(records, "completed")
    events = total(records, "events")
    covered = sum(int(r["events"]) > 0 for r in records)
    check(name, (n, done, events, covered), expected)
    print(f"{name}: {done:,} completions in {n:,} phases, {events:,} events in {covered:,} phases")

for row in mac + windows:
    daily[row["finished"][:10]] += int(row["completed"].removesuffix(".0"))
check("IST completions", dict(daily), {"2026-12-14": 9049450, "2026-12-15": 1556200})
for day, count in sorted(daily.items()):
    print(f"{day} IST: {count:,} completions by phase finish date")

drills = [r for r in mac if r["scenario"] == "B1"]
times = [float(r["recovery_seconds"]) for r in drills]
check("worker drills", (len(drills), median(times), max(times)), (36, 3.5, 4.7))
for row in drills:
    check(row["phase"], (row["passed"], row["workers"], row["activities"]), ("True", "4", "600"))
misses = [r for r in mac if r["passed"] == "False"]
check("Mac misses", (len(misses), total(misses, "completed"), {r["scenario"] for r in misses}),
      (9, 564000, {"steady"}))
check("planned timeouts", total(mac, "timed_out"), 150000)
restarts = [r for r in windows if r["scenario"] == "L4"]
check("restart tests", (len(restarts), total(restarts, "completed")), (2, 8000))
print("Mac: 36/36 worker drills passed, 9 steady-load misses, 150,000 planned timeouts")
print("Windows: 8,000 completions across two restart trials")
