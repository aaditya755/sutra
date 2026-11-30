import test from 'node:test';
import assert from 'node:assert/strict';
import { EMPTY_SEARCH, countText, describeFilter, hasFilters, parseSearchParams, parseTag, searchQuery, toRunFilter, toSearchParams } from '../src/feature/workflows/search.ts';
import { getWorkflowListReturn, restoreWorkflowPaging } from '../src/feature/workflows/paging.ts';

test('a search survives a round trip through the URL', () => {
  const url = new URLSearchParams('status=running,FAILED,BLOCKED&type=ReportWF&tag=sutra.backfill=abc&tag=org=acme&created=24h&closed_after=2026-11-01T00:00:00Z&has_task_error=true&order=created_asc&size=100&count=1');
  const s = parseSearchParams(url);
  assert.deepEqual(s.statuses, ['RUNNING', 'FAILED', 'BLOCKED']);
  assert.deepEqual(s.tags, [['sutra.backfill', 'abc'], ['org', 'acme']]);
  assert.deepEqual(s.created, { preset: '24h' });
  assert.equal(s.closed.after, '2026-11-01T00:00:00Z');
  assert.equal(s.order, 'created_asc');
  assert.equal(s.size, 100);
  assert.equal(s.count, true);
  assert.deepEqual(parseSearchParams(toSearchParams(s)), s);
  assert.equal(toSearchParams(EMPTY_SEARCH).toString(), '');
  assert.equal(hasFilters(EMPTY_SEARCH), false);
  assert.equal(hasFilters(s), true);
  // Old links: a single tag=key=value and unknown values.
  assert.deepEqual(parseSearchParams(new URLSearchParams('tag=sutra.backfill%3Dx&size=7&order=nope')).tags, [['sutra.backfill', 'x']]);
  assert.equal(parseTag('a=b=c')?.[1], 'b=c');
  assert.equal(parseTag('=x'), null);
});

test('filters become API parameters and a bulk RunFilter', () => {
  const now = Date.parse('2026-11-27T10:00:00Z');
  const s = { ...EMPTY_SEARCH, statuses: ['RUNNING'], tags: [['sutra.backfill', 'b1']], created: { preset: '1h' }, hasTaskError: 'false' };
  const f = toRunFilter(s, now);
  assert.deepEqual(f, { status: ['RUNNING'], tags: { 'sutra.backfill': 'b1' }, created_after: '2026-11-27T09:00:00.000Z', has_task_error: false });
  const q = new URLSearchParams(searchQuery(f, { order: 'closed_desc', limit: 50, cursor: 'c1', count: true }).slice(1));
  assert.equal(q.get('tag.sutra.backfill'), 'b1');
  assert.equal(q.get('status'), 'RUNNING');
  assert.equal(q.get('has_task_error'), 'false');
  assert.equal(q.get('order'), 'closed_desc');
  assert.equal(q.get('cursor'), 'c1');
  assert.equal(q.get('count'), 'true');
  const words = describeFilter(f);
  assert.equal(words[0], 'Status: Running');
  assert.equal(words[1], 'Tag sutra.backfill = b1');
  assert.equal(words[3], 'No task error');
  assert.equal(countText(100000, true), '100,000+');
});

test('workflow return restores the cursor trail for page three', () => {
  const saved = { key: 'default|status=RUNNING|created_desc|50', page: 2, cursors: ['', 'cursor-2', 'cursor-3'], count: { count: 125 } };
  assert.deepEqual(restoreWorkflowPaging({ workflowsPaging: saved }, saved.key), saved);
  assert.deepEqual(restoreWorkflowPaging({ workflowsPaging: saved }, 'other-filter'), { key: 'other-filter', page: 0, cursors: [''] });
  assert.deepEqual(getWorkflowListReturn({ workflowListReturn: { to: '/console/workflows?status=RUNNING', paging: saved } }), { to: '/console/workflows?status=RUNNING', paging: saved });
  assert.equal(getWorkflowListReturn({ workflowListReturn: { to: '/console/usage', paging: saved } }), null);
});
