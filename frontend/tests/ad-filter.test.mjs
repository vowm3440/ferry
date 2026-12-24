import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parseAdFilteringConfig, parseAdFilterSnapshot, parseAdListImportPreview, parseAdListImportCommitResult } from '../src/lib/api/parse-adfilter.ts';
import { adCategoriesForMode, normalizeAdDomain, validAdDomain } from '../src/lib/ad-filter.ts';
import { parseLazyPresetOptions } from '../src/lib/api/parse-rules.ts';
import { createDemoBackend } from '../src/lib/api/demo.ts';
import { METHODS } from '../src/lib/api/wails.ts';

test('ad-filter parsers default safely and preserve explicit empty category selections', () => {
  const empty = { mode: 'off', categories: [], allowDomains: [], customBlockDomains: [], customLists: [] };
  assert.deepEqual(parseAdFilteringConfig(null), empty);
  assert.deepEqual(parseAdFilteringConfig({ mode: 'optimal' }).categories, ['ads', 'privacy', 'malware']);
  assert.deepEqual(parseAdFilteringConfig({ mode: 'optimal', categories: [] }).categories, []);
  assert.equal(parseAdFilteringConfig({ mode: 'invalid' }).mode, 'off');
  assert.deepEqual(parseAdFilteringConfig({ allowDomains: ['safe.example', 4], customLists: null }).allowDomains, ['safe.example']);
  const snapshot = parseAdFilterSnapshot({ mode: 'basic', dnsBlocked: 3, routeBlocked: 2, totalBlocked: 5, recent: [{ time: '2026-12-24T00:00:00Z', domain: 'ads.example', layer: 'dns', category: 'ads' }], topDomains: [{ domain: 'ads.example', count: 5, lastSeen: '2026-12-24T00:00:00Z', lastLayer: 'dns' }] });
  assert.equal(snapshot.totalBlocked, 5);
  assert.equal(snapshot.recent[0].domain, 'ads.example');
  assert.equal(snapshot.topDomains[0].count, 5);
  assert.equal(parseAdFilterSnapshot({ dnsBlocked: -2 }).dnsBlocked, 0);
  assert.deepEqual(parseAdListImportPreview(null), { blockImported: 0, allowImported: 0, ignored: 0, rejected: 0, samples: [], blockDomains: [], allowDomains: [] });
  assert.deepEqual(parseAdListImportCommitResult({ blockImported: 3, allowImported: 2, token: 'secret' }), { blockImported: 3, allowImported: 2 });
});

test('ad modes and lazy presets retain the selected mode', () => {
  assert.deepEqual(adCategoriesForMode('off'), []);
  assert.deepEqual(adCategoriesForMode('basic'), ['ads']);
  assert.deepEqual(adCategoriesForMode('complete'), ['ads', 'privacy', 'malware', 'annoyances', 'cn']);
  assert.equal(normalizeAdDomain(' ADS.Example. '), 'ads.example');
  assert.equal(validAdDomain('ads.example'), true);
  assert.equal(validAdDomain('192.0.2.10'), false);
  assert.equal(parseLazyPresetOptions({ adMode: 'complete' }).adMode, 'complete');
  assert.equal(METHODS.coreAdFilterSnapshot, 'ferry/internal/app.Core.AdFilterSnapshot');
  assert.equal(METHODS.rulesGetAdFiltering, 'ferry/internal/app.Rules.GetAdFiltering');
  assert.equal(METHODS.rulesPreviewAdList, 'ferry/internal/app.Rules.PreviewAdList');
});

test('Demo ad config, allowlist and text import use the same transaction contract', async () => {
  const backend = createDemoBackend();
  // No listeners are registered: Demo stays stopped and owns no timer.
  assert.equal((await backend.rulesGetAdFiltering()).mode, 'off');
  const input = { mode: 'optimal', categories: [], allowDomains: ['Old.Example.'], customBlockDomains: ['old-block.example'], customLists: [{ id: 'my-ads', name: 'My ads', url: 'https://example.com/ads.txt', enabled: true }] };
  const saved = await backend.rulesSaveAdFiltering(input);
  assert.deepEqual(saved.categories, []);
  assert.deepEqual(saved.allowDomains, ['old.example']);
  saved.customLists[0].name = 'changed';
  assert.equal((await backend.rulesGetAdFiltering()).customLists[0].name, 'My ads');
  await backend.rulesAllowAdDomain('SAFE.Example.');
  await backend.rulesAllowAdDomain('safe.example');
  assert.deepEqual((await backend.rulesGetAdFiltering()).allowDomains, ['old.example', 'safe.example']);
  await backend.rulesRemoveAllowAdDomain('SAFE.Example.');
  const text = '! Title\n||ads.example^\n@@||safe.ads.example^$document\n0.0.0.0 host.example\n##.banner\n||path.example/file.js\nbad input';
  const preview = await backend.rulesPreviewAdList(text);
  assert.deepEqual([preview.blockImported, preview.allowImported, preview.ignored, preview.rejected], [2, 1, 2, 1]);
  assert.deepEqual(preview.blockDomains, ['ads.example', 'host.example']);
  assert.equal((await backend.rulesGetAdFiltering()).customBlockDomains.length, 1);
  assert.deepEqual(await backend.rulesImportAdList(text, false), { blockImported: 2, allowImported: 1 });
  assert.deepEqual((await backend.rulesGetAdFiltering()).customBlockDomains, ['old-block.example', 'ads.example', 'host.example']);
  await backend.rulesImportAdList(text, true);
  assert.deepEqual((await backend.rulesGetAdFiltering()).allowDomains, ['safe.ads.example']);
  await assert.rejects(backend.rulesAllowAdDomain('127.0.0.1'));
  await assert.rejects(backend.rulesSaveAdFiltering({ ...input, customLists: [{ ...input.customLists[0], url: 'http://example.com/ads.txt' }] }));
  assert.deepEqual((await backend.coreAdFilterSnapshot()).categories, []);
  assert.equal((await backend.coreAdFilterSnapshot()).totalBlocked, 0);
});
