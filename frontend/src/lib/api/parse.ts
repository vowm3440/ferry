/*
 * 把后端返回值（unknown）解析成类型化对象。字段缺失或类型不符时回退到
 * 安全默认值：宁可显示空数据，也不把 undefined/NaN 渲染到界面上。
 */

import {
  asRecord,
  readArray,
  readBool,
  readNumber,
  readNumberArray,
  readString,
  readStringArray,
} from '../guard';
import type {
  AppUsage,
  CoreState,
  DnsRule,
  DnsServer,
  DnsSettings,
  Group,
  HostEntry,
  NetworkScene,
  Node,
  NodeDetail,
  NodeList,
  PortBinding,
  PruneResult,
  SettingsValue,
  SkippedLine,
  SubFilter,
  Subscription,
  Traffic,
  TunSettings,
  XrayBridgeConfig,
} from './types';

export function parseNode(value: unknown): Node {
  const source = asRecord(value);
  const detour = readString(source, 'detour');
  const detourName = readString(source, 'detourName');
  const alias = readString(source, 'alias');
  const region = readString(source, 'region');
  const latencySource = readString(source, 'latencySource');
  const bridge = readString(source, 'needsBridge');
  const needsBridge = bridge === 'xray' || bridge === 'omhy' ? bridge : undefined;
  return {
    id: readString(source, 'id'),
    tag: readString(source, 'tag'),
    ...(alias === '' ? {} : { alias }),
    name: readString(source, 'name'),
    groupId: readString(source, 'groupId'),
    type: readString(source, 'type'),
    server: readString(source, 'server'),
    port: readNumber(source, 'port'),
    ...(detour === '' ? {} : { detour }),
    ...(detourName === '' ? {} : { detourName }),
    ...(region === '' ? {} : { region }),
    ...(needsBridge ? { needsBridge } : {}),
    ...(needsBridge && readBool(source, 'bridgeMissing') ? { bridgeMissing: true } : {}),
    latencyMs: readNumber(source, 'latencyMs', -1),
    latencyStatus: readString(source, 'latencyStatus', 'idle'),
    ...(latencySource === '' ? {} : { latencySource }),
    selected: readBool(source, 'selected'),
    favorite: readBool(source, 'favorite'),
  };
}

export function parsePruneResult(value: unknown): PruneResult {
  const source = asRecord(value);
  return {
    removed: readNumber(source, 'removed'),
    skipped: readNumber(source, 'skipped'),
  };
}

export function parseNodeDetail(value: unknown): NodeDetail {
  const source = asRecord(value);
  return {
    node: parseNode(source.node),
    outboundJson: readString(source, 'outboundJson'),
  };
}

export function parseGroup(value: unknown): Group {
  const source = asRecord(value);
  const selected = readString(source, 'selected');
  const tolerance = readNumber(source, 'tolerance');
  const matchRegex = readString(source, 'matchRegex');
  const excludeRegex = readString(source, 'excludeRegex');
  const sourceSubIds = readStringArray(source, 'sourceSubIds');
  const declaredMembers = readStringArray(source, 'declaredMembers');
  return {
    id: readString(source, 'id'),
    name: readString(source, 'name'),
    type: readString(source, 'type'),
    members: readStringArray(source, 'members'),
    ...(declaredMembers.length > 0 ? { declaredMembers } : {}),
    ...(readBool(source, 'implicitBlock') ? { implicitBlock: true } : {}),
    ...(selected === '' ? {} : { selected }),
    testUrl: readString(source, 'testUrl'),
    intervalMin: readNumber(source, 'intervalMin'),
    ...(tolerance > 0 ? { tolerance } : {}),
    ...(readBool(source, 'interruptExist') ? { interruptExist: true } : {}),
    ...(readBool(source, 'stickyFallback') ? { stickyFallback: true } : {}),
    ...(matchRegex === '' ? {} : { matchRegex }),
    ...(excludeRegex === '' ? {} : { excludeRegex }),
    ...(sourceSubIds.length === 0 ? {} : { sourceSubIds }),
  };
}

export function parseNodeList(value: unknown): NodeList {
  const source = asRecord(value);
  return {
    groups: readArray(source, 'groups').map(parseGroup),
    nodes: readArray(source, 'nodes').map(parseNode),
  };
}

function parseSkipped(value: unknown): SkippedLine {
  const source = asRecord(value);
  return { line: readNumber(source, 'line'), reason: readString(source, 'reason') };
}

function parseSubFilter(value: unknown): SubFilter | undefined {
  const src = asRecord(value);
  const excludeRegex = readString(src, 'excludeRegex');
  const includeRegex = readString(src, 'includeRegex');
  const renamePrefix = readString(src, 'renamePrefix');
  const renameFind = readString(src, 'renameFind');
  const renameReplace = readString(src, 'renameReplace');
  if (excludeRegex === '' && includeRegex === '' && renamePrefix === '' && renameFind === '' && renameReplace === '') {
    return undefined;
  }
  return {
    ...(excludeRegex === '' ? {} : { excludeRegex }),
    ...(includeRegex === '' ? {} : { includeRegex }),
    ...(renamePrefix === '' ? {} : { renamePrefix }),
    ...(renameFind === '' ? {} : { renameFind }),
    ...(renameReplace === '' ? {} : { renameReplace }),
  };
}

export function parseSubscription(value: unknown): Subscription {
  const source = asRecord(value);
  const error = readString(source, 'error');
  const remainingBytes = readNumber(source, 'remainingBytes');
  const filter = parseSubFilter(source.filter);
  const webPageUrl = safeHttpUrl(readString(source, 'webPageUrl'));
  const supportUrl = safeHttpUrl(readString(source, 'supportUrl'));
  const announce = readString(source, 'announce');
  return {
    id: readString(source, 'id'),
    name: readString(source, 'name'),
    urlMasked: readString(source, 'urlMasked'),
    nodeCount: readNumber(source, 'nodeCount'),
    groupCount: readNumber(source, 'groupCount'),
    usedBytes: readNumber(source, 'usedBytes'),
    totalBytes: readNumber(source, 'totalBytes'),
    ...(remainingBytes > 0 ? { remainingBytes } : {}),
    expiresAt: readNumber(source, 'expiresAt'),
    lastUpdatedAt: readNumber(source, 'lastUpdatedAt'),
    intervalHours: readNumber(source, 'intervalHours'),
    autoUpdate: readBool(source, 'autoUpdate'),
    userAgent: readString(source, 'userAgent'),
    status: readString(source, 'status', 'ok'),
    ...(error === '' ? {} : { error }),
    skipped: readArray(source, 'skipped')
      .map(parseSkipped)
      .filter((item) => item.reason !== ''),
    warnings: readStringArray(source, 'warnings').filter((item) => item !== ''),
    ...(filter === undefined ? {} : { filter }),
    ...(webPageUrl === '' ? {} : { webPageUrl }),
    ...(supportUrl === '' ? {} : { supportUrl }),
    ...(announce === '' ? {} : { announce }),
  };
}

function safeHttpUrl(raw: string): string {
  const trimmed = raw.trim();
  return /^https?:\/\//i.test(trimmed) ? trimmed : '';
}

/** 没有 id 的条目无法删除，也不该显示。 */
export function parseSubscriptions(value: unknown): Subscription[] {
  return (Array.isArray(value) ? value : []).map(parseSubscription).filter((item) => item.id !== '');
}

export function parseCoreState(value: unknown): CoreState {
  const source = asRecord(value);
  const error = readString(source, 'error');
  const restartCount = source.restartCount;
  const coreInstanceId = readString(source, 'coreInstanceId');
  return {
    status: readString(source, 'status', 'stopped'),
    mode: readString(source, 'mode', 'rule'),
    uptimeMs: readNumber(source, 'uptimeMs'),
    memoryBytes: readNumber(source, 'memoryBytes'),
    version: readString(source, 'version'),
    coreVersion: readString(source, 'coreVersion'),
    serviceMode: readBool(source, 'serviceMode'),
    ...(typeof restartCount === 'number' && Number.isSafeInteger(restartCount) && restartCount >= 0 ? { restartCount } : {}),
    ...(coreInstanceId ? { coreInstanceId } : {}),
    ...(error === '' ? {} : { error }),
  };
}

function parseAppUsage(value: unknown): AppUsage {
  const source = asRecord(value);
  return {
    name: readString(source, 'name'),
    totalBytes: readNumber(source, 'totalBytes'),
    conns: readNumber(source, 'conns'),
  };
}

export function parseTraffic(value: unknown): Traffic {
  const source = asRecord(value);
  const topApps = readArray(source, 'topApps').map(parseAppUsage);
  const summary = readBool(source, 'summary');
  return {
    up: readNumber(source, 'up'),
    down: readNumber(source, 'down'),
    activeConns: readNumber(source, 'activeConns'),
    totalUp: readNumber(source, 'totalUp'),
    totalDown: readNumber(source, 'totalDown'),
    memoryBytes: readNumber(source, 'memoryBytes'),
    upHistory: readNumberArray(source, 'upHistory'),
    downHistory: readNumberArray(source, 'downHistory'),
    ...(topApps.length > 0 ? { topApps } : {}),
    ...(summary ? { summary: true } : {}),
  };
}

function parseTun(value: unknown): TunSettings {
  const source = asRecord(value);
  const dnsMode = readString(source, 'dnsMode');
  return {
    stack: readString(source, 'stack'),
    strictRoute: readBool(source, 'strictRoute'),
    ...(dnsMode === '' ? {} : { dnsMode }),
    excludes: readStringArray(source, 'excludes'),
    mtu: readNumber(source, 'mtu'),
    fakeIp: readBool(source, 'fakeIp'),
  };
}

function parseDnsServer(value: unknown): DnsServer {
  const source = asRecord(value);
  const detour = readString(source, 'detour');
  const isIntranet = readBool(source, 'isIntranet');
  return {
    id: readString(source, 'id'),
    name: readString(source, 'name'),
    address: readString(source, 'address'),
    ...(detour === '' ? {} : { detour }),
    ...(isIntranet ? { isIntranet: true } : {}),
  };
}

function parseDnsRule(value: unknown): DnsRule {
  const source = asRecord(value);
  return {
    id: readString(source, 'id'),
    name: readString(source, 'name'),
    enabled: readBool(source, 'enabled', true),
    domains: readStringArray(source, 'domains'),
    server: readString(source, 'server'),
  };
}

function parseHostEntry(value: unknown): HostEntry {
  const source = asRecord(value);
  return {
    domain: readString(source, 'domain'),
    ips: readStringArray(source, 'ips'),
  };
}

function parseDns(value: unknown): DnsSettings {
  const source = asRecord(value);
  const fakeIpFilter = readStringArray(source, 'fakeIpFilter');
  const autoDhcpDns = readBool(source, 'autoDhcpDns');
  return {
    remote: readString(source, 'remote'),
    direct: readString(source, 'direct'),
    strategy: readString(source, 'strategy'),
    servers: readArray(source, 'servers').map(parseDnsServer).filter((item) => item.id !== ''),
    rules: readArray(source, 'rules').map(parseDnsRule).filter((item) => item.id !== ''),
    hosts: readArray(source, 'hosts').map(parseHostEntry).filter((item) => item.domain !== ''),
    fakeIpFilter,
    ...(autoDhcpDns ? { autoDhcpDns: true } : {}),
  };
}

export function parseBridge(value: unknown): XrayBridgeConfig | undefined {
  const source = asRecord(value);
  const enabled = readBool(source, 'enabled');
  const disabled = readBool(source, 'disabled');
  const binaryPath = readString(source, 'binaryPath');
  const sha256 = readString(source, 'sha256');
  if (!enabled && !disabled && binaryPath === '' && sha256 === '') return undefined;
  return { enabled, ...(disabled ? { disabled: true } : {}), binaryPath, sha256 };
}

function parsePortBinding(value: unknown): PortBinding {
  const source = asRecord(value);
  return {
    id: readString(source, 'id'),
    name: readString(source, 'name'),
    port: readNumber(source, 'port'),
    allowLan: readBool(source, 'allowLan'),
    target: readString(source, 'target'),
    enabled: readBool(source, 'enabled', true),
  };
}

function parseNetworkScene(value: unknown): NetworkScene {
  const source = asRecord(value);
  const proxyMode = readString(source, 'proxyMode');
  const primaryOutbound = readString(source, 'primaryOutbound');
  const rawDns = source.enableIntranetDns;
  return {
    id: readString(source, 'id'),
    name: readString(source, 'name'),
    enabled: readBool(source, 'enabled', true),
    isDefault: readBool(source, 'isDefault'),
    ssids: readStringArray(source, 'ssids'),
    subnets: readStringArray(source, 'subnets'),
    gateways: readStringArray(source, 'gateways'),
    ...(proxyMode === '' ? {} : { proxyMode }),
    ...(primaryOutbound === '' ? {} : { primaryOutbound }),
    toggleRuleSetIds: readStringArray(source, 'toggleRuleSetIds'),
    enableIntranetDns: typeof rawDns === 'boolean' ? rawDns : null,
  };
}

export function parseSettings(value: unknown): SettingsValue {
  const source = asRecord(value);
  const ruleSetUpdateHours = readNumber(source, 'ruleSetUpdateHours', 24);
  const xrayBridge = parseBridge(source.xrayBridge);
  const omhyBridge = parseBridge(source.omhyBridge);
  return {
    autoStart: readBool(source, 'autoStart'),
    ...(readBool(source, 'autoStartCore') ? { autoStartCore: true } : {}),
    startMinimized: readBool(source, 'startMinimized'),
    lightweight: readBool(source, 'lightweight'),
    language: readString(source, 'language', 'zh-CN'),
    theme: readString(source, 'theme', 'system'),
    mixedPort: readNumber(source, 'mixedPort'),
    allowLan: readBool(source, 'allowLan'),
    extraInbounds: readArray(source, 'extraInbounds').map(parsePortBinding).filter((item) => item.id !== ''),
    sysProxyOnStart: readBool(source, 'sysProxyOnStart'),
    tun: parseTun(source.tun),
    dns: parseDns(source.dns),
    blockQuic: readBool(source, 'blockQuic'),
    blockWebRtc: readBool(source, 'blockWebRtc'),
    defaultInterface: readString(source, 'defaultInterface'),
    ...(xrayBridge === undefined ? {} : { xrayBridge }),
    ...(omhyBridge === undefined ? {} : { omhyBridge }),
    ...(readBool(source, 'omhyBundledReady') ? { omhyBundledReady: true } : {}),
    autoSceneEnabled: readBool(source, 'autoSceneEnabled'),
    scenes: readArray(source, 'scenes').map(parseNetworkScene).filter((item) => item.id !== ''),
    ruleSetAutoUpdate: readBool(source, 'ruleSetAutoUpdate'),
    ruleSetUpdateHours: ruleSetUpdateHours > 0 ? ruleSetUpdateHours : 24,
    githubMirror: readString(source, 'githubMirror'),
    subscriptionUA: readString(source, 'subscriptionUA'),
    subscriptionUpdateHours: readNumber(source, 'subscriptionUpdateHours'),
    logLevel: readString(source, 'logLevel', 'info'),
    updateChannel: readString(source, 'updateChannel', 'stable'),
    clashApiMode: readString(source, 'clashApiMode', 'random'),
  };
}
