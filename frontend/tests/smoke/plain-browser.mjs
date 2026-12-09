// 场景 A：普通浏览器（无桌面桥接）；场景 B：显式演示模式下走完七个页面与三种宽度。
import { CLIPPED, NO_OVERFLOW, createChecks, launchBrowser, openPage, sleep, startServer } from './harness.mjs';

const SIZES = [
  [1280, 800],
  [900, 640],
  [620, 700],
];
const PAGES = ['概览', '节点', '订阅', '规则', '连接', '日志', '设置'];

const { check, summary } = createChecks();

const FOCUS = `(() => {
  const el = document.activeElement;
  if (!el || el === document.body) return 'body';
  const style = getComputedStyle(el);
  const name = (el.getAttribute('aria-label') || el.innerText || el.getAttribute('title') || '').replace(/\\s+/g, ' ').trim().slice(0, 24);
  return el.tagName.toLowerCase() + '[' + name + '] outline=' + style.outlineStyle + '/' + style.outlineWidth + ' visible=' + el.matches(':focus-visible');
})()`;

async function scenarioPlain(browser, server) {
  console.log('\n== A 普通浏览器 ==');
  const page = await openPage(browser.port);
  await page.viewport(1280, 800);
  await page.goto(`${server.url}/`);

  check('A1 显示「未连接桌面后端」', await page.waitFor(`document.body.innerText.includes('未连接桌面后端')`));
  console.log('      正文：', (await page.text('main')).slice(0, 220));
  check('A2 没有向 /wails 发起任何请求', !server.requests.some((item) => item.includes('/wails')), server.requests.join(', '));
  check('A3 1280 宽无横向溢出', await page.eval(NO_OVERFLOW));
  await page.shot('a-nobridge-1280');

  await page.clickText('重新检测');
  check('A4 重新检测后仍诚实显示未连接', await page.waitFor(`document.body.innerText.includes('未连接桌面后端')`));
  check('A5 重新检测也没有请求 /wails', !server.requests.some((item) => item.includes('/wails')));

  await page.key('3', { ctrl: true, code: 'Digit3', vk: 51 });
  const active = await page.eval(`document.querySelector('.nav button[aria-current="page"]')?.innerText.replace(/\\s+/g, ' ').trim()`);
  check('A6 未连接时 Ctrl+3 仍能切换导航且不报错', String(active).startsWith('订阅'), String(active));
  check('A7 未连接时页面区不显示业务内容', await page.eval(`document.body.innerText.includes('未连接桌面后端')`));

  await page.viewport(620, 700);
  await sleep(250);
  check('A8 620 宽无横向溢出', await page.eval(NO_OVERFLOW));
  const clipped = await page.eval(CLIPPED);
  check('A9 620 宽没有被裁掉的元素', clipped.length === 0, clipped.join(' | '));
  await page.shot('a-nobridge-620');

  await page.viewport(1280, 800);
  await page.clickText('进入演示模式');
  check('A10 点击后进入演示模式并有明显标识', await page.waitFor(`document.body.innerText.includes('演示模式')`));
  console.log('      横幅：', (await page.text('.demo-banner, [class*="demo"]')).slice(0, 160));

  const policy = await page.eval(`document.querySelector('meta[http-equiv="Content-Security-Policy"]')?.content ?? ''`);
  check('A12 构建产物带内容安全策略：脚本只来自应用自身、不许内联', policy.includes("default-src 'none'") && policy.includes("script-src 'self'") && !/script-src[^;]*unsafe/.test(policy), policy);
  check('A11 全程没有控制台错误或警告', page.problems.length === 0, page.problems.join('\n      '));
  // 放在「没有控制台错误」之后：这一步会故意触发一条策略违规报告。
  const injected = await page.eval(`(() => { const el = document.createElement('script'); el.textContent = 'window.__injected = true'; document.head.append(el); return window.__injected === true; })()`);
  check('A13 注入的内联脚本不会执行', injected === false);
  page.close();
}


async function productionContrast(page) {
  await page.eval(`(() => {
    const surface = document.createElement('div');
    surface.id = 'ferry-aa-sample';
    surface.style.cssText = 'position:fixed;left:-10000px;background:var(--surface)';
    const button = document.createElement('button');
    button.className = 'btn primary';
    button.style.transition = 'none';
    const muted = document.createElement('span');
    muted.className = 'muted';
    surface.append(button, muted);
    document.body.append(surface);
  })()`);
  const readColors = `(() => {
    const surface = document.querySelector('#ferry-aa-sample');
    const button = getComputedStyle(surface.querySelector('button'));
    return { theme: document.documentElement.dataset.theme, fg: button.color, bg: button.backgroundColor,
      muted: getComputedStyle(surface.querySelector('.muted')).color, surface: getComputedStyle(surface).backgroundColor };
  })()`;
  try {
    const normal = await page.eval(readColors);
    await page.send('DOM.enable');
    await page.send('CSS.enable');
    const { root } = await page.send('DOM.getDocument');
    const { nodeId } = await page.send('DOM.querySelector', { nodeId: root.nodeId, selector: '#ferry-aa-sample button' });
    await page.send('CSS.forcePseudoState', { nodeId, forcedPseudoClasses: ['hover'] });
    const hover = await page.eval(readColors);
    const values = [contrast(normal.fg, normal.bg), contrast(hover.fg, hover.bg), contrast(normal.muted, normal.surface)];
    check('B ' + normal.theme + ' 主按钮、悬停、辅助文字实际颜色达到 AA', values.every((n) => n >= 4.5), values.map((n) => n.toFixed(2)).join(', '));
  } finally {
    await page.eval("document.querySelector('#ferry-aa-sample')?.remove()");
  }
}

function contrast(a, b) {
  const luminance = (rgb) => {
    const channels = rgb.match(/[\d.]+/g).slice(0, 3).map((v) => Number(v) / 255)
      .map((s) => s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4);
    return channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722;
  };
  return (Math.max(luminance(a), luminance(b)) + 0.05) / (Math.min(luminance(a), luminance(b)) + 0.05);
}

async function scenarioDemo(browser, server) {
  console.log('\n== B 演示模式 ==');
  const page = await openPage(browser.port);
  await page.viewport(1280, 800);
  await page.goto(`${server.url}/#demo`);
  check('B1 #demo 直接进入演示模式', await page.waitFor(`document.body.innerText.includes('演示模式')`));

  for (const [width, height] of SIZES) {
    await page.viewport(width, height);
    await sleep(250);
    for (const [index, label] of PAGES.entries()) {
      const digit = String(index + 1);
      await page.key(digit, { ctrl: true, code: `Digit${digit}`, vk: 48 + index + 1 });
      const reached = await page.waitFor(`document.querySelector('main h1')?.innerText.trim() === ${JSON.stringify(label)}`, 2500);
      const overflow = await page.eval(NO_OVERFLOW);
      const clipped = await page.eval(CLIPPED);
      await sleep(250);
      await page.shot(`b-${width}-${index + 1}`);
      check(`B ${width}px Ctrl+${digit} → ${label}`, reached && overflow && clipped.length === 0, `到达=${reached} 无溢出=${overflow} 被裁=${clipped.join(' | ')}`);
    }
  }

  await page.viewport(1280, 800);
  await page.key('1', { ctrl: true, code: 'Digit1', vk: 49 });
  await sleep(200);
  console.log('\n   Tab 顺序（概览页，前 16 个焦点）：');
  for (let step = 0; step < 16; step += 1) {
    await page.key('Tab', { code: 'Tab', vk: 9 });
    console.log(`     ${String(step + 1).padStart(2)}. ${await page.eval(FOCUS)}`);
  }

  await productionContrast(page);
  await page.click('.foot-row .icon-btn');
  await sleep(300);
  console.log('\n   切换主题后：', await page.eval(`JSON.stringify({ attr: document.documentElement.getAttribute('data-theme'), scheme: getComputedStyle(document.documentElement).colorScheme })`));
  await productionContrast(page);
  await page.shot('b-theme-1');
  await page.key('7', { ctrl: true, code: 'Digit7', vk: 55 });
  await sleep(300);
  await page.shot('b-theme-7');

  check('B 全程没有控制台错误或警告', page.problems.length === 0, page.problems.join('\n      '));
  page.close();
}

const server = await startServer();
const browser = await launchBrowser();
let passed = false;
try {
  await scenarioPlain(browser, server);
  await scenarioDemo(browser, server);
  passed = summary();
} catch (error) {
  console.error('冒烟脚本自身出错：', error);
} finally {
  await browser.close();
  await server.close();
}
process.exit(passed ? 0 : 1);
