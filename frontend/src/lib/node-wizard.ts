import { t } from './i18n/locale';
import { asRecord, readArray, readBool, readString, readStringArray } from './guard';
import { parsePort, stable } from './settings-view';

export const HY2_OBFS = ['salamander', 'gecko'];
export const OMHY_OBFS = [
  ...HY2_OBFS, 'goanna', 'blink', 'presto', 'prestolite', 'prestokmac', 'prestolitekmac',
  'prestoaegis', 'prestoliteaegis', 'prestoaegiskmac', 'prestoliteaegiskmac', 'netfront',
  'netfrontlite', 'trident', 'carakan', 'servo', 'tasman', 'mariner',
];
export const CONGESTIONS = ['bbr', 'bbr3', 'reno', 'cubic', 'copa', 'geodesic'];
export const BBR_PROFILES = ['standard', 'conservative', 'aggressive'];
export const PQC_GROUPS = ['X25519MLKEM768', 'SecP384r1MLKEM1024'];

const DURATION_UNITS: Readonly<Record<string, number>> = {
  ns: 1, us: 1e3, 'µs': 1e3, 'μs': 1e3, ms: 1e6, s: 1e9, m: 60e9, h: 3600e9,
};
const MIN_HOP_NS = 5e9;
const MAX_HOP_NS = 24 * 3600e9;

// 只记录表单无法区分的原始表示，例如省略的默认值和显式 false。
interface HysteriaSource {
  proto: string;
  hasSni: boolean;
  hasCongestion: boolean;
  keepFixedPort: boolean;
  chromeFalse: boolean;
  mtuFalse: boolean;
  insecureFalse: boolean;
  requirePqcFalse: boolean;
  requireMldsaFalse: boolean;
  fastOpenFalse: boolean;
  lossCompFalse: boolean;
  blinkFragFalse: boolean;
}

export function createWizard() {
  return {
    proto: 'vless', server: '', portText: '443', secret: '', method: '2022-blake3-aes-128-gcm', sni: '',
    serverPorts: '', hopInterval: '', hopIntervalMax: '', alpn: '', tlsInsecure: false,
    obfs: '', obfsPassword: '', geckoMinPacketSize: '', geckoMaxPacketSize: '',
    blinkFragmentation: false, blinkMaxPacketSize: '', blinkPaddingMax: '', blinkJunkPackets: '',
    extraPorts: '', targetEntropy: '', upMbps: '', downMbps: '',
    congestion: 'bbr', bbrProfile: '', slowStart: '', pinSha256: '', requirePqc: false, pqcGroup: '',
    requireMldsa: false, mldsaCa: '', disableChromeParrot: false, disablePathMtuDiscovery: false,
    fastOpen: false, disableLossCompensation: false,
    source: null as HysteriaSource | null,
  };
}

export type NodeWizard = ReturnType<typeof createWizard>;
type Fields = Record<string, unknown>;
type Outbound = Fields & { server_port?: number };

function port(text: string): number {
  const value = parsePort(text);
  if (value === null) throw new Error(t('端口必须是 1 到 65535 的整数。', 'Port must be an integer from 1 to 65535.'));
  return value;
}

function optionalInt(raw: string, min: number, max: number, zh: string, en: string): number | undefined {
  const value = raw.trim();
  if (!value) return undefined;
  const num = Number(value);
  if (!/^\d+$/.test(value) || num < min || num > max) {
    throw new Error(t(`${zh}须为 ${min} 到 ${max} 的整数。`, `${en} must be an integer from ${min} to ${max}.`));
  }
  return num;
}

function parseHopDurationNs(raw: string): number {
  const invalid = () => new Error(t('跳跃间隔须为 5s 到 24h 的时长（如 30s、1m）。', 'Hop interval must be a Go duration from 5s to 24h (e.g. 30s, 1m).'));
  if (!raw || raw.length > 32) throw invalid();
  const start = raw.startsWith('+') ? 1 : 0;
  if (start >= raw.length) throw invalid();
  const token = /(\d+(?:\.\d*)?|\.\d+)(ns|us|µs|μs|ms|s|m|h)/gy;
  token.lastIndex = start;
  let total = 0;
  while (token.lastIndex < raw.length) {
    const match = token.exec(raw);
    if (!match) throw invalid();
    const value = Number(match[1]) * DURATION_UNITS[match[2]];
    if (!Number.isFinite(value)) throw invalid();
    total += value;
    if (total > MAX_HOP_NS) throw invalid();
  }
  if (total < MIN_HOP_NS || total > MAX_HOP_NS) throw invalid();
  return total;
}

function applyHopIntervals(form: NodeWizard, out: Outbound, omhy: boolean): void {
  const minRaw = form.hopInterval.trim();
  const maxRaw = form.hopIntervalMax.trim();
  if (!minRaw && !maxRaw) return;
  if (omhy && !out.server_ports) {
    throw new Error(t('oh-my-hysteria 设置跳跃间隔时必须填写跳跃端口。', 'oh-my-hysteria hop intervals require port hopping.'));
  }
  if (omhy && maxRaw && !minRaw) {
    throw new Error(t('oh-my-hysteria 设置最大跳跃间隔时必须填写跳跃间隔。', 'oh-my-hysteria requires hop interval when max hop interval is set.'));
  }
  let minNs = 0;
  if (minRaw) {
    minNs = parseHopDurationNs(minRaw);
    out.hop_interval = minRaw;
  }
  if (maxRaw) {
    const maxNs = parseHopDurationNs(maxRaw);
    if (minRaw && maxNs < minNs) {
      throw new Error(t('最大跳跃间隔不能小于跳跃间隔。', 'Max hop interval cannot be less than hop interval.'));
    }
    out.hop_interval_max = maxRaw;
  }
}

function parseAlpn(raw: string): string[] | undefined {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const list = trimmed.split(',').map((item) => item.trim());
  if (list.length > 16 || list.some((item) => !item || new TextEncoder().encode(item).length > 255 || /\p{Cc}/u.test(item))) {
    throw new Error(t('ALPN 须为逗号分隔的 1–16 个协议名称（如 h3）。', 'ALPN must be 1–16 comma-separated protocol names (e.g. h3).'));
  }
  return list;
}

export function hoppingPorts(text: string): string[] {
  const ranges: [number, number][] = [];
  let total = 0;
  for (const item of text.split(',')) {
    const match = /^(\d{1,5})(?:\s*[:-]\s*(\d{1,5}))?$/.exec(item.trim());
    if (!match) throw new Error(t('跳跃端口格式示例为 443,20000:30000。', 'Use ports or ranges such as 443,20000:30000.'));
    const first = port(match[1]);
    const last = match[2] === undefined ? first : port(match[2]);
    if (first > last || ranges.some(([low, high]) => first <= high && last >= low)) {
      throw new Error(t('端口范围必须从小到大，且不能重叠。', 'Port ranges must be ascending and must not overlap.'));
    }
    total += last - first + 1;
    if (ranges.length >= 32 || total > 32768) throw new Error(t('最多 32 段，共 32768 个端口。', 'Use at most 32 ranges and 32768 ports in total.'));
    ranges.push([first, last]);
  }
  return ranges.map(([first, last]) => `${first}:${last}`);
}

function password(value: string, min: number, max: number, obfs = false): string {
  const bytes = new TextEncoder().encode(value).length;
  if (bytes < min || bytes > max || /\p{Cc}/u.test(value)) {
    const label = obfs ? t('混淆密码', 'Obfuscation password') : t('密码', 'Password');
    throw new Error(t(`${label}须为 ${min}–${max} 字节且不能含控制字符。`, `${label} must be ${min}–${max} bytes without control characters.`));
  }
  return value;
}

function obfuscation(form: NodeWizard, omhy: boolean, primaryPort: number | undefined, source: HysteriaSource | null): Fields {
  const type = form.obfs;
  if (!(omhy ? OMHY_OBFS : HY2_OBFS).includes(type)) throw new Error(t('不支持该混淆类型。', 'Unsupported obfuscation type.'));
  const fixed = !HY2_OBFS.includes(type);
  if (fixed && primaryPort === undefined) throw new Error(t('此混淆要求固定端口，请清空跳跃端口。', 'This obfuscator requires a fixed port. Clear port hopping.'));
  const min = fixed ? (type === 'blink' ? 16 : 32) : (omhy ? 4 : 1);
  const result: Fields = { type, password: password(form.obfsPassword, min, fixed ? 1024 : 8192, true) };
  if (type === 'gecko') {
    const minSize = optionalInt(form.geckoMinPacketSize, 64, 2048, 'Gecko 最小包大小', 'Gecko min packet size');
    const maxSize = optionalInt(form.geckoMaxPacketSize, 64, 2048, 'Gecko 最大包大小', 'Gecko max packet size');
    if (minSize !== undefined && maxSize !== undefined && minSize > maxSize) {
      throw new Error(t('Gecko 最小包大小不能大于最大包大小。', 'Gecko min packet size cannot exceed max packet size.'));
    }
    if (minSize !== undefined) result.min_packet_size = minSize;
    if (maxSize !== undefined) result.max_packet_size = maxSize;
  } else if (type === 'blink') {
    if (form.blinkFragmentation || source?.blinkFragFalse) result.fragmentation = form.blinkFragmentation;
    const minPacket = form.blinkFragmentation ? 512 : 1272;
    const maxPacket = optionalInt(form.blinkMaxPacketSize, minPacket, 1400, 'Blink 最大包大小', 'Blink max packet size');
    const paddingMax = optionalInt(form.blinkPaddingMax, 0, 128, 'Blink 最大填充', 'Blink max padding');
    const junkPackets = optionalInt(form.blinkJunkPackets, 0, 4, 'Blink 垃圾包数', 'Blink junk packets');
    if (maxPacket !== undefined) result.max_packet_size = maxPacket;
    if (paddingMax !== undefined) result.padding_max = paddingMax;
    if (junkPackets !== undefined) result.junk_packets = junkPackets;
  } else if (type === 'netfront' || type === 'netfrontlite') {
    const extras = form.extraPorts.split(',').map(port);
    if (extras.length < 2 || extras.length > 3 || new Set([primaryPort, ...extras]).size !== extras.length + 1) {
      throw new Error(t('需要 2 或 3 个不同的附加端口，且不能与主端口相同。', 'Enter 2 or 3 distinct extra ports, excluding the primary port.'));
    }
    result.extra_ports = extras;
  } else if (type === 'carakan') {
    const entropy = form.targetEntropy.trim();
    if (entropy) {
      const value = Number(entropy);
      if (!/^\d+(?:\.\d{1,2})?$/.test(entropy) || value < 1 || value > 7.5) {
        throw new Error(t('目标熵范围为 1–7.5，最多两位小数。', 'Target entropy must be 1–7.5 with at most two decimal places.'));
      }
      result.target_entropy = value;
    }
  }
  return result;
}

function inlineCA(text: string): boolean {
  if (text.length > 21848 || !/^(?:[\w-]+|[a-zA-Z0-9+/]+)={0,2}$/.test(text)) return false;
  try {
    const base64 = text.replaceAll('-', '+').replaceAll('_', '/');
    const der = atob(base64);
    if (der.length > 16384 || der.charCodeAt(0) !== 0x30 || der.length <= 2) return false;
    if (btoa(der).replace(/=+$/, '') !== base64.replace(/=+$/, '')) return false;
    const length = der.charCodeAt(1);
    if (length < 128) return der.length === length + 2;
    if (length === 0x81) return der.charCodeAt(2) >= 128 && der.length === der.charCodeAt(2) + 3;
    return length === 0x82 && der.charCodeAt(2) > 0 && der.length === der.charCodeAt(2) * 256 + der.charCodeAt(3) + 4;
  } catch {
    return false;
  }
}

function omhySecurity(form: NodeWizard, out: Fields, tls: Fields, source: HysteriaSource | null): void {
  const fingerprint = form.pinSha256.trim();
  if (fingerprint) {
    const pin = fingerprint.replace(/[:-]/g, '').toLowerCase();
    if (!/^[a-f0-9]{64}$/.test(pin)) throw new Error(t('证书指纹须为 64 位十六进制 SHA-256。', 'The certificate pin must be a 64-digit hexadecimal SHA-256.'));
    tls.pin_sha256 = pin;
  }
  if (form.requirePqc || source?.requirePqcFalse) out.require_pqc = form.requirePqc;
  if (form.pqcGroup) {
    if (!PQC_GROUPS.includes(form.pqcGroup)) throw new Error(t('不支持该 PQC 组。', 'Unsupported PQC group.'));
    out.pqc_group = form.pqcGroup;
  }
  const ca = form.mldsaCa.trim();
  if (form.tlsInsecure && (form.requireMldsa || ca)) {
    throw new Error(t('跳过 TLS 证书校验不能与 ML-DSA 校验同时启用。', 'Skip TLS verification cannot be combined with ML-DSA verification.'));
  }
  if (form.requireMldsa || source?.requireMldsaFalse) tls.require_mldsa = form.requireMldsa;
  if (ca) {
    if (!inlineCA(ca)) throw new Error(t('ML-DSA CA 仅接受单行 Base64 编码的 DER 证书，最大 16 KiB。', 'Use a single-line Base64-encoded DER certificate for ML-DSA CA, up to 16 KiB.'));
    tls.mldsa_ca = ca;
  }
}

function hysteria(form: NodeWizard, out: Outbound): void {
  const omhy = form.proto === 'oh-my-hysteria';
  const source = form.source?.proto === form.proto ? form.source : null;
  const tls: Fields = { enabled: true };
  if (!source || source.hasSni || form.sni.trim()) tls.server_name = form.sni.trim() || out.server;
  if (!omhy) {
    const alpn = parseAlpn(form.alpn);
    if (alpn) tls.alpn = alpn;
  }
  if (form.tlsInsecure || source?.insecureFalse) tls.insecure = form.tlsInsecure;
  out.tls = tls;
  out.password = password(form.secret, 1, 8192);
  applyHopIntervals(form, out, omhy);
  if (form.disableChromeParrot || source?.chromeFalse) out.disable_chrome_parrot = form.disableChromeParrot;
  if (form.disablePathMtuDiscovery || source?.mtuFalse) out.disable_path_mtu_discovery = form.disablePathMtuDiscovery;
  if (form.obfs) out.obfs = obfuscation(form, omhy, out.server_port, source);
  for (const [key, raw] of [['up_mbps', form.upMbps], ['down_mbps', form.downMbps]]) {
    const mbps = optionalInt(raw, 0, 1000000, '带宽', 'Bandwidth');
    if (mbps !== undefined) out[key] = mbps;
  }
  if (omhy) {
    if (!CONGESTIONS.includes(form.congestion)) throw new Error(t('不支持该拥塞控制。', 'Unsupported congestion control.'));
    if (!source || source.hasCongestion || form.congestion !== 'bbr') out.congestion = form.congestion;
    if (form.fastOpen || source?.fastOpenFalse) out.fast_open = form.fastOpen;
    if (form.disableLossCompensation || source?.lossCompFalse) out.disable_loss_compensation = form.disableLossCompensation;
    omhySecurity(form, out, tls, source);
  }
  if ((!omhy || form.congestion === 'bbr' || form.congestion === 'bbr3') && form.bbrProfile) {
    if (!BBR_PROFILES.includes(form.bbrProfile)) throw new Error(t('不支持该 BBR 配置。', 'Unsupported BBR profile.'));
    out.bbr_profile = form.bbrProfile;
  }
  if (omhy && ['reno', 'cubic'].includes(form.congestion) && form.slowStart) {
    if (form.slowStart !== 'hystart++') throw new Error(t('不支持该慢启动方式。', 'Unsupported slow start.'));
    out.slow_start = form.slowStart;
  }
}

export function buildWizardJson(form: NodeWizard): string {
  const type = form.proto;
  const server = form.server.trim();
  const isHysteria = type === 'hysteria2' || type === 'oh-my-hysteria';
  const out: Outbound = { type, server };
  if (isHysteria && form.serverPorts.trim()) {
    out.server_ports = hoppingPorts(form.serverPorts);
    if (type === 'hysteria2' && form.source?.keepFixedPort) out.server_port = port(form.portText);
  } else out.server_port = port(form.portText);
  if (!server) throw new Error(t('请填写服务器地址。', 'Enter a server address.'));
  const sni = form.sni.trim();
  const secret = form.secret.trim();
  if (isHysteria) hysteria(form, out);
  else if (type === 'vless') {
    out.uuid = secret;
    if (sni) out.tls = { enabled: true, server_name: sni, utls: { enabled: true, fingerprint: 'chrome' } };
  } else if (type === 'trojan') {
    out.password = secret;
    out.tls = { enabled: true, server_name: sni || server };
  } else if (type === 'shadowsocks') {
    out.method = form.method;
    out.password = secret;
  } else {
    if (type === 'socks') out.version = '5';
    if (secret) out.password = secret;
  }
  return JSON.stringify(out, null, 2);
}

/** 仅在表单能完整还原出站时切换视图。JSON 专有字段始终保留在原编辑器中。 */
export function parseWizardJson(text: string): NodeWizard | null {
  try {
    const out = asRecord(JSON.parse(text));
    const proto = out.type;
    if (proto !== 'hysteria2' && proto !== 'oh-my-hysteria') return null;
    const tls = asRecord(out.tls);
    const obfs = asRecord(out.obfs);
    const obfsType = readString(obfs, 'type');
    const numText = (rec: Fields, key: string) => (typeof rec[key] === 'number' ? String(rec[key]) : '');
    const form: NodeWizard = {
      ...createWizard(), proto,
      server: readString(out, 'server'), portText: numText(out, 'server_port'),
      serverPorts: readArray(out, 'server_ports').join(', '),
      hopInterval: readString(out, 'hop_interval'), hopIntervalMax: readString(out, 'hop_interval_max'),
      secret: readString(out, 'password'),
      sni: readString(tls, 'server_name'), alpn: proto === 'hysteria2' ? readStringArray(tls, 'alpn').join(', ') : '',
      tlsInsecure: readBool(tls, 'insecure'), pinSha256: readString(tls, 'pin_sha256'),
      obfs: obfsType, obfsPassword: readString(obfs, 'password'),
      geckoMinPacketSize: obfsType === 'gecko' ? numText(obfs, 'min_packet_size') : '',
      geckoMaxPacketSize: obfsType === 'gecko' ? numText(obfs, 'max_packet_size') : '',
      blinkFragmentation: obfsType === 'blink' && readBool(obfs, 'fragmentation'),
      blinkMaxPacketSize: obfsType === 'blink' ? numText(obfs, 'max_packet_size') : '',
      blinkPaddingMax: obfsType === 'blink' ? numText(obfs, 'padding_max') : '',
      blinkJunkPackets: obfsType === 'blink' ? numText(obfs, 'junk_packets') : '',
      extraPorts: readArray(obfs, 'extra_ports').join(', '), targetEntropy: numText(obfs, 'target_entropy'),
      upMbps: numText(out, 'up_mbps'), downMbps: numText(out, 'down_mbps'),
      congestion: readString(out, 'congestion', 'bbr'), bbrProfile: readString(out, 'bbr_profile'),
      slowStart: readString(out, 'slow_start'), requirePqc: readBool(out, 'require_pqc'),
      pqcGroup: readString(out, 'pqc_group'), requireMldsa: readBool(tls, 'require_mldsa'),
      mldsaCa: readString(tls, 'mldsa_ca'), disableChromeParrot: readBool(out, 'disable_chrome_parrot'),
      disablePathMtuDiscovery: readBool(out, 'disable_path_mtu_discovery'),
      fastOpen: readBool(out, 'fast_open'), disableLossCompensation: readBool(out, 'disable_loss_compensation'),
      source: {
        proto, hasSni: tls.server_name !== undefined, hasCongestion: out.congestion !== undefined,
        keepFixedPort: proto === 'hysteria2' && out.server_port !== undefined && out.server_ports !== undefined,
        chromeFalse: out.disable_chrome_parrot === false, mtuFalse: out.disable_path_mtu_discovery === false,
        insecureFalse: tls.insecure === false,
        requirePqcFalse: proto === 'oh-my-hysteria' && out.require_pqc === false,
        requireMldsaFalse: proto === 'oh-my-hysteria' && tls.require_mldsa === false,
        fastOpenFalse: proto === 'oh-my-hysteria' && out.fast_open === false,
        lossCompFalse: proto === 'oh-my-hysteria' && out.disable_loss_compensation === false,
        blinkFragFalse: proto === 'oh-my-hysteria' && obfsType === 'blink' && obfs.fragmentation === false,
      },
    };
    const rebuilt = JSON.parse(buildWizardJson(form));
    return JSON.stringify(stable(rebuilt)) === JSON.stringify(stable(out)) ? form : null;
  } catch {
    return null;
  }
}
