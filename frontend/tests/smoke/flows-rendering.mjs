import { createChecks, launchBrowser, startServer } from './harness.mjs';
import { createFakeBackend } from './fake-backend.mjs';
import { createTicker, openBridgePage } from './bridge-kit.mjs';

const { check, summary } = createChecks();
const fake = createFakeBackend({
  capabilities: ['nodes.groups', 'settings.persist'],
  extra: [() => ({ 'Nodes.SaveGroup': (group) => group })],
});
fake.s.status = 'running';
fake.s.startedAt = Date.now();
fake.s.nodes = Array.from({ length: 500 }, (_, i) => ({
  id: `n${i}`, tag: `Candidate ${i}`,
  outbound: { type: 'socks', server: 'example.invalid', server_port: 1080 },
}));
fake.s.groups = [{ id: 'filtered', name: '过滤分组', type: 'select', members: ['__block'], declaredMembers: ['old-member', '__block'] }];

async function checkChart(page, tick) {
  await page.waitFor("document.querySelector('main h1') !== null");
  await tick();
  const canvas = "document.querySelector('canvas.spark')";
  check('实测渲染流量曲线', await page.waitFor(`${canvas}?.clientWidth > 0`));
  const metrics = (scale) => page.send('Emulation.setDeviceMetricsOverride', { width:1180, height:780, deviceScaleFactor:scale, mobile:false });
  await metrics(3);
  // CDP updates devicePixelRatio synchronously, but Chromium only dispatches the
  // resolution MediaQueryList change after it reevaluates screen media.
  await page.send('Emulation.setEmulatedMedia', { media: 'screen' });
  check('仅改变 DPR 即重设位图，支持 3×', await page.waitFor(`${canvas}.width === 3 * ${canvas}.clientWidth`));
  await metrics(8);
  await page.send('Emulation.setEmulatedMedia', { media: '' });
  check('高 DPR 位图受 4 MiB 上限约束', await page.waitFor(`${canvas}.width > 3 * ${canvas}.clientWidth && ${canvas}.width * ${canvas}.height <= 1048576`));
  await page.eval(`window.chartDashes=[]; const nativeStroke=CanvasRenderingContext2D.prototype.stroke;
    CanvasRenderingContext2D.prototype.stroke=function(...args) {
      if(this.canvas.matches('.spark')) window.chartDashes.push(this.getLineDash().join(','));
      return nativeStroke.apply(this,args);
    }`);
  await page.send('Emulation.setEmulatedMedia', { features:[{name:'forced-colors',value:'active'}] });
  check('高对比度立即重画实线和虚线', await page.waitFor("window.chartDashes.includes('') && window.chartDashes.includes('6,3')"));
  await metrics(1);
  await page.send('Emulation.setEmulatedMedia', { features:[] });
}

async function checkMembers(page) {
  await page.key('2',{ ctrl:true,code:'Digit2',vk:50 });
  const edit = 'button[aria-label="编辑分组 过滤分组"]';
  await page.waitFor(`document.querySelector('${edit}') !== null`);
  await page.click(edit);
  const list = "document.querySelector('.mem-list')";
  const rows = "document.querySelectorAll('.mem-item').length";
  check('500 节点、208px 成员视口最多挂载 32 行', await page.waitFor(`${list}?.clientHeight === 208 && ${rows} > 0 && ${rows} <= 32`), String(await page.eval(rows)));
  await page.eval("document.querySelector('.mem-item input').focus()");
  await page.eval(`${list}.scrollTop = ${list}.scrollHeight`);
  check('跨窗口滚动后保留真实焦点和受限行数', await page.waitFor(`${list}.innerText.includes('old-member') && document.activeElement.closest('.mem-item')?.innerText.includes('Candidate 0') && ${rows} <= 32`));
  await page.key('End',{ code:'End',vk:35 });
  check('键盘可定位有效阻断成员', await page.waitFor("document.activeElement.closest('.mem-item')?.innerText.includes('拦截') && document.activeElement.checked"));
  await page.key('ArrowUp',{ code:'ArrowUp',vk:38 });
  check('键盘可定位已声明但暂不可用的成员', await page.waitFor("document.activeElement.closest('.mem-item')?.innerText.includes('old-member') && document.activeElement.checked"));
  await page.eval(`const search=document.querySelector('#group-edit-form input[type=search]');search.focus();search.value='Candidate';search.dispatchEvent(new Event('input',{bubbles:true}))`);
  check('搜索重设滚动位置', await page.waitFor(`${list}.scrollTop === 0 && ${list}.innerText.includes('Candidate 0')`));
  await page.click('.mem-head .link-btn');
  await page.click('button[form="group-edit-form"]');
  await page.waitFor("!document.querySelector('#group-edit-form')");
  const members = fake.s.log.findLast((r) => r.method === 'Nodes.SaveGroup')?.args[0].members ?? [];
  check('全选作用于全部匹配项，保留已隐藏和阻断声明', new Set(members).size === 502 && ['__block','old-member','n499'].every((m) => members.includes(m)), String(members.length));
}

const server = await startServer(fake.handle);
const browser = await launchBrowser();
try {
  const page = await openBridgePage(browser,server);
  await checkChart(page,createTicker(page,fake));
  await checkMembers(page);
  page.close();
  process.exitCode = summary() ? 0 : 1;
} finally {
  await browser.close();
  await server.close();
}
