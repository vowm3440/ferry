import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  countPPXSelection,
  detectPPXDependencyConflicts,
  initialPPXSelectedIDs,
  isPPXItemSelectable,
  ppxCommitText,
  ppxReasonText,
} from '../src/lib/ppx-view.ts';

const item = (id, section, extra = {}) => Object.freeze({
  id, section, name: id, status: 'preserved', selected: true, summary: 'Redacted preview', ...extra,
});
const proxy = item('proxy:1', 'proxy', { hasAuth: true });
const chain = item('chain:1', 'chain', { status: 'adapted', dependsOn: Object.freeze(['proxy:1']) });
const rule = item('rule:1', 'rule', { dependsOn: Object.freeze(['chain:1']) });
const directRule = item('rule:2', 'rule');
const skipped = item('proxy:2', 'proxy', { status: 'skipped', selected: false, reasonCode: 'unsupported_auth' });
const disabled = item('proxy:3', 'proxy', { selected: false });
const option = item('option:1', 'option', { status: 'skipped', selected: false });
const items = Object.freeze([proxy, chain, rule, directRule, skipped, disabled, option]);

const reasons = [
  ['unsupported_protocol', '不支持的代理协议', 'Unsupported proxy protocol'],
  ['unsupported_auth', '不支持的认证方式或加密密码', 'Unsupported authentication or encrypted password'],
  ['private_proxy_endpoint', '代理地址为非公网地址', 'Proxy endpoint is not public'],
  ['invalid_proxy_endpoint', '代理地址或端口无效', 'Invalid proxy address or port'],
  ['unsupported_chain_type', '不支持的代理链类型', 'Unsupported proxy chain type'],
  ['chain_too_deep', '代理链跳数超过限制', 'Proxy chain exceeds the hop limit'],
  ['chain_cycle_or_missing_hop', '代理链存在循环或缺失节点', 'Proxy chain contains a cycle or missing hop'],
  ['unresolved_action_target', '无法解析规则动作目标', 'Unresolved rule action target'],
  ['unsupported_rule_semantics', '不支持的规则语义', 'Unsupported rule semantics'],
  ['catch_all_adapted', '兜底规则已适配', 'Catch-all rule adapted'],
  ['system_option_skipped', '系统选项已跳过', 'System option skipped'],
  ['comment_ignored', '注释已忽略', 'Comment ignored'],
];

for (const [code, zh, en] of reasons) {
  test(`ppxReasonText translates ${code} without depending on Svelte state`, () => {
    assert.equal(ppxReasonText(code, 'zh'), zh);
    assert.equal(ppxReasonText(code, 'en'), en);
  });
}

test('ppxReasonText preserves unknown codes and omits absent reasons', () => {
  assert.equal(ppxReasonText('future_reason', 'en'), 'future_reason');
  assert.equal(ppxReasonText('constructor', 'zh'), 'constructor');
  assert.equal(ppxReasonText(undefined, 'zh'), '');
  assert.equal(ppxReasonText('', 'en'), '');
});

test('initialPPXSelectedIDs allows only backend-selected importable entries', () => {
  const unsafeSkipped = item('skipped:true', 'proxy', { status: 'skipped' });
  const unsafeOption = item('option:true', 'option');
  const unknownStatus = item('unknown:status', 'proxy', { status: 'future-status' });
  const unknownSection = item('unknown:section', 'future-section');
  assert.deepEqual(initialPPXSelectedIDs([...items, unsafeSkipped, unsafeOption, unknownStatus, unknownSection]), [
    'proxy:1', 'chain:1', 'rule:1', 'rule:2',
  ]);
  assert.equal(isPPXItemSelectable(proxy), true);
  assert.equal(isPPXItemSelectable(chain), true);
  for (const entry of [skipped, disabled, option, unsafeSkipped, unsafeOption, unknownStatus, unknownSection]) {
    assert.equal(isPPXItemSelectable(entry), false, entry.id);
  }
});

test('countPPXSelection counts chain hops as nodes and ignores ineligible or repeated IDs', () => {
  const selected = Object.freeze(['rule:2', 'rule:1', 'chain:1', 'proxy:1', 'proxy:1', 'proxy:2', 'proxy:3', 'option:1', 'missing']);
  assert.deepEqual(countPPXSelection(items, selected), { nodes: 2, chains: 1, rules: 2 });
  assert.deepEqual(countPPXSelection(items, []), { nodes: 0, chains: 0, rules: 0 });
  assert.equal(proxy.selected, true);
  assert.equal(skipped.selected, false);
});

test('detectPPXDependencyConflicts returns the selected chain and its missing proxy', () => {
  const result = detectPPXDependencyConflicts(items, Object.freeze(['chain:1', 'rule:1']));
  assert.deepEqual(result, [{ item: chain, missingIDs: ['proxy:1'] }]);
  assert.equal(result[0].item, chain);
  assert.deepEqual(chain.dependsOn, ['proxy:1']);
});

test('detectPPXDependencyConflicts reports a rule whose chain was deselected, without dropping it', () => {
  const selected = Object.freeze(['proxy:1', 'rule:1', 'rule:2']);
  assert.deepEqual(detectPPXDependencyConflicts(items, selected), [{ item: rule, missingIDs: ['chain:1'] }]);
  assert.deepEqual(selected, ['proxy:1', 'rule:1', 'rule:2']);
});

test('detectPPXDependencyConflicts reports every affected entry in preview order', () => {
  assert.deepEqual(detectPPXDependencyConflicts(items, ['rule:1', 'chain:1']), [{ item: chain, missingIDs: ['proxy:1'] }]);
  const missingRule = item('rule:missing', 'rule', { dependsOn: ['gone', 'proxy:2', 'proxy:3', 'gone'] });
  assert.deepEqual(detectPPXDependencyConflicts([...items, missingRule], ['rule:missing', 'chain:1', 'proxy:2', 'proxy:3']), [
    { item: chain, missingIDs: ['proxy:1'] },
    { item: missingRule, missingIDs: ['gone', 'proxy:2', 'proxy:3'] },
  ]);
});

test('detectPPXDependencyConflicts ignores unselected entries and accepts complete dependencies', () => {
  assert.deepEqual(detectPPXDependencyConflicts(items, ['proxy:1', 'chain:1', 'rule:1', 'rule:2']), []);
  assert.deepEqual(detectPPXDependencyConflicts(items, ['proxy:1', 'rule:2']), []);
  assert.deepEqual(detectPPXDependencyConflicts(items, []), []);
});

test('ppxCommitText reports all three committed counts in either language, including zero', () => {
  assert.equal(ppxCommitText({ addedNodes: 2, addedChains: 1, addedRules: 3 }, 'zh'), '已导入 2 个节点、1 条代理链、3 条规则');
  assert.equal(ppxCommitText({ addedNodes: 2, addedChains: 1, addedRules: 3 }, 'en'), 'Imported 2 nodes, 1 chain, 3 rules');
  assert.equal(ppxCommitText({ addedNodes: 0, addedChains: 0, addedRules: 1 }, 'zh'), '已导入 0 个节点、0 条代理链、1 条规则');
});
