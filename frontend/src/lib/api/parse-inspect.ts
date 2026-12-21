/*
 * 连接、日志、测速、订阅进度、系统代理、局域网分享与能力列表的解析。
 * 约定与 parse.ts 相同：字段缺失或类型不符时回退到安全默认值，只取约定的字段。
 */

import { asRecord, isRecord, readArray, readBool, readNumber, readString, readStringArray } from '../guard';
import {
  LATENCY_IDLE,
  type BackupInfo,
  type Connection,
  type ConnectionDelta,
  type DHCPIntranetInfo,
  type ExcludePreset,
  type ExitInfo,
  type LanInterface,
  type LanShare,
  type LatencyMap,
  type LatencyUpdate,
  type LeakEndpointResult,
  type LeakFinding,
  type LeakReport,
  type LogEntry,
  type NetworkFingerprint,
  type RunningApp,
  type SceneStatus,
  type SubsProgress,
  type SysProxyStatus,
  type UWPApp,
  type VirtualAdapter,
  type XrayBinaryInfo,
} from './types-inspect';

export function parseConnection(value: unknown): Connection {
  const source = asRecord(value);
  const ruleId = readString(source, 'ruleId');
  const ruleDetail = readString(source, 'ruleDetail');
  const network = readString(source, 'network');
  const inbound = readString(source, 'inbound');
  return {
    id: readString(source, 'id'),
    process: readString(source, 'process'),
    processPath: readString(source, 'processPath'),
    host: readString(source, 'host'),
    port: readNumber(source, 'port'),
    ...(network === '' ? {} : { network }),
    ...(inbound === '' ? {} : { inbound }),
    ruleName: readString(source, 'ruleName'),
    ...(ruleId === '' ? {} : { ruleId }),
    ...(ruleDetail === '' ? {} : { ruleDetail }),
    action: readString(source, 'action'),
    outboundTag: readString(source, 'outboundTag'),
    chain: readStringArray(source, 'chain'),
    up: readNumber(source, 'up'),
    down: readNumber(source, 'down'),
    startAt: readNumber(source, 'startAt'),
  };
}

/** Connections.Snapshot() 的结果：没有 id 的连接无法关闭，也不该显示。 */
export function parseConnections(value: unknown): Connection[] {
  return (Array.isArray(value) ? value : []).map(parseConnection).filter((item) => item.id !== '');
}

/** connections:snapshot 事件：items 已经是完整列表，差量字段（added/updated/removed）不需要。 */
export function parseConnectionsEvent(value: unknown): Connection[] {
  return parseConnections(asRecord(value).items);
}

/** 解析 connections:snapshot：支持纯增量（delta: true）和兼容模式全量（items）。 */
export function parseConnectionsDelta(value: unknown): ConnectionDelta {
  const source = asRecord(value);
  if (readBool(source, 'delta')) {
    return {
      full: false,
      items: [],
      added: parseConnections(source.added),
      updated: parseConnections(source.updated),
      removed: readStringArray(source, 'removed'),
    };
  }
  return {
    full: true,
    items: parseConnections(source.items),
    added: [],
    updated: [],
    removed: [],
  };
}

/** 将增量差量原地合并至当前列表，复用未变化连接的 JS 对象引用以降低 V8 分配抖动。 */
export function mergeConnectionDelta(current: readonly Connection[], delta: ConnectionDelta): Connection[] {
  if (delta.full) return delta.items;
  const rows = new Map(current.map((item) => [item.id, item]));
  for (const item of delta.added) rows.set(item.id, item);
  for (const item of delta.updated) rows.set(item.id, item);
  for (const id of delta.removed) rows.delete(id);
  return [...rows.values()];
}

function parseLogEntry(value: Record<string, unknown>): LogEntry {
  return {
    seq: readNumber(value, 'seq'),
    time: readNumber(value, 'time'),
    level: readString(value, 'level'),
    message: readString(value, 'message'),
  };
}

/** Logs.Snapshot() 的结果与 logs:entry 事件的负载，保持后端给出的顺序（旧 → 新）。 */
export function parseLogEntries(value: unknown): LogEntry[] {
  return (Array.isArray(value) ? value : []).filter(isRecord).map(parseLogEntry);
}

function parseLatencyUpdate(value: Record<string, unknown>): LatencyUpdate {
  const source = readString(value, 'source');
  return {
    latencyMs: readNumber(value, 'latencyMs', -1),
    status: readString(value, 'status', LATENCY_IDLE),
    ...(source === '' ? {} : { source }),
  };
}

export function parseExitInfo(value: unknown): ExitInfo {
  const source = asRecord(value);
  const country = readString(source, 'country');
  const countryCode = readString(source, 'countryCode');
  const region = readString(source, 'region');
  const city = readString(source, 'city');
  const asn = readString(source, 'asn');
  const org = readString(source, 'org');
  const src = readString(source, 'source');
  return {
    nodeId: readString(source, 'nodeId'),
    ip: readString(source, 'ip'),
    ...(country === '' ? {} : { country }),
    ...(countryCode === '' ? {} : { countryCode }),
    ...(region === '' ? {} : { region }),
    ...(city === '' ? {} : { city }),
    ...(asn === '' ? {} : { asn }),
    ...(org === '' ? {} : { org }),
    latencyMs: readNumber(source, 'latencyMs'),
    ...(src === '' ? {} : { source: src }),
  };
}

/** nodes:latency 事件的负载：节点 id → 结果。 */
export function parseLatencyMap(value: unknown): LatencyMap {
  const entries = Object.entries(asRecord(value)).flatMap(([id, item]): [string, LatencyUpdate][] =>
    isRecord(item) ? [[id, parseLatencyUpdate(item)]] : [],
  );
  return Object.fromEntries(entries);
}

/** Core.LatencyTest() 的返回值：节点 id → 毫秒，-1 表示超时。 */
export function parseLatencyResult(value: unknown): Record<string, number> {
  const entries = Object.entries(asRecord(value)).filter(
    (entry): entry is [string, number] => typeof entry[1] === 'number' && Number.isFinite(entry[1]),
  );
  return Object.fromEntries(entries);
}

export function parseSubsProgress(value: unknown): SubsProgress {
  const source = asRecord(value);
  const error = readString(source, 'error');
  return {
    id: readString(source, 'id'),
    phase: readString(source, 'phase'),
    ...(error === '' ? {} : { error }),
  };
}

export function parseSysProxyStatus(value: unknown): SysProxyStatus {
  const source = asRecord(value);
  return {
    enabled: readBool(source, 'enabled'),
    address: readString(source, 'address'),
    bypass: readStringArray(source, 'bypass'),
  };
}

export function parseLanShare(value: unknown): LanShare {
  const source = asRecord(value);
  return {
    url: readString(source, 'url'),
    expiresAt: readNumber(source, 'expiresAt'),
    active: readBool(source, 'active'),
  };
}

/** System.Capabilities() 的结果：能力名列表，去重并丢弃非字符串。 */
export function parseCapabilities(value: unknown): string[] {
  const names = (Array.isArray(value) ? value : []).filter(
    (item): item is string => typeof item === 'string' && item !== '',
  );
  return [...new Set(names)];
}

export function parseBackupInfo(value: unknown): BackupInfo {
  return { format: readString(asRecord(value), 'format') };
}

export function parseVirtualAdapters(value: unknown): VirtualAdapter[] {
  return (Array.isArray(value) ? value : []).filter(isRecord).map((item) => ({
    name: readString(item, 'name'),
    description: readString(item, 'description'),
    category: readString(item, 'category'),
    cidrs: readStringArray(item, 'cidrs'),
  }));
}

export function parseExcludePresets(value: unknown): ExcludePreset[] {
  return (Array.isArray(value) ? value : []).filter(isRecord).map((item) => ({
    id: readString(item, 'id'),
    name: readString(item, 'name'),
    nameEn: readString(item, 'nameEn'),
    cidrs: readStringArray(item, 'cidrs'),
  }));
}

export function parseNetworkFingerprint(value: unknown): NetworkFingerprint {
  const source = asRecord(value);
  return {
    ssid: readString(source, 'ssid'),
    subnets: readStringArray(source, 'subnets'),
    gateways: readStringArray(source, 'gateways'),
    hash: readString(source, 'hash'),
  };
}

export function parseSceneStatus(value: unknown): SceneStatus {
  const source = asRecord(value);
  const activeSceneId = readString(source, 'activeSceneId');
  const activeSceneName = readString(source, 'activeSceneName');
  return {
    autoEnabled: readBool(source, 'autoEnabled'),
    paused: readBool(source, 'paused'),
    manualOverride: readBool(source, 'manualOverride'),
    ...(activeSceneId === '' ? {} : { activeSceneId }),
    ...(activeSceneName === '' ? {} : { activeSceneName }),
    network: parseNetworkFingerprint(source.network),
  };
}

function parseLeakEndpoint(value: unknown): LeakEndpointResult {
  const source = asRecord(value);
  const ip = readString(source, 'ip');
  const country = readString(source, 'country');
  const org = readString(source, 'org');
  const latencyMs = readNumber(source, 'latencyMs', 0);
  const error = readString(source, 'error');
  return {
    ok: readBool(source, 'ok'),
    ...(ip === '' ? {} : { ip }),
    ...(country === '' ? {} : { country }),
    ...(org === '' ? {} : { org }),
    ...(latencyMs > 0 ? { latencyMs } : {}),
    ...(error === '' ? {} : { error }),
  };
}

function parseLeakFinding(value: Record<string, unknown>): LeakFinding {
  return {
    level: readString(value, 'level', 'ok'),
    title: readString(value, 'title'),
    detail: readString(value, 'detail'),
  };
}

export function parseLeakReport(value: unknown): LeakReport {
  const source = asRecord(value);
  const findings = readArray(source, 'findings').filter(isRecord).map(parseLeakFinding);
  return {
    checkedAt: readNumber(source, 'checkedAt'),
    coreRunning: readBool(source, 'coreRunning'),
    mode: readString(source, 'mode', 'rule'),
    directIpv4: parseLeakEndpoint(source.directIpv4),
    proxyIpv4: parseLeakEndpoint(source.proxyIpv4),
    directIpv6: parseLeakEndpoint(source.directIpv6),
    proxyIpv6: parseLeakEndpoint(source.proxyIpv6),
    overall: readString(source, 'overall', 'warn'),
    findings,
  };
}

export function parseUWPApps(value: unknown): UWPApp[] {
  return (Array.isArray(value) ? value : [])
    .filter(isRecord)
    .map((item) => ({
      sid: readString(item, 'sid'),
      name: readString(item, 'name'),
      displayName: readString(item, 'displayName'),
      exempt: readBool(item, 'exempt'),
      ...(readBool(item, 'common') ? { common: true } : {}),
    }))
    .filter((item) => item.sid !== '');
}

export function parseRunningApps(value: unknown): RunningApp[] {
  return (Array.isArray(value) ? value : [])
    .filter(isRecord)
    .map((item) => ({
      name: readString(item, 'name'),
      path: readString(item, 'path'),
      title: readString(item, 'title'),
      productName: readString(item, 'productName'),
      pidCount: readNumber(item, 'pidCount'),
      hasWindow: readBool(item, 'hasWindow'),
    }))
    .filter((item) => item.name !== '');
}

export function parseLanInterfaces(value: unknown): LanInterface[] {
  return (Array.isArray(value) ? value : [])
    .filter(isRecord)
    .map((item) => ({
      name: readString(item, 'name'),
      ip: readString(item, 'ip'),
      primary: readBool(item, 'primary'),
    }))
    .filter((item) => item.name !== '');
}

export function parseXrayBinaryInfo(value: unknown): XrayBinaryInfo {
  const source = asRecord(value);
  return {
    exists: readBool(source, 'exists'),
    path: readString(source, 'path'),
    size: readNumber(source, 'size'),
    sha256: readString(source, 'sha256'),
  };
}

export function parseDHCPIntranetInfo(value: unknown): DHCPIntranetInfo[] {
  return (Array.isArray(value) ? value : [])
    .filter(isRecord)
    .map((item) => ({
      interface: readString(item, 'interface'),
      serverIp: readString(item, 'serverIp'),
      suffixes: readStringArray(item, 'suffixes'),
    }))
    .filter((item) => item.serverIp !== '' && item.suffixes.length > 0);
}
