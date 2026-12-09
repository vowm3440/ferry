import { createFakeBackend } from './fake-backend.mjs';
import { appendLogs, fakeInspect, makeConnection } from './fake-inspect.mjs';
import { dispatch, openBridgePage } from './bridge-kit.mjs';
import { sleep } from './harness.mjs';

async function observed(predicate) {
  for (let i = 0; i < 40 && !predicate(); i++) await sleep(50);
  return Boolean(predicate());
}

export async function streamSection(browser, server, check) {
  const lease = 'smoke-native-document';
  let demand;
  let epoch = 0;
  let ready;
  const acknowledged = [];
  const extra = ({ s, Rejected }) => ({
    'Window.SetViewDemand': intent => {
      if (intent.lease !== lease || intent.revision < (demand?.revision ?? 0)) throw new Rejected('stale demand');
      demand = intent;
    },
    'Connections.OpenStream': (lease, revision) => {
      if (!demand?.connsActive || demand.lease !== lease || demand.revision !== revision) throw new Rejected('missing demand');
      return { lease, revision, epoch: ++epoch, seq: 0, items: s.conns.map((c, i) => ({ ...c, slot: i + 1 })) };
    },
    'Connections.AckStream': c => {
      acknowledged.push(c);
      if (c.seq === 0) ready = c;
    },
  });
  const fake = createFakeBackend({ capabilities: ['connections', 'logs', 'telemetry.demand', 'telemetry.stream.v2'], extra: [fakeInspect, extra] });
  fake.s.status = 'running';
  fake.s.startedAt = Date.now();
  server.use((req, res) => {
    if (req.url === '/theme-init.js') {
      res.writeHead(200, { 'Content-Type': 'application/javascript' }).end(`document.currentScript.dataset.telemetryLease = ${JSON.stringify(lease)};`);
      return true;
    }
    return fake.handle(req, res);
  });
  const page = await openBridgePage(browser, server);
  try {
    await page.waitFor("document.querySelector('main h1') !== null");
    await page.key('5', { ctrl: true, code: 'Digit5', vk: 53 });
    await page.waitFor("document.body.innerText.includes('当前没有活动连接')");
    check('v2 installs and acknowledges an authoritative empty baseline on mount', await observed(() => ready?.seq === 0 && demand?.connsActive));
    if (!ready) return;
    const row = { ...makeConnection({ id: '84438ea3-66d0-44f9-aee8-fb2befcb5a18', host: 'v2.example.invalid' }), slot: 1 };
    await dispatch(page, 'connections:frame', { ...ready, seq: 1, sampleMs: 1000, upsert: [row] });
    check('v2 renders slotted connection metadata', await page.waitFor("document.body.innerText.includes('v2.example.invalid')"));
    const frame = { ...ready, seq: 2, sampleMs: 2000, counters: [[1, 2048, 4096]] };
    await dispatch(page, 'connections:frame', frame);
    await dispatch(page, 'connections:frame', frame);
    check('v2 uses the backend interval and ignores replays', await page.waitFor("document.querySelector('tbody')?.innerText.includes('2.00 KB/s')"));
    await dispatch(page, 'connections:frame', { ...ready, seq: 3, sampleMs: 2000, settled: true });
    check('v2 acknowledges settling after quiet traffic', await page.waitFor("document.querySelector('tbody')?.innerText.includes('0 B/s')") && await observed(() => acknowledged.some(c => c.seq === 3)));
    await page.clickText('暂停', '.page-head button');
    const closing = 'button[aria-label^="关闭连接：chrome.exe"]';
    await page.click(closing);
    check('v2 actions use the UUID while paused', await observed(() => fake.s.log.some(c => c.method === 'Connections.Close' && c.args[0] === row.id)));
    check('v2 pause clears demand and renders the confirmed close', await page.waitFor("document.body.innerText.includes('当前没有活动连接')") && !demand.connsActive);
    await page.clickText('继续', '.page-head button');
    check('v2 resume opens a new epoch without legacy calls', await observed(() => epoch > 1) && !fake.s.log.some(c => ['Connections.Snapshot','Connections.Pause','Window.SetViewState'].includes(c.method)));
    await page.key('6', { ctrl: true, code: 'Digit6', vk: 54 });
    check('日志监听就绪后提交独立需求', await observed(() => demand?.logsActive && !demand.connsActive));
    await page.clickText('暂停', '.page-head button');
    check('暂停日志撤销当前需求', await observed(() => demand.page === 'logs' && !demand.logsActive));
    appendLogs(fake.s, [['info','while-paused']]);
    await page.clickText('继续', '.page-head button');
    check('恢复日志用新需求和快照补齐暂停期间记录', await page.waitFor("document.querySelector('.log')?.innerText.includes('while-paused')") &&
      await observed(() => demand.logsActive) && !fake.s.calls.includes('Logs.Pause'));
    const reads = () => fake.s.calls.filter(method => method === 'Logs.Snapshot').length;
    const visibility = (value) => `Object.defineProperty(document,'visibilityState',{configurable:true,value:'${value}'}); document.dispatchEvent(new Event('visibilitychange'));`;
    await page.eval(visibility('hidden'));
    await observed(() => !demand.logsActive);
    appendLogs(fake.s, [['warn','GUI-only record while hidden']]);
    const before = reads();
    await page.eval(visibility('visible') + `window._wails.dispatchWailsEvent({name:'telemetry:resume',data:${JSON.stringify(lease)},sender:''})`);
    check('同一日志页恢复时合并原生与浏览器通知，补齐隐藏时的 GUI 记录', await page.waitFor("document.querySelector('.log')?.innerText.includes('GUI-only record while hidden')") && reads() === before+1);
  } finally {
    page.close();
  }
}
