// Exercises the production chunks and Wails adapter with an isolated browser profile and a fake backend.
import assert from 'node:assert/strict';
import { after, before, test } from 'node:test';
import { consoleReport, dispatch, openBridgePage } from './bridge-kit.mjs';
import { createFakeBackend } from './fake-backend.mjs';
import { launchBrowser, sleep, startServer } from './harness.mjs';

let browser;
before(async () => { browser = await launchBrowser(); });
after(async () => { await browser?.close(); });

function gate() {
  let release;
  const promise = new Promise((done) => { release = done; });
  return { promise, release };
}

const nav = (page, n) => page.key(String(n), { ctrl: true, code: 'Digit' + n, vk: 48 + n });
const count = (fake, method) => fake.s.calls.filter((name) => name === method).length;
const port = `document.querySelector('.input.port input')?.value`;
const ua = `document.querySelector('.input.ua input')?.value`;
const text = (selector) => `(document.querySelector(${JSON.stringify(selector)})?.textContent ?? '')`;

async function fill(page, selector, value) {
  await page.eval(`(() => { const el = document.querySelector(${JSON.stringify(selector)}); el.value = ${JSON.stringify(value)}; el.dispatchEvent(new Event('input', { bubbles: true })); })()`);
}

async function fixture(t, options = {}, asset, initialText = '内核未启动') {
  const fake = createFakeBackend(options);
  const server = await startServer(async (req, res) => {
    if (asset && await asset(req, res)) return true;
    if (req.url === '/theme-init.js') {
      res.writeHead(200, { 'Content-Type': 'text/javascript' });
      res.end('window.__FERRY_BOOT__ = { theme: "system", language: "zh-CN" }');
      return true;
    }
    return fake.handle(req, res);
  });
  const page = await openBridgePage(browser, server);
  const { targetInfo } = await page.send('Target.getTargetInfo');
  t.after(async () => {
    page.close();
    await fetch(`http://127.0.0.1:${browser.port}/json/close/${targetInfo.targetId}`);
    await server.close();
  });
  assert.ok(await page.waitFor(`document.body.innerText.includes(${JSON.stringify(initialText)})`));
  return { fake, page, server };
}

test('Rules and Connections each try once on activation and recover on explicit retry', async (t) => {
  let fail = true;
  const { fake, page } = await fixture(t, {
    capabilities: ['rules', 'connections'],
    extra: [({ Rejected }) => ({
      'Rules.List': async () => {
        await sleep(40);
        if (fail) throw new Rejected('rule read unavailable');
        return [];
      },
      'Connections.List': () => [],
    })],
  });
  assert.equal(count(fake, 'Rules.List'), 0);
  for (const [index, expected] of [[4, 1], [5, 2]]) {
    await nav(page, index);
    assert.ok(await page.waitFor(`${text('main [role="alert"]')}.includes('rule read unavailable')`));
    await sleep(280);
    assert.equal(count(fake, 'Rules.List'), expected);
    await nav(page, 1);
  }
  await nav(page, 5);
  assert.ok(await page.waitFor(`${text('main [role="alert"]')}.includes('rule read unavailable')`));
  fail = false;
  await page.clickText('重试', 'main button');
  assert.ok(await page.waitFor("!document.querySelector('main [role=alert]')"));
  assert.equal(count(fake, 'Rules.List'), 4);
  await nav(page, 4);
  assert.ok(await page.waitFor("!!document.querySelector('#rules-title')"));
  assert.equal(count(fake, 'Rules.List'), 4);
  assert.deepEqual(consoleReport(page, fake).others, []);
});

test('Preference confirmations preserve invalid port text and another dirty setting', async (t) => {
  const { fake, page } = await fixture(t);
  await nav(page, 7);
  await fill(page, '.input.port input', '0');
  await fill(page, '.input.ua input', 'unsaved-agent');
  await page.clickText('深色', 'button[role=radio]');
  assert.equal(fake.s.settings.theme, 'dark');
  await page.clickText('English', 'button[role=radio]');
  assert.equal(fake.s.settings.language, 'en-US');
  assert.equal(await page.eval(port), '0');
  assert.equal(await page.eval(ua), 'unsaved-agent');
  assert.equal(await page.eval("document.querySelector('.savebar .primary')?.disabled"), true);
  assert.equal(count(fake, 'Settings.Set'), 0);
  assert.deepEqual(consoleReport(page, fake).others, []);
});

test('Rapid clicks and full saves serialize with confirmed preferences and retain the latest choice', async (t) => {
  const initialTheme = gate();
  const fullSave = gate();
  t.after(() => { initialTheme.release(); fullSave.release(); });
  const { fake, page } = await fixture(t, {
    extra: [({ s, Rejected }) => ({
      'Settings.SetTheme': async (choice) => {
        if (choice === 'dark') await initialTheme.promise;
        if (choice === 'light') throw new Rejected('theme rejected');
        s.settings = { ...s.settings, theme: choice };
      },
      'Settings.Set': async (value) => { await fullSave.promise; s.settings = value; },
    })],
  });
  await nav(page, 7);
  await fill(page, '.input.port input', '8899');
  await page.clickText('深色', 'button[role=radio]');
  await page.clickText('浅色', 'button[role=radio]');
  await page.click('.savebar .primary');
  await page.clickText('English', 'button[role=radio]');
  const earlyMethods = fake.s.log.filter(({ method }) => ['Settings.SetTheme', 'Settings.Set', 'Settings.SetLanguage'].includes(method));
  initialTheme.release();
  assert.deepEqual(earlyMethods.map(({ method, args }) => [method, args[0]]), [['Settings.SetTheme', 'dark']]);
  assert.ok(await page.waitFor(`${text('.toasts')}.includes('theme rejected')`));
  assert.equal(await page.eval('document.documentElement.dataset.theme'), 'dark');
  fullSave.release();
  assert.ok(await page.waitFor("document.querySelector('.savebar') === null"));
  assert.equal(fake.s.settings.theme, 'dark');
  assert.equal(fake.s.settings.mixedPort, 8899);
  assert.equal(fake.s.settings.language, 'en-US');
  assert.equal(await page.eval('document.documentElement.lang'), 'en-US');
  assert.deepEqual(consoleReport(page, fake).others, []);
});

test('Rejected language restores the last confirmation and retains the draft', async (t) => {
  const { fake, page } = await fixture(t);
  await nav(page, 7);
  await page.clickText('English', 'button[role=radio]');
  await fill(page, '.input.port input', '8801');
  fake.s.faults.set('Settings.SetLanguage', { status: 422, body: { kind: 'RuntimeError', message: 'language rejected' } });
  await page.clickText('简体中文', 'button[role=radio]');
  assert.ok(await page.waitFor(`${text('.toasts')}.includes('language rejected')`));
  assert.equal(await page.eval('document.documentElement.lang'), 'en-US');
  assert.equal(fake.s.settings.language, 'en-US');
  assert.equal(await page.eval(port), '8801');
});

test('The desktop sidebar reports an unavailable preference backend without changing the confirmed theme', async (t) => {
  const { page, fake } = await fixture(t, {
    extra: [({ Rejected }) => ({ 'Core.Status': () => { throw new Rejected('backend offline'); } })],
  }, undefined, 'backend offline');
  const previous = await page.eval('document.documentElement.dataset.theme');
  await page.click('.foot-row .icon-btn');
  assert.ok(await page.waitFor(`${text('.toasts')}.includes('未连接到桌面后端')`));
  assert.equal(await page.eval('document.documentElement.dataset.theme'), previous);
  assert.equal(count(fake, 'Settings.SetTheme'), 0);
});

test('Failed page chunks expose a retry, and late imports cannot replace the active page', async (t) => {
  let fail = true;
  const hold = gate();
  t.after(() => hold.release());
  const { page } = await fixture(t, {}, async (req, res) => {
    if (/\/assets\/NodesPage-[^/]+\.js/.test(req.url) && fail) {
      fail = false;
      res.writeHead(503, { 'Cache-Control': 'no-store' }).end();
      return true;
    }
    if (/\/assets\/LogsPage-[^/]+\.js/.test(req.url)) await hold.promise;
    return false;
  });
  await nav(page, 2);
  assert.ok(await page.waitFor("!!document.querySelector('main [role=alert]')"), 'page import failure is visible');
  await page.clickText('重试', 'main button');
  assert.ok(await page.waitFor("!!document.querySelector('#nodes-title')"));
  await nav(page, 6);
  assert.ok(await page.waitFor("!!document.querySelector('main [role=status]')"), 'page import has loading feedback');
  await nav(page, 2);
  hold.release();
  await sleep(200);
  assert.ok(await page.eval("!!document.querySelector('#nodes-title')"));
  assert.ok(!page.problems.some((item) => item.startsWith('exception:')), page.problems.join('\n'));
});

test('Dialog chunks load only on open, retry in place, and ignore completion after close', async (t) => {
  let fail = true;
  const hold = gate();
  t.after(() => hold.release());
  const { page, server } = await fixture(t, { capabilities: ['rules'], extra: [() => ({ 'Rules.List': () => [] })] }, async (req, res) => {
    if (/\/assets\/ImportDialog-[^/]+\.js/.test(req.url) && fail) {
      fail = false;
      res.writeHead(503, { 'Cache-Control': 'no-store' }).end();
      return true;
    }
    if (/\/assets\/DeepLinkDialog-[^/]+\.js/.test(req.url)) await hold.promise;
    return false;
  });
  await nav(page, 4);
  assert.ok(!server.requests.some((item) => item.includes('/ImportDialog-')));
  await page.eval("[...document.querySelectorAll('.page-head button')].find((button) => button.innerText.trim() === '导入').focus()");
  await page.clickText('导入', '.page-head button');
  assert.ok(await page.waitFor("!!document.querySelector('[role=dialog] [role=alert]')"));
  await page.clickText('重试', '[role=dialog] button');
  assert.ok(await page.waitFor("!!document.querySelector('[role=dialog] textarea')"), 'import dialog opened on retry');
  await page.key('Escape', { code: 'Escape', vk: 27 });
  assert.ok(await page.waitFor("!document.querySelector('[role=dialog]') && document.activeElement?.innerText.trim() === '导入'"));
  await dispatch(page, 'deeplink:received', { scheme: 'ferry', kind: 'text', payload: 'demo', name: 'Smoke' });
  assert.ok(await page.waitFor("!!document.querySelector('[role=dialog] [role=status]')"));
  await page.key('Escape', { code: 'Escape', vk: 27 });
  hold.release();
  await sleep(300);
  assert.ok(await page.eval("!document.querySelector('[role=dialog]')"));
  assert.ok(!page.problems.some((item) => item.startsWith('exception:')), page.problems.join('\n'));
});

test('Retry restores the page stylesheet after a transient CSS failure', async (t) => {
  let fail = true;
  const { page, server } = await fixture(t, {}, (req, res) => {
    if (/\/assets\/NodesPage-[^/]+\.css/.test(req.url) && fail) {
      fail = false;
      res.writeHead(503, { 'Cache-Control': 'no-store' }).end();
      return true;
    }
    return false;
  });
  await nav(page, 2);
  assert.ok(await page.waitFor("!!document.querySelector('main [role=alert]')"));
  await page.clickText('重试', 'main button');
  assert.ok(await page.waitFor("!!document.querySelector('#nodes-title')"));
  assert.ok(await page.eval("[...document.styleSheets].some((sheet) => sheet.href?.includes('/NodesPage-') && sheet.cssRules.length > 0)"));
  assert.equal(server.requests.filter((request) => /NodesPage-.*\.css/.test(request)).length, 2);
});

test('Heavy dialogs are fetched on first open and remain usable when revisited', async (t) => {
  const { page, server, fake } = await fixture(t, {
    capabilities: ['rules', 'system.tools', 'share'],
    extra: [({ s }) => {
      s.nodes = [{ id: 'smoke', tag: 'Smoke', outbound: { type: 'socks', server: '192.0.2.9', server_port: 1080 } }];
      return {
        'Rules.List': () => [],
        'Subs.ExportNode': (_id, _format) => 'socks5://example.test:1080',
      };
    }],
  });
  const dialog = '[role=dialog]';
  const cases = [
    [2, 'NodeEditorDialog', '新建节点', '新建单节点'],
    [2, 'NodeInspectDialog', '[aria-label="体检节点出口 Smoke"]', '出口体检 · Smoke'],
    [2, 'ShareDialog', '[aria-label="分享节点 Smoke"]', '分享「Smoke」'],
    [4, 'ImportDialog', '导入', '导入'],
    [4, 'PackDialog', '配置包', '配置包工坊'],
    [7, 'PrivacyLeakDialog', '隐私泄漏自检…', '隐私与泄漏自检'],
    [7, 'UwpLoopbackDialog', 'UWP 回环豁免…', 'UWP 应用回环豁免'],
    [7, 'XrayBridgeDialog', '配置桥接…', 'Xray-core 辅核桥接'],
  ];
  const chunkRequests = (name) => server.requests.filter((entry) => entry.includes('/' + name + '-') && entry.endsWith('.js')).length;
  for (const [index, chunk, trigger, title] of cases) {
    await nav(page, index);
    assert.equal(chunkRequests(chunk), 0, chunk + ' should remain unloaded on page entry');
    for (let visit = 0; visit < 2; visit++) {
      if (trigger.startsWith('[')) await page.click(trigger);
      else await page.clickText(trigger, 'main button');
      assert.ok(await page.waitFor(`${text(dialog + ' h2')}.includes(${JSON.stringify(title)})`), chunk);
      await page.key('Escape', { code: 'Escape', vk: 27 });
      assert.ok(await page.waitFor("!document.querySelector('[role=dialog]')"), chunk + ' closes');
    }
    assert.equal(chunkRequests(chunk), 1, chunk + ' fetched once');
  }
  assert.deepEqual(consoleReport(page, fake).others, []);
});
