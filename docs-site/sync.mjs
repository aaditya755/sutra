// Copy ../docs into Starlight's content folder. The files in docs/ stay plain
// Markdown that reads well on GitHub; everything the website needs is added here.
import { existsSync, readFileSync, rmSync, mkdirSync, writeFileSync, statSync, readdirSync, cpSync } from 'node:fs';
import { dirname, join, posix, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const HERE = dirname(fileURLToPath(import.meta.url));
const ROOT = resolve(HERE, '..');
const DOCS = join(ROOT, 'docs');
const OUT = join(HERE, 'src/content/docs');
const REPO = 'https://github.com/debrajrout/sutra';
const BASE = '/sutra';
const PAGES = JSON.parse(readFileSync(join(HERE, 'pages.json'), 'utf8'));
const DEMOS = new Set(readdirSync(join(HERE, 'src/demos')).filter((f) => f.startsWith('demo-')).map((f) => f.slice(5, -3)));
const SKIP = new Set(['testing']);

function walk(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? (dir === DOCS && SKIP.has(e.name) ? [] : walk(join(dir, e.name))) : [join(dir, e.name)]);
}
const files = walk(DOCS).map((f) => relative(DOCS, f).split(sep).join('/'));
const pages = files.filter((f) => f.endsWith('.md'));
const missing = pages.filter((p) => !PAGES[p]).concat(Object.keys(PAGES).filter((p) => !pages.includes(p)));
if (missing.length) throw new Error(`docs-site/pages.json and docs/ disagree about: ${missing.join(', ')}`);

/** The address of a page. These are public links: do not change them. */
export const slugOf = (p) => (p === 'README.md' ? 'overview' : p.replace(/\.md$/, ''));

function link(src, target) {
  if (!target || target.startsWith('#') || /^[a-z]+:/.test(target)) return target;
  const [path, anchor] = target.split('#');
  const full = posix.normalize(posix.join('docs', posix.dirname(src), path));
  const tail = anchor ? `#${anchor}` : '';
  const inDocs = full.startsWith('docs/') ? full.slice(5) : null;
  if (inDocs && PAGES[inDocs]) return `${BASE}/${slugOf(inDocs)}/${tail}`;
  if (inDocs && /\.(png|svg)$/.test(inDocs) && files.includes(inDocs)) return `${BASE}/${inDocs}`;
  if (!existsSync(join(ROOT, full))) throw new Error(`${src}: ${target} does not exist`);
  return `${REPO}/${statSync(join(ROOT, full)).isDirectory() ? 'tree' : 'blob'}/main/${full}${tail}`;
}

function convert(src) {
  const [title, description] = PAGES[src];
  const lines = readFileSync(join(DOCS, src), 'utf8').split(/\r?\n/);
  const h1 = lines.findIndex((l) => l.startsWith('# '));
  if (h1 < 0) throw new Error(`${src}: no H1`);
  const heading = lines[h1].slice(2).trim();
  // Keep links from the MkDocs quickstart and duplicate section headings working.
  const oldSections = new Map([
    ['## 2. Run an order', '1-execute-a-workflow'],
    ['## 3. See what happened', '2-inspect-the-journal'],
    ['## 4. Restart it', '3-check-persistence'],
    ['## Next', '4-develop-locally'],
  ]);
  const headings = new Set();
  const out = [];
  let fence = '';
  let note = false;
  lines.forEach((line, i) => {
    if (i === h1) return;
    const mark = /^\s*(`{3,}|~{3,})/.exec(line)?.[1];
    if (mark) {
      if (!fence) fence = mark;
      else if (mark.startsWith(fence)) fence = '';
    }
    if (mark || fence) return out.push(line);
    if (line.startsWith('##')) {
      const slug = line.replace(/^#+ +/, '').toLowerCase().replaceAll(' ', '-');
      const alias = src === 'guides/getting-started.md' ? oldSections.get(line)
        : headings.has(slug) && ['how-to-use-it', 'on-failure', 'what-happens'].includes(slug) ? slug + '_1' : null;
      if (alias) out.push(`<span id="${alias}"></span>`, '');
      headings.add(slug);
    }
    if (note && !line.startsWith('>')) { out.push(':::'); note = false; }
    const alert = /^> \[!(\w+)\]\s*$/.exec(line)?.[1]?.toLowerCase();
    if (alert) {
      note = true;
      return out.push(`:::${{ important: 'note', warning: 'caution', caution: 'danger' }[alert] ?? alert}`);
    }
    if (note) line = line.replace(/^> ?/, '');
    // <!-- demo: name --> in docs/ becomes an interactive demo here.
    const demo = /^<!-- demo: ([\w-]+) -->$/.exec(line.trim())?.[1];
    if (demo) {
      if (!DEMOS.has(demo)) throw new Error(`${src}: unknown demo ${demo}`);
      return out.push('', `<sutra-${demo} class="demo not-content"></sutra-${demo}>`, '');
    }
    out.push(line.replace(/(\]\()([^)\s]+)(\))/g, (_, a, t, b) => a + link(src, t) + b));
  });
  if (note) out.push(':::');
  const meta = {
    title: heading, description, slug: slugOf(src),
    editUrl: `${REPO}/edit/main/docs/${src}`,
    head: [{ tag: 'title', content: `${title} | Sutra`.length <= 70 ? `${title} | Sutra` : title }],
  };
  const front = Object.entries(meta).map(([k, v]) => `${k}: ${JSON.stringify(v)}`).join('\n');
  return `---\n${front}\n---\n${out.join('\n')}`;
}

rmSync(OUT, { recursive: true, force: true });
for (const p of pages) {
  mkdirSync(dirname(join(OUT, p)), { recursive: true });
  writeFileSync(join(OUT, p), convert(p));
}
for (const f of files.filter((f) => /^[^/]+\.(png|svg)$/.test(f))) cpSync(join(DOCS, f), join(HERE, 'public', f));
console.log(`Prepared ${pages.length} pages`);
