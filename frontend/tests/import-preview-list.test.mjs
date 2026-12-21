import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { virtualRange } from '../src/lib/virtual.ts';

const component = await readFile(new URL('../src/pages/rules/ImportPreviewList.svelte', import.meta.url), 'utf8');

test('import preview renders all rows through 50 and windows lists above 50', () => {
  const full = virtualRange(50, 720, 264, 36, 6, 50);
  assert.deepEqual(full, { start: 0, end: 50, topPx: 0, bottomPx: 0 });

  const windowed = virtualRange(51, 720, 264, 36, 6, 50);
  assert.ok(windowed.start > 0);
  assert.ok(windowed.end < 51);
  assert.equal(windowed.topPx, windowed.start * 36);
  assert.equal(windowed.bottomPx, (51 - windowed.end) * 36);
});

test('import preview component uses an accessible scroll region and absolute row indexes', () => {
  assert.match(component, /import \{ virtualRange \} from ['"]\.\.\/\.\.\/lib\/virtual['"]/);
  assert.match(component, /virtualRange\(rules\.length, scrollTop, viewHeight, ROW_PX, 6, 50\)/);
  assert.match(component, /role="region"[^\n]*aria-label=\{tr\([^\n]*'Import preview rules'\)\}[^\n]*tabindex="0"/);
  assert.match(component, /range\.topPx/);
  assert.match(component, /range\.bottomPx/);
  assert.match(component, /onclick=\{\(\) => !busy && onremove\(index\)\}/);
  assert.match(component, /targetNames = \$derived\(new Map/);
  assert.match(component, /appGroupNames = \$derived\(new Map/);
  assert.match(component, /position: sticky/);
});
