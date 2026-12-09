import test from 'node:test';
import assert from 'node:assert/strict';
import { readPage } from '../webview-cdp.mjs';

const target = { type: 'page', url: 'http://wails.localhost/', webSocketDebuggerUrl: 'ws://127.0.0.1:9222/devtools/page/123' };
for (const [label, targets] of Object.entries({
  absent: [], foreign: [{ ...target, url: 'https://example.invalid' }],
  duplicate: [target, target], redirected: [{ ...target, webSocketDebuggerUrl: 'ws://localhost:9876/devtools/page/123' }],
  external: [{ ...target, webSocketDebuggerUrl: 'ws://example.invalid:9222/devtools/page/123' }],
})) {
  test('rejects ' + label + ' page without connecting', async () => {
    let opened = false;
    await assert.rejects(readPage(9222, { list: async () => targets, open: async () => { opened = true; } }));
    assert.equal(opened, false);
  });
}
for (const heap of [0, 1048576, null]) {
  test('reads explicit JSHeapUsedSize ' + heap, async () => {
    const calls = [];
    const result = await readPage(9222, { list: async () => [target], open: async url => {
      assert.equal(url, target.webSocketDebuggerUrl);
      return { close() {}, async call(method) {
        calls.push(method);
        if (method === 'Performance.getMetrics') return { metrics: heap === null ? [] : [{ name: 'JSHeapUsedSize', value: heap }] };
        if (method === 'Runtime.evaluate') return { result: { value: { ready: true, page: 'connections', connections: 200 } } };
        return {};
      } };
    } });
    assert.deepEqual(calls, ['Performance.enable','Performance.getMetrics','Runtime.evaluate']);
    assert.equal(result.heap, heap);
    assert.equal(result.connections, 200);
  });
}
