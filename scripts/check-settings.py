"""Check that the settings page lists exactly the SUTRA_* settings the server uses."""
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
DOCS = "docs/reference/settings.md"

# Names in the server code that do not belong on the page, and why.
SKIP = {
    "SUTRA_TEST_FAULT": "fault injection for end-to-end tests, see internal/testfault",
    "SUTRA_TEST_FAULTS": "turns the fault injection on",
    "SUTRA_TEST_PANIC": "panic injection for end-to-end tests",
    "SUTRA_TEST_STALL_AFTER": "stall injection for end-to-end tests",
}

# The last character is never "_", so the "SUTRA_*" wildcard in prose is not a name.
NAME = re.compile(r"\bSUTRA_[A-Z0-9_]*[A-Z0-9]\b")


def find(path):
    """Map each name in a file to the first place it appears."""
    found = {}
    for line_no, line in enumerate((ROOT / path).read_text(encoding="utf-8").splitlines(), 1):
        for name in NAME.findall(line):
            found.setdefault(name, f"{path}:{line_no}")
    return found


files = subprocess.check_output(
    ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "cmd/*.go", "internal/*.go"],
    cwd=ROOT,
).decode().split("\0")
used = {}
for path in sorted(set(files) - {""}):
    if not path.endswith("_test.go") and (ROOT / path).is_file():
        used = find(path) | used
documented = find(DOCS)

errors = 0
for name in sorted(used.keys() - documented.keys() - SKIP.keys()):
    print(f"{used[name]}: {name} is missing from {DOCS}")
    errors += 1
for name in sorted(documented.keys() - used.keys()):
    print(f"{documented[name]}: {name} is not used by the server")
    errors += 1
for name in sorted(SKIP.keys() - used.keys() | SKIP.keys() & documented.keys()):
    print(f"scripts/check-settings.py: remove {name} from SKIP, it is documented or no longer used")
    errors += 1
print(f"Checked {len(used.keys() - SKIP.keys())} settings, {errors} errors")
sys.exit(bool(errors))
