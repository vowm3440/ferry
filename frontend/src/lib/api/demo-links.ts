/*
 * 演示模式的分享链接解析：只取协议、地址、端口与名称，用来演示导入流程。
 * 不校验凭据与传输参数，也不保留它们；真实的解析与白名单在 Go 后端（internal/convert）。
 */

import { hoppingPorts, HY2_OBFS } from '../node-wizard';
import type { Node, SettingsValue, SkippedLine } from './types';

const TYPES: Readonly<Record<string, string>> = {
  vless: 'vless',
  hy2: 'hysteria2',
  hysteria2: 'hysteria2',
  omhy: 'oh-my-hysteria',
  trojan: 'trojan',
  ss: 'shadowsocks',
  socks: 'socks',
  socks5: 'socks',
};

export interface DemoLink {
  needsBridge?: Node['needsBridge'];
  name: string;
  type: string;
  server: string;
  port: number;
}

export function missingBridge(node: Pick<Node, 'needsBridge'>, settings: SettingsValue): string {
  if (node.needsBridge === 'omhy') {
    const b = settings.omhyBridge;
    const bundledActive = Boolean(settings.omhyBundledReady) && !b?.disabled && !b?.binaryPath && !b?.sha256;
    if (!b?.enabled && !bundledActive) return 'oh-my-hysteria';
  }
  if (node.needsBridge === 'xray' && !settings.xrayBridge?.enabled) return 'Xray';
  return '';
}

function isNoObfs(value: string | null): boolean {
  const normalized = (value ?? '').trim().toLowerCase();
  return normalized === '' || normalized === 'none' || normalized === 'plain';
}

function linkBridge(type: string, q: URLSearchParams): Node['needsBridge'] {
  if (type === 'oh-my-hysteria') return 'omhy';
  if (type === 'hysteria2') {
    const obfs = q.get('obfs');
    if (!isNoObfs(obfs) && !HY2_OBFS.includes(obfs ?? '')) return 'omhy';
    const extensions = ['pinSHA256', 'require-pqc', 'pqc-group', 'mldsa-ca', 'require-mldsa', 'congestion', 'slow-start', 'fast-open', 'fast_open', 'fastopen', 'disable-loss-compensation'];
    return extensions.some(key => q.has(key)) ? 'omhy' : undefined;
  }
  const encryption = q.get('encryption')?.toLowerCase();
  if (type === 'vless' && encryption && encryption !== 'none') return 'xray';
  if (['vless', 'trojan'].includes(type) && ['xhttp', 'splithttp'].includes(q.get('type') ?? '')) return 'xray';
  return undefined;
}

export interface DemoLinks {
  links: DemoLink[];
  skipped: SkippedLine[];
}

function decodeName(hash: string, fallback: string): string {
  try {
    const name = decodeURIComponent(hash.replace(/^#/, '')).trim();
    return name === '' ? fallback : name;
  } catch {
    return fallback;
  }
}

// URL 不接受端口范围。只拆出地址末尾的范围，与 mport 一起校验。
function hysteriaURL(line: string): URL {
  const match = /^([a-z0-9-]+:\/\/[^/?#]+):([\d,-]+)(?=[/?#]|$)/i.exec(line);
  if (!match || !/[,-]/.test(match[2])) return new URL(line);
  const url = new URL(match[1] + line.slice(match[0].length));
  url.searchParams.append('mport', match[2]);
  return url;
}

function hysteriaPort(url: URL, omhy: boolean): number {
  const ports = url.searchParams.getAll('mport');
  if (ports.length === 0) return Number(url.port || 443);
  const obfs = url.searchParams.get('obfs');
  if (url.port === '0' || (!isNoObfs(obfs) && !HY2_OBFS.includes(obfs ?? ''))) return 0;
  const ranges = ports.map(value => hoppingPorts(value).join(','));
  if (ranges.some(value => value !== ranges[0])) return 0;
  return Number(!omhy && url.port ? url.port : ranges[0].split(':')[0]);
}

function parseLine(line: string): DemoLink | string {
  const scheme = /^([a-z0-9-]+):\/\//i.exec(line)?.[1]?.toLowerCase();
  if (scheme === undefined) return '无法识别的内容';
  const type = TYPES[scheme];
  if (type === undefined) return `暂不支持 ${scheme} 协议`;
  const hysteria = type === 'hysteria2' || type === 'oh-my-hysteria';
  let url: URL;
  let needsBridge: Node['needsBridge'];
  let port: number;
  try {
    url = hysteria ? hysteriaURL(line) : new URL(line);
    needsBridge = linkBridge(type, url.searchParams);
    port = hysteria ? hysteriaPort(url, needsBridge === 'omhy') : Number(url.port);
  } catch {
    return '链接无法解析';
  }
  if (url.hostname === '' || !Number.isInteger(port) || port < 1 || port > 65535) return '演示模式只识别带地址与端口的链接';
  const server = url.hostname.replace(/^\[|\]$/g, '');
  const protocol = needsBridge === 'omhy' ? 'oh-my-hysteria' : type;
  return { name: decodeName(url.hash, `${server}:${port}`), type: protocol, server, port, ...(needsBridge ? { needsBridge } : {}) };
}

export function parseDemoLinks(text: string): DemoLinks {
  const result: DemoLinks = { links: [], skipped: [] };
  text.split(/\r?\n/).forEach((raw, index) => {
    const line = raw.trim();
    if (line === '') return;
    const parsed = parseLine(line);
    if (typeof parsed === 'string') result.skipped.push({ line: index + 1, reason: parsed });
    else result.links.push(parsed);
  });
  return result;
}
