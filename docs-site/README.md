# Documentation website

The site at <https://debrajrout.github.io/sutra/> is built from [docs](../docs/README.md). Edit the Markdown there. This folder holds only what the site needs on top.

| File | Purpose |
| --- | --- |
| `pages.json` | Search title and description for each page. The build fails if a page has none. |
| `home.md` | Home page followed by the directory from Workflow patterns onward |
| `lab.js` | Two browser-only failure simulations on the home page |
| `hooks.py` | Adapts GitHub Markdown and points links outside `docs/` to GitHub |
| `social-preview.html` | Source of `docs/social-preview.png` (1280 × 640) |

Preview from the repository root with Python 3.11 or newer:

```sh
python3 -m venv .venv
.venv/bin/pip install -r docs-site/requirements.txt
.venv/bin/mkdocs serve
```

Add a new page to `nav` in [mkdocs.yml](../mkdocs.yml) and to `pages.json`. Give it a unique title and a one or two sentence description of what the reader will find. Pushes to `main` publish the site.
