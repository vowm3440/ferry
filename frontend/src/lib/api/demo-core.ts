/* 演示后端：内核、节点与设置。行为与报错文案贴近真实后端（internal/app）。 */

import { asRecord, readArray, readNumber, readString } from '../guard';
import type { CoreApi, NodesApi, SettingsApi } from './backend';
import { delay, makeDemoNode, rejected, DEMO_GROUP_ID, type DemoWorld } from './demo-world';
import { EVENT_LATENCY, type Group, type Node } from './types';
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

function nodesFromSpec(specJson: string): Node[] {
  let parsed: unknown;
  try {
    parsed = JSON.parse(specJson);
  } catch {
    throw rejected(INVALID_SPEC);
  }
  const nodes = readArray(asRecord(parsed), 'nodes')
    .map((item) => {
      const source = asRecord(item);
      const outbound = asRecord(source.outbound);
      const id = readString(source, 'id');
      return makeDemoNode(
        id,
        readString(source, 'tag', id),
        readString(outbound, 'type'),
        readString(outbound, 'server'),
        readNumber(outbound, 'server_port'),
      );
    })
    .filter((node) => node.id !== '' && node.type !== '');
  if (nodes.length === 0) throw rejected(INVALID_SPEC);
  return nodes;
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
  return {
    async coreStatus() {
      return world.coreState();
    },

    async coreStart() {
      await world.start();
    },

    async coreStop() {
      await world.stop();
    },

    async coreRestart() {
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
        world.setGroups(world.groups.map((g) => g.id === groupId ? { ...g, selected: nodeId, implicitBlock: false } : g));
        return;
      }
      const known = groupId === DEMO_GROUP_ID && world.nodes.some((node) => node.id === nodeId);
      if (world.groups.length > 0 || !known) throw rejected('节点不存在');
      world.select(nodeId);
    },

    async coreSnapshot() {
      return { ...world.traffic };
    },

    async coreConfigure(specJson) {
      if (new Blob([specJson]).size > MAX_SPEC_BYTES) throw rejected('配置过大');
      if (world.running) throw rejected('请先停止内核，再导入配置');
      world.replaceConfig(nodesFromSpec(specJson));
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
      return world.nodeList();
    },

    async nodesGet(id) {
      const node = world.nodes.find((n) => n.id === id);
      if (node === undefined) throw rejected('节点不存在');
      const outbound = { type: node.type, server: node.server, server_port: node.port };
      return { node, outboundJson: JSON.stringify(outbound, null, 2) };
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
      const port = readNumber(parsed, 'server_port', 443);
      const id = input.id.trim() !== '' ? input.id.trim() : `demo-m-${Date.now()}`;
      const alias = (input.alias ?? '').trim();
      const base = makeDemoNode(id, tag, type, server, port);
      const saved: Node = {
        ...base,
        name: alias !== '' ? alias : tag,
        ...(alias === '' ? {} : { alias }),
        ...(input.detour ? { detour: input.detour } : {}),
      };
      const exists = world.nodes.some((n) => n.id === id);
      world.setNodes(exists ? world.nodes.map((n) => (n.id === id ? saved : n)) : [...world.nodes, saved]);
      return saved;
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
      world.setNodes([...world.nodes, cloned]);
      return cloned;
    },

    async nodesRemoveNode(id) {
      if (!world.nodes.some((n) => n.id === id)) throw rejected('节点不存在');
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
      world.setNodes(world.nodes.filter((n) => !deadIds.has(n.id)));
      return { removed: dead.length, skipped: 0 };
    },

    async nodesInspectExit(nodeId) {
      const node = world.nodes.find((n) => n.id === nodeId);
      if (node === undefined) throw rejected('节点不存在');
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
