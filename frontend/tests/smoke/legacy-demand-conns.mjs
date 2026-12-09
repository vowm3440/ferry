import { createFakeBackend } from './fake-backend.mjs';
import { fakeInspect, makeConnection } from './fake-inspect.mjs';
import { dispatch, openBridgePage } from './bridge-kit.mjs';
import { sleep } from './harness.mjs';

async function observed(predicate) {
  for (let i = 0; i < 30 && !predicate(); i++) await sleep(40);
  return Boolean(predicate());
}

export async function legacyDemandConnections(browser, server, check) {
  let hold;
  let active = false;
  let reads = 0;
  const fake = createFakeBackend({
    capabilities: ['connections', 'telemetry.demand'],
    extra: [fakeInspect, ({ s }) => ({
      'Window.SetViewState': (_page, conns) => { active = conns; },
      'Connections.Snapshot': async () => {
        reads++;
        const sampled = [...s.conns];
        await hold?.promise;
        return sampled;
      },
    })],
  });
  fake.s.status = 'running';
  fake.s.startedAt = Date.now();
  const row = (id, host) => makeConnection({ id, host });
  fake.s.conns = [row('same', 'before.invalid')];
  server.use(fake.handle);
  const page = await openBridgePage(browser, server);
  const visibility = value => page.eval(`Object.defineProperty(document, 'visibilityState', { configurable: true, value: '${value}' }); document.dispatchEvent(new Event('visibilitychange'));`);
  const has = host => `document.querySelector('tbody')?.innerText.includes(${JSON.stringify(host)})`;
  const goto = n => page.key(String(n), { ctrl: true, code: 'Digit' + n, vk: 48 + n });
  try {
    await page.waitFor("document.querySelector('main h1') !== null");
    await goto(5);
    await page.waitFor(has('before.invalid'));
    await dispatch(page, 'connections:snapshot', { delta: true, added: [row('same', 'readded.invalid')] });
    check('v1 reconciles fresh metadata for an already-known added UUID', await page.waitFor(has('readded.invalid')));
    await visibility('hidden');
    await observed(() => !active);
    fake.s.conns = [];
    const first = reads;
    await visibility('visible');
    check('v1 visible restore installs an empty authoritative snapshot without a delta', await page.waitFor("document.body.innerText.includes('当前没有活动连接')") && reads === first + 1);
    await visibility('hidden');
    await observed(() => !active);
    fake.s.conns = [row('same', 'older.invalid'), row('gone', 'gone.invalid'), row('quiet', 'quiet.invalid')];
    hold = Promise.withResolvers();
    const before = reads;
    await visibility('visible');
    if (!(await observed(() => reads > before))) return;
    await dispatch(page, 'connections:snapshot', { delta: true, added: [row('same', 'fresh.invalid'), row('new', 'arrived.invalid')], removed: ['gone'] });
    hold.resolve();
    hold = null;
    check('v1 late baseline retains untouched rows and overlapping adds, updates and removals', await page.waitFor(`${has('quiet.invalid')} && ${has('fresh.invalid')} && ${has('arrived.invalid')} && !${has('gone.invalid')} && !${has('older.invalid')}`));
    await visibility('hidden');
    await observed(() => !active);
    fake.s.conns = [row('late', 'abandoned.invalid')];
    const obsolete = Promise.withResolvers();
    hold = obsolete;
    const oldReads = reads;
    await visibility('visible');
    await observed(() => reads > oldReads);
    await goto(1);
    await observed(() => !active);
    hold = null;
    fake.s.conns = [row('new-mount', 'current.invalid')];
    await goto(5);
    const remounted = await page.waitFor(has('current.invalid'));
    obsolete.resolve();
    await sleep(120);
    check('v1 ignores a pending snapshot from a previous mount', remounted && await page.eval(`${has('current.invalid')} && !${has('abandoned.invalid')}`));
    await page.clickText('暂停', '.page-head button');
    await page.waitFor("document.body.innerText.includes('已暂停刷新')");
    const pausedReads = reads;
    await visibility('hidden');
    await observed(() => !active);
    await visibility('visible');
    await observed(() => active);
    check('v1 paused inspection skips restore reads', reads === pausedReads);
  } finally {
    hold?.resolve();
    page.close();
  }
}
