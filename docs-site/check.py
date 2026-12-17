"""Check the built site: one H1, unique titles and descriptions, canonical URLs, sitemap."""
import json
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

    if 'role="dialog" aria-label="Search documentation"' not in html:
        errors.append(f"{name}: missing accessible search label")
    one("H1", r"<h1[ >](.*?)</h1>")
    image = one("og:image", r'<meta property="og:image" content="([^"]+)"')
    if image != base + "social-preview.png" or not (site / "social-preview.png").is_file():
        errors.append(f"{name}: missing or incorrect preview image")
    if one("og:url", r'<meta property="og:url" content="([^"]+)"') != url:
        errors.append(f"{name}: social URL differs from canonical")
    data = one("structured data", r'<script type="application/ld\+json">(.*?)</script>')
    if data:
        schema = json.loads(data)
        expected = "SoftwareSourceCode" if name == "index.html" else "TechArticle"
        if schema.get("@type") != expected or schema.get("url") != url:
            errors.append(f"{name}: incorrect structured data")
    if 'name="robots" content="noindex' in html:
        errors.append(f"{name}: unexpected noindex")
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
if 'name="robots" content="noindex"' not in (site / "404.html").read_text(encoding="utf-8"):
    errors.append("404 page must be excluded from search results")
index = json.loads((site / "search/search_index.json").read_text(encoding="utf-8"))
indexed = {doc["location"].split("#")[0] for doc in index["docs"]}
for page in pages:
    slug = page.relative_to(site).as_posix().removesuffix("index.html")
    if slug not in indexed:
        errors.append(f"{slug}: absent from local search index")
print("\n".join(errors) or f"Checked {len(pages)} pages, 0 errors")
sys.exit(bool(errors) or not pages)
