import assert from 'node:assert/strict';
import { test } from 'node:test';
import { cloneSettings, createDefaultSettings } from '../src/lib/api/defaults.ts';
import { createDemoCore } from '../src/lib/api/demo-core.ts';
import { parseDemoLinks } from '../src/lib/api/demo-links.ts';
import { createDemoSubs } from '../src/lib/api/demo-subs.ts';
import { DemoWorld } from '../src/lib/api/demo-world.ts';
import { parseNode, parseSettings } from '../src/lib/api/parse.ts';
import { buildGroupViews, currentSelection, protocolBadge, protocolLabel } from '../src/lib/nodes-view.ts';
import { isOMHYBridgeActive, omhyBridgeStatusLabel } from '../src/lib/settings-view.ts';

test('OMHY settings are optional and cloned independently of Xray', () => {
  const defaults = createDefaultSettings();
  assert.deepEqual(defaults.omhyBridge, { enabled: false, binaryPath: '', sha256: '' });
  assert.notEqual(defaults.omhyBridge, defaults.xrayBridge);
  assert.equal(parseSettings({}).omhyBridge, undefined);
  const omhyBridge = { enabled: true, binaryPath: 'C:/Tools/oh-my-hysteria.exe', sha256: 'a'.repeat(64) };
  const xrayBridge = { enabled: false, binaryPath: 'C:/Tools/xray.exe', sha256: 'b'.repeat(64) };
  const parsed = parseSettings({ omhyBridge, xrayBridge });
  assert.deepEqual(parsed.omhyBridge, omhyBridge);
  const copy = cloneSettings(parsed);
  copy.omhyBridge.enabled = false;
  copy.omhyBridge.sha256 = '';
  assert.deepEqual(parsed.omhyBridge, omhyBridge);
  assert.deepEqual(copy.xrayBridge, xrayBridge);
  assert.deepEqual(parseSettings({ omhyBridge: { ...omhyBridge, enabled: 'true' } }).omhyBridge, { ...omhyBridge, enabled: false });
});

test('node summaries distinguish OMHY, Xray, and native HY2', () => {
  for (const needsBridge of ['omhy', 'xray']) assert.equal(parseNode({ needsBridge }).needsBridge, needsBridge);
  assert.equal(parseNode({ needsBridge: 'unknown' }).needsBridge, undefined);
  assert.equal(parseNode({ type: 'hysteria2' }).needsBridge, undefined);
  assert.equal(protocolLabel('oh-my-hysteria'), 'oh-my-hysteria');
  assert.equal(protocolBadge('oh-my-hysteria'), 'OMHY');
  assert.equal(protocolBadge('hysteria2'), 'HY2');
});

test('only disabled known bridges flag group members and the current selection', () => {
  for (const needsBridge of ['omhy', 'xray']) {
    const node = parseNode({ id: 'm', tag: 'Edge', groupId: 'g', needsBridge, bridgeMissing: true });
    const native = parseNode({ id: 'n', type: 'hysteria2', groupId: 'g' });
    const group = { id: 'g', name: 'Proxy', type: 'select', members: ['m', 'n'], selected: 'm' };
    const list = { groups: [group], nodes: [node, native] };
    const [view] = buildGroupViews(list, { query: '', favoritesOnly: false, sort: 'default' });
    assert.equal(view.members[0].bridgeMissing, true);
    assert.equal(view.members[1].bridgeMissing, undefined);
    assert.equal(currentSelection(list).bridgeMissing, true);
    assert.equal(currentSelection(list).needsBridge, needsBridge);
    group.selected = 'n';
    assert.equal(currentSelection(list).bridgeMissing, undefined);
    assert.equal(parseNode({ needsBridge, bridgeMissing: 'true' }).bridgeMissing, undefined);
    assert.equal(parseNode({ needsBridge, bridgeMissing: false }).bridgeMissing, undefined);
  }
  assert.equal(parseNode({ needsBridge: 'unknown', bridgeMissing: true }).bridgeMissing, undefined);
});

test('demo bridge state follows settings and blocks selection, start and inspection only when missing', async () => {
  const demo = createDemoCore(new DemoWorld());
  const nodes = [
    { id: 'o', outbound: { type: 'oh-my-hysteria' } },
    { id: 'x', outbound: { type: 'vless', transport: { type: 'xhttp' } } },
    { id: 'n', outbound: { type: 'hysteria2' } },
  ];
  await demo.coreConfigure(JSON.stringify({ nodes }));
  assert.deepEqual((await demo.nodesList()).nodes.map(n => n.bridgeMissing), [true, true, undefined]);
  await assert.rejects(demo.coreStart(), /oh-my-hysteria/);
  await assert.rejects(demo.nodesInspectExit('x'), /Xray/);
  await assert.rejects(demo.coreSelectNode('proxy', 'o'), /oh-my-hysteria/);
  await demo.coreSelectNode('proxy', 'n');
  const settings = await demo.settingsGet();
  await demo.settingsSet({ ...settings, omhyBridge: { ...settings.omhyBridge, enabled: true } });
  assert.equal((await demo.nodesGet('o')).node.bridgeMissing, undefined);
  assert.deepEqual((await demo.nodesList()).nodes.map(n => n.bridgeMissing), [undefined, true, undefined]);
  await demo.coreSelectNode('proxy', 'o');
  await demo.settingsSet(settings);
  assert.equal((await demo.nodesGet('o')).node.bridgeMissing, true);
  const saved = await demo.nodesSaveNode({ id: 'e', tag: 'X', outboundJson: JSON.stringify({ type: 'vless', encryption: 'encrypted' }) });
  assert.equal(saved.needsBridge, 'xray');
  assert.equal(saved.bridgeMissing, true);
});

test('pasted demo links report missing bridges and keep native QUIC flags native', async () => {
  const world = new DemoWorld();
  const demo = createDemoCore(world);
  const subs = createDemoSubs(world);
  const result = await subs.subsAddFromText('Mixed', [
    'hy2://private@edge.test:57043?mport=50000-60000&require-pqc=1',
    'omhy://private@other.test:443',
    'vless://private@web.test:443?type=xhttp',
    'hy2://private@native.test:443?disable-path-mtu-discovery=1',
  ].join('\n'));
  assert.equal(result.nodeCount, 4);
  assert.equal(result.warnings.length, 2);
  assert.match(result.warnings.join(' '), /oh-my-hysteria/);
  assert.match(result.warnings.join(' '), /Xray/);
  const list = await demo.nodesList();
  assert.deepEqual(list.nodes.map(n => n.needsBridge), ['omhy', 'omhy', 'xray', undefined]);
  assert.deepEqual(list.nodes.map(n => n.bridgeMissing), [true, true, true, undefined]);
  assert.equal(list.nodes[0].port, 50000);
  assert.doesNotMatch(JSON.stringify([result, list]), /private/);
  const settings = await demo.settingsGet();
  await demo.settingsSet({ ...settings, omhyBridge: { ...settings.omhyBridge, enabled: true } });
  const [updated] = await subs.subsList();
  assert.equal(updated.warnings.length, 1);
  assert.match(updated.warnings[0], /Xray/);
});

test('demo RunSpec replacement follows the primary group, mode and individual bridge settings', async () => {
  const demo = createDemoCore(new DemoWorld());
  const nodes = [
    { id: 'o', outbound: { type: 'oh-my-hysteria' } },
    { id: 'x', outbound: { type: 'vless', transport: { type: 'xhttp' } } },
    { id: 'n', outbound: { type: 'hysteria2' } },
  ];
  const groups = [{ id: 'first', type: 'select', members: ['x', 'n'] }];
  const omhyBridge = { enabled: true, binaryPath: 'C:/Tools/oh-my-hysteria.exe', sha256: 'a'.repeat(64) };
  await demo.coreConfigure(JSON.stringify({ nodes, groups, mode: 'global', omhyBridge }));
  assert.equal((await demo.coreStatus()).mode, 'global');
  assert.deepEqual((await demo.settingsGet()).omhyBridge, omhyBridge);
  assert.deepEqual((await demo.nodesList()).nodes.map(n => n.bridgeMissing), [undefined, true, undefined]);
  await assert.rejects(demo.coreStart(), /Xray/);
  await demo.coreSelectNode('first', 'n');
  assert.equal(currentSelection(await demo.nodesList()).bridgeMissing, undefined);
  await demo.coreConfigure(JSON.stringify({ nodes, mode: 'direct' }));
  assert.equal((await demo.coreStatus()).mode, 'direct');
  assert.equal(currentSelection(await demo.nodesList()).needsBridge, 'omhy');
  assert.equal(currentSelection(await demo.nodesList()).bridgeMissing, true);
});

test('demo RunSpec and manual node summaries use the same Hysteria hopping port rules', async () => {
  const demo = createDemoCore(new DemoWorld());
  const nodes = [
    { id: 'o', outbound: { type: 'oh-my-hysteria', server_ports: ['21000:22000'] } },
    { id: 'h', outbound: { type: 'hysteria2', server_ports: ['23000:24000'] } },
    { id: 'n', outbound: { type: 'hysteria2', server_port: 57043, server_ports: ['50000:60000'] } },
  ];
  await demo.coreConfigure(JSON.stringify({ nodes }));
  assert.deepEqual((await demo.nodesList()).nodes.map(n => n.port), [21000, 23000, 57043]);
  for (const { id, outbound } of nodes) {
    await demo.nodesSaveNode({ id, tag: id, outboundJson: JSON.stringify(outbound) });
  }
  assert.deepEqual((await demo.nodesList()).nodes.map(n => n.port), [21000, 23000, 57043]);
});

test('demo links accept Hysteria range authorities, retain native ports and reject incompatible ranges', () => {
  const result = parseDemoLinks([
    'hysteria2://private@edge.test:50000-60000/?require-pqc=F#Hop',
    'hy2://private@[2001:db8::1]:3000-4000,443?mport=3000:4000,443&disable-path-mtu-discovery=1',
    'hy2://private@native.test:57043?mport=50000-60000',
    'omhy://private@other.test?mport=21000-22000&obfs=gecko',
    'hy2://private@conflict.test:50000-60000?mport=50000-60001',
    'hy2://private@fixed.test:57043?mport=50000-60000&obfs=presto',
    'omhy://private@invalid.test?mport=60000-50000',
  ].join('\n'));
  assert.deepEqual(result.links.map(n => [n.server, n.port, n.needsBridge]), [
    ['edge.test', 50000, 'omhy'], ['2001:db8::1', 3000, undefined],
    ['native.test', 57043, undefined], ['other.test', 21000, 'omhy'],
  ]);
  assert.deepEqual(result.skipped.map(s => s.line), [5, 6, 7]);
  assert.doesNotMatch(JSON.stringify(result), /private/);
});

test('demo node summaries show the first hopping port and keep full JSON private to the editor', async () => {
  const demo = createDemoCore(new DemoWorld());
  const outboundJson = JSON.stringify({ type: 'oh-my-hysteria', server: 'edge.test', server_ports: ['21000:22000'],
    password: 'private-value', tls: { enabled: true }, require_pqc: true });
  const saved = await demo.nodesSaveNode({ id: '', tag: 'Custom', outboundJson, detour: '' });
  assert.equal(saved.needsBridge, 'omhy');
  assert.equal(saved.bridgeMissing, true);
  assert.equal(saved.port, 21000);
  assert.equal(saved.tag, 'Custom');
  assert.equal(JSON.stringify(await demo.nodesList()).includes('private-value'), false);
  assert.equal((await demo.nodesGet(saved.id)).outboundJson, outboundJson);
  const clone = await demo.nodesCloneNode(saved.id, 'Copy', '');
  await demo.nodesRemoveNode(saved.id);
  assert.equal((await demo.nodesGet(clone.id)).outboundJson, outboundJson);
});

test('bundled OMHY ready flag, explicit disable and status labels cover all states', async () => {
  assert.equal(parseSettings({}).omhyBundledReady, undefined);
  assert.equal(parseSettings({ omhyBundledReady: true }).omhyBundledReady, true);
  assert.equal(parseSettings({ omhyBundledReady: 'true' }).omhyBundledReady, undefined);
  assert.deepEqual(parseSettings({ omhyBridge: { disabled: true } }).omhyBridge, {
    enabled: false,
    disabled: true,
    binaryPath: '',
    sha256: '',
  });
  assert.equal(parseSettings({ omhyBridge: { disabled: 'true' } }).omhyBridge, undefined);

  // Built-in ready in default/auto state.
  assert.equal(isOMHYBridgeActive({ omhyBundledReady: true }), true);
  assert.equal(omhyBridgeStatusLabel({ omhyBundledReady: true }), '内置已就绪 (v1.4.1)');

  // Explicitly disabled overrides built-in ready.
  const explicitOff = { omhyBundledReady: true, omhyBridge: { enabled: false, disabled: true, binaryPath: '', sha256: '' } };
  assert.equal(isOMHYBridgeActive(explicitOff), false);
  assert.equal(omhyBridgeStatusLabel(explicitOff), '已禁用');

  // Custom enabled overrides built-in ready with distinct label.
  const customOn = { omhyBundledReady: true, omhyBridge: { enabled: true, binaryPath: 'C:/Tools/omhy.exe', sha256: 'a'.repeat(64) } };
  assert.equal(isOMHYBridgeActive(customOn), true);
  assert.equal(omhyBridgeStatusLabel(customOn), '已启用（自定义 SHA-256）');

  // Missing built-in falls back cleanly.
  assert.equal(isOMHYBridgeActive({ omhyBundledReady: false }), false);
  assert.equal(omhyBridgeStatusLabel({ omhyBundledReady: false }), '未启用');

  // Demo backend auto-enables OMHY when omhyBundledReady is true, and respects explicit disable.
  const demo = createDemoCore(new DemoWorld());
  await demo.coreConfigure(JSON.stringify({ nodes: [{ id: 'o', outbound: { type: 'oh-my-hysteria' } }] }));
  const base = await demo.settingsGet();
  await demo.settingsSet({ ...base, omhyBundledReady: true, omhyBridge: { enabled: false, binaryPath: '', sha256: '' } });
  assert.equal((await demo.nodesGet('o')).node.bridgeMissing, undefined);
  await demo.coreSelectNode('proxy', 'o');
  await demo.settingsSet({ ...base, omhyBundledReady: true, omhyBridge: { enabled: false, disabled: true, binaryPath: '', sha256: '' } });
  assert.equal((await demo.nodesGet('o')).node.bridgeMissing, true);
  await assert.rejects(
    demo.settingsSet({ ...base, omhyBridge: { enabled: true, disabled: true, binaryPath: 'C:/Tools/omhy.exe', sha256: 'a'.repeat(64) } }),
    /同时处于启用与禁用/,
  );
});
