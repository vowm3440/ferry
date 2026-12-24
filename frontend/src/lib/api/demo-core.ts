/* 演示后端：内核、节点与设置。行为与报错文案贴近真实后端（internal/app）。 */

import { asRecord, readArray, readNumber, readString } from '../guard';
import type { CoreApi, NodesApi, SettingsApi } from './backend';
import { missingBridge } from './demo-links';
import { delay, makeDemoNode, rejected, DEMO_GROUP_ID, type DemoWorld } from './demo-world';
import { parseBridge, parseGroup } from './parse';
import { EVENT_LATENCY, type Group, type Node, type SettingsValue } from './types';
import { LATENCY_OK, LATENCY_TESTING, LATENCY_TIMEOUT, type LatencyMap, type LatencyUpdate } from './types-inspect';

const MAX_SPEC_BYTES = 1024 * 1024;
const INVALID_SPEC = '配置无效，请检查节点、端口与支持的字段';
const LATENCY_BATCH = 32;
const LATENCY_MAX_IDS = 1024;
const LATENCY_DELAY_MS = 600;
/** 合成延迟的范围，以及大约每八个节点出现一次的「超时」。 */
const LATENCY_MIN_MS = 40;
const LATENCY_SPAN_MS = 380;
const TIMEOUT_ODDS = 0.125;

function bridgeFields(outbound: Record<string, unknown>): Pick<Node, 'needsBridge'> {
  if (outbound.type === 'oh-my-hysteria') return { needsBridge: 'omhy' };
  const encryption = readString(outbound, 'encryption').toLowerCase();
  if (asRecord(outbound.transport).type === 'xhttp' || (outbound.type === 'vless' && encryption && encryption !== 'none')) {
    return { needsBridge: 'xray' };
  }
  return {};
}

function bridgeView(node: Node, settings: SettingsValue): Node {
  return missingBridge(node, settings) ? { ...node, bridgeMissing: true } : node;
}

function displayPort(outbound: Record<string, unknown>): number {
  const fixed = readNumber(outbound, 'server_port');
  if (fixed || (outbound.type !== 'hysteria2' && outbound.type !== 'oh-my-hysteria')) return fixed;
  const range = readArray(outbound, 'server_ports')[0];
  const first = typeof range === 'string' ? Number(range.split(':')[0]) : 0;
  return Number.isInteger(first) && first > 0 && first <= 65535 ? first : 0;
}

function checkBridge(world: DemoWorld, id: string | undefined): void {
  const node = world.nodes.find(n => n.id === id);
  const name = node && missingBridge(node, world.settings);
  if (name) {
    throw rejected(`请先在「设置 → 代理与入站」中配置并启用 ${name} 辅核桥接，或切换节点。`);
  }
}

function checkStart(world: DemoWorld): void {
  if (world.mode === 'direct') return;
  const group = world.nodeList().groups[0];
  if (group?.type === 'select') checkBridge(world, group.selected);
}

function configure(world: DemoWorld, specJson: string): void {
  let spec: Record<string, unknown>;
  try {
    spec = asRecord(JSON.parse(specJson));
  } catch {
    throw rejected(INVALID_SPEC);
  }
  const nodes = readArray(spec, 'nodes')
    .map((item) => {
      const source = asRecord(item);
      const outbound = asRecord(source.outbound);
      const id = readString(source, 'id');
      const node = makeDemoNode(
        id,
        readString(source, 'tag', id),
        readString(outbound, 'type'),
        readString(outbound, 'server'),
        displayPort(outbound),
      );
      return { ...node, ...bridgeFields(outbound) };
    })
    .filter((node) => node.id !== '' && node.type !== '');
  if (nodes.length === 0) throw rejected(INVALID_SPEC);
  const groups = readArray(spec, 'groups').map(parseGroup);
  world.setMode(readString(spec, 'mode', 'rule'));
  world.replaceConfig(nodes);
  world.setGroups(groups);
  world.setSettings({ ...world.settings, omhyBridge: parseBridge(spec.omhyBridge), xrayBridge: parseBridge(spec.xrayBridge) });
}

function syntheticLatency(): LatencyUpdate {
  if (Math.random() < TIMEOUT_ODDS) return { latencyMs: -1, status: LATENCY_TIMEOUT };
  return { latencyMs: LATENCY_MIN_MS + Math.round(Math.random() * LATENCY_SPAN_MS), status: LATENCY_OK };
}

/** 写回节点并发出 nodes:latency，与真实后端「先标记测速中，再给结果」的两段式一致。 */
function applyLatency(world: DemoWorld, updates: LatencyMap): void {
  world.mapNodes((node) => {
    const update = updates[node.id];
    return update === undefined ? node : { ...node, latencyMs: update.latencyMs, latencyStatus: update.status };
  });
  world.emit(EVENT_LATENCY, updates);
}

async function testLatency(world: DemoWorld, ids: readonly string[]): Promise<Record<string, number>> {
  if (ids.length === 0 || ids.length > LATENCY_MAX_IDS) throw rejected('请选择需要测速的节点');
  const known = new Set(world.nodes.map((node) => node.id));
  if (ids.some((id) => !known.has(id))) throw rejected('测速节点不存在');
  if (!world.running) throw rejected('请先启动内核再测速');

  let result: Record<string, number> = {};
  for (let start = 0; start < ids.length; start += LATENCY_BATCH) {
    const batch = ids.slice(start, start + LATENCY_BATCH);
    applyLatency(
      world,
      Object.fromEntries(batch.map((id) => [id, { latencyMs: -1, status: LATENCY_TESTING }])),
    );
    await delay(LATENCY_DELAY_MS);
    const done: LatencyMap = Object.fromEntries(batch.map((id) => [id, syntheticLatency()]));
    applyLatency(world, done);
    result = { ...result, ...Object.fromEntries(batch.map((id) => [id, done[id]?.latencyMs ?? -1])) };
  }
  return result;
}

export function createDemoCore(world: DemoWorld): CoreApi & NodesApi & SettingsApi {
  const manualOutbounds = new Map<string, string>();
  world.onReset(() => manualOutbounds.clear());
  return {
    async coreAdFilterSnapshot() { return demoAdFilterSnapshot(world); },
    async coreStatus() {
      return world.coreState();
    },

    async coreStart() {
      if (!world.running) checkStart(world);
      await world.start();
    },

    async coreStop() {
      await world.stop();
    },

    async coreRestart() {
      checkStart(world);
      await world.stop();
      await world.start();
    },

    async coreSetMode(mode) {
      world.setMode(mode);
    },

    async coreSelectNode(groupId, nodeId) {
      const group = world.groups.find((g) => g.id === groupId);
      if (group !== undefined) {
        if (group.type !== 'select' || !group.members.includes(nodeId)) throw rejected('成员不可选');
        checkBridge(world, nodeId);
        world.setGroups(world.groups.map((g) => g.id === groupId ? { ...g, selected: nodeId, implicitBlock: false } : g));
        return;
      }
      const known = groupId === DEMO_GROUP_ID && world.nodes.some((node) => node.id === nodeId);
      if (world.groups.length > 0 || !known) throw rejected('节点不存在');
      checkBridge(world, nodeId);
      world.select(nodeId);
    },

    async coreSnapshot() {
      return { ...world.traffic };
    },

    async coreConfigure(specJson) {
      if (new Blob([specJson]).size > MAX_SPEC_BYTES) throw rejected('配置过大');
      if (world.running) throw rejected('请先停止内核，再导入配置');
      configure(world, specJson);
    },

    coreLatencyTest(ids) {
      return testLatency(world, ids);
    },

    async coreLatencyTestWithMode(ids, mode) {
      if (mode === 'tcp') {
        if (ids.length === 0 || ids.length > LATENCY_MAX_IDS) throw rejected('请选择需要测速的节点');
        const done: LatencyMap = Object.fromEntries(ids.map((id) => [id, syntheticLatency()]));
        applyLatency(world, done);
        return Object.fromEntries(ids.map((id) => [id, done[id]?.latencyMs ?? -1]));
      }
      return testLatency(world, ids);
    },

    async nodesList() {
      const { groups, nodes } = world.nodeList();
      const settings = world.settings;
      return { groups, nodes: nodes.map(node => bridgeView(node, settings)) };
    },

    async nodesGet(id) {
      const node = world.nodes.find((n) => n.id === id);
      if (node === undefined) throw rejected('节点不存在');
      const outbound = { type: node.type, server: node.server, server_port: node.port };
      return { node: bridgeView(node, world.settings), outboundJson: manualOutbounds.get(id) ?? JSON.stringify(outbound, null, 2) };
    },

    async nodesSaveNode(input) {
      const tag = input.tag.trim();
      if (tag === '') throw rejected('节点名称无效');
      let parsed: Record<string, unknown>;
      try {
        parsed = asRecord(JSON.parse(input.outboundJson));
      } catch {
        throw rejected('节点出站 JSON 格式无效');
      }
      const type = readString(parsed, 'type', 'socks');
      const server = readString(parsed, 'server', '198.51.100.1');
      const id = input.id.trim() !== '' ? input.id.trim() : `demo-m-${Date.now()}`;
      const alias = (input.alias ?? '').trim();
      const base = makeDemoNode(id, tag, type, server, displayPort(parsed));
      const saved: Node = {
        ...base,
        tag,
        ...bridgeFields(parsed),
        name: alias !== '' ? alias : tag,
        ...(alias === '' ? {} : { alias }),
        ...(input.detour ? { detour: input.detour } : {}),
      };
      const exists = world.nodes.some((n) => n.id === id);
      manualOutbounds.set(id, input.outboundJson);
      world.setNodes(exists ? world.nodes.map((n) => (n.id === id ? saved : n)) : [...world.nodes, saved]);
      return bridgeView(saved, world.settings);
    },

    async nodesCloneNode(id, newTag, detour) {
      const src = world.nodes.find((n) => n.id === id);
      if (src === undefined) throw rejected('源节点不存在');
      const tag = newTag.trim() || `${src.name} (副本)`;
      const cloned: Node = {
        ...src,
        id: `demo-c-${Date.now()}`,
        tag,
        name: tag,
        selected: false,
        ...(detour ? { detour } : {}),
      };
      const outbound = manualOutbounds.get(id);
      if (outbound !== undefined) manualOutbounds.set(cloned.id, outbound);
      world.setNodes([...world.nodes, cloned]);
      return bridgeView(cloned, world.settings);
    },

    async nodesRemoveNode(id) {
      if (!world.nodes.some((n) => n.id === id)) throw rejected('节点不存在');
      manualOutbounds.delete(id);
      world.setNodes(world.nodes.filter((n) => n.id !== id));
    },

    async nodesSetAlias(id, alias) {
      if (!world.nodes.some((n) => n.id === id)) throw rejected('节点不存在');
      const clean = alias.trim();
      world.mapNodes((n) => (n.id === id ? { ...n, alias: clean || undefined, name: clean || n.tag } : n));
    },

    async nodesPruneTimedOut() {
      const dead = world.nodes.filter((n) => n.latencyStatus === LATENCY_TIMEOUT);
      if (dead.length === 0) return { removed: 0, skipped: 0 };
      const deadIds = new Set(dead.map((n) => n.id));
      for (const id of deadIds) manualOutbounds.delete(id);
      world.setNodes(world.nodes.filter((n) => !deadIds.has(n.id)));
      return { removed: dead.length, skipped: 0 };
    },

    async nodesInspectExit(nodeId) {
      const node = world.nodes.find((n) => n.id === nodeId);
      if (node === undefined) throw rejected('节点不存在');
      checkBridge(world, nodeId);
      await delay(250);
      return {
        nodeId,
        ip: '203.0.113.42',
        country: 'Japan',
        countryCode: 'JP',
        region: 'Tokyo',
        city: 'Shibuya',
        asn: 'AS13335',
        org: 'Cloudflare, Inc. (Demo)',
        latencyMs: node.latencyMs > 0 ? node.latencyMs : 68,
        source: 'demo',
      };
    },

    async nodesSetFavorite(id, on) {
      if (!world.nodes.some((node) => node.id === id)) throw rejected('节点不存在');
      world.mapNodes((node) => (node.id === id ? { ...node, favorite: on } : node));
    },

    async nodesSetDetour(nodeId, detourId) {
      if (!world.nodes.some((node) => node.id === nodeId)) throw rejected('节点不存在');
      if (detourId === nodeId) throw rejected('前置代理不能指向节点自身');
      const targetName =
        world.nodes.find((n) => n.id === detourId)?.name ??
        world.groups.find((g) => g.id === detourId)?.name ??
        '';
      world.mapNodes((node) =>
        node.id === nodeId
          ? {
              ...node,
              ...(detourId === '' ? { detour: undefined, detourName: undefined } : { detour: detourId, detourName: targetName }),
            }
          : node,
      );
    },

    async nodesSaveGroup(group: Group) {
      const name = group.name.trim();
      if (name === '') throw rejected('分组名称无效');
      if (group.type !== 'select' && group.type !== 'urltest' && group.type !== 'fallback') {
        throw rejected('分组类型仅支持手动选择、自动测速或故障转移');
      }
      const matchRegex = (group.matchRegex ?? '').trim();
      const excludeRegex = (group.excludeRegex ?? '').trim();
      const previous = world.groups.find((g) => g.id === group.id);
      const pinned = previous?.selected === '__block' && !previous.implicitBlock;
      let members = [...group.members];
      if (matchRegex !== '' || excludeRegex !== '') {
        const inc = matchRegex ? new RegExp(matchRegex) : null;
        const exc = excludeRegex ? new RegExp(excludeRegex) : null;
        members = world.nodes
          .filter((n) => (!inc || inc.test(n.name) || inc.test(n.tag)) && (!exc || (!exc.test(n.name) && !exc.test(n.tag))))
          .map((n) => n.id);
        if (members.length === 0 || (group.type === 'select' && pinned)) members.unshift('__block');
      }
      if (members.length === 0) throw rejected('请至少选择一个节点或子分组');
      const id = group.id.trim() !== '' ? group.id.trim() : `demo-grp-${Date.now()}`;
      const isProbe = group.type === 'urltest' || group.type === 'fallback';
      const selected = previous?.selected && members.includes(previous.selected) ? previous.selected : members[0] ?? '';
      const saved: Group = {
        id,
        name,
        type: group.type,
        members,
        selected,
        ...(group.type === 'select' && selected === '__block' && !pinned ? { implicitBlock: true } : {}),
        testUrl: isProbe ? group.testUrl.trim() : '',
        intervalMin: isProbe ? (group.intervalMin > 0 ? group.intervalMin : 5) : 0,
        ...(isProbe && (group.tolerance ?? 0) > 0 ? { tolerance: group.tolerance } : group.type === 'fallback' ? { tolerance: 5000 } : {}),
        ...(group.interruptExist ? { interruptExist: true } : {}),
        ...(matchRegex ? { matchRegex } : {}),
        ...(excludeRegex ? { excludeRegex } : {}),
        ...(group.sourceSubIds && group.sourceSubIds.length > 0 ? { sourceSubIds: [...group.sourceSubIds] } : {}),
      };
      const existing = world.groups;
      const next = existing.some((g) => g.id === id) ? existing.map((g) => (g.id === id ? saved : g)) : [...existing, saved];
      world.setGroups(next);
      return saved;
    },

    async nodesRemoveGroup(id) {
      const existing = world.groups;
      if (!existing.some((g) => g.id === id)) {
        throw rejected(id === DEMO_GROUP_ID ? '默认代理分组不可删除' : '分组不存在');
      }
      if (existing.some((g) => g.id !== id && g.members.includes(id))) {
        throw rejected('其它分组或规则仍引用此分组，请先移除对应引用');
      }
      world.setGroups(existing.filter((g) => g.id !== id));
    },

    async settingsGet() {
      return world.settings;
    },

    async settingsSet(value) {
      if (!Number.isInteger(value.mixedPort) || value.mixedPort < 1 || value.mixedPort > 65535) {
        throw rejected('代理端口必须在 1 到 65535 之间');
      }
      const automation =
        value.autoStart || value.startMinimized || value.lightweight || value.sysProxyOnStart || value.ruleSetAutoUpdate;
      if (automation) throw rejected('这些自动化功能尚未开放');
      if (value.omhyBridge?.enabled && value.omhyBridge?.disabled) {
        throw rejected('oh-my-hysteria 辅核桥接不能同时处于启用与禁用状态');
      }
      world.setSettings(value);
    },

    async settingsSetLanguage(lang) {
      if (lang !== 'zh-CN' && lang !== 'en-US') throw rejected('语言设置无效');
      world.setSettings({ ...world.settings, language: lang });
    },

    async settingsSetTheme(theme) {
      if (theme !== 'system' && theme !== 'dark' && theme !== 'light') throw rejected('主题设置无效');
      world.setSettings({ ...world.settings, theme });
    },
  };
}
import { demoAdFilterSnapshot } from './demo-adfilter';
