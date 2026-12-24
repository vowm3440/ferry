/*
 * 演示后端：规则、应用分组与规则集。
 *
 * 规则与应用分组保存在内存里，校验与错误文案照抄 Go 侧（internal/app/rules.go、appgroups.go、
 * internal/spec/validation_rules.go），改动后同样会「重建内核」并推送 rules:applied。
 * 规则导入的解析、规则测试与规则集下载在浏览器里没有对应实现，一律如实报「演示模式不提供此功能」；
 * 规则集列表只给出目录，状态恒为「未下载」。
 */

import { appProblem, hostProblem, isValidId, isValidLabel, isValidRuleApp, isValidRuleSetUrl, MAX_APP_GROUPS, MAX_CUSTOM_RULE_SETS, MAX_RULE_ITEMS, MAX_RULES, portProblem } from '../rules-validate';
import { parseRule } from './parse-rules';
import { demoPackAPI, importDemoPackAssets } from './demo-pack';
import { createDemoAdFiltering } from './demo-adfilter';
import { adCategoriesForMode } from '../ad-filter';
import type { RulesApi } from './backend';
import { rejected, unsupported, type DemoWorld } from './demo-world';
import { EVENT_RULES_APPLIED } from './types';
import type { Node } from './types';
import { CUSTOM_RULE_SET_PREFIX, DEFAULT_TARGET_ID, RULE_ACTIONS, RULE_ID_DEFAULT, RULE_ID_LAN, RULE_NETWORKS, type AppGroup, type CustomRuleSet, type LazyPresetOptions, type PPXImportPreview, type PPXPreviewItem, type Rule, type RuleSetInfo } from './types-rules';

const LAN_HOSTS: readonly string[] = [
  '0.0.0.0/8',
  '10.0.0.0/8',
  '127.0.0.0/8',
  '169.254.0.0/16',
  '172.16.0.0/12',
  '192.168.0.0/16',
  '224.0.0.0/4',
  '255.255.255.255/32',
  '::/128',
  '::1/128',
  'fc00::/7',
  'fe80::/10',
  'ff00::/8',
];

const UPSTREAM = 'https://raw.githubusercontent.com/SagerNet/';

/** 与 internal/core/rulesets/catalog.go 相同的目录。演示模式不下载，所以都是「未下载」。 */
const RULE_SET_CATALOG: readonly RuleSetInfo[] = [
  { id: 'geosite-cn', name: 'China domains', url: `${UPSTREAM}sing-geosite/rule-set/geosite-cn.srs`, updatedAt: 0, sizeBytes: 0, status: 'missing' },
  { id: 'geosite-non-cn', name: 'Non-China domains', url: `${UPSTREAM}sing-geosite/rule-set/geosite-geolocation-!cn.srs`, updatedAt: 0, sizeBytes: 0, status: 'missing' },
  { id: 'geoip-cn', name: 'China IP addresses', url: `${UPSTREAM}sing-geoip/rule-set/geoip-cn.srs`, updatedAt: 0, sizeBytes: 0, status: 'missing' },
  { id: 'geoip-private', name: 'Private IP addresses', url: 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/private.srs', updatedAt: 0, sizeBytes: 0, status: 'missing' },
];

/** 与 spec.DefaultRules() 一致的固定首尾两条规则。 */
function builtinRules(): Rule[] {
  const base = { enabled: true, apps: [], ports: [], network: 'any', resolveBefore: false, pinned: true };
  return [
    { ...base, id: RULE_ID_LAN, name: '本机 / 局域网', hosts: [...LAN_HOSTS], action: 'direct' },
    { ...base, id: RULE_ID_DEFAULT, name: '默认规则', hosts: [], action: 'proxy', targetId: DEFAULT_TARGET_ID },
  ];
}

function cloneRule(rule: Rule): Rule {
  return { ...rule, apps: [...rule.apps], hosts: [...rule.hosts], ports: [...rule.ports] };
}

function cloneGroup(group: AppGroup): AppGroup {
  return { ...group, apps: [...group.apps] };
}

function randomId(prefix: string): string {
  const bytes = crypto.getRandomValues(new Uint8Array(12));
  return prefix + [...bytes].map((byte) => byte.toString(16).padStart(2, '0')).join('');
}

const isBuiltin = (id: string): boolean => id === RULE_ID_LAN || id === RULE_ID_DEFAULT;

/** 第一处不合法的条件对应的后端文案。 */
function firstProblem(items: readonly string[], check: (item: string) => string): string {
  for (const item of items) {
    const problem = check(item);
    if (problem !== '') return problem;
  }
  return '';
}

const COMMUNITY_BASE = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/';
const COMMUNITY_PRESETS: readonly CustomRuleSet[] = [
  { id: 'openai', name: 'OpenAI / ChatGPT', url: `${COMMUNITY_BASE}openai.srs`, autoUpdate: true, updateHours: 24 },
  { id: 'anthropic', name: 'Claude / Anthropic', url: `${COMMUNITY_BASE}anthropic.srs`, autoUpdate: true, updateHours: 24 },
  { id: 'apple-cn', name: 'Apple 国内直连', url: `${COMMUNITY_BASE}apple-cn.srs`, autoUpdate: true, updateHours: 24 },
  { id: 'steam-cn', name: 'Steam 国内直连', url: `${COMMUNITY_BASE}steam@cn.srs`, autoUpdate: true, updateHours: 24 },
  { id: 'ads', name: '广告与跟踪拦截', url: `${COMMUNITY_BASE}category-ads-all.srs`, autoUpdate: true, updateHours: 24 },
  { id: 'github', name: 'GitHub', url: `${COMMUNITY_BASE}github.srs`, autoUpdate: true, updateHours: 24 },
  { id: 'google', name: 'Google', url: `${COMMUNITY_BASE}google.srs`, autoUpdate: true, updateHours: 24 },
];

const DEMO_PPX_PROXY_NODES: Readonly<Record<string, { type: string; server: string; port: number }>> = {
  'proxy:100': { type: 'socks', server: 'proxy-100.demo.invalid', port: 1080 },
  'proxy:101': { type: 'http', server: 'proxy-101.demo.invalid', port: 443 },
};

const DEMO_PPX_CHAIN_HOPS: Readonly<Record<string, readonly string[]>> = {
  'chain:200': ['proxy:100', 'proxy:101'],
};

function demoPPXProfile(token: string): PPXImportPreview {
  const items: PPXPreviewItem[] = [
    { id: 'proxy:100', section: 'proxy', name: 'Office SOCKS5', status: 'preserved', selected: true, summary: 'SOCKS5 proxy-100.demo.invalid:1080', hasAuth: true },
    { id: 'proxy:101', section: 'proxy', name: 'Secure HTTPS', status: 'adapted', selected: true, summary: 'HTTPS proxy-101.demo.invalid:443' },
    { id: 'proxy:102', section: 'proxy', name: 'Legacy SOCKS4', status: 'skipped', selected: false, reasonCode: 'unsupported_protocol', summary: 'Unsupported proxy protocol' },
    { id: 'chain:200', section: 'chain', name: 'Office relay', status: 'adapted', selected: true, summary: 'Simple chain (2 hops)', dependsOn: ['proxy:100', 'proxy:101'] },
    { id: 'chain:201', section: 'chain', name: 'Redundancy group', status: 'skipped', selected: false, reasonCode: 'unsupported_chain_type', summary: 'Unsupported chain type' },
    { id: 'rule:1', section: 'rule', name: 'Imported application route', status: 'preserved', selected: true, summary: 'Application and port route through Office relay', dependsOn: ['chain:200'] },
    { id: 'option:NameResolution', section: 'option', name: 'NameResolution', status: 'skipped', selected: false, reasonCode: 'system_option_skipped', summary: 'System option not imported' },
  ];
  return {
    token,
    version: '101',
    sections: [
      { id: 'proxies', status: 'partial', total: 3, preserved: 1, adapted: 1, skipped: 1, reasonCodes: ['unsupported_protocol'] },
      { id: 'chains', status: 'partial', total: 2, preserved: 0, adapted: 1, skipped: 1, reasonCodes: ['unsupported_chain_type'] },
      { id: 'rules', status: 'preserved', total: 1, preserved: 1, adapted: 0, skipped: 0, reasonCodes: [] },
      { id: 'options', status: 'skipped', total: 1, preserved: 0, adapted: 0, skipped: 1, reasonCodes: ['system_option_skipped'] },
    ],
    items,
    summary: { total: 7, preserved: 2, adapted: 2, skipped: 3, importableNodes: 4, importableChains: 1, importableRules: 1 },
  };
}

function clonePPXProfile(profile: PPXImportPreview): PPXImportPreview {
  return {
    ...profile,
    sections: profile.sections.map((section) => ({ ...section, reasonCodes: [...section.reasonCodes] })),
    items: profile.items.map((item) => ({ ...item, ...(item.dependsOn === undefined ? {} : { dependsOn: [...item.dependsOn] }) })),
    summary: { ...profile.summary },
  };
}

/** 与 spec.ValidateRule 相同的顺序与文案（展开后的应用条件上限除外）。 */
function ruleProblem(rule: Rule, groups: readonly AppGroup[], targets: ReadonlySet<string>, customSetIds: ReadonlySet<string>): string {
  if (!isValidId(rule.id) || !isValidLabel(rule.name)) return '规则标识或名称无效';
  if (!(RULE_NETWORKS as readonly string[]).includes(rule.network) || !(RULE_ACTIONS as readonly string[]).includes(rule.action)) return '规则协议或动作无效';
  if (rule.pinned === true) return isBuiltin(rule.id) ? '固定规则不可修改' : '普通规则不可标记为固定规则';
  const target = rule.targetId ?? '';
  const targetOk = rule.action === 'proxy' ? target === '' || target === DEFAULT_TARGET_ID || targets.has(target) : target === '';
  if (!targetOk) return '规则目标不存在或不适用于此动作';
  if (rule.apps.length > MAX_RULE_ITEMS || rule.hosts.length > MAX_RULE_ITEMS || rule.ports.length > MAX_RULE_ITEMS) return '规则条件数量超过限制';
  return firstProblem(rule.apps, (app) => appProblem(app, groups)) || firstProblem(rule.hosts, (host) => hostProblem(host, customSetIds)) || firstProblem(rule.ports, portProblem);
}

function groupProblem(group: AppGroup): string {
  if (!isValidId(group.id) || !isValidLabel(group.name)) return '应用分组标识或名称无效';
  if (group.apps.length > MAX_RULE_ITEMS) return '应用分组成员数量超过限制';
  return group.apps.some((app) => app.startsWith('@') || !isValidRuleApp(app)) ? '应用分组成员无效，不能引用其它分组' : '';
}

/** 与 reorderRules 相同：必须是当前全部规则的一个排列，固定规则留在首尾。 */
function reordered(current: readonly Rule[], ids: readonly string[]): Rule[] {
  if (ids.length !== current.length || ids.length < 2 || ids[0] !== RULE_ID_LAN || ids[ids.length - 1] !== RULE_ID_DEFAULT) {
    throw rejected('规则顺序无效，固定规则须位于首尾');
  }
  const byId = new Map(current.map((rule) => [rule.id, rule]));
  return ids.map((id) => {
    const rule = byId.get(id);
    if (rule === undefined) throw rejected('规则顺序含重复或未知标识');
    byId.delete(id);
    return rule;
  });
}

export function createDemoRules(world: DemoWorld): RulesApi {
  let rules: readonly Rule[] = builtinRules();
  let groups: readonly AppGroup[] = [];
  let customSets: readonly CustomRuleSet[] = [];
  const ppxPreviews = new Map<string, PPXImportPreview>();
  let version = 0;

  world.onReset(() => {
    rules = builtinRules();
    groups = [];
    customSets = [];
    ppxPreviews.clear();
  });

  const targets = (): ReadonlySet<string> => {
    const list = world.nodeList();
    return new Set([...list.groups.map((group) => group.id), ...list.nodes.map((node) => node.id)]);
  };

  /** 校验整份规则与分组，通过后提交、重建内核并推送 rules:applied。 */
  async function commit(nextRules: readonly Rule[], nextGroups: readonly AppGroup[], assets?: ReturnType<typeof importDemoPackAssets>, nextNodes?: readonly Node[]): Promise<void> {
    if (nextGroups.length > MAX_APP_GROUPS) throw rejected('应用分组数量超过限制');
    for (const group of nextGroups) {
      const problem = groupProblem(group);
      if (problem !== '') throw rejected(problem);
    }
    if (nextRules.length > MAX_RULES) throw rejected('规则数量超过限制');
    const ids = new Set(targets());
    for (const node of nextNodes ?? []) ids.add(node.id);
    for (const g of assets?.strategyGroups ?? []) ids.add(g.id);
    const customIds = new Set((assets?.ruleSets ?? customSets).map((item) => item.id));
    for (const rule of nextRules) {
      if (isBuiltin(rule.id)) continue;
      const problem = ruleProblem(rule, nextGroups, ids, customIds);
      if (problem !== '') throw rejected(problem);
    }
    if (assets) {
      customSets = assets.ruleSets;
      world.setSettings(assets.settings);
      world.setGroups(assets.strategyGroups);
    }
    if (nextNodes !== undefined) world.setNodes(nextNodes);
    rules = nextRules;
    groups = nextGroups;
    await world.reconfigure();
    version += 1;
    world.emit(EVENT_RULES_APPLIED, { version });
  }

  const findRule = (id: string, pinnedMessage: string): Rule => {
    if (isBuiltin(id)) throw rejected(pinnedMessage);
    const rule = rules.find((item) => item.id === id);
    if (rule === undefined) throw rejected('规则不存在');
    return rule;
  };

  return {
    ...createDemoAdFiltering(world, () => customSets.map((item) => item.id)),
    async rulesList() {
      return rules.map(cloneRule);
    },

    async rulesSave(input) {
      if (input.pinned === true || isBuiltin(input.id)) throw rejected('固定规则不可编辑');
      const rule = cloneRule({ ...input, id: input.id === '' ? randomId('r-') : input.id });
      const exists = rules.some((item) => item.id === rule.id);
      const next = exists ? rules.map((item) => (item.id === rule.id ? rule : item)) : [...rules.slice(0, -1), rule, ...rules.slice(-1)];
      await commit(next, groups);
      return cloneRule(rule);
    },

    async rulesSaveMany(batch) {
      if (batch.length === 0) throw rejected('没有可导入的规则');
      if (batch.some((item) => item.pinned === true || isBuiltin(item.id))) throw rejected('固定规则不可编辑');
      const fresh = batch.map((item) => cloneRule({ ...item, id: randomId('r-') }));
      await commit([...rules.slice(0, -1), ...fresh, ...rules.slice(-1)], groups);
    },

    async rulesRemove(id) {
      const target = findRule(id, '固定规则不可删除');
      await commit(rules.filter((rule) => rule !== target), groups);
    },

    async rulesSetEnabled(id, on) {
      const target = findRule(id, '固定规则不可禁用');
      await commit(rules.map((rule) => (rule === target ? { ...rule, enabled: on } : rule)), groups);
    },

    async rulesReorder(ids) {
      await commit(reordered(rules, ids), groups);
    },

    async rulesApply(ids) {
      await commit(reordered(rules, ids), groups);
    },

    async rulesCreateFromConnection(connectionId) {
      const item = world.connections.find((connection) => connection.id === connectionId);
      if (item === undefined) throw rejected('连接已结束或不存在');
      const plain = item.action === 'direct' || item.action === 'block';
      return {
        id: '',
        name: '连接规则',
        enabled: true,
        apps: item.processPath === '' ? [] : [item.processPath],
        hosts: item.host === '' ? [] : [item.host],
        ports: item.port > 0 ? [String(item.port)] : [],
        network: 'any',
        action: plain ? item.action : 'proxy',
        ...(plain ? {} : { targetId: world.nodeList().groups[0]?.id ?? DEFAULT_TARGET_ID }),
        resolveBefore: true,
      };
    },

    async rulesImport(kind, _content) {
      if (kind !== 'ppx') throw unsupported();
      const token = randomId('demo-ppx-');
      const profile = demoPPXProfile(token);
      ppxPreviews.set(token, clonePPXProfile(profile));
      const warnings = profile.items
        .filter((item) => item.status === 'skipped')
        .map((item) => `PPX ${item.id} (${item.reasonCode})`);
      return { rules: [], warnings, profile };
    },

    async rulesCommitPPXImport(token, selectedItemIDs) {
      const profile = ppxPreviews.get(token);
      if (profile === undefined) throw rejected('PPX 预览不存在或已提交');
      if (selectedItemIDs.length === 0) throw rejected('请选择至少一个可导入的 PPX 项目');
      const selected = new Set(selectedItemIDs);
      if (selected.size !== selectedItemIDs.length) throw rejected('PPX 选择包含重复项目');
      const itemByID = new Map(profile.items.map((item) => [item.id, item]));
      for (const id of selected) {
        const item = itemByID.get(id);
        if (item === undefined || !item.selected) throw rejected('PPX 选择包含不可导入项目');
        if ((item.dependsOn ?? []).some((dependency) => !selected.has(dependency))) {
          throw rejected(`PPX 项目 ${id} 缺少依赖`);
        }
      }

      const usedIDs = new Set([...world.nodes.map((node) => node.id), ...world.groups.map((group) => group.id), ...rules.map((rule) => rule.id)]);
      const freshID = (prefix: string): string => {
        let id = randomId(prefix);
        while (usedIDs.has(id)) id = randomId(prefix);
        usedIDs.add(id);
        return id;
      };
      const importGroup = world.nodeList().groups[0]?.id ?? 'proxy';
      const addedNodes: Node[] = [];
      const directNodes = new Map<string, Node>();
      for (const item of profile.items) {
        if (!selected.has(item.id) || item.section !== 'proxy') continue;
        const source = DEMO_PPX_PROXY_NODES[item.id];
        if (source === undefined) throw rejected('PPX proxy candidate missing');
        const node: Node = {
          id: freshID('ppx-node-'),
          tag: item.name,
          name: item.name,
          groupId: importGroup,
          type: source.type,
          server: source.server,
          port: source.port,
          latencyMs: -1,
          latencyStatus: 'idle',
          selected: false,
          favorite: false,
        };
        directNodes.set(item.id, node);
        addedNodes.push(node);
      }

      const chainTargets = new Map<string, string>();
      let addedChains = 0;
      for (const item of profile.items) {
        if (!selected.has(item.id) || item.section !== 'chain') continue;
        const hops = DEMO_PPX_CHAIN_HOPS[item.id];
        if (hops === undefined || hops.length === 0) throw rejected('PPX chain candidate missing');
        let previousID = '';
        for (const [index, proxyID] of hops.entries()) {
          const source = directNodes.get(proxyID);
          if (source === undefined) throw rejected(`PPX 项目 ${item.id} 缺少依赖`);
          const id = freshID('ppx-chain-');
          const node: Node = {
            ...source,
            id,
            tag: `${item.name} hop ${index + 1}`,
            name: `${item.name} hop ${index + 1}`,
            ...(previousID === '' ? {} : { detour: previousID }),
          };
          previousID = id;
          addedNodes.push(node);
        }
        chainTargets.set(item.id, previousID);
        addedChains += 1;
      }

      const importedRules: Rule[] = [];
      for (const item of profile.items) {
        if (!selected.has(item.id) || item.section !== 'rule') continue;
        const targetID = (item.dependsOn ?? []).map((id) => chainTargets.get(id) ?? directNodes.get(id)?.id ?? '').find((id) => id !== '') ?? '';
        if (targetID === '') throw rejected('PPX rule target cannot be rewritten');
        importedRules.push({
          id: freshID('ppx-rule-'),
          name: item.name,
          enabled: true,
          apps: ['chrome.exe'],
          hosts: ['app.demo.invalid'],
          ports: ['443'],
          network: 'tcp',
          action: 'proxy',
          targetId: targetID,
          resolveBefore: false,
        });
      }
      const nextRules = [...rules.slice(0, -1), ...importedRules, ...rules.slice(-1)];
      await commit(nextRules, groups, undefined, [...world.nodes, ...addedNodes]);
      ppxPreviews.delete(token);
      return { addedNodes: addedNodes.length, addedChains, addedRules: importedRules.length };
    },

    async rulesTest() {
      throw unsupported();
    },

    async rulesDefaultLazyPreset(): Promise<LazyPresetOptions> {
      return {
        replaceExisting: true,
        enableAds: true,
        adMode: 'optimal',
        enableAi: true,
        enableAppleSteam: true,
        enableCnSplit: true,
        enableSplitDns: true,
        intranetDns: '',
        intranetDomains: ['*.corp', '*.local', '*.lan', '*.internal', '*.home.arpa'],
      };
    },

    async rulesApplyLazyPreset(opts: LazyPresetOptions) {
      const adMode = opts.adMode ?? (opts.enableAds ? 'optimal' : 'off');
      const addSets = COMMUNITY_PRESETS.filter(
        (rs) =>
          (opts.enableAi && (rs.id === 'openai' || rs.id === 'anthropic')) ||
          (opts.enableAppleSteam && (rs.id === 'apple-cn' || rs.id === 'steam-cn')),
      );
      for (const rs of addSets) {
        customSets = customSets.some((cur) => cur.id === rs.id) ? customSets.map((cur) => (cur.id === rs.id ? rs : cur)) : [...customSets, rs];
      }
      const nextGroups: AppGroup[] = [
        ...groups.filter((g) => !['ag-cn-office', 'ag-ai-dev', 'ag-games'].includes(g.id)),
        { id: 'ag-cn-office', name: '国内办公与通讯', apps: ['WeChat.exe', 'QQ.exe', 'DingTalk.exe', 'Feishu.exe'] },
        ...(opts.enableAi ? [{ id: 'ag-ai-dev', name: 'AI 与开发工具', apps: ['Cursor.exe', 'Code.exe', 'git.exe'] }] : []),
        ...(opts.enableAppleSteam ? [{ id: 'ag-games', name: '游戏平台', apps: ['steam.exe', 'EpicGamesLauncher.exe'] }] : []),
      ];
      const proxyTarget = world.nodeList().groups[0]?.id ?? DEFAULT_TARGET_ID;
      const presetRules: Rule[] = [
        ...(opts.intranetDomains.length > 0 ? [{ id: 'preset-intranet-direct', name: '公司内网 / 本地域名直连', enabled: true, apps: [], hosts: [...opts.intranetDomains], ports: [], network: 'any', action: 'direct', resolveBefore: false }] : []),
        ...(opts.enableAi ? [{ id: 'preset-ai-apps', name: 'AI 与开发工具代理', enabled: true, apps: ['@group:ag-ai-dev'], hosts: [], ports: [], network: 'any', action: 'proxy', targetId: proxyTarget, resolveBefore: false }, { id: 'preset-ai-domains', name: 'AI 服务分流 (OpenAI / Claude)', enabled: true, apps: [], hosts: ['ruleset:openai', 'ruleset:anthropic'], ports: [], network: 'any', action: 'proxy', targetId: proxyTarget, resolveBefore: false }] : []),
        { id: 'preset-cn-office', name: '国内办公与通讯直连', enabled: true, apps: ['@group:ag-cn-office'], hosts: [], ports: [], network: 'any', action: 'direct', resolveBefore: false },
        ...(opts.enableAppleSteam ? [{ id: 'preset-apple-steam-cn', name: 'Apple / Steam 国内直连', enabled: true, apps: [], hosts: ['ruleset:apple-cn', 'ruleset:steam-cn'], ports: [], network: 'any', action: 'direct', resolveBefore: false }] : []),
        ...(opts.enableCnSplit ? [{ id: 'preset-cn-domains', name: '中国大陆域名直连', enabled: true, apps: [], hosts: ['geosite:cn'], ports: [], network: 'any', action: 'direct', resolveBefore: false }, { id: 'preset-non-cn-domains', name: '海外域名代理', enabled: true, apps: [], hosts: ['geosite:geolocation-!cn'], ports: [], network: 'any', action: 'proxy', targetId: proxyTarget, resolveBefore: false }, { id: 'preset-cn-ip', name: '中国大陆 IP 直连', enabled: true, apps: [], hosts: ['geoip:cn'], ports: [], network: 'any', action: 'direct', resolveBefore: true }] : []),
      ];
      const base = opts.replaceExisting ? [] : rules.filter((r) => !isBuiltin(r.id));
      const [lan, def] = builtinRules();
      const previousAdFiltering = world.adFiltering;
      world.adFiltering = { ...previousAdFiltering, mode: adMode, categories: adCategoriesForMode(adMode) };
      try {
        await commit([lan!, ...base, ...presetRules, def!], nextGroups);
      } catch (error: unknown) {
        world.adFiltering = previousAdFiltering;
        throw error;
      }
      return { ruleCount: rules.length, ruleSetCount: customSets.length, appGroupCount: groups.length, dnsRuleCount: opts.enableSplitDns ? 2 : 0, missingRuleSets: [] };
    },

    ...demoPackAPI(world, () => ({ sets: customSets, groups, rules: rules.filter((r) => !isBuiltin(r.id)) })),

    async rulesPreviewPack(content) {
      let parsed: Record<string, unknown>;
      try {
        parsed = JSON.parse(content) as Record<string, unknown>;
      } catch {
        throw rejected('配置包 JSON 无效');
      }
      if (parsed.format !== 'ferry-pack-v1') throw rejected('配置包格式无效，仅支持 ferry-pack-v1');
      return {
        name: String(parsed.name ?? 'Ferry 配置包'),
        description: String(parsed.description ?? ''),
        ruleSetCount: Array.isArray(parsed.ruleSets) ? parsed.ruleSets.length : 0,
        appGroupCount: Array.isArray(parsed.appGroups) ? parsed.appGroups.length : 0,
        preRuleCount: Array.isArray(parsed.preRules) ? parsed.preRules.length : 0,
        postRuleCount: Array.isArray(parsed.postRules) ? parsed.postRules.length : 0,
        groupCount: Array.isArray(parsed.groups) ? parsed.groups.length : 0,
        hostCount: Array.isArray(parsed.hosts) ? parsed.hosts.length : 0,
        dnsServerCount: Array.isArray(parsed.dnsServers) ? parsed.dnsServers.length : 0,
        dnsRuleCount: Array.isArray(parsed.dnsRules) ? parsed.dnsRules.length : 0,
        warnings: [],
      };
    },

    async rulesImportPack(content, mode) {
      await this.rulesPreviewPack(content);
      const assets = importDemoPackAssets(content, world, customSets, groups);
      const parsed = JSON.parse(content) as { preRules?: unknown[]; postRules?: unknown[] };
      const [lan, def] = builtinRules();
      const existing = mode === 'replace' ? [] : rules.filter((r) => !isBuiltin(r.id));
      const used = new Set([RULE_ID_LAN, RULE_ID_DEFAULT, ...existing.map((r) => r.id)]);
      const available = new Set([...targets(), ...assets.strategyGroups.map((g) => g.id), DEFAULT_TARGET_ID, '']);
      const incoming = (items: unknown[] = []) => items.map((item) => {
        const r = parseRule(item);
        const id = r.id && !used.has(r.id) ? r.id : randomId('r-');
        used.add(id);
        const targetId = r.action === 'proxy' && !available.has(r.targetId ?? '') ? DEFAULT_TARGET_ID : r.targetId;
        return { ...r, id, targetId, pinned: false };
      });
      const pre = incoming(parsed.preRules);
      const post = incoming(parsed.postRules);
      const next = mode === 'append' ? [lan!, ...existing, ...pre, ...post, def!] : [lan!, ...pre, ...existing, ...post, def!];
      await commit(next, assets.appGroups, assets);
      return { addedRules: pre.length + post.length, ...assets.counts };
    },

    async appGroupsList() {
      return groups.map(cloneGroup);
    },

    async appGroupsSave(input) {
      const group = cloneGroup({ ...input, id: input.id === '' ? randomId('ag-') : input.id });
      const exists = groups.some((item) => item.id === group.id);
      await commit(rules, exists ? groups.map((item) => (item.id === group.id ? group : item)) : [...groups, group]);
      return cloneGroup(group);
    },

    async appGroupsAddApp(groupId, app) {
      const current = groups.find((item) => item.id === groupId);
      if (current === undefined) throw rejected('应用分组不存在');
      const next = cloneGroup({ ...current, apps: current.apps.includes(app) ? current.apps : [...current.apps, app] });
      await commit(rules, groups.map((item) => (item.id === groupId ? next : item)));
      return cloneGroup(next);
    },

    async appGroupsRemove(id) {
      if (!groups.some((group) => group.id === id)) throw rejected('应用分组不存在');
      if (rules.some((rule) => rule.apps.includes(`@group:${id}`))) throw rejected('规则仍在引用此应用分组，请先移除对应引用');
      await commit(rules, groups.filter((group) => group.id !== id));
    },

    async ruleSetsList() {
      return [
        ...RULE_SET_CATALOG.map((item) => ({ ...item })),
        ...customSets.map((item) => ({ ...item, updatedAt: 0, sizeBytes: 0, status: 'missing', custom: true })),
      ];
    },

    async ruleSetsUpdate() {
      throw unsupported();
    },

    async ruleSetsPresets() {
      return COMMUNITY_PRESETS.map((item) => ({ ...item }));
    },

    async ruleSetsSave(input) {
      const rs: CustomRuleSet = { ...input, id: input.id.trim(), name: input.name.trim(), url: input.url.trim() };
      if (!isValidId(rs.id) || RULE_SET_CATALOG.some((item) => item.id === rs.id) || !isValidLabel(rs.name)) {
        throw rejected('自定义规则集标识或名称无效，且不能与内置规则集重名');
      }
      if (!isValidRuleSetUrl(rs.url)) throw rejected('自定义规则集地址须为有效的 HTTPS .srs 链接');
      const exists = customSets.some((item) => item.id === rs.id);
      if (!exists && customSets.length >= MAX_CUSTOM_RULE_SETS) throw rejected('自定义规则集数量超过限制');
      customSets = exists ? customSets.map((item) => (item.id === rs.id ? rs : item)) : [...customSets, rs];
      version += 1;
      world.emit(EVENT_RULES_APPLIED, { version });
      return { ...rs };
    },

    async ruleSetsRemove(id) {
      if (RULE_SET_CATALOG.some((item) => item.id === id)) throw rejected('内置规则集不可删除');
      if (!customSets.some((item) => item.id === id)) throw rejected('自定义规则集不存在');
      if (rules.some((rule) => rule.hosts.includes(CUSTOM_RULE_SET_PREFIX + id))) throw rejected('仍有路由规则或分流 DNS 引用此规则集，请先移除引用');
      customSets = customSets.filter((item) => item.id !== id);
      version += 1;
      world.emit(EVENT_RULES_APPLIED, { version });
    },
  };
}
