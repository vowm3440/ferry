import { normalizeAdDomain, validAdDomain } from '../ad-filter';
import { isValidId, isValidLabel } from '../rules-validate';
import { parseAdFilteringConfig } from './parse-adfilter';
import { rejected, type DemoWorld } from './demo-world';
import { EVENT_RULES_APPLIED } from './types';
import { AD_FILTER_MODES, AD_FILTER_CATEGORIES, type AdFilteringConfig, type AdListImportPreview, type AdFilterSnapshot } from './types-rules';
import type { RulesApi } from './backend';

const domains = (items: readonly string[]): string[] => [...new Set(items.map(normalizeAdDomain).filter(Boolean))];
const catalog = ['geosite-cn', 'geosite-non-cn', 'geoip-cn', 'geoip-private', 'ads', 'ads-privacy', 'ads-malware', 'ads-annoyances', 'ads-cn'];

function validateConfig(input: AdFilteringConfig, customIDs: readonly string[]): AdFilteringConfig {
  if (!AD_FILTER_MODES.includes(input.mode)) throw rejected('广告拦截模式无效');
  if (input.categories.length > 5 || new Set(input.categories).size !== input.categories.length || input.categories.some((item) => !AD_FILTER_CATEGORIES.includes(item))) throw rejected('广告拦截分类无效或重复');
  const cfg = parseAdFilteringConfig(input);
  cfg.allowDomains = domains(cfg.allowDomains);
  cfg.customBlockDomains = domains(cfg.customBlockDomains);
  if (cfg.allowDomains.length > 4096 || cfg.customBlockDomains.length > 8192) throw rejected('广告拦截域名数量超过限制');
  if ([...cfg.allowDomains, ...cfg.customBlockDomains].some((item) => !validAdDomain(item))) throw rejected('广告拦截域名无效');
  if (cfg.customLists.length > 64) throw rejected('广告拦截自定义列表数量超过限制');
  const used = new Set([...catalog, ...customIDs]);
  for (const list of cfg.customLists) {
    list.id = list.id.trim(); list.name = list.name.trim(); list.url = list.url.trim();
    if (!isValidId(list.id) || !isValidLabel(list.name) || used.has(list.id)) throw rejected('广告拦截列表标识或名称无效或重复');
    used.add(list.id);
    let url: URL;
    try { url = new URL(list.url); } catch { throw rejected('广告列表地址须为 HTTPS .srs 或 .txt 链接'); }
    if (list.url.length > 2048 || /[\s\p{Cc}]/u.test(list.url) || url.protocol !== 'https:' || !url.hostname || url.username || url.password || url.hash || !/\.(srs|txt)$/i.test(url.pathname)) throw rejected('广告列表地址须为 HTTPS .srs 或 .txt 链接');
    if (!Number.isInteger(list.updateHours) || list.updateHours! < 0 || list.updateHours! > 720) throw rejected('规则集刷新间隔须在 0 到 720 小时之间');
  }
  return cfg;
}

export function parseDemoAdList(text: string): { preview: AdListImportPreview; blocks: string[]; allows: string[] } {
  if (text.length === 0 || new TextEncoder().encode(text).length > 4 * 1024 * 1024) throw rejected('广告列表内容为空或超过 4 MiB 限制');
  const blocks = new Set<string>(), allows = new Set<string>();
  const preview: AdListImportPreview = { blockImported: 0, allowImported: 0, ignored: 0, rejected: 0, samples: [], blockDomains: [], allowDomains: [] };
  const addReason = (status: 'ignored' | 'rejected', reason: string, line: string): void => {
    preview[status] += 1;
    if (preview.samples.length < 20) preview.samples.push(`${status}: ${reason}: ${line.length > 192 ? line.slice(0, 192) + '…' : line}`);
  };
  const lines = text.split('\n');
  if (lines.length > 1_000_000) throw rejected('广告列表超过行数限制');
  for (const raw of lines) {
    if (new TextEncoder().encode(raw).length > 8192) { addReason('rejected', 'line too long', raw); continue; }
    const line = raw.trim();
    const cosmetic = /##|#@#|#%#|#\?#|#\$#/.test(line);
    if (!line || line.startsWith('!') || line.startsWith('[Adblock') || (line.startsWith('#') && !cosmetic)) continue;
    if (cosmetic) { addReason('ignored', 'cosmetic rule', line); continue; }
    const hosts = line.split(/\s+/);
    if (hosts.length > 1 && ['0.0.0.0', '127.0.0.1', '::', '::1'].includes(hosts[0]!)) {
      for (const field of hosts.slice(1)) { if (field.startsWith('#')) break; const host = normalizeAdDomain(field); if (host.includes('.') && validAdDomain(host)) blocks.add(host); }
      continue;
    }
    const allow = line.startsWith('@@');
    const body = allow ? line.slice(2) : line;
    let domain = body, suffix = '';
    if (body.startsWith('||')) {
      const marker = body.indexOf('^');
      if (marker < 3) { addReason(body.includes('/') ? 'ignored' : 'rejected', body.includes('/') ? 'path or resource rule' : 'invalid domain rule', line); continue; }
      domain = body.slice(2, marker); suffix = body.slice(marker + 1);
    }
    if (domain.includes('/')) { addReason('ignored', 'path or resource rule', line); continue; }
    domain = normalizeAdDomain(domain);
    if (!domain.includes('.') || !validAdDomain(domain)) { addReason('rejected', 'invalid domain rule', line); continue; }
    if (suffix && (!suffix.startsWith('$') || suffix.slice(1).split(',').some((item) => !['all', 'document', 'doc', 'important'].includes(item)))) { addReason('ignored', 'unsupported resource modifier', line); continue; }
    (allow ? allows : blocks).add(domain);
  }
  const sortedBlocks = [...blocks].sort(), sortedAllows = [...allows].sort();
  preview.blockImported = blocks.size; preview.allowImported = allows.size;
  preview.blockDomains = sortedBlocks.slice(0, 20); preview.allowDomains = sortedAllows.slice(0, 20);
  return { preview, blocks: sortedBlocks, allows: sortedAllows };
}

type AdRulesApi = Pick<RulesApi, 'rulesGetAdFiltering' | 'rulesSaveAdFiltering' | 'rulesAllowAdDomain' | 'rulesRemoveAllowAdDomain' | 'rulesPreviewAdList' | 'rulesImportAdList'>;

export function createDemoAdFiltering(world: DemoWorld, customIDs: () => readonly string[]): AdRulesApi {
  let version = 0;
  async function save(input: AdFilteringConfig): Promise<AdFilteringConfig> {
    const cfg = validateConfig(input, customIDs());
    await world.reconfigure();
    world.adFiltering = cfg;
    world.emit(EVENT_RULES_APPLIED, { version: ++version });
    return parseAdFilteringConfig(cfg);
  }
  world.onReset(() => { world.adFiltering = parseAdFilteringConfig(null); });
  return {
    async rulesGetAdFiltering() { return parseAdFilteringConfig(world.adFiltering); },
    rulesSaveAdFiltering: save,
    async rulesAllowAdDomain(raw) {
      const domain = normalizeAdDomain(raw);
      if (!validAdDomain(domain)) throw rejected('广告拦截域名无效');
      return save({ ...world.adFiltering, allowDomains: [...world.adFiltering.allowDomains, domain] });
    },
    async rulesRemoveAllowAdDomain(raw) {
      const domain = normalizeAdDomain(raw);
      if (!validAdDomain(domain)) throw rejected('广告拦截域名无效');
      return save({ ...world.adFiltering, allowDomains: world.adFiltering.allowDomains.filter((item) => item !== domain) });
    },
    async rulesPreviewAdList(text) { return parseDemoAdList(text).preview; },
    async rulesImportAdList(text, replace) {
      const { blocks, allows, preview } = parseDemoAdList(text);
      if (blocks.length + allows.length === 0) throw rejected('广告列表中没有可导入的域名');
      const cfg = world.adFiltering;
      await save({ ...cfg, customBlockDomains: [...(replace ? [] : cfg.customBlockDomains), ...blocks], allowDomains: [...(replace ? [] : cfg.allowDomains), ...allows] });
      return { blockImported: preview.blockImported, allowImported: preview.allowImported };
    },
  };
}

export function demoAdFilterSnapshot(world: DemoWorld): AdFilterSnapshot {
  const cfg = world.adFiltering;
  const active = world.running && cfg.mode !== 'off' && (cfg.categories.length > 0 || cfg.customBlockDomains.length > 0 || cfg.customLists.some((list) => list.enabled));
  const total = active ? 12 + Math.floor(world.coreState().uptimeMs / 1000) : 0;
  const domain = cfg.customBlockDomains.find((item) => !cfg.allowDomains.includes(item)) ?? 'ads.demo.invalid';
  const time = new Date().toISOString();
  return { mode: cfg.mode, categories: cfg.mode === 'off' ? [] : [...cfg.categories], dnsBlocked: Math.ceil(total * 0.75), routeBlocked: Math.floor(total * 0.25), totalBlocked: total, overflowEvents: 0, updatedAt: time,
    recent: total ? [{ domain, time, layer: 'dns', category: cfg.categories[0] ?? '' }] : [],
    topDomains: total ? [{ domain, count: total, lastSeen: time, lastLayer: 'dns' }] : [] };
}
