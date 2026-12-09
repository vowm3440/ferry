import { isValidId, isValidLabel, isValidRuleSetUrl, MAX_CUSTOM_RULE_SETS } from '../rules-validate';
import { asRecord, readArray, readString } from '../guard';
import { parseGroup, parseSettings } from './parse';
import { parseAppGroup, parseCustomRuleSet } from './parse-rules';
import type { DemoWorld } from './demo-world';
import { rejected } from './demo-world';
import type { AppGroup, CustomRuleSet, PackExportOptions, PackExportReview, Rule } from './types-rules';

function template(world: DemoWorld, ruleSets: readonly CustomRuleSet[], groups: readonly AppGroup[], rules: readonly Rule[]) {
  const dns = world.settings.dns;
  return {
    format: 'ferry-pack-v1', ruleSets, appGroups: groups, preRules: rules,
    groups: world.groups.filter((g) => g.matchRegex || g.excludeRegex || g.sourceSubIds?.length).map((g) => ({
      id: g.id, name: g.name, type: g.type, members: ['__block'],
      testUrl: g.testUrl, matchRegex: g.matchRegex, excludeRegex: g.excludeRegex,
      ...(g.intervalMin ? { interval: g.intervalMin + 'm' } : {}),
      tolerance: g.tolerance, interruptExist: g.interruptExist, stickyFallback: g.stickyFallback,
    })),
    dnsRules: dns.rules ?? [], dnsServers: dns.servers ?? [], hosts: dns.hosts ?? [],
  };
}

async function review(pack: ReturnType<typeof template>): Promise<PackExportReview> {
  const bytes = new TextEncoder().encode(JSON.stringify(pack));
  const digest = await crypto.subtle.digest('SHA-256', bytes);
  return {
    revision: Array.from(new Uint8Array(digest), (v) => v.toString(16).padStart(2, '0')).join(''),
    ruleSets: pack.ruleSets.filter((s) => /[?#]/.test(s.url)).map((s) => ({
      id: s.id,
      routeRules: pack.preRules.filter((r) => r.hosts.includes('ruleset:' + s.id)).length,
      dnsRules: pack.dnsRules.filter((r) => r.domains.includes('ruleset:' + s.id)).length,
    })),
    probeGroups: pack.groups.filter((g) => /[?#]/.test(g.testUrl)).map((g) => g.id),
  };
}

export function demoPackAPI(world: DemoWorld, state: () => { sets: readonly CustomRuleSet[]; groups: readonly AppGroup[]; rules: readonly Rule[] }) {
  const current = () => {
    const { sets, groups, rules } = state();
    return template(world, sets, groups, rules);
  };
  async function encode(name: string, description: string, options?: PackExportOptions) {
    const pack = current();
    const risk = await review(pack);
    if (!options && (risk.ruleSets.length || risk.probeGroups.length)) throw rejected('配置包含私有链接，请先预览导出范围');
    if (options && options.revision !== risk.revision) throw rejected('配置已变化，请重新预览导出范围');
    const choices = options?.ruleSetURLs ?? {};
    const omit = new Set<string>();
    if (Object.keys(choices).length !== risk.ruleSets.length) throw rejected('请确认每个私有规则集的导出方式');
    for (const { id } of risk.ruleSets) {
      if (!Object.hasOwn(choices, id)) throw rejected('规则集的导出选择已过期');
      const url = choices[id]!;
      if (!url) omit.add('ruleset:' + id);
      else if (!isValidRuleSetUrl(url) || /[?#]/.test(url) || !publicReplacementHost(new URL(url).hostname)) throw rejected('替代地址须为不带查询串或片段的公网 HTTPS .srs 地址');
    }
    return JSON.stringify({ ...pack, name: name.trim() || 'Ferry 分流配置包', description: description.trim(),
      ruleSets: pack.ruleSets.filter((r) => !omit.has('ruleset:' + r.id)).map((r) => ({ ...r, url: Object.hasOwn(choices, r.id) ? choices[r.id] : r.url })),
      groups: pack.groups.map((g) => ({ ...g, testUrl: risk.probeGroups.includes(g.id) ? '' : g.testUrl })),
      preRules: pack.preRules.filter((r) => !r.hosts.some((h) => omit.has(h))),
      dnsRules: pack.dnsRules.filter((r) => !r.domains.some((h) => omit.has(h))),
    }, null, 2);
  }
  return {
    rulesPreviewPackExport: () => review(current()),
    rulesExportPack: (name: string, description: string) => encode(name, description),
    rulesExportPackWithOptions: (name: string, description: string, options: PackExportOptions) => encode(name, description, options),
  };
}

function publicIPv4(a: number, b: number, c: number): boolean {
  if (a === 0 || a === 10 || a === 127 || a >= 224) return false;
  if (a === 100 && b >= 64 && b <= 127 || a === 172 && b >= 16 && b <= 31) return false;
  if (a === 169 && b === 254 || a === 192 && b === 168 || a === 198 && (b === 18 || b === 19)) return false;
  return !(a === 192 && (b === 0 && (c === 0 || c === 2) || b === 88 && c === 99)
    || a === 198 && b === 51 && c === 100 || a === 203 && b === 0 && c === 113);
}

function publicReplacementHost(host: string): boolean {
  const h = host.toLowerCase().replace(/\.$/, '');
  if (h === 'localhost' || h.endsWith('.localhost')) return false;
  if (h.startsWith('[')) {
    // URL.hostname canonicalizes the numeric address (including mapped IPv4).
    const [left, right = ''] = h.slice(1, -1).split('::');
    const prefix = left ? left.split(':') : [];
    const suffix = right ? right.split(':') : [];
    const words = [...prefix, ...Array(8 - prefix.length - suffix.length).fill('0'), ...suffix].map((s) => Number.parseInt(s, 16));
    if (words.slice(0, 5).every((v) => v === 0) && words[5] === 0xffff) {
      return publicIPv4(words[6]! >>> 8, words[6]! & 255, words[7]! >>> 8);
    }
    const [first, second] = words;
    return (first! >>> 13) === 1 && first !== 0x2002 && !(first === 0x2001 && (second! < 0x200 || second === 0xdb8))
      && !(first === 0x3fff && second! < 0x1000);
  }
  if (!/^\d+(\.\d+){3}$/.test(h)) return !/^(\d+|0x[0-9a-f]+)(\.(\d+|0x[0-9a-f]+))*$/.test(h);
  const [a, b, c] = h.split('.').map(Number);
  return publicIPv4(a!, b!, c!);
}

function mergeUnique<T>(current: readonly T[], incoming: readonly T[], key: (item: T) => string): T[] {
  const seen = new Set(current.map(key));
  const result = [...current];
  for (const item of incoming) {
    const id = key(item);
    if (!id || seen.has(id)) continue;
    seen.add(id);
    result.push(item);
  }
  return result;
}

export function importDemoPackAssets(raw: string, world: DemoWorld, currentSets: readonly CustomRuleSet[], currentApps: readonly AppGroup[]) {
  const data = asRecord(JSON.parse(raw));
  const sets = readArray(data, 'ruleSets').map(parseCustomRuleSet);
  if (sets.some((s) => !isValidId(s.id) || !isValidLabel(s.name) || !isValidRuleSetUrl(s.url))) throw rejected('自定义规则集无效');
  const ruleSets = mergeUnique(currentSets, sets, (r) => r.id);
  if (ruleSets.length > MAX_CUSTOM_RULE_SETS) throw rejected('自定义规则集数量超过限制');
  const appGroups = mergeUnique(currentApps, readArray(data, 'appGroups').map(parseAppGroup), (g) => g.id);
  const incoming = readArray(data, 'groups').map((entry) => {
    const group = parseGroup(entry);
    const duration = readString(asRecord(entry), 'interval');
    const match = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(duration);
    if (match) group.intervalMin = Math.floor(Number(match[1] ?? 0) * 60 + Number(match[2] ?? 0) + Number(match[3] ?? 0) / 60);
    return { ...group, members: ['__block'], sourceSubIds: [] };
  }).filter((g) => g.matchRegex || g.excludeRegex);
  const strategyGroups = mergeUnique(world.groups, incoming, (g) => g.id);
  const settings = world.settings;
  const imported = parseSettings({ dns: { servers: data.dnsServers, rules: data.dnsRules, hosts: data.hosts } }).dns;
  const dns = settings.dns;
  const hosts = mergeUnique(dns.hosts ?? [], imported.hosts ?? [], (h) => h.domain.toLowerCase());
  const servers = mergeUnique(dns.servers, imported.servers, (s) => s.id);
  const dnsRules = mergeUnique(dns.rules, imported.rules, (r) => r.id);
  const ids = new Set(ruleSets.map((s) => s.id));
  const catalog = new Set(['geosite-cn', 'geosite-non-cn', 'geoip-cn', 'geoip-private']);
  for (const r of dnsRules) {
    if (r.domains.some((d) => d.startsWith('ruleset:') && !ids.has(d.slice(8)) && !catalog.has(d.slice(8)))) throw rejected('分流 DNS 引用的规则集不存在');
  }
  return {
    ruleSets, appGroups, strategyGroups, settings: { ...settings, dns: { ...dns, hosts, servers, rules: dnsRules } },
    counts: { addedRuleSets: ruleSets.length - currentSets.length, addedAppGroups: appGroups.length - currentApps.length,
      addedGroups: strategyGroups.length - world.groups.length, addedHosts: hosts.length - (dns.hosts?.length ?? 0),
      addedDnsServers: servers.length - dns.servers.length, addedDnsRules: dnsRules.length - dns.rules.length },
  };
}
