"""Build the website from docs/ while those files stay readable on GitHub."""
import json
import posixpath
import re
from pathlib import Path

from mkdocs.exceptions import PluginError
from mkdocs.structure.files import File

ROOT = Path(__file__).resolve().parents[1]
SITE = Path(__file__).resolve().parent
REPO = "https://github.com/debrajrout/sutra"
PAGES = json.loads((SITE / "pages.json").read_text(encoding="utf-8"))
LINK = re.compile(r"(\]\()([^)\s]+)(\))")
FENCE = re.compile(r"\s*(`{3,}|~{3,})")
ITEM = re.compile(r"\s*([-*]|\d+\.)\s")


def slugify(text, sep):
    """Match GitHub heading anchors, so the same links work in both places."""
    return re.sub(r"[^\w\- ]", "", text.strip().lower()).replace(" ", sep)


def on_config(config):
    config.mdx_configs.setdefault("toc", {})["slugify"] = slugify
    return config


def on_files(files, config):
    for name in ("site.css", "sutra-mark.svg", "lab.js"):
        files.append(File.generated(config, name, content=(SITE / name).read_text(encoding="utf-8")))
    return files


def on_page_markdown(markdown, page, config, files):
    src = page.file.src_uri
    if src not in PAGES:
        raise PluginError(f"Add a title and description for {src} to docs-site/pages.json")
    page.meta["title"], page.meta["description"] = PAGES[src]
    if src == "README.md":
        page.meta["hide"] = ["navigation", "toc"]
        home = (SITE / "home.md").read_text(encoding="utf-8").replace("](../docs/", "](")
        _, section, directory = markdown.partition("## Workflow patterns")
        if not section:
            raise PluginError("Missing Workflow patterns section in docs/README.md")
        markdown = home + "\n" + section + directory

    def rewrite(match):
        target, mark, anchor = match[2].partition("#")
        if not target or re.match(r"[a-z]+:", target):
            return match[0]
        path = posixpath.normpath(posixpath.join("docs", posixpath.dirname(src), target))
        if path.startswith("docs/") and files.get_file_from_path(path[5:]):
            known = files.get_file_from_path(path[5:])
            if not known.inclusion.is_excluded():
                return match[0]
        kind = "tree" if (ROOT / path).is_dir() else "blob"
        return f"{match[1]}{REPO}/{kind}/main/{path}{mark}{anchor}{match[3]}"

    out, fence, note = [], "", False
    for line in markdown.splitlines():
        mark = FENCE.match(line)
        if mark:
            if not fence:
                fence = mark[1]
            elif mark[1].startswith(fence):
                fence = ""
            out.append(line)
            continue
        if fence:
            out.append(line)
            continue
        line = LINK.sub(rewrite, line)
        alert = re.match(r"> \[!(\w+)\]\s*$", line)
        if alert:
            out += [f"!!! {alert[1].lower()}", ""]
            note = True
            continue
        if note and line.startswith(">"):
            out.append("    " + line[1:].strip())
            continue
        note = False
        # GitHub starts a list right after a paragraph. Python-Markdown needs a blank line.
        if ITEM.match(line) and not line.startswith(" ") and out and out[-1].strip() and not ITEM.match(out[-1]) and not out[-1].startswith(" "):
            out.append("")
        out.append(line)
    return "\n".join(out)


def on_post_page(output, page, config):
    # Keep the repository link static. Material otherwise queries GitHub for
    # release stats on every visit, including projects with only pre-releases.
    return output.replace(' data-md-component="source"', '').replace(
        'data-md-component="search" role="dialog"',
        'data-md-component="search" role="dialog" aria-label="Search documentation"',
    )
