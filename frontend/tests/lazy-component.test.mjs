import test from 'node:test';
import assert from 'node:assert/strict';
import * as resource from '../src/lib/lazy-component.ts';

test('a lazy component shares an in-flight import, retries failure, and reuses the loaded component', async () => {
  let attempts = 0;
  let rejectFirst;
  const component = () => {};
  const load = resource.lazyComponent(() => {
    attempts++;
    if (attempts === 1) return new Promise((resolve, reject) => { rejectFirst = reject; });
    return Promise.resolve({ default: component });
  });
  assert.equal(attempts, 0);
  const first = load();
  assert.equal(load(), first);
  rejectFirst(new Error('temporarily unavailable'));
  await assert.rejects(first, /temporarily unavailable/);
  assert.equal(await load(), component);
  assert.equal(load(), component);
  assert.equal(attempts, 2);
});
