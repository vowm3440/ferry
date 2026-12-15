/*
 * 与 Go 侧 JSON 字段严格对应的类型。字段名来自 internal/ipc/types.go、
 * internal/app/nodes.go、internal/app/subs.go、internal/app/settings_types.go，不要改名。
 * 规则相关类型见 types-rules.ts，连接、日志、测速、分享与系统代理见 types-inspect.ts。
 */

import { t } from '../i18n/locale';

/** Core.Status() / core:state 事件的负载（internal/ipc.State）。 */
export interface CoreState {
  status: string;
  mode: string;
  uptimeMs: number;
  memoryBytes: number;
  version: string;
  coreVersion: string;
  serviceMode: boolean;
  restartCount?: number;
  coreInstanceId?: string;
  error?: string;
}

export interface AppUsage {
  name: string;
  totalBytes: number;
  conns: number;
}

/** Core.Snapshot() / traffic 事件的负载（internal/ipc.Traffic）。 */
export interface Traffic {
  up: number;
  down: number;
  activeConns: number;
  totalUp: number;
  totalDown: number;
  memoryBytes: number;
  upHistory: number[];
  downHistory: number[];
  topApps?: AppUsage[];
  summary?: boolean;
}

/** Nodes.List() 里的节点（internal/app.Node）。 */
export interface Node {
  id: string;
  tag: string;
  alias?: string;
  name: string;
  groupId: string;
  type: string;
  server: string;
  port: number;
  detour?: string;
  detourName?: string;
  region?: string;
  latencyMs: number;
  latencyStatus: string;
  latencySource?: string;
  needsBridge?: 'xray' | 'omhy';
  bridgeMissing?: boolean;
  selected: boolean;
  favorite: boolean;
}

export interface NodeInput {
  id: string;
  tag: string;
  alias?: string;
  detour?: string;
  outboundJson: string;
  groupId?: string;
}

export interface NodeDetail {
  node: Node;
  outboundJson: string;
}

export interface PruneResult {
  removed: number;
  skipped: number;
}

/** Nodes.List() 里的分组（internal/app.Group）。 */
export interface Group {
  id: string;
  name: string;
  type: string;
  members: string[];
  declaredMembers?: string[];
  implicitBlock?: boolean;
  selected?: string;
  testUrl: string;
  intervalMin: number;
  tolerance?: number;
  interruptExist?: boolean;
  stickyFallback?: boolean;
  matchRegex?: string;
  excludeRegex?: string;
  sourceSubIds?: string[];
}

/** Nodes.List() 的返回值。未配置节点时两个数组为空，不会是 null。 */
export interface NodeList {
  groups: Group[];
  nodes: Node[];
}

/** 导入时被跳过的一行。line 为 0 表示与行号无关（例如节点已存在）。 */
export interface SkippedLine {
  line: number;
  reason: string;
}

export interface SubFilter {
  excludeRegex?: string;
  includeRegex?: string;
  renamePrefix?: string;
  renameFind?: string;
  renameReplace?: string;
}

/** Subs.List() 与各导入方法返回的订阅（internal/app.Subscription）。 */
export interface Subscription {
  id: string;
  name: string;
  /** 形如 https://example.com/****；粘贴、文件、二维码导入的订阅没有地址，为空串。 */
  urlMasked: string;
  nodeCount: number;
  groupCount: number;
  usedBytes: number;
  /** 0 表示套餐总量未知。 */
  totalBytes: number;
  /** 可选：仅检测到剩余流量时的字节数。 */
  remainingBytes?: number;
  /** Unix 毫秒；0 表示到期时间未知。 */
  expiresAt: number;
  lastUpdatedAt: number;
  intervalHours: number;
  autoUpdate: boolean;
  userAgent: string;
  /** ok | updating | error */
  status: string;
  error?: string;
  /** 只在导入的返回值里出现。 */
  skipped: SkippedLine[];
  /** 例如「此订阅使用未加密的 HTTP」。 */
  warnings: string[];
  /** 节点清洗与重命名规则。 */
  filter?: SubFilter;
  /** 机场官网或续费入口（来自 profile-web-page-url）。 */
  webPageUrl?: string;
  /** 机场客服支持链接（来自 support-url）。 */
  supportUrl?: string;
  /** 机场公告提示（来自 announce）。 */
  announce?: string;
}

export const SUB_STATUS_UPDATING = 'updating';
export const SUB_STATUS_ERROR = 'error';

export interface TunSettings {
  stack: string;
  strictRoute: boolean;
  dnsMode?: string;
  excludes: string[];
  mtu: number;
  fakeIp: boolean;
}

export interface DnsServer {
  id: string;
  name: string;
  address: string;
  /** direct | proxy */
  detour?: string;
  /** 是否为内网 DNS（供网络场景开关定向控制） */
  isIntranet?: boolean;
}

export interface DnsRule {
  id: string;
  name: string;
  enabled: boolean;
  domains: string[];
  /** direct | remote | 自定义 DnsServer.id */
  server: string;
}

export interface HostEntry {
  domain: string;
  ips: string[];
}

export interface DnsSettings {
  remote: string;
  direct: string;
  strategy: string;
  servers: DnsServer[];
  rules: DnsRule[];
  hosts?: HostEntry[];
  fakeIpFilter?: string[];
  autoDhcpDns?: boolean;
}

export interface XrayBridgeConfig {
  enabled: boolean;
  disabled?: boolean;
  binaryPath: string;
  sha256: string;
}

export interface PortBinding {
  id: string;
  name: string;
  port: number;
  allowLan: boolean;
  target: string;
  enabled: boolean;
}

export interface NetworkScene {
  id: string;
  name: string;
  enabled: boolean;
  isDefault?: boolean;
  ssids: string[];
  subnets: string[];
  gateways: string[];
  proxyMode?: string;
  primaryOutbound?: string;
  toggleRuleSetIds?: string[];
  enableIntranetDns?: boolean | null;
}

/** Settings.Get() / Settings.Set() 的取值（internal/app.SettingsValue）。 */
export interface SettingsValue {
  autoStart: boolean;
  autoStartCore?: boolean;
  startMinimized: boolean;
  lightweight: boolean;
  language: string;
  theme: string;
  mixedPort: number;
  allowLan: boolean;
  extraInbounds: PortBinding[];
  sysProxyOnStart: boolean;
  tun: TunSettings;
  dns: DnsSettings;
  blockQuic?: boolean;
  blockWebRtc?: boolean;
  defaultInterface?: string;
  xrayBridge?: XrayBridgeConfig;
  omhyBridge?: XrayBridgeConfig;
  omhyBundledReady?: boolean;
  autoSceneEnabled: boolean;
  scenes: NetworkScene[];
  ruleSetAutoUpdate: boolean;
  ruleSetUpdateHours: number;
  githubMirror?: string;
  subscriptionUA: string;
  subscriptionUpdateHours: number;
  logLevel: string;
  updateChannel: string;
  clashApiMode: string;
}

/** 后端事件名（Go 侧 emit 使用）。 */
export const EVENT_CORE_STATE = 'core:state';
export const EVENT_TRAFFIC = 'traffic';
export const EVENT_CONNECTIONS = 'connections:snapshot';
export const EVENT_CONNECTION_FRAME = 'connections:frame';
export const EVENT_TELEMETRY_RESUME = 'telemetry:resume';
export const EVENT_LOGS = 'logs:entry';
export const EVENT_LATENCY = 'nodes:latency';
export const EVENT_SUBS_PROGRESS = 'subs:progress';
export const EVENT_RULES_APPLIED = 'rules:applied';
export const EVENT_DEEPLINK = 'deeplink:received';
export const EVENT_UPDATE_STATE = 'update:state';
export const EVENT_SCENE_STATUS = 'scene:status';

export type BackendEvent =
  | typeof EVENT_CORE_STATE
  | typeof EVENT_TRAFFIC
  | typeof EVENT_CONNECTIONS
  | typeof EVENT_CONNECTION_FRAME
  | typeof EVENT_TELEMETRY_RESUME
  | typeof EVENT_LOGS
  | typeof EVENT_LATENCY
  | typeof EVENT_SUBS_PROGRESS
  | typeof EVENT_RULES_APPLIED
  | typeof EVENT_DEEPLINK
  | typeof EVENT_UPDATE_STATE
  | typeof EVENT_SCENE_STATUS;

/** 代理模式。与 Core.SetMode 校验的三个取值一致。 */
export const PROXY_MODES = ['rule', 'global', 'direct'] as const;
export type ProxyMode = (typeof PROXY_MODES)[number];

export const MODE_LABELS: Record<ProxyMode, string> = {
  rule: '规则',
  global: '全局',
  direct: '直连',
};

export function modeLabel(mode: ProxyMode): string {
  if (mode === 'global') return t('全局', 'Global');
  if (mode === 'direct') return t('直连', 'Direct');
  return t('规则', 'Rule');
}

export function isProxyMode(value: string): value is ProxyMode {
  return (PROXY_MODES as readonly string[]).includes(value);
}

/** 内核状态。'starting'/'stopping' 是内部过渡态，界面用 pending 表达。 */
export const CORE_STATUS_RUNNING = 'running';
export const CORE_STATUS_STOPPED = 'stopped';
export const CORE_STATUS_STARTING = 'starting';
export const CORE_STATUS_STOPPING = 'stopping';
export const CORE_STATUS_ERROR = 'error';

export function isCoreRunning(status: string): boolean {
  return status === CORE_STATUS_RUNNING;
}

export function isCoreBusy(status: string): boolean {
  return status === CORE_STATUS_STARTING || status === CORE_STATUS_STOPPING;
}
