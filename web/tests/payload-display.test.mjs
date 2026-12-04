import test from 'node:test';
import assert from 'node:assert/strict';
import { hasValue, prettyJson } from '../src/lib/format.ts';

test('display and copy preserve the payload type, whitespace and empty values', () => {
  for (const value of [null, '', false, 0, 'false', '42', '{"value":1}', 'a  b', { data: [42] }]) {
    assert.equal(hasValue(value), true);
    assert.deepEqual(JSON.parse(prettyJson(value)), value);
  }
  assert.equal(hasValue(undefined), false);
  assert.equal(prettyJson(undefined), '');
});
