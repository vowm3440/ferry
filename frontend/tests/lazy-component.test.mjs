import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import * as resource from '../src/lib/lazy-component.ts';

const topApps = readFileSync(new URL('../src/pages/overview/TopAppsCard.svelte', import.meta.url), 'utf8');
const lazyView = readFileSync(new URL('../src/lib/components/LazyView.svelte', import.meta.url), 'utf8');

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

test('overview app picker and lazy dialog fallback stay off the static dialog path', () => {
  assert.match(topApps, /lazyComponent\(\(\) => import\('\.\.\/rules\/ApplicationPickerDialog\.svelte'\)\)/);
  assert.doesNotMatch(topApps, /import\s+ApplicationPickerDialog\s+from/);
  assert.doesNotMatch(lazyView, /import\s+Dialog\s+from/);
  assert.match(lazyView, /Could not load \$\{title\}/);
  assert.match(lazyView, /modal\.push\(\)/);
  assert.match(lazyView, /event\.key === 'Escape'/);
  assert.match(lazyView, /event\.key !== 'Tab'/);
});
