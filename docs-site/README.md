# Documentation website

The pages at [debrajrout.github.io/sutra](https://debrajrout.github.io/sutra/) come from the Markdown files in [docs](../docs). Edit those files. They stay plain Markdown, so they also read well on GitHub.

## Preview

Use Node 22.23.4 or newer.

```sh
cd docs-site
npm ci
npm run dev
```

Before you open a pull request:

```sh
npm run build      # builds the site, then checks links, titles and old addresses
npm run check:go   # compiles the recipes and the tutorial
```

## Add a page

1. Write the file in `docs/`.
2. Add its search title and description to [pages.json](pages.json).
3. Add it to [sidebar.mjs](sidebar.mjs) and to [All pages](../docs/README.md).

A page's address comes from its file name. Keep the addresses in [public-urls.json](public-urls.json) working, because other sites link to them.

## Add an interactive demo

Put `<!-- demo: name -->` on its own line in a page. GitHub hides it, and the website replaces it with the demo from `src/demos/demo-name.ts`. Write the text around it so the page still makes sense without it.

| File | Purpose |
| --- | --- |
| [sync.mjs](sync.mjs) | Copies `docs/` into the site and rewrites links |
| [astro.config.mjs](astro.config.mjs) | Site settings |
| [src/components/Landing.astro](src/components/Landing.astro) | The home page. Its examples come from [the recipes](../docs/guides/recipes.md). |
| [src/styles/theme.css](src/styles/theme.css) | Colors, type and demo styles |
| [Render the share image and README animation](../scripts/render-recovery.py) | Run with Pillow and Segoe UI on Windows |
