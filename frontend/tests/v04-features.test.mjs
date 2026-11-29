import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parseNodeList, parseSettings } from '../src/lib/api/parse.ts';
import { parseBackupInfo, parseExcludePresets, parseSceneStatus, parseVirtualAdapters } from '../src/lib/api/parse-inspect.ts';
import { validDetourCandidates } from '../src/lib/nodes-view.ts';
import { usageView } from '../src/lib/sub-usage.ts';

test('validDetourCandidates：过滤自身、直接环与通过分组形成的间接环', () => {
  const list = {
    groups: [
      { id: 'g1', name: 'G1', type: 'select', members: ['n1'], testUrl: '', intervalMin: 0 },
      { id: 'g2', name: 'G2', type: 'select', members: ['n2'], testUrl: '', intervalMin: 0 },
    ],
    nodes: [
      { id: 'n1', tag: 'Relay', name: 'Relay', groupId: 'g1', type: 'socks', server: '1.1.1.1', port: 1080, latencyMs: -1, latencyStatus: 'idle', selected: false, favorite: false },
      { id: 'n2', tag: 'Exit', name: 'Exit', groupId: 'g2', type: 'http', server: '2.2.2.2', port: 8080, detour: 'n1', detourName: 'Relay', latencyMs: -1, latencyStatus: 'idle', selected: false, favorite: false },
      { id: 'n3', tag: 'Free', name: 'Free', groupId: '', type: 'socks', server: '3.3.3.3', port: 1080, latencyMs: -1, latencyStatus: 'idle', selected: false, favorite: false },
    ],
  };

  // For n1: n1 (self), n2 (n2->n1 cycle), g1 (contains n1), g2 (contains n2->n1) must all be filtered out!
  const forN1 = validDetourCandidates(list, 'n1');
  assert.deepEqual(forN1.nodes.map((n) => n.id), ['n3']);
  assert.deepEqual(forN1.groups.map((g) => g.id), []);

  // For n3: all other nodes and groups are valid!
  const forN3 = validDetourCandidates(list, 'n3');
  assert.deepEqual(forN3.nodes.map((n) => n.id), ['n1', 'n2']);
  assert.deepEqual(forN3.groups.map((g) => g.id), ['g1', 'g2']);
});

test('parseNodeList / parseSettings / parseSceneStatus 解析 v0.4.0 新字段', () => {
  const nl = parseNodeList({
    nodes: [{ id: 'n2', tag: 'Exit', name: 'Exit', detour: 'n1', detourName: 'Relay', type: 'socks', server: '1.2.3.4', port: 1080 }],
    groups: [],
  });
  assert.equal(nl.nodes[0].detour, 'n1');
  assert.equal(nl.nodes[0].detourName, 'Relay');

  const st = parseSettings({
    extraInbounds: [{ id: 'jp', name: 'JP', port: 7891, allowLan: true, target: 'n2', enabled: true }],
    autoSceneEnabled: true,
    scenes: [{ id: 'sc1', name: 'Office', enabled: true, ssids: ['Corp-*'], subnets: ['10.20.0.0/16'], gateways: ['10.20.0.1'], proxyMode: 'direct', enableIntranetDns: true }],
  });
  assert.equal(st.extraInbounds.length, 1);
  assert.equal(st.extraInbounds[0].port, 7891);
  assert.equal(st.autoSceneEnabled, true);
  assert.equal(st.scenes.length, 1);
  assert.equal(st.scenes[0].enableIntranetDns, true);

  assert.deepEqual(parseBackupInfo({ format: 'portable' }), { format: 'portable' });
  const adapters = parseVirtualAdapters([{ name: 'vEthernet (WSL)', description: 'Hyper-V', category: 'WSL', cidrs: ['172.28.0.0/20'] }]);
  assert.equal(adapters.length, 1);
  assert.equal(adapters[0].category, 'WSL');

  const presets = parseExcludePresets([{ id: 'docker', name: 'Docker', nameEn: 'Docker', cidrs: ['172.17.0.0/16'] }]);
  assert.equal(presets[0].id, 'docker');

  const scene = parseSceneStatus({
    autoEnabled: true,
    paused: false,
    manualOverride: true,
    activeSceneId: 'sc1',
    activeSceneName: 'Office',
    network: { ssid: 'Corp-5G', subnets: ['10.20.0.0/16'], gateways: ['10.20.0.1'], hash: 'abc' },
  });
  assert.equal(scene.activeSceneName, 'Office');
  assert.equal(scene.manualOverride, true);
  assert.equal(scene.network.ssid, 'Corp-5G');

  const remainOnly = usageView(0, 0, 50 * 1024 ** 3);
  assert.equal(remainOnly.empty, false);
  assert.equal(remainOnly.hasTotal, false);
  assert.equal(remainOnly.remainingText, '50.0 GB');
});
