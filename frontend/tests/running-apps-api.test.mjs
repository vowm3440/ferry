import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createDemoSystem } from '../src/lib/api/demo-system.ts';
import { DemoWorld } from '../src/lib/api/demo-world.ts';
import { parseRunningApps } from '../src/lib/api/parse-inspect.ts';
import { METHODS } from '../src/lib/api/wails.ts';
import { normalizeDirectoryGlob, pickDirectory } from '../src/lib/api/shell.ts';

test('running app parser keeps declared fields and drops malformed rows', () => {
  assert.deepEqual(parseRunningApps([
    { name: 'chrome.exe', path: 'C:\\Chrome\\chrome.exe', title: 'Inbox', productName: 'Chrome', pidCount: 3, hasWindow: true, password: 'ignored' },
    { name: '', path: 'missing.exe', pidCount: 1 }, null,
  ]), [{ name: 'chrome.exe', path: 'C:\\Chrome\\chrome.exe', title: 'Inbox', productName: 'Chrome', pidCount: 3, hasWindow: true }]);
  assert.deepEqual(parseRunningApps('invalid'), []);
});

test('Wails exposes System.ListRunningApps', () => {
  assert.equal(METHODS.listRunningApps, 'ferry/internal/app.System.ListRunningApps');
});

test('demo running apps are searchable across labels and list windowed apps first', async () => {
  const api = createDemoSystem(new DemoWorld());
  const all = await api.listRunningApps('');
  assert.ok(all.length > 60);
  const firstHidden = all.findIndex((app) => !app.hasWindow);
  assert.ok(firstHidden > 0);
  assert.equal(all.slice(0, firstHidden).every((app) => app.hasWindow), true);
  assert.equal(all.slice(firstHidden).every((app) => !app.hasWindow), true);
  assert.ok(all.some((app) => app.name === 'chrome.exe'));
  assert.ok(all.some((app) => app.name === 'cursor.exe'));
  assert.equal(all.filter((app) => app.name === 'code.exe').length, 2);
  assert.equal((await api.listRunningApps('cursor')).length, 1);
  assert.equal((await api.listRunningApps('Visual Studio Code')).some((app) => app.name === 'code.exe'), true);
  assert.equal((await api.listRunningApps('Ferry project')).some((app) => app.name === 'code.exe'), true);
  assert.equal((await api.listRunningApps('D:\\PortableApps')).some((app) => app.name === 'code.exe'), true);
});

test('directory glob normalization preserves drive and UNC roots', () => {
  assert.equal(normalizeDirectoryGlob('C:\\'), 'C:\\*');
  assert.equal(normalizeDirectoryGlob('C:/'), 'C:\\*');
  assert.equal(normalizeDirectoryGlob('C:\\Users\\demo\\'), 'C:\\Users\\demo\\*');
  assert.equal(normalizeDirectoryGlob('C:/Users/demo/'), 'C:\\Users\\demo\\*');
  assert.equal(normalizeDirectoryGlob('\\\\server\\share\\'), '\\\\server\\share\\*');
  assert.equal(normalizeDirectoryGlob('\\\\server\\share'), '\\\\server\\share\\*');
  assert.equal(normalizeDirectoryGlob(''), '');
});

test('directory picker reports unavailable outside the desktop bridge', async () => {
  await assert.rejects(pickDirectory({ title: 'Choose folder' }), { kind: 'unavailable' });
});

test('directory picker sends the directory-only Wails dialog options', async () => {
  const oldWindow = globalThis.window;
  globalThis.window = { chrome: { webview: { postMessage() {} } } };
  let runtime;
  try {
    runtime = await import('@wailsio/runtime');
    const calls = [];
    let result = 'C:\\Demo';
    runtime.setTransport({ call: async (objectID, method, windowName, args) => {
      calls.push({ objectID, method, windowName, args });
      return result;
    } });
    assert.equal(await pickDirectory({ title: 'Choose folder' }), 'C:\\Demo');
    assert.deepEqual(calls[0], {
      objectID: runtime.objectNames.Dialog,
      method: 4,
      windowName: '',
      args: { Title: 'Choose folder', CanChooseFiles: false, CanChooseDirectories: true, AllowsMultipleSelection: false },
    });
    result = '';
    assert.equal(await pickDirectory({ title: 'Choose folder' }), null);
  } finally {
    runtime?.setTransport(null);
    if (oldWindow === undefined) delete globalThis.window;
    else globalThis.window = oldWindow;
  }
});

