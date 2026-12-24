/*
 * 规则、应用分组与规则集的解析。约定与 parse.ts 相同：后端返回值一律当作 unknown，
 * 字段缺失或类型不符时回退到安全默认值，且只取约定的字段。
 */

import { asRecord, isRecord, readArray, readBool, readNumber, readString, readStringArray } from '../guard';
import { parseAdMode } from './parse-adfilter';
import type {
  AppGroup,
  ApplyPresetResult,
  CustomRuleSet,
  ImportPreview,
  LazyPresetOptions,
  PackExportReview,
  PackImportResult,
  PackPreview,
  PPXCommitResult,
  PPXImportPreview,
  PPXPreviewItem,
  PPXSectionSummary,
  Rule,
  RuleSetInfo,
  RuleTestResult,
} from './types-rules';

/** 动作缺失时保持空串：界面把它显示成「未知」，不会冒充成代理或直连。 */
export function parseRule(value: unknown): Rule {
  const source = asRecord(value);
  const targetId = readString(source, 'targetId');
  return {
    id: readString(source, 'id'),
    name: readString(source, 'name'),
    enabled: readBool(source, 'enabled'),
    apps: readStringArray(source, 'apps'),
    hosts: readStringArray(source, 'hosts'),
    ports: readStringArray(source, 'ports'),
    network: readString(source, 'network', 'any'),
    action: readString(source, 'action'),
    ...(targetId === '' ? {} : { targetId }),
    resolveBefore: readBool(source, 'resolveBefore', true),
    ...(readBool(source, 'pinned') ? { pinned: true } : {}),
  };
}

/** Rules.List() 的结果：没有 id 的条目无法操作，也不该显示。 */
export function parseRules(value: unknown): Rule[] {
  return (Array.isArray(value) ? value : []).map(parseRule).filter((rule) => rule.id !== '');
}

export function parseAppGroup(value: unknown): AppGroup {
  const source = asRecord(value);
  return {
    id: readString(source, 'id'),
    name: readString(source, 'name'),
    apps: readStringArray(source, 'apps'),
  };
}

export function parseAppGroups(value: unknown): AppGroup[] {
  return (Array.isArray(value) ? value : []).map(parseAppGroup).filter((group) => group.id !== '');
}

/** 预览里的规则还没有保存，id 只是临时标识，所以这里不按 id 过滤。 */
export function parseImportPreview(value: unknown): ImportPreview {
  const source = asRecord(value);
  const profile = isRecord(source.profile) ? parsePPXImportPreview(source.profile) : undefined;
  return {
    rules: readArray(source, 'rules').filter(isRecord).map(parseRule),
    warnings: readStringArray(source, 'warnings'),
    ...(profile === undefined ? {} : { profile }),
  };
}

function parsePPXSectionSummary(value: unknown): PPXSectionSummary {
  const source = asRecord(value);
  return {
    id: readString(source, 'id'),
    status: readString(source, 'status'),
    total: readNumber(source, 'total'),
    preserved: readNumber(source, 'preserved'),
    adapted: readNumber(source, 'adapted'),
    skipped: readNumber(source, 'skipped'),
    reasonCodes: readStringArray(source, 'reasonCodes'),
  };
}

function parsePPXPreviewItem(value: unknown): PPXPreviewItem {
  const source = asRecord(value);
  const reasonCode = readString(source, 'reasonCode');
  const hasAuth = readBool(source, 'hasAuth');
  const dependsOn = readStringArray(source, 'dependsOn');
  return {
    id: readString(source, 'id'),
    section: readString(source, 'section'),
    name: readString(source, 'name'),
    status: readString(source, 'status'),
    selected: readBool(source, 'selected'),
    ...(reasonCode === '' ? {} : { reasonCode }),
    summary: readString(source, 'summary'),
    ...(hasAuth ? { hasAuth } : {}),
    ...(dependsOn.length === 0 ? {} : { dependsOn }),
  };
}

function parsePPXImportSummary(value: unknown): PPXImportPreview['summary'] {
  const source = asRecord(value);
  return {
    total: readNumber(source, 'total'),
    preserved: readNumber(source, 'preserved'),
    adapted: readNumber(source, 'adapted'),
    skipped: readNumber(source, 'skipped'),
    importableNodes: readNumber(source, 'importableNodes'),
    importableChains: readNumber(source, 'importableChains'),
    importableRules: readNumber(source, 'importableRules'),
  };
}

function parsePPXImportPreview(value: unknown): PPXImportPreview {
  const source = asRecord(value);
  const token = readString(source, 'token');
  const version = readString(source, 'version');
  return {
    ...(token === '' ? {} : { token }),
    ...(version === '' ? {} : { version }),
    sections: readArray(source, 'sections').filter(isRecord).map(parsePPXSectionSummary),
    items: readArray(source, 'items').filter(isRecord).map(parsePPXPreviewItem),
    summary: parsePPXImportSummary(source.summary),
  };
}

export function parsePPXCommitResult(value: unknown): PPXCommitResult {
  const source = asRecord(value);
  return {
    addedNodes: readNumber(source, 'addedNodes'),
    addedChains: readNumber(source, 'addedChains'),
    addedRules: readNumber(source, 'addedRules'),
  };
}

/** stage 缺失时为空串；只有 stage === 'matched' 才能当作确定命中。 */
export function parseRuleTestResult(value: unknown): RuleTestResult {
  const source = asRecord(value);
  return {
    matchedRuleId: readString(source, 'matchedRuleId'),
    matchedRuleName: readString(source, 'matchedRuleName'),
    action: readString(source, 'action'),
    outboundTag: readString(source, 'outboundTag'),
    chain: readStringArray(source, 'chain'),
    stage: readString(source, 'stage'),
  };
}

function parseRuleSet(value: unknown): RuleSetInfo {
  const source = asRecord(value);
  const custom = readBool(source, 'custom');
  const autoUpdate = readBool(source, 'autoUpdate');
  const updateHours = readNumber(source, 'updateHours');
  return {
    id: readString(source, 'id'),
    name: readString(source, 'name'),
    url: readString(source, 'url'),
    updatedAt: readNumber(source, 'updatedAt'),
    sizeBytes: readNumber(source, 'sizeBytes'),
    status: readString(source, 'status', 'missing'),
    ...(custom ? { custom: true } : {}),
    ...(autoUpdate ? { autoUpdate: true } : {}),
    ...(updateHours > 0 ? { updateHours } : {}),
  };
}

export function parseRuleSets(value: unknown): RuleSetInfo[] {
  return (Array.isArray(value) ? value : []).map(parseRuleSet).filter((item) => item.id !== '');
}

export function parseCustomRuleSet(value: unknown): CustomRuleSet {
  const source = asRecord(value);
  const autoUpdate = readBool(source, 'autoUpdate');
  const updateHours = readNumber(source, 'updateHours');
  return {
    id: readString(source, 'id'),
    name: readString(source, 'name'),
    url: readString(source, 'url'),
    ...(autoUpdate ? { autoUpdate: true } : {}),
    ...(updateHours > 0 ? { updateHours } : {}),
  };
}

export function parseCustomRuleSets(value: unknown): CustomRuleSet[] {
  return (Array.isArray(value) ? value : []).map(parseCustomRuleSet).filter((item) => item.id !== '');
}

export function parseLazyPresetOptions(value: unknown): LazyPresetOptions {
  const source = asRecord(value);
  return {
    replaceExisting: readBool(source, 'replaceExisting', true),
    enableAds: readBool(source, 'enableAds', true),
    ...(typeof source.adMode === 'string' && source.adMode !== '' ? { adMode: parseAdMode(source.adMode) } : {}),
    enableAi: readBool(source, 'enableAi', true),
    createAiGroup: readBool(source, 'createAiGroup', false),
    enableAppleSteam: readBool(source, 'enableAppleSteam', true),
    enableCnSplit: readBool(source, 'enableCnSplit', true),
    enableSplitDns: readBool(source, 'enableSplitDns', true),
    enableFakeIpFilter: readBool(source, 'enableFakeIpFilter', true),
    intranetDns: readString(source, 'intranetDns'),
    intranetDomains: readStringArray(source, 'intranetDomains'),
  };
}

export function parseApplyPresetResult(value: unknown): ApplyPresetResult {
  const source = asRecord(value);
  return {
    ruleCount: readNumber(source, 'ruleCount'),
    ruleSetCount: readNumber(source, 'ruleSetCount'),
    appGroupCount: readNumber(source, 'appGroupCount'),
    dnsRuleCount: readNumber(source, 'dnsRuleCount'),
    missingRuleSets: readStringArray(source, 'missingRuleSets'),
  };
}

export function parsePackExportReview(value: unknown): PackExportReview {
  const s = asRecord(value);
  if (typeof s.revision !== 'string' || !s.revision || !Array.isArray(s.ruleSets) || !Array.isArray(s.probeGroups)) {
    throw new Error('无法校验配置包导出范围');
  }
  return {
    revision: s.revision,
    ruleSets: s.ruleSets.map((item: unknown) => {
      const row = asRecord(item);
      if (!readString(row, 'id')) throw new Error('配置包导出范围无效');
      return { id: readString(row, 'id'), routeRules: readNumber(row, 'routeRules'), dnsRules: readNumber(row, 'dnsRules') };
    }),
    probeGroups: readStringArray(s, 'probeGroups'),
  };
}

export function parsePackPreview(value: unknown): PackPreview {
  const source = asRecord(value);
  const description = readString(source, 'description');
  const warnings = readStringArray(source, 'warnings').filter((item) => item !== '');
  return {
    name: readString(source, 'name'),
    ...(description === '' ? {} : { description }),
    ruleSetCount: readNumber(source, 'ruleSetCount'),
    appGroupCount: readNumber(source, 'appGroupCount'),
    preRuleCount: readNumber(source, 'preRuleCount'),
    postRuleCount: readNumber(source, 'postRuleCount'),
    groupCount: readNumber(source, 'groupCount'),
    hostCount: readNumber(source, 'hostCount'),
    dnsServerCount: readNumber(source, 'dnsServerCount'),
    dnsRuleCount: readNumber(source, 'dnsRuleCount'),
    ...(warnings.length > 0 ? { warnings } : {}),
  };
}

export function parsePackImportResult(value: unknown): PackImportResult {
  const source = asRecord(value);
  return {
    addedRules: readNumber(source, 'addedRules'),
    addedRuleSets: readNumber(source, 'addedRuleSets'),
    addedAppGroups: readNumber(source, 'addedAppGroups'),
    addedGroups: readNumber(source, 'addedGroups'),
    addedHosts: readNumber(source, 'addedHosts'),
    addedDnsServers: readNumber(source, 'addedDnsServers'),
    addedDnsRules: readNumber(source, 'addedDnsRules'),
  };
}
