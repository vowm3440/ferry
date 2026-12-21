import type { PPXCommitResult, PPXPreviewItem } from './api';

export interface PPXDependencyConflict {
  readonly item: PPXPreviewItem;
  readonly missingIDs: readonly string[];
}

const REASONS: ReadonlyMap<string, readonly [string, string]> = new Map([
  ['unsupported_protocol', ['不支持的代理协议', 'Unsupported proxy protocol']],
  ['unsupported_auth', ['不支持的认证方式或加密密码', 'Unsupported authentication or encrypted password']],
  ['private_proxy_endpoint', ['代理地址为非公网地址', 'Proxy endpoint is not public']],
  ['invalid_proxy_endpoint', ['代理地址或端口无效', 'Invalid proxy address or port']],
  ['unsupported_chain_type', ['不支持的代理链类型', 'Unsupported proxy chain type']],
  ['chain_too_deep', ['代理链跳数超过限制', 'Proxy chain exceeds the hop limit']],
  ['chain_cycle_or_missing_hop', ['代理链存在循环或缺失节点', 'Proxy chain contains a cycle or missing hop']],
  ['unresolved_action_target', ['无法解析规则动作目标', 'Unresolved rule action target']],
  ['unsupported_rule_semantics', ['不支持的规则语义', 'Unsupported rule semantics']],
  ['catch_all_adapted', ['兜底规则已适配', 'Catch-all rule adapted']],
  ['system_option_skipped', ['系统选项已跳过', 'System option skipped']],
  ['comment_ignored', ['注释已忽略', 'Comment ignored']],
]);

/** 固定原因码文案，与 Svelte 当前 locale 解耦，供纯函数测试和视图调用。 */
export function ppxReasonText(code: string | undefined, language: 'zh' | 'en'): string {
  if (code === undefined || code === '') return '';
  const text = REASONS.get(code);
  return text === undefined ? code : text[language === 'en' ? 1 : 0];
}

/** 仅允许后端初始标记可选、且状态和区段都可提交的项目参与选择。 */
export function isPPXItemSelectable(item: PPXPreviewItem): boolean {
  return item.selected === true
    && (item.status === 'preserved' || item.status === 'adapted')
    && (item.section === 'proxy' || item.section === 'chain' || item.section === 'rule');
}

export function initialPPXSelectedIDs(items: readonly PPXPreviewItem[]): string[] {
  const selected: string[] = [];
  const seen = new Set<string>();
  for (const item of items) {
    if (!isPPXItemSelectable(item) || item.id === '' || seen.has(item.id)) continue;
    seen.add(item.id);
    selected.push(item.id);
  }
  return selected;
}

export interface PPXSelectionCount {
  readonly nodes: number;
  readonly chains: number;
  readonly rules: number;
}

/** 节点计数包含已选代理链实际展开的每一跳，和后端提交结果同口径。 */
export function countPPXSelection(items: readonly PPXPreviewItem[], selectedIDs: readonly string[]): PPXSelectionCount {
  const selected = new Set(selectedIDs);
  let nodes = 0;
  let chains = 0;
  let rules = 0;
  for (const item of items) {
    if (!selected.has(item.id) || !isPPXItemSelectable(item)) continue;
    if (item.section === 'proxy') nodes += 1;
    else if (item.section === 'chain') {
      chains += 1;
      nodes += item.dependsOn?.length ?? 0;
    } else if (item.section === 'rule') rules += 1;
  }
  return { nodes, chains, rules };
}

/** 不自动级联修改选择；逐项指出哪些已选对象缺少依赖。 */
export function detectPPXDependencyConflicts(
  items: readonly PPXPreviewItem[],
  selectedIDs: readonly string[],
): PPXDependencyConflict[] {
  const selected = new Set(selectedIDs);
  const selectable = new Set(items.filter(isPPXItemSelectable).map((item) => item.id));
  const conflicts: PPXDependencyConflict[] = [];
  for (const item of items) {
    if (!selected.has(item.id) || !isPPXItemSelectable(item) || item.dependsOn === undefined) continue;
    const missingIDs = [...new Set(item.dependsOn.filter((id) => !selected.has(id) || !selectable.has(id)))];
    if (missingIDs.length > 0) conflicts.push({ item, missingIDs });
  }
  return conflicts;
}

function plural(count: number, singular: string, pluralForm = `${singular}s`): string {
  return count === 1 ? singular : pluralForm;
}

export function ppxCommitText(result: PPXCommitResult, language: 'zh' | 'en'): string {
  if (language === 'zh') return `已导入 ${result.addedNodes} 个节点、${result.addedChains} 条代理链、${result.addedRules} 条规则`;
  return `Imported ${result.addedNodes} ${plural(result.addedNodes, 'node')}, ${result.addedChains} ${plural(result.addedChains, 'chain')}, ${result.addedRules} ${plural(result.addedRules, 'rule')}`;
}
