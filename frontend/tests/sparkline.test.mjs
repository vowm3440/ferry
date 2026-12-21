import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import {
  colorWithAlpha,
  computeMonotoneBeziers,
  sparklineFingerprint,
  observeSparkDisplay,
  sparklinePixels,
} from '../src/lib/sparkline.ts';

const sparklineComponent = readFileSync(new URL('../src/lib/components/Sparkline.svelte', import.meta.url), 'utf8');

test('sparklineFingerprint：相同数据/尺寸/主题产出稳定指纹，任一变化即更新', () => {
  const a = sparklineFingerprint([0, 0, 0], [0, 0, 0], 420, 96, 1.5, 'dark');
  const b = sparklineFingerprint([0, 0, 0], [0, 0, 0], 420, 96, 1.5, 'dark');
  const c = sparklineFingerprint([0, 1, 0], [0, 0, 0], 420, 96, 1.5, 'dark');
  const d = sparklineFingerprint([0, 0, 0], [0, 0, 0], 420, 96, 1.5, 'light');
  assert.equal(a, b);
  assert.notEqual(a, c);
  assert.notEqual(a, d);
});

test('DPR and forced-colors listeners rebind and dispose independently', () => {
  const queries = new Map();
  const device = { devicePixelRatio: 1, matchMedia(query) {
    if (!queries.has(query)) queries.set(query, Object.assign(new EventTarget(), { matches: false }));
    return queries.get(query);
  }};
  const history = [];
  const stop = observeSparkDisplay(device, (...state) => history.push(state));
  const one = queries.get('(resolution: 1dppx)');
  const colors = queries.get('(forced-colors: active)');
  device.devicePixelRatio = 3;
  one.dispatchEvent(new Event('change'));
  colors.matches = true;
  colors.dispatchEvent(new Event('change'));
  one.dispatchEvent(new Event('change'));
  stop();
  queries.get('(resolution: 3dppx)').dispatchEvent(new Event('change'));
  colors.dispatchEvent(new Event('change'));
  assert.deepEqual(history, [[1, false], [3, false], [3, true]]);
  assert.deepEqual(sparklinePixels(400, 96, 3), { width: 1200, height: 288 });
  for (const [w,h,dpr] of [[3200,160,8],[90000,1,4],[1,90000,4]]) {
    const pixels = sparklinePixels(w,h,dpr);
    assert.ok(pixels.width * pixels.height * 4 <= 4 * 1024 * 1024);
  }
});

test('computeMonotoneBeziers：输出 N-1 段且控制点不越出 [pad, baseline]', () => {
  const points = [
    { x: 0, y: 93 },
    { x: 50, y: 3 },
    { x: 100, y: 93 },
  ];
  const segs = computeMonotoneBeziers(points, 3, 93);
  assert.equal(segs.length, 2);
  for (const s of segs) {
    assert.ok(s.c1y >= 3 && s.c1y <= 93);
    assert.ok(s.c2y >= 3 && s.c2y <= 93);
  }
});

test('colorWithAlpha：正确转换 hex 与 rgb 为 rgba', () => {
  assert.equal(colorWithAlpha('#5b8cff', 0.22), 'rgba(91, 140, 255, 0.22)');
  assert.equal(colorWithAlpha('#fff', 0.5), 'rgba(255, 255, 255, 0.5)');
  assert.equal(colorWithAlpha('rgb(10, 20, 30)', 0.18), 'rgba(10, 20, 30, 0.18)');
});

test('canvas series avoid Path2D allocations and cache theme color gradients', () => {
  assert.doesNotMatch(sparklineComponent, /new Path2D/);
  assert.match(sparklineComponent, /ctx\.beginPath\(\)/);
  assert.match(sparklineComponent, /colorCacheKey !== colorKey/);
  assert.match(sparklineComponent, /gradientCacheKey !== colorKey/);
  assert.doesNotMatch(sparklineComponent, /willReadFrequently/);
});

test('cubic stays monotone within each steep/shallow segment', () => {
  for (const ys of [[93, 50, 49, 3], [3, 49, 50, 93], [3, 48, 48, 93], [93, 22, 23, 5]]) {
    const points = ys.map((y, i) => ({ x: [0, 1, 3, 4][i], y }));
    const segments = computeMonotoneBeziers(points, 3, 93);
    segments.forEach((s, i) => {
      let previous = ys[i];
      for (let j = 1; j <= 128; j++) {
        const t = j / 128;
        const u = 1 - t;
        const y = u**3 * ys[i] + 3*u*u*t*s.c1y + 3*u*t*t*s.c2y + t**3*s.y;
        assert.ok(Math.min(ys[i], ys[i+1]) - 1e-8 <= y && y <= Math.max(ys[i], ys[i+1]) + 1e-8);
        assert.ok((y - previous) * (ys[i+1] - ys[i]) >= -1e-8);
        previous = y;
      }
    });
  }
});
