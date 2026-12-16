"""Check the built site: one H1, unique titles and descriptions, canonical URLs, sitemap."""
import re
import sys
from html import unescape
from pathlib import Path

site = Path(__file__).resolve().parents[1] / "site"
base = "https://debrajrout.github.io/sutra/"
errors, seen = [], {}
sitemap = (site / "sitemap.xml").read_text(encoding="utf-8")
pages = [p for p in sorted(site.rglob("*.html")) if p.name != "404.html"]
for page in pages:
    html = page.read_text(encoding="utf-8")
    name = page.relative_to(site).as_posix()
    url = base + name.removesuffix("index.html")

    def one(label, pattern):
        found = re.findall(pattern, html, re.S)
        if len(found) != 1:
            errors.append(f"{name}: expected one {label}, found {len(found)}")
            return ""
        return unescape(found[0]).strip()

    one("H1", r"<h1[ >](.*?)</h1>")
    one("og:image", r'<meta property="og:image" content="([^"]+)"')
    for label, text, low, high in (
        ("title", one("title", r"<title>(.*?)</title>"), 10, 75),
        ("description", one("description", r'<meta name="description" content="([^"]*)"'), 60, 170),
    ):
        if not low <= len(text) <= high:
            errors.append(f"{name}: {label} has {len(text)} characters")
        if (label, text) in seen:
            errors.append(f"{name}: same {label} as {seen[label, text]}")
        seen[label, text] = name
    if one("canonical", r'<link rel="canonical" href="([^"]+)"') != url:
        errors.append(f"{name}: wrong canonical URL")
    if f"<loc>{url}</loc>" not in sitemap:
        errors.append(f"{name}: missing from sitemap.xml")
print("\n".join(errors) or f"Checked {len(pages)} pages, 0 errors")
sys.exit(bool(errors) or not pages)
