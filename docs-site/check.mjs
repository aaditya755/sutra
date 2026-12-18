// Check the built site: one H1, unique titles and descriptions, canonical URLs, sitemap, local files.
import { copyFileSync, existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, resolve, sep } from 'node:path';

const SITE = resolve(import.meta.dirname, '../site');
const ORIGIN = 'https://debrajrout.github.io';
const BASE = `${ORIGIN}/sutra/`;
const errors = [];
const seen = new Map();
// The old site had /sitemap.xml. Keep that address for search engines that already know it.
copyFileSync(join(SITE, 'sitemap-0.xml'), join(SITE, 'sitemap.xml'));
const sitemap = readdirSync(SITE).filter((f) => /^sitemap-\d+\.xml$/.test(f)).map((f) => readFileSync(join(SITE, f), 'utf8')).join('');
const pages = readdirSync(SITE, { recursive: true }).map((f) => f.split(sep).join('/')).filter((f) => f.endsWith('.html') && f !== '404.html');
const decode = (s) => s.replace(/&(amp|lt|gt|quot|#39|#x27);/g, (_, e) => ({ amp: '&', lt: '<', gt: '>', quot: '"' })[e] ?? "'");

for (const name of pages) {
  const html = readFileSync(join(SITE, name), 'utf8');
  const url = BASE + name.replace(/index\.html$/, '');
  const one = (label, re) => {
    const found = [...html.matchAll(re)];
    if (found.length !== 1) errors.push(`${name}: expected one ${label}, found ${found.length}`);
    return decode(found[0]?.[1] ?? '').trim();
  };
  const schema = JSON.parse(one('structured data', /<script type="application\/ld\+json">([\s\S]*?)<\/script>/g));
  if (schema.url !== url || schema['@type'] !== (name === 'index.html' ? 'SoftwareSourceCode' : 'TechArticle'))
    errors.push(`${name}: incorrect structured data`);
  if (html.includes('name="robots" content="noindex"')) errors.push(`${name}: unexpected noindex`);
  one('H1', /<h1[ >]([\s\S]*?)<\/h1>/g);
  one('og:image', /<meta property="og:image" content="([^"]+)"/g);
  for (const [label, re, low, high] of [
    ['title', /<title>([\s\S]*?)<\/title>/g, 10, 75],
    ['description', /<meta name="description" content="([^"]*)"/g, 60, 170],
  ]) {
    const text = one(label, re);
    if (text.length < low || text.length > high) errors.push(`${name}: ${label} has ${text.length} characters`);
    const key = `${label}:${text}`;
    if (seen.has(key)) errors.push(`${name}: same ${label} as ${seen.get(key)}`);
    seen.set(key, name);
  }
  if (one('canonical', /<link rel="canonical" href="([^"]+)"/g) !== url) errors.push(`${name}: wrong canonical URL`);
  if (!sitemap.includes(`<loc>${url}</loc>`)) errors.push(`${name}: missing from the sitemap`);
  for (const [, ref] of html.matchAll(/(?:href|src)="(\/[^"#?]*)/g)) {
    if (!ref.startsWith('/sutra/')) { errors.push(`${name}: ${ref} is outside /sutra/`); continue; }
    const file = join(SITE, decodeURI(ref.slice('/sutra/'.length)));
    if (!existsSync(ref.endsWith('/') ? join(file, 'index.html') : file)) errors.push(`${name}: ${ref} does not exist`);
  }
}
const missingPage = readFileSync(join(SITE, '404.html'), 'utf8');
if (!missingPage.includes('name="robots" content="noindex"') || missingPage.includes('<sutra-order'))
  errors.push('404 must be excluded from search and use the error page');

// Addresses that were public before this site existed must keep working.
for (const path of JSON.parse(readFileSync(join(import.meta.dirname, 'public-urls.json'), 'utf8')))
  if (!existsSync(join(SITE, path, 'index.html'))) errors.push(`${path} was a public page and is gone`);

console.log(errors.length ? [...new Set(errors)].join('\n') : `Checked ${pages.length} pages, 0 errors`);
process.exit(errors.length || !pages.length ? 1 : 0);
