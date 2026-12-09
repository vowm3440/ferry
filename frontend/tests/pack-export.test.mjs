import test from 'node:test';
import assert from 'node:assert/strict';
import { createDemoRules } from '../src/lib/api/demo-rules.ts';
import { DemoWorld } from '../src/lib/api/demo-world.ts';
import { demoPackAPI } from '../src/lib/api/demo-pack.ts';
import { parsePackExportReview } from '../src/lib/api/parse-rules.ts';

test('sharing a demo pack requires explicit private URL choices and removes entire dependent rules', async () => {
  const secret = 'demo-private-marker';
  const sets = [{ id: 'private', name: 'Office', url: 'https://example.org/office.srs?credential=' + secret }];
  const hosts = ['ruleset:private', 'office.example'];
  const world = { groups: [], settings: { dns: { hosts: [], servers: [], rules: [{ id: 'dns', domains: hosts }] } } };
  const api = demoPackAPI(world, () => ({ sets, groups: [], rules: [{ id: 'route', hosts, enabled: false }] }));
  await assert.rejects(api.rulesExportPack('pack', ''));
  const info = parsePackExportReview(await api.rulesPreviewPackExport());
  assert.deepEqual(info.ruleSets, [{ id: 'private', routeRules: 1, dnsRules: 1 }]);
  assert.ok(!JSON.stringify(info).includes(secret));
  for (const replacement of ['', 'https://public.example/new.srs']) {
    const result = await api.rulesExportPackWithOptions('pack', '', { revision: info.revision, ruleSetURLs: { private: replacement } });
    const parsed = JSON.parse(result);
    assert.ok(!result.includes(secret));
    assert.equal(parsed.preRules.length, replacement ? 1 : 0);
    assert.equal(parsed.dnsRules.length, replacement ? 1 : 0);
    assert.equal(parsed.ruleSets.length, replacement ? 1 : 0);
    assert.equal(sets[0].url.includes(secret), true);
  }
  sets[0].url += '2';
  await assert.rejects(api.rulesExportPackWithOptions('pack', '', { revision: info.revision, ruleSetURLs: { private: '' } }));
});

test('demo import keeps private sets locally and re-exports a self-contained v1 pack', async () => {
  const api = createDemoRules(new DemoWorld());
  const rule = { id: 'office-rule', name: 'Office', enabled: false, apps: [], hosts: ['ruleset:office'], ports: [], network: 'any', action: 'block' };
  const doc = { format: 'ferry-pack-v1', name: 'Personal', ruleSets: [{ id: 'office', name: 'Office', url: 'https://cdn.example/a.srs?access=test-only' }],
    preRules: [rule], dnsRules: [{ id: 'split', name: 'Split', enabled: false, domains: ['ruleset:office'], server: 'remote' }] };
  await api.rulesImportPack(JSON.stringify(doc), 'prepend');
  const preview = await api.rulesPreviewPackExport();
  assert.deepEqual(preview.ruleSets, [{ id: 'office', routeRules: 1, dnsRules: 1 }]);
  const shared = await api.rulesExportPackWithOptions('Share', '', { revision: preview.revision, ruleSetURLs: { office: 'https://cdn.example/public.srs' } });
  const dest = createDemoRules(new DemoWorld());
  await dest.rulesImportPack(shared, 'prepend');
  assert.equal((await dest.rulesPreviewPackExport()).ruleSets.length, 0);
  assert.equal(JSON.parse(await dest.rulesExportPack('Shared', '')).ruleSets[0].url, 'https://cdn.example/public.srs');
});

test('fresh demo receivers preserve unique rule IDs and project absent sender targets onto the default selector', async () => {
  const api = createDemoRules(new DemoWorld());
  const doc = { format: 'ferry-pack-v1', name: 'Public set', ruleSets: [{ id: 'office', name: 'Office', url: 'https://cdn.example/public.srs' }],
    preRules: [{ id: 'office-route', name: 'Office', enabled: true, action: 'proxy', network: 'any', hosts: ['ruleset:office'], targetId: 'sender-only' }] };
  await api.rulesImportPack(JSON.stringify(doc), 'prepend');
  const imported = (await api.rulesList()).find((r) => r.id === 'office-route');
  assert.equal(imported?.targetId, 'proxy');
});

test('demo replacement rejects reserved IPv6 blocks just like the desktop exporter', async () => {
  const sets = [{ id: 'private', name: 'Office', url: 'https://example.org/a.srs?q=1' }];
  const api = demoPackAPI({ groups: [], settings: { dns: { rules: [] } } }, () => ({ sets, groups: [], rules: [] }));
  const { revision } = await api.rulesPreviewPackExport();
  for (const host of ['[3fff::1]', '[2001:100::1]', '[2001:db8::2]', '[::ffff:127.0.0.1]']) {
    await assert.rejects(api.rulesExportPackWithOptions('share', '', { revision, ruleSetURLs: { private: 'https://' + host + '/a.srs' } }));
  }
});
