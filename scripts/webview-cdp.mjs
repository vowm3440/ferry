import { pathToFileURL } from 'node:url';

const timeout = 2000;
const pageExpression = String.raw`(() => {
  const find = selector => document.querySelector(selector);
  const overview = !!find('#overview-title');
  const connections = !!find('#conns-title');
  const raw = connections ? find('.summary > b.num')?.textContent :
    [...document.querySelectorAll('.stat')].find(tile => /^(Active Conns|\u6d3b\u52a8\u8fde\u63a5)$/.test(tile.querySelector('.k')?.textContent.trim()))?.querySelector('.v')?.textContent;
  const count = raw?.trim().match(/^([0-9][\d,]*)/);
  return { ready: document.readyState === 'complete' && !!find('.sidebar'), page: overview ? 'overview' : connections ? 'connections' : '',
    running: !!find('.core-chip .dot.ok'), connections: count ? Number(count[1].replaceAll(',', '')) : null,
    refreshing: !!find('[aria-labelledby="conns-title"] .actions > button[aria-pressed="false"]:not(:disabled)') };
})()`;

async function listTargets(port) {
  const response = await fetch('http://127.0.0.1:' + port + '/json/list', { redirect: 'error', signal: AbortSignal.timeout(timeout) });
  if (!response.ok) throw new Error('CDP unavailable');
  return response.json();
}

async function openSocket(url) {
  const socket = new WebSocket(url);
  const pending = new Map();
  let id = 0;
  const close = () => {
    for (const {reject} of pending.values()) reject(new Error('CDP socket closed'));
    pending.clear();
    socket.close();
  };
  await new Promise((resolve,reject) => {
    const timer = setTimeout(() => { socket.close(); reject(new Error('CDP connect timeout')); },timeout);
    socket.addEventListener('open', () => { clearTimeout(timer); resolve(); }, {once:true});
    socket.addEventListener('error', () => { clearTimeout(timer); reject(new Error('CDP socket error')); }, {once:true});
  });
  socket.addEventListener('message', event => {
    const msg = JSON.parse(event.data);
    const request = pending.get(msg.id);
    if (!request) return;
    pending.delete(msg.id);
    msg.error ? request.reject(new Error('CDP command failed')) : request.resolve(msg.result);
  });
  socket.addEventListener('close', close, {once:true});
  return { close, call(method, params = {}) {
    const key = ++id;
    return new Promise((resolve,reject) => {
      const timer = setTimeout(() => {pending.delete(key); reject(new Error('CDP command timeout'));}, timeout);
      pending.set(key, {resolve: value => {clearTimeout(timer); resolve(value);}, reject: error => {clearTimeout(timer); reject(error);}});
      socket.send(JSON.stringify({id:key,method,params}));
    });
  } };
}

export async function readPage(port, { list = listTargets, open = openSocket } = {}) {
  if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error('Invalid loopback port');
  const targets = await list(port);
  const pages = targets.filter(p => p.type === 'page' && /^https?:\/\/wails\.localhost(?::\d+)?(?:\/|$)/i.test(p.url));
  if (pages.length !== 1) throw new Error('Expected one Ferry page');
  const url = new URL(pages[0].webSocketDebuggerUrl);
  if (url.protocol !== 'ws:' || !['127.0.0.1','localhost'].includes(url.hostname) || Number(url.port) !== port ||
      url.username || url.password || !/^\/devtools\/page\/[\w-]+$/.test(url.pathname)) throw new Error('Unexpected CDP endpoint');
  // Pin localhost to the IPv4 listener whose owner was checked by the sampler.
  url.hostname = '127.0.0.1';
  const socket = await open(url.href);
  try {
    await socket.call('Performance.enable');
    const { metrics } = await socket.call('Performance.getMetrics');
    const heap = metrics.find(m => m.name === 'JSHeapUsedSize')?.value;
    const state = await socket.call('Runtime.evaluate', { expression: pageExpression, returnByValue: true });
    return { ...state.result?.value, heap: Number.isFinite(heap) && heap >= 0 ? heap : null };
  } finally {socket.close();}
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  try { console.log(JSON.stringify(await readPage(Number(process.argv[2])))); }
  catch {process.exitCode = 1;}
}
