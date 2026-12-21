import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createDemoRules } from '../src/lib/api/demo-rules.ts';
import { DemoWorld } from '../src/lib/api/demo-world.ts';
import { parseImportPreview, parsePPXCommitResult } from '../src/lib/api/parse-rules.ts';
import { METHODS } from '../src/lib/api/wails.ts';

const PROFILE = {
  token: 'token-1', version: '101',
  sections: [{ id: 'proxies', status: 'partial', total: 2, preserved: 1, adapted: 1, skipped: 0, reasonCodes: [] }],
  items: [{ id: 'proxy:100', section: 'proxy', name: 'Office', status: 'preserved', selected: true, summary: 'SOCKS5 proxy.example.invalid:1080', hasAuth: true }],
  summary: { total: 2, preserved: 1, adapted: 1, skipped: 0, importableNodes: 1, importableChains: 0, importableRules: 0 },
};

test('PPX preview parsing keeps only DTO fields and omits credentials or unknown data', () => {
  const preview = parseImportPreview({ rules: [], warnings: ['Skipped one unsupported entry', 4],
    profile: { ...PROFILE, password: 'must-not-leak', items: [{ ...PROFILE.items[0], username: 'secret', extra: true }] }, extra: 'ignored' });
  assert.deepEqual(preview, { rules: [], warnings: ['Skipped one unsupported entry'], profile: PROFILE });
  assert.equal(JSON.stringify(preview).includes('secret'), false);
  assert.deepEqual(parseImportPreview({ rules: [], warnings: [], profile: null }), { rules: [], warnings: [] });
  assert.deepEqual(parsePPXCommitResult({ addedNodes: 2, addedChains: 1, addedRules: 3, extra: true }), { addedNodes: 2, addedChains: 1, addedRules: 3 });
  assert.deepEqual(parsePPXCommitResult(null), { addedNodes: 0, addedChains: 0, addedRules: 0 });
});

test('Wails exposes PPX commit with the app Rules service name', () => {
  assert.equal(METHODS.rulesCommitPPXImport, 'ferry/internal/app.Rules.CommitPPXImport');
});

test('demo PPX import returns a redacted dependency preview and commits atomically once', async () => {
  const world = new DemoWorld();
  const api = createDemoRules(world);
  const secret = 'ppx-demo-secret-marker';
  const preview = await api.rulesImport('ppx', `<Profile><Password>${secret}</Password></Profile>`);
  assert.deepEqual(preview.rules, []);
  assert.ok(preview.profile);
  assert.equal(preview.profile.items.some((item) => item.id === 'proxy:100' && item.hasAuth), true);
  assert.equal(preview.profile.items.some((item) => item.id === 'proxy:101' && item.status === 'adapted'), true);
  assert.equal(preview.profile.items.some((item) => item.id === 'chain:200' && item.dependsOn.includes('proxy:100')), true);
  assert.equal(preview.profile.items.some((item) => item.id === 'rule:1' && item.dependsOn.includes('chain:200')), true);
  assert.equal(preview.profile.items.some((item) => item.status === 'skipped' && item.reasonCode === 'unsupported_protocol'), true);
  assert.equal(preview.profile.items.some((item) => item.status === 'skipped' && item.reasonCode === 'unsupported_chain_type'), true);
  assert.equal(preview.profile.items.some((item) => item.section === 'option' && item.reasonCode === 'system_option_skipped'), true);
  assert.deepEqual(preview.profile.summary, { total: 7, preserved: 2, adapted: 2, skipped: 3, importableNodes: 4, importableChains: 1, importableRules: 1 });
  assert.equal(JSON.stringify(preview).includes(secret), false);

  const selected = preview.profile.items.filter((item) => item.selected).map((item) => item.id);
  const nodesBefore = world.nodes.length;
  const rulesBefore = await api.rulesList();
  await assert.rejects(api.rulesCommitPPXImport(preview.profile.token, selected.filter((id) => id !== 'proxy:100')));
  assert.equal(world.nodes.length, nodesBefore);
  assert.deepEqual(await api.rulesList(), rulesBefore);
  assert.deepEqual(await api.rulesCommitPPXImport(preview.profile.token, selected), { addedNodes: 4, addedChains: 1, addedRules: 1 });
  assert.equal(world.nodes.length, nodesBefore + 4);
  assert.ok(world.nodes.some((node) => node.server === 'proxy-100.demo.invalid'));
  assert.ok(world.nodes.some((node) => node.server === 'proxy-101.demo.invalid'));
  const importedRule = (await api.rulesList()).find((rule) => rule.name === 'Imported application route');
  assert.ok(importedRule);
  assert.equal(world.nodes.some((node) => node.id === importedRule.targetId), true);
  assert.equal(world.nodes.find((node) => node.id === importedRule.targetId)?.detour !== undefined, true);
  await assert.rejects(api.rulesCommitPPXImport(preview.profile.token, selected));
  assert.equal(world.nodes.length, nodesBefore + 4);
});
