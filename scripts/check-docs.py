"""Validate relative Markdown file links without network access."""
import re
import subprocess
import sys
from pathlib import Path
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parents[1]
links = re.compile(r"!?\[[^\]]*\]\(([^)\s]+)\)")
files = subprocess.check_output(
    ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "*.md"],
    cwd=ROOT,
).decode().split("\0")
errors = 0
checked = 0
for name in sorted(set(files) - {""}):
    page = ROOT / name
    if not page.is_file():
        continue
    fence = False
    for line_no, line in enumerate(page.read_text(encoding="utf-8").splitlines(), 1):
        if line.lstrip().startswith(("\x60\x60\x60", "~~~")):
            fence = not fence
            continue
        if fence:
            continue
        for link in links.findall(line):
            url = urlsplit(link)
            if url.scheme or url.netloc or not url.path:
                continue
            target = (page.parent / unquote(url.path)).resolve()
            checked += 1
            if not target.is_relative_to(ROOT) or not target.exists():
                print(f"{name}:{line_no}: broken local link {link}")
                errors += 1
print(f"Checked {checked} relative links, {errors} errors")
sys.exit(bool(errors))
