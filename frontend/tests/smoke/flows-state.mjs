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
  assert.ok(await page.waitFor(`document.querySelector(${JSON.stringify(selector)}) !== null`), `missing input ${selector}`);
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
  assert.ok(await page.waitFor("[...document.querySelectorAll('.page-head button')].some((button) => button.innerText.trim() === '导入')"), 'rules page import button ready');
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

test('missing bridges show recovery actions without switching blocked nodes', async (t) => {
  const nodes = [
    { id: 'a', tag: 'Legacy', type: 'oh-my-hysteria', needsBridge: 'omhy', bridgeMissing: true },
    { id: 'b', tag: 'XHTTP', type: 'vless', needsBridge: 'xray', bridgeMissing: true },
    { id: 'c', tag: 'Native', type: 'hysteria2' },
  ].map(n => ({ ...n, groupId: 'proxy' }));
  const { page, fake } = await fixture(t, {
    extra: [({ s }) => ({
      'Nodes.List': () => ({ nodes, groups: [{ id: 'proxy', type: 'select', members: ['a', 'b', 'c'], selected: s.selected.get('proxy') ?? 'a' }] }),
    })],
  });
  const alert = text('.hero [role=alert]');
  assert.ok(await page.waitFor(`${alert}.includes('oh-my-hysteria')`));
  await page.clickText('直连', '.hero button');
  assert.ok(await page.waitFor(`!${alert}.includes('oh-my-hysteria')`));
  await page.clickText('规则', '.hero button');
  assert.ok(await page.waitFor(`${alert}.includes('oh-my-hysteria')`));
  await page.clickText('切换节点', '.hero [role=alert] button');
  assert.ok(await page.waitFor(`!!document.querySelector('#nodes-title')`));
  const warning = await page.eval(`[...document.querySelectorAll('main .inline-note')].map(n => n.innerText).join(' ')`);
  assert.match(warning, /oh-my-hysteria/);
  assert.match(warning, /Xray/);
  assert.equal(await page.eval(`[...document.querySelectorAll('main li button')].filter(b => b.innerText === '配置辅核').length`), 2);
  await page.click('main li [title="XHTTP"]');
  assert.equal(count(fake, 'Core.SelectNode'), 0);
  await page.clickText('配置辅核', 'main li button');
  assert.ok(await page.waitFor(`!!document.querySelector('#settings-title')`));
  await nav(page, 2);
  await page.click('[aria-label="使用节点 Native"]');
  assert.equal(count(fake, 'Core.SelectNode'), 1);
  await nav(page, 1);
  assert.ok(await page.waitFor(`${text('.cur-node')}.includes('Native') && !${alert}.includes('oh-my-hysteria')`));
});

test('Node wizard preserves edited JSON and existing OMHY fields across save', async (t) => {
  const outbound = { type: 'oh-my-hysteria', server: 'edge.example', server_port: 443, password: 'secret', tls: { enabled: true }, fast_open: true };
  const node = { id: 'manual', tag: 'Edge', type: outbound.type, needsBridge: 'omhy' };
  const saved = [];
  const { page, fake } = await fixture(t, {
    extra: [() => ({
      'Nodes.List': () => ({ groups: [], nodes: [node] }),
      'Nodes.Get': (id) => ({ node: { ...node, id }, outboundJson: JSON.stringify(outbound) }),
      'Nodes.SaveNode': (input) => { saved.push(input); return node; },
    })],
  });
  await page.viewport(620, 540);
  await nav(page, 2);
  assert.ok(await page.waitFor(`document.querySelector('main .pill[title*="ML-DSA"]')?.textContent === 'OMHY'`));
  await page.click('[aria-label="编辑节点 Edge"]');
  const json = `document.querySelector('textarea.json-area')?.value`;
  assert.ok(await page.waitFor(`${json} === ${JSON.stringify(JSON.stringify(outbound))}`));
  await page.clickText('保存节点');
  assert.equal(saved[0].outboundJson, JSON.stringify(outbound));
  await page.clickText('新建节点', 'main button');
  assert.ok(await page.waitFor(`!!document.querySelector('#node-workshop-form')`));
  const select = (name, value) => page.eval(`(() => { const el = document.querySelector('select[name=${name}]'); el.value = '${value}'; el.dispatchEvent(new Event('change', { bubbles: true })); })()`);
  await fill(page, '#node-workshop-form [data-autofocus]', 'New');
  await select('protocol', 'oh-my-hysteria');
  await fill(page, 'input[name=server]', 'new.example');
  await fill(page, 'input[name=secret]', 'secret');
  await fill(page, 'input[name=port]', '443oops');
  await page.clickText('安全 JSON');
  assert.ok(await page.waitFor(`${text('[role=dialog] [role=alert]')}.includes('65535')`));
  assert.ok(await page.eval(`document.querySelector('[role=dialog] [role=alert]').getBoundingClientRect().bottom <= innerHeight`));
  await fill(page, 'input[name=server_ports]', '20000:30000');
  await select('obfs', 'gecko');
  await fill(page, 'input[name=obfs_password]', 'password');
  await page.click('input[name=disable_chrome_parrot]');
  await page.click('input[name=disable_path_mtu_discovery]');
  await page.clickText('安全 JSON');
  const generated = JSON.parse(await page.eval(json));
  assert.equal(generated.type, 'oh-my-hysteria');
  assert.equal(generated.disable_chrome_parrot, true);
  assert.equal(generated.disable_path_mtu_discovery, true);
  const native = { ...generated, type: 'hysteria2' };
  delete native.congestion;
  delete native.disable_chrome_parrot;
  await fill(page, 'textarea.json-area', JSON.stringify(native));
  await page.clickText('向导表单');
  assert.equal(await page.eval("document.querySelector('input[name=disable_chrome_parrot]')?.checked"), false);
  assert.equal(await page.eval("document.querySelector('input[name=disable_path_mtu_discovery]')?.checked"), true);
  await select('protocol', 'oh-my-hysteria');
  await page.clickText('安全 JSON');
  assert.equal(await page.eval(`document.querySelector('#node-workshop-form select').disabled`), true);
  assert.deepEqual(generated.server_ports, ['20000:30000']);
  assert.deepEqual(generated.obfs, { type: 'gecko', password: 'password' });
  const edited = JSON.stringify({
    ...generated,
    tls: { ...generated.tls, ech: 'AEX+DQBBWQAgACCSoBIz2yIYUYzLu7wk3yBoavQXs3OI3mRg6UARl0d3CQAEAAEAAQASY2xvdWRmbGFyZS1lY2guY29tAAA=' },
  });
  await fill(page, 'textarea.json-area', edited);
  await page.clickText('向导表单');
  await page.clickText('继续编辑 JSON');
  assert.equal(await page.eval(json), edited);
  await page.clickText('保存节点');
  assert.equal(saved[1].outboundJson, edited);
  Object.assign(outbound, generated);
  delete outbound.fast_open;
  delete outbound.server_port;
  await page.click('[aria-label="编辑节点 Edge"]');
  assert.ok(await page.waitFor(`${json} === ${JSON.stringify(JSON.stringify(outbound))}`));
  await page.clickText('向导表单');
  assert.equal(await page.eval("document.querySelector('input[name=disable_chrome_parrot]')?.checked"), true);
  await page.click('input[name=disable_path_mtu_discovery]');
  await page.clickText('保存节点');
  const expected = { ...generated };
  delete expected.disable_path_mtu_discovery;
  assert.deepEqual(JSON.parse(saved[2].outboundJson), expected);
  assert.deepEqual(consoleReport(page, fake).others, []);
});

test('OMHY saves immediately, displays rejection in place and refreshes node availability', async (t) => {
  const sha256 = 'a'.repeat(64);
  const binaryPath = 'C:/Tools/oh-my-hysteria.exe';
  const xrayBridge = { enabled: true, binaryPath: 'C:/Tools/xray.exe', sha256: 'b'.repeat(64) };
  const { fake, page } = await fixture(t, {
    capabilities: ['system.tools'],
    extra: [({ s }) => {
      s.settings.xrayBridge = xrayBridge;
      return {
        'System.InspectXrayBinary': (path) => ({ exists: true, size: 3456, path, sha256 }),
        'Subs.List': () => [{
          id: 's', name: 'Mixed subscription', nodeCount: 1,
          warnings: s.settings.omhyBridge?.enabled ? [] : ['请启用 oh-my-hysteria 辅核桥接'],
        }],
        'Nodes.List': () => ({
          groups: [{ id: 'proxy', type: 'select', members: ['o'], selected: 'o' }],
          nodes: [{ id: 'o', tag: 'Test', type: 'oh-my-hysteria', needsBridge: 'omhy', bridgeMissing: !s.settings.omhyBridge?.enabled }],
        }),
      };
    }],
  });
  await nav(page, 7);
  await fill(page, '.input.ua input', 'keep-other-draft');
  const open = async () => {
    await page.clickText('配置 OMHY…', 'main button');
    assert.ok(await page.waitFor(`!!document.querySelector('[role=dialog] input[name=omhyPath]')`));
  };
  const pathInput = '[role=dialog] input[name=omhyPath]';
  await open();
  await page.click('[role=dialog] [role=switch]');
  await fill(page, pathInput, '//remote/oh-my-hysteria.exe');
  await page.clickText('计算 SHA-256', '[role=dialog] button');
  assert.ok(await page.waitFor(`${text('[role=dialog] [role=alert]')}.includes('绝对路径')`));
  assert.equal(count(fake, 'System.InspectXrayBinary'), 0);
  await page.clickText('取消', '[role=dialog] button');
  await open();
  assert.equal(await page.eval(`document.querySelector('${pathInput}').value`), '');
  await page.click('[role=dialog] [role=switch]');
  fake.s.dialogReplies.push(binaryPath);
  await page.clickText('浏览…', '[role=dialog] button');
  assert.ok(JSON.stringify(fake.s.dialogs.at(-1).args).includes('oh-my-hysteria*.exe'));
  assert.ok(await page.waitFor(`${text('[role=dialog]')}.includes('${sha256}')`));
  await page.clickText('锁定此 SHA-256', '[role=dialog] button');
  await fill(page, pathInput, 'C:/Tools/oh-my-hysteria2.exe');
  assert.ok(!(await page.eval(`${text('[role=dialog]')}.includes('${sha256}')`)));
  await fill(page, pathInput, binaryPath);
  await page.clickText('计算 SHA-256', '[role=dialog] button');
  await page.clickText('锁定此 SHA-256', '[role=dialog] button');
  assert.match(await page.eval(text('[role=dialog]')), /256 MiB/);
  fake.s.faults.set('Settings.Set', { status: 422, body: { kind: 'RuntimeError', message: 'bridge rejected' } });
  await page.clickText('保存并应用', '[role=dialog] button');
  assert.ok(await page.waitFor(`${text('[role=dialog] [role=alert]')}.includes('bridge rejected')`));
  fake.s.faults.delete('Settings.Set');
  await page.clickText('保存并应用', '[role=dialog] button');
  assert.ok(await page.waitFor(`!document.querySelector('[role=dialog]')`));
  assert.equal(await page.eval(ua), 'keep-other-draft');
  assert.equal(count(fake, 'Settings.Set'), 2);
  assert.ok(await page.waitFor(`!document.querySelector('.savebar')`));
  assert.deepEqual(fake.s.settings.omhyBridge, { enabled: true, binaryPath, sha256 });
  assert.deepEqual(fake.s.settings.xrayBridge, xrayBridge);
  await nav(page, 3);
  assert.ok(await page.waitFor(`${text('main .list .row')}.includes('Mixed subscription')`));
  assert.doesNotMatch(await page.eval(text('main .list .row')), /oh-my-hysteria/);
  await nav(page, 1);
  assert.ok(await page.waitFor(`${text('.cur-node')}.includes('Test') && !document.querySelector('.hero [role=alert]')`));
  await nav(page, 7);
  await open();
  await page.click('[role=dialog] [role=switch]');
  await page.clickText('保存并应用', '[role=dialog] button');
  await page.clickText('确认禁用', '[role=dialog] button');
  assert.ok(await page.waitFor(`!document.querySelector('[role=dialog]')`));
  assert.deepEqual(fake.s.settings.omhyBridge, { enabled: false, binaryPath, sha256 });
  await nav(page, 3);
  assert.ok(await page.waitFor(`${text('main .list .row .warn')}.includes('oh-my-hysteria')`));
  await nav(page, 1);
  assert.ok(await page.waitFor(`${text('.hero [role=alert]')}.includes('oh-my-hysteria')`));
  assert.deepEqual(consoleReport(page, fake).others, []);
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
    [7, 'OMHYBridgeDialog', '配置 OMHY…', 'oh-my-hysteria 辅核桥接'],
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
