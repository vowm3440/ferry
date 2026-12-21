import test from 'node:test';
import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';

import { buildVariableOffsets, estimateLogRowHeight, variableVirtualRange, virtualRange } from '../src/lib/virtual.ts';
import { buildGroupViews, regionCode } from '../src/lib/nodes-view.ts';
import { actionLabel } from '../src/lib/rules-view.ts';
import { parseCoreState, parseGroup, parseNode, parsePruneResult, parseSettings, parseSubscription, parseTraffic } from '../src/lib/api/parse.ts';
import { parseDHCPIntranetInfo, parseExitInfo, parseLanInterfaces, parseLeakReport, parseUWPApps, parseXrayBinaryInfo } from '../src/lib/api/parse-inspect.ts';
import { parseLazyPresetOptions, parsePackImportResult, parsePackPreview } from '../src/lib/api/parse-rules.ts';
import { sortConnections } from '../src/lib/conns-view.ts';
import { isValidMtu, sameSettings } from '../src/lib/settings-view.ts';
import { createDefaultSettings } from '../src/lib/api/defaults.ts';
import { mergeEntries } from '../src/lib/logs-view.ts';

const logListSource = readFileSync(new URL('../src/pages/logs/LogList.svelte', import.meta.url), 'utf8');
const virtualSource = readFileSync(new URL('../src/lib/virtual.ts', import.meta.url), 'utf8');

function relLuminance(hex) {
  const n = Number.parseInt(hex.slice(1), 16);
  const chan = [(n >> 16) & 255, (n >> 8) & 255, n & 255].map((c) => {
    const s = c / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * chan[0] + 0.7152 * chan[1] + 0.0722 * chan[2];
}

function contrastRatio(a, b) {
  const l1 = relLuminance(a);
  const l2 = relLuminance(b);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

function cssBlock(styles, selector) {
  const start = styles.indexOf(selector + ' {');
  assert.notEqual(start, -1, 'missing CSS selector ' + selector);
  return styles.slice(start + selector.length + 2, styles.indexOf('}', start));
}

function cssProperty(block, name, fallback) {
  const value = block.split(';').map((decl) => decl.trim()).find((decl) => decl.startsWith(name + ':'));
  if (!value && fallback !== undefined) return fallback;
  assert.ok(value, 'missing CSS declaration ' + name);
  return value.slice(name.length + 1).trim();
}

function colorIn(theme, value, seen = new Set()) {
  const variable = /^var\((--[\w-]+)\)$/.exec(value);
  if (!variable) {
    assert.match(value, /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i, 'unresolved theme color ' + value);
    return value.length === 4 ? '#' + [...value.slice(1)].map((c) => c + c).join('') : value;
  }
  assert.ok(!seen.has(variable[1]), 'cyclic theme color');
  return colorIn(theme, cssProperty(theme, variable[1]), seen.add(variable[1]));
}

test('WCAG AA contrast targets for shipped primary, hover, and muted text in both themes', () => {
  const css = (name) => readFileSync(new URL('../src/styles/' + name, import.meta.url), 'utf8');
  const tokens = css('tokens.css');
  const base = css('base.css');
  const primary = cssBlock(base, '.btn.primary');
  const hover = cssBlock(base, ".btn.primary:hover:not(:disabled, [aria-disabled='true'])");
  for (const mode of ['light', 'dark']) {
    const theme = cssBlock(tokens, "[data-theme='" + mode + "']") + ';' + cssBlock(tokens, ':root');
    const normalColor = cssProperty(primary, 'color');
    for (const state of [primary, hover]) {
      const foreground = colorIn(theme, cssProperty(state, 'color', normalColor));
      const background = colorIn(theme, cssProperty(state, 'background'));
      assert.ok(contrastRatio(foreground, background) >= 4.5, mode + ' primary button');
    }
    assert.ok(contrastRatio(colorIn(theme, 'var(--text-3)'), colorIn(theme, 'var(--surface)')) >= 4.5, mode + ' secondary text');
  }
});

test('virtualRange windows large lists accurately and bypasses small lists', () => {
  assert.deepEqual(virtualRange(30, 0, 400, 40, 5, 60), { start: 0, end: 30, topPx: 0, bottomPx: 0 });
  assert.ok(virtualRange(51, 0, 400, 40).end < 51);
  const mid = virtualRange(500, 2000, 400, 40, 5, 60);
  // first = 50, visible = 10 -> [45, 65)
  assert.deepEqual(mid, { start: 45, end: 65, topPx: 45 * 40, bottomPx: 435 * 40 });
  assert.deepEqual(virtualRange(0, 0, 400, 40), { start: 0, end: 0, topPx: 0, bottomPx: 0 });
});

test('variable offsets are reusable and log height counting handles empty and trailing lines', () => {
  const heights = Array.from({ length: 160 }, (_, index) => (index % 7) + 18);
  const offsets = buildVariableOffsets(heights);
  assert.equal(offsets.length, heights.length + 1);
  assert.equal(offsets[0], 0);
  assert.equal(offsets[heights.length], heights.reduce((sum, height) => sum + height, 0));
  assert.deepEqual(
    variableVirtualRange(heights, 730, 260, 8, 120, offsets),
    variableVirtualRange(heights, 730, 260, 8, 120),
  );
  assert.equal(estimateLogRowHeight('', 80), 22);
  assert.equal(estimateLogRowHeight('a\n', 80), 44);
  assert.equal(estimateLogRowHeight('a\n\nb', 80), 66);
});

test('LogList derives reusable offsets outside the scroll range calculation', () => {
  assert.match(logListSource, /const rowOffsets = \$derived\(buildVariableOffsets\(rowHeights\)\)/);
  assert.match(logListSource, /variableVirtualRange\(rowHeights, scrollTop, viewHeight, 18, 50, rowOffsets\)/);
  assert.doesNotMatch(virtualSource, /message\.split\('\n'\)/);
});

test('regionCode detects Chinese, English, ISO, and emoji flags', () => {
  assert.equal(regionCode('🇭🇰 香港 IPLC 01'), 'HK');
  assert.equal(regionCode('Tokyo Node 02'), 'JP');
  assert.equal(regionCode('新加坡高速'), 'SG');
  assert.equal(regionCode('US West 03'), 'US');
  assert.equal(regionCode('台湾原生'), 'TW');
  assert.equal(regionCode('Plain Server'), '');
});

test('sortConnections supports multi-column sorting (down, up, total, process, duration)', () => {
  const mk = (id, process, up, down, startAt) => ({
    id,
    process,
    processPath: '',
    host: 'example.com',
    port: 443,
    ruleName: 'r',
    action: 'proxy',
    outboundTag: 'a',
    chain: [],
    up,
    down,
    startAt,
  });
  const list = [mk('1', 'chrome.exe', 100, 500, 1000), mk('2', 'curl.exe', 900, 200, 2000), mk('3', 'app.exe', 300, 800, 1500)];
  const rates = new Map([
    ['1', { up: 10, down: 500 }],
    ['2', { up: 900, down: 100 }],
    ['3', { up: 50, down: 200 }],
  ]);

  assert.deepEqual(sortConnections(list, 'down', 'desc', rates).map((c) => c.id), ['1', '3', '2']);
  assert.deepEqual(sortConnections(list, 'up', 'desc', rates).map((c) => c.id), ['2', '3', '1']);
  assert.deepEqual(sortConnections(list, 'total', 'desc').map((c) => c.id), ['2', '3', '1']);
  assert.deepEqual(sortConnections(list, 'process', 'asc').map((c) => c.id), ['3', '1', '2']);
  assert.deepEqual(sortConnections(list, 'duration', 'desc').map((c) => c.id), ['1', '3', '2']);
});

test('isValidMtu and sameSettings ignore immediate-persisted theme & language', () => {
  assert.equal(isValidMtu(1500), true);
  assert.equal(isValidMtu(1280), true);
  assert.equal(isValidMtu(65535), true);
  assert.equal(isValidMtu(1279), false);
  assert.equal(isValidMtu(70000), false);

  const a = createDefaultSettings();
  const b = { ...createDefaultSettings(), theme: 'dark', language: 'en-US' };
  assert.equal(sameSettings(a, b), true);
  assert.equal(sameSettings(a, { ...b, mixedPort: 7899 }), false);
});

test('mergeEntries handles monotonic append fast path and out-of-order merge', () => {
  const ring = [
    { seq: 1, time: 1, level: 'info', message: 'a' },
    { seq: 2, time: 2, level: 'info', message: 'b' },
  ];
  const fast = mergeEntries(
    ring,
    [
      { seq: 3, time: 3, level: 'info', message: 'c' },
      { seq: 4, time: 4, level: 'info', message: 'd' },
    ],
    0,
    3,
  );
  assert.deepEqual(fast.map((e) => e.seq), [2, 3, 4]);

  const merged = mergeEntries(fast, [{ seq: 2, time: 2, level: 'info', message: 'dup' }, { seq: 5, time: 5, level: 'warn', message: 'e' }], 0, 10);
  assert.deepEqual(merged.map((e) => e.seq), [2, 3, 4, 5]);
});

test('Part 3-4 workshop helpers: fallback & dynamic regex groups, direct_fragment label, Hosts, Mirror, SubFilter', () => {
  const views = buildGroupViews(
    {
      groups: [
        { id: 'g-fb', name: 'AI 故障转移', type: 'fallback', members: ['n1'], testUrl: '', intervalMin: 3, tolerance: 5000, matchRegex: '(?i)HK' },
      ],
      nodes: [
        { id: 'n1', tag: 'HK-01', alias: '香港专线', name: '香港专线', groupId: 'g-fb', type: 'vless', server: '1.1.1.1', port: 443, latencyMs: 32, latencyStatus: 'ok', selected: false, favorite: true },
      ],
    },
    { query: '', favoritesOnly: false, sort: 'default' },
  );
  assert.equal(views[0].kind, 'fallback');
  assert.equal(views[0].dynamic, true);
  assert.equal(views[0].members[0].name, '香港专线');

  assert.equal(actionLabel('direct_fragment'), '直连分片');

  const parsedSettings = parseSettings({
    mixedPort: 7890,
    githubMirror: 'https://ghfast.top/',
    dns: { remote: 'https://1.1.1.1/dns-query', direct: 'https://223.5.5.5/dns-query', strategy: 'prefer_ipv4', hosts: [{ domain: 'github.com', ips: ['140.82.114.4'] }] },
  });
  assert.equal(parsedSettings.githubMirror, 'https://ghfast.top/');
  assert.deepEqual(parsedSettings.dns.hosts, [{ domain: 'github.com', ips: ['140.82.114.4'] }]);

  const parsedSub = parseSubscription({
    id: 's1',
    name: 'Test',
    filter: { excludeRegex: '剩余流量', renamePrefix: '[主力] ' },
  });
  assert.deepEqual(parsedSub.filter, { excludeRegex: '剩余流量', renamePrefix: '[主力] ' });
});

test('v0.5.1 runtime parsers preserve restartCount, region, latencySource, topApps, and pack/exit payloads', () => {
  const st = parseCoreState({ status: 'running', mode: 'rule', restartCount: 2 });
  assert.equal(st.restartCount, 2);
  const first = parseCoreState({ restartCount: 0, coreInstanceId: 'first' });
  assert.equal(first.restartCount, 0);
  assert.equal(first.coreInstanceId, 'first');
  for (const value of [{}, { restartCount: null }, { restartCount: -1 }]) {
    assert.equal(parseCoreState(value).restartCount, undefined);
  }

  const node = parseNode({ id: 'n1', tag: 'HK', region: 'HK', latencyMs: -1, latencyStatus: 'timeout', latencySource: 'tcp' });
  assert.equal(node.region, 'HK');
  assert.equal(node.latencySource, 'tcp');

  const tr = parseTraffic({
    up: 10,
    down: 20,
    topApps: [{ name: 'chrome.exe', totalBytes: 4096, conns: 3 }],
  });
  assert.deepEqual(tr.topApps, [{ name: 'chrome.exe', totalBytes: 4096, conns: 3 }]);

  assert.deepEqual(parsePruneResult({ removed: 3, skipped: 1 }), { removed: 3, skipped: 1 });
  assert.equal(parseExitInfo({ nodeId: 'n1', ip: '1.1.1.1', asn: 'AS13335', latencyMs: 50 }).asn, 'AS13335');
  assert.equal(parsePackPreview({ name: 'Dev', preRuleCount: 2, warnings: ['w1'] }).preRuleCount, 2);
  assert.equal(parsePackImportResult({ addedRules: 4, addedHosts: 2 }).addedHosts, 2);
});

test('v0.6.0 variableVirtualRange, stickyFallback, and airport subscription metadata parsers', () => {
  assert.equal(estimateLogRowHeight('short', 60, 22), 22);
  assert.equal(estimateLogRowHeight('line1\nline2', 60, 22), 44);
  assert.equal(estimateLogRowHeight('a'.repeat(125), 60, 22), 66);

  const heights = Array.from({ length: 200 }, (_, i) => (i % 5 === 0 ? 66 : 22));
  const r = variableVirtualRange(heights, 1500, 400, 10, 120);
  assert.ok(r.start > 0 && r.end < 200);
  assert.ok(r.topPx > 0 && r.bottomPx > 0);

  const grp = parseGroup({ id: 'g1', name: 'AI', type: 'fallback', members: ['n1', 'n2'], stickyFallback: true });
  assert.equal(grp.stickyFallback, true);

  const sub = parseSubscription({
    id: 's1',
    name: 'Airport',
    webPageUrl: 'https://portal.example.com',
    supportUrl: 'javascript:alert(1)',
    announce: '今晚维护',
  });
  assert.equal(sub.webPageUrl, 'https://portal.example.com');
  assert.equal(sub.supportUrl, undefined);
  assert.equal(sub.announce, '今晚维护');
});

test('v0.7.0 parsers preserve privacy shield, DNS/TUN options, LeakReport, UWPApp, LanInterface, and LazyPresetOptions', () => {
  const settings = parseSettings({
    mixedPort: 7890,
    blockQuic: true,
    blockWebRtc: true,
    defaultInterface: 'WLAN',
    tun: { stack: 'mixed', strictRoute: true, excludes: [], mtu: 1500, fakeIp: true, dnsMode: 'native' },
    dns: {
      remote: 'https://1.1.1.1/dns-query',
      direct: 'https://223.5.5.5/dns-query',
      strategy: 'prefer_ipv4',
      fakeIpFilter: ['*.lan', 'time.windows.com'],
    },
  });
  assert.equal(settings.blockQuic, true);
  assert.equal(settings.blockWebRtc, true);
  assert.equal(settings.defaultInterface, 'WLAN');
  assert.equal(settings.tun.dnsMode, 'native');
  assert.deepEqual(settings.dns.fakeIpFilter, ['*.lan', 'time.windows.com']);

  const leak = parseLeakReport({
    checkedAt: 1700000000000,
    coreRunning: true,
    mode: 'rule',
    directIpv4: { ok: true, ip: '203.0.113.1', country: 'CN', latencyMs: 20 },
    proxyIpv4: { ok: true, ip: '198.51.100.2', country: 'US', latencyMs: 80 },
    directIpv6: { ok: false, error: 'disabled' },
    proxyIpv6: { ok: false, error: 'disabled' },
    overall: 'safe',
    findings: [{ level: 'ok', title: 'IPv4 OK', detail: 'Isolated' }],
  });
  assert.equal(leak.overall, 'safe');
  assert.equal(leak.proxyIpv4.country, 'US');
  assert.equal(leak.findings.length, 1);

  const uwp = parseUWPApps([
    { sid: 'S-1-15-2-1', name: 'Microsoft.WindowsStore', displayName: 'Store', exempt: true, common: true },
    { sid: '', name: 'Invalid' },
  ]);
  assert.equal(uwp.length, 1);
  assert.equal(uwp[0].exempt, true);
  assert.equal(uwp[0].common, true);

  const nics = parseLanInterfaces([
    { name: 'WLAN', ip: '192.168.1.5', primary: true },
    { name: '', ip: '0.0.0.0' },
  ]);
  assert.deepEqual(nics, [{ name: 'WLAN', ip: '192.168.1.5', primary: true }]);

  const preset = parseLazyPresetOptions({
    replaceExisting: true,
    enableAds: true,
    enableAi: true,
    createAiGroup: true,
    enableAppleSteam: true,
    enableCnSplit: true,
    enableSplitDns: true,
    enableFakeIpFilter: true,
    intranetDns: '',
    intranetDomains: ['*.corp'],
  });
  assert.equal(preset.createAiGroup, true);
  assert.equal(preset.enableFakeIpFilter, true);
});

test('v0.8.0 parsers preserve xrayBridge, autoDhcpDns, needsBridge, XrayBinaryInfo, and DHCPIntranetInfo', () => {
  const hash = 'a'.repeat(64);
  const settings = parseSettings({
    mixedPort: 7890,
    dns: { remote: 'https://1.1.1.1/dns-query', direct: 'https://223.5.5.5/dns-query', strategy: 'prefer_ipv4', autoDhcpDns: true },
    xrayBridge: { enabled: true, binaryPath: 'C:\\Tools\\xray.exe', sha256: hash },
  });
  assert.equal(settings.dns.autoDhcpDns, true);
  assert.deepEqual(settings.xrayBridge, { enabled: true, binaryPath: 'C:\\Tools\\xray.exe', sha256: hash });

  const node = parseNode({ id: 'nx', tag: 'XHTTP', type: 'vless', needsBridge: 'xray' });
  assert.equal(node.needsBridge, 'xray');

  const bin = parseXrayBinaryInfo({ exists: true, path: 'C:\\Tools\\xray.exe', size: 12345, sha256: hash });
  assert.equal(bin.exists, true);
  assert.equal(bin.sha256, hash);

  const dhcp = parseDHCPIntranetInfo([
    { interface: 'WLAN', serverIp: '10.0.0.53', suffixes: ['corp.internal'] },
    { interface: 'Bad', serverIp: '', suffixes: ['x'] },
  ]);
  assert.deepEqual(dhcp, [{ interface: 'WLAN', serverIp: '10.0.0.53', suffixes: ['corp.internal'] }]);
});

test('v1.0.0 autoStartCore round-trip and terminalProxyEnvCommand formatting', async () => {
  const { terminalProxyEnvCommand, withAutomationOff } = await import('../src/lib/settings-view.ts');

  const parsed = parseSettings({ mixedPort: 7899, autoStartCore: true });
  assert.equal(parsed.autoStartCore, true);
  const masked = withAutomationOff(parsed);
  assert.equal(masked.autoStartCore, false);

  const ps = terminalProxyEnvCommand('powershell', 7899);
  assert.ok(ps.includes('$env:HTTP_PROXY="http://127.0.0.1:7899"'));
  assert.ok(ps.includes('$env:ALL_PROXY="socks5://127.0.0.1:7899"'));

  const cmd = terminalProxyEnvCommand('cmd', 7899);
  assert.ok(cmd.includes('set HTTP_PROXY=http://127.0.0.1:7899'));

  const bash = terminalProxyEnvCommand('bash', 7899);
  assert.ok(bash.includes('export http_proxy=http://127.0.0.1:7899'));
  assert.ok(bash.includes('all_proxy=socks5://127.0.0.1:7899'));
});
