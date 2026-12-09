import test from 'node:test';
import assert from 'node:assert/strict';
import { NO_LIMITS, effectiveBurst, hasLimits, limitLevel, limitsToForm, parseLimitsForm, rejectedToday, sameLimits, usePercent } from '../src/feature/settings/limits.ts';

const GiB = 1024 ** 3;

test('limits survive a round trip through the form', () => {
  const l = { max_start_rate: 2.5, start_burst: 10, max_open_runs: 5000, max_storage_bytes: 20 * GiB };
  const f = limitsToForm(l);
  assert.deepEqual(f, { rate: '2.5', burst: '10', openRuns: '5000', storageGiB: '20' });
  const { limits, errors } = parseLimitsForm(f);
  assert.deepEqual(errors, {});
  assert.deepEqual(limits, l);
  assert.equal(sameLimits(l, limits), true);
});

test('empty fields mean no limit', () => {
  const { limits } = parseLimitsForm({ rate: '', burst: ' ', openRuns: '', storageGiB: '' });
  assert.deepEqual(limits, NO_LIMITS);
  assert.equal(hasLimits(limits), false);
  assert.deepEqual(limitsToForm(NO_LIMITS), { rate: '', burst: '', openRuns: '', storageGiB: '' });
  assert.equal(hasLimits({ ...NO_LIMITS, max_open_runs: 0 }), true); // 0 is a limit (refuse everything)
});

test('bad values are refused like the server does', () => {
  const bad = (f) => parseLimitsForm({ rate: '', burst: '', openRuns: '', storageGiB: '', ...f });
  assert.ok(bad({ rate: '0' }).errors.rate);
  assert.ok(bad({ rate: '-1' }).errors.rate);
  assert.ok(bad({ rate: 'abc' }).errors.rate);
  assert.ok(bad({ rate: '2000000' }).errors.rate);
  assert.ok(bad({ burst: '5' }).errors.burst, 'burst without a rate');
  assert.ok(bad({ rate: '5', burst: '1.5' }).errors.burst);
  assert.ok(bad({ rate: '5', burst: '0' }).errors.burst);
  assert.ok(bad({ openRuns: '-1' }).errors.openRuns);
  assert.ok(bad({ openRuns: '2.5' }).errors.openRuns);
  assert.ok(bad({ storageGiB: '-3' }).errors.storageGiB);
  assert.equal(bad({ rate: '0.5', burst: '1', openRuns: '0', storageGiB: '0.5' }).limits.max_storage_bytes, GiB / 2);
});

test('use against a limit', () => {
  assert.equal(usePercent(50, 100), 50);
  assert.equal(usePercent(5, null), null);
  assert.equal(usePercent(null, 10), null);
  assert.equal(usePercent(0, 0), 100); // a 0 limit is always full
  assert.equal(limitLevel(null), 'none');
  assert.equal(limitLevel(79.9), 'ok');
  assert.equal(limitLevel(80), 'warn');
  assert.equal(limitLevel(100), 'full');
  assert.equal(limitLevel(130), 'full');
});

test('effective burst and refusals today', () => {
  assert.equal(effectiveBurst({ ...NO_LIMITS, max_start_rate: 2.5 }), 3);
  assert.equal(effectiveBurst({ ...NO_LIMITS, max_start_rate: 0.2 }), 1);
  assert.equal(effectiveBurst({ ...NO_LIMITS, max_start_rate: 20, start_burst: 7 }), 7);
  assert.equal(effectiveBurst(NO_LIMITS), null);
  assert.equal(rejectedToday({ starts_rejected_today: { NAMESPACE_OPEN_RUNS_LIMIT: 3, NAMESPACE_START_RATE_LIMITED: 4 } }), 7);
  assert.equal(rejectedToday(undefined), 0);
});
