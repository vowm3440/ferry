import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const store = readFileSync(new URL('../src/lib/stores/conns.svelte.ts', import.meta.url), 'utf8');
const table = readFileSync(new URL('../src/pages/conns/ConnTable.svelte', import.meta.url), 'utf8');

test('connection duration clock is re-armed by display frames and idles by timeout', () => {
  const syncStart = store.indexOf('#syncClock =');
  const syncEnd = store.indexOf('async #open(', syncStart);
  const syncClock = store.slice(syncStart, syncEnd);
  assert.match(syncClock, /window\.setTimeout\(/);
  assert.match(syncClock, /this\.now = Date\.now\(\)/);
  assert.match(syncClock, /this\.#syncClock\(\)/);
  assert.match(store, /window\.clearTimeout\(this\.#clock\)/);
  assert.doesNotMatch(store, /window\.setInterval\(/);
  const display = store.match(/#display\(list: readonly Connection\[\], at: number\): void \{([\s\S]*?)\n  \}/)?.[1] ?? '';
  assert.match(display, /this\.#syncClock\(\)/);
});

test('connection rule hit numbers use one derived index map', () => {
  assert.match(table, /ruleNumbers = \$derived\(new Map\(rules\.list\.map/);
  assert.match(table, /ruleNumbers\.get\(conn\.ruleId\)/);
  assert.doesNotMatch(table, /ruleNumber\(rules\.list/);
});
