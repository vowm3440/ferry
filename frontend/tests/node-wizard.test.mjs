import assert from 'node:assert/strict';
import { test } from 'node:test';
import { buildWizardJson, createWizard, parseWizardJson, OMHY_OBFS, CONGESTIONS } from '../src/lib/node-wizard.ts';
import { setCurrentLocale } from '../src/lib/i18n/locale.ts';

const obfsPassword = '1234567890abcdef'.repeat(2);
const base = { proto: 'hysteria2', server: ' edge.example ', secret: ' secret ' };
const build = (fields) => JSON.parse(buildWizardJson({ ...createWizard(), ...base, ...fields }));
const omhy = (fields) => build({ proto: 'oh-my-hysteria', ...fields });

test('HY2 and OMHY independently roundtrip Chrome parrot and path MTU controls', () => {
  for (const builder of [build, omhy]) {
    for (const [disableChromeParrot, disablePathMtuDiscovery] of [[true, false], [false, true], [true, true]]) {
      const json = builder({ disableChromeParrot, disablePathMtuDiscovery, serverPorts: '50000-60000', obfs: 'gecko', obfsPassword });
      assert.equal(json.disable_chrome_parrot, disableChromeParrot || undefined);
      assert.equal(json.disable_path_mtu_discovery, disablePathMtuDiscovery || undefined);
      const parsed = parseWizardJson(JSON.stringify(json));
      assert.equal(parsed.disableChromeParrot, disableChromeParrot);
      assert.equal(parsed.disablePathMtuDiscovery, disablePathMtuDiscovery);
      assert.deepEqual(JSON.parse(buildWizardJson(parsed)), json);
      if (json.type === 'hysteria2') assert.equal(parseWizardJson(JSON.stringify({ ...json, fast_open: true })), null);
      else assert.equal(parseWizardJson(JSON.stringify({ ...json, fast_open: true })).fastOpen, true);
      assert.equal(parseWizardJson(JSON.stringify({ ...json, tls: { ...json.tls, ech: 'AAAA' } })), null);
      assert.equal(parseWizardJson(JSON.stringify({ ...json, disable_chrome_parrot: 'true' })), null);
    }
  }
  const socks = build({ proto: 'socks', disableChromeParrot: true, disablePathMtuDiscovery: true });
  assert.equal(socks.disable_chrome_parrot, undefined);
  assert.equal(socks.disable_path_mtu_discovery, undefined);
});

test('all protocols reject missing, truncated and out-of-range ports without a hopping list', () => {
  for (const proto of ['vless', 'trojan', 'shadowsocks', 'socks', 'http', 'hysteria2', 'oh-my-hysteria']) {
    for (const portText of ['', '0', '-1', '65536', '1.5', '443abc', '1e3', '0x10']) {
      assert.throws(() => build({ proto, portText }), /端口/);
    }
    assert.equal(build({ proto, portText: ' 65535 ' }).server_port, 65535);
  }
  assert.throws(() => build({ proto: 'socks', portText: '', serverPorts: '443' }), /端口/);
  setCurrentLocale('en-US');
  try { assert.throws(() => build({ portText: '0' }), /port/i); }
  finally { setCurrentLocale('zh-CN'); }
});

test('editing the native hopping sample preserves its authority port and ALPN', () => {
  const sample = {
    type: 'hysteria2', server: 'edge.example', password: 'secret', server_port: 57043, server_ports: ['50000:60000'],
    tls: { enabled: true, alpn: ['h3'], server_name: 'edge.example' },
    disable_path_mtu_discovery: true, disable_chrome_parrot: false,
  };
  const wizard = parseWizardJson(JSON.stringify(sample));
  assert.ok(wizard);
  assert.deepEqual(JSON.parse(buildWizardJson(wizard)), sample);
  wizard.disableChromeParrot = true;
  assert.deepEqual(JSON.parse(buildWizardJson(wizard)), { ...sample, disable_chrome_parrot: true });
  wizard.serverPorts = '';
  const fixed = JSON.parse(buildWizardJson(wizard));
  assert.equal(fixed.server_port, 57043);
  assert.equal(fixed.server_ports, undefined);
});

test('editing imported HY2 or OMHY toggles does not inject missing optional defaults', () => {
  for (const type of ['oh-my-hysteria', 'hysteria2']) {
    const json = { type, server: 'node.test', password: 'secret', server_port: 443, tls: { enabled: true }, disable_chrome_parrot: true };
    const form = parseWizardJson(JSON.stringify(json));
    assert.ok(form);
    form.disablePathMtuDiscovery = true;
    assert.deepEqual(JSON.parse(buildWizardJson(form)), { ...json, disable_path_mtu_discovery: true });
  }
});

test('native HY2 emits only relevant options, preserves passwords, and uses default ALPN', () => {
  assert.deepEqual(build({}), {
    type: 'hysteria2', server: 'edge.example', server_port: 443, password: ' secret ',
    tls: { enabled: true, server_name: 'edge.example' },
  });
  assert.deepEqual(build({
    portText: '', serverPorts: '20000:30000, 443, 40000-40001', sni: ' sni.example ',
    obfs: 'gecko', obfsPassword, upMbps: '0', downMbps: '1000000', bbrProfile: 'conservative',
    requirePqc: true, requireMldsa: true, congestion: 'cubic', pinSha256: 'bad',
  }), {
    type: 'hysteria2', server: 'edge.example', server_ports: ['20000:30000', '443:443', '40000:40001'],
    password: ' secret ', tls: { enabled: true, server_name: 'sni.example' },
    obfs: { type: 'gecko', password: obfsPassword }, up_mbps: 0, down_mbps: 1000000, bbr_profile: 'conservative',
  });
  assert.equal(build({ obfs: 'salamander', obfsPassword: 'x' }).obfs.password, 'x');
  for (const fields of [{ secret: '' }, { server: '' }, { obfs: 'gecko' }, { obfs: 'blink', obfsPassword },
    { upMbps: '3.5' }, { downMbps: '-1' }, { upMbps: '1000001' }, { bbrProfile: 'unknown' }]) {
    assert.throws(() => build(fields));
  }
});

test('requested HY2 and OMHY outbound shapes open in the wizard without data loss', () => {
  const hy2 = {
    type: 'hysteria2', server: 'hy.example.org', server_port: 57043, server_ports: ['50000:60000'], password: 'pw',
    tls: { enabled: true, server_name: 'hy.example.org', alpn: ['h3'] },
  };
  const hy2Form = parseWizardJson(JSON.stringify(hy2));
  assert.ok(hy2Form);
  assert.deepEqual(JSON.parse(buildWizardJson(hy2Form)), hy2);

  const omhy = {
    type: 'oh-my-hysteria', server: '198.51.100.1', server_port: 33787, password: 'pw',
    obfs: { type: 'presto', password: 'p'.repeat(43) },
    tls: { enabled: true, server_name: '198.51.100.1', insecure: true, pin_sha256: 'ab'.repeat(32) },
  };
  const omhyForm = parseWizardJson(JSON.stringify(omhy));
  assert.ok(omhyForm);
  assert.deepEqual(JSON.parse(buildWizardJson(omhyForm)), omhy);

  const advanced = {
    type: 'hysteria2', server: 'hy.example.org', server_port: 57043, server_ports: ['50000:60000'], password: 'pw',
    hop_interval: '30s', hop_interval_max: '60s',
    obfs: { type: 'gecko', password: 'secret', min_packet_size: 512, max_packet_size: 1400 },
    tls: { enabled: true, server_name: 'hy.example.org', alpn: ['h3'], insecure: true },
    disable_chrome_parrot: true, disable_path_mtu_discovery: true,
  };
  const advancedForm = parseWizardJson(JSON.stringify(advanced));
  assert.ok(advancedForm);
  assert.equal(advancedForm.hopInterval, '30s');
  assert.equal(advancedForm.hopIntervalMax, '60s');
  assert.equal(advancedForm.alpn, 'h3');
  assert.equal(advancedForm.tlsInsecure, true);
  assert.equal(advancedForm.geckoMinPacketSize, '512');
  assert.equal(advancedForm.geckoMaxPacketSize, '1400');
  assert.deepEqual(JSON.parse(buildWizardJson(advancedForm)), advanced);

  const multiAlpn = {
    type: 'hysteria2', server: 'hy.example.org', server_port: 443, password: 'pw',
    tls: { enabled: true, server_name: 'hy.example.org', alpn: ['h3', 'h3-29'], insecure: false },
  };
  const multiAlpnForm = parseWizardJson(JSON.stringify(multiAlpn));
  assert.ok(multiAlpnForm);
  assert.equal(multiAlpnForm.alpn, 'h3, h3-29');
  assert.deepEqual(JSON.parse(buildWizardJson(multiAlpnForm)), multiAlpn);

  const omhyExplicitFalse = {
    type: 'oh-my-hysteria', server: 'edge.example', server_port: 443, password: 'pw',
    obfs: { type: 'blink', password: obfsPassword, fragmentation: false, max_packet_size: 1300, padding_max: 0, junk_packets: 0 },
    tls: { enabled: true, server_name: 'edge.example', insecure: false, require_mldsa: false },
    require_pqc: false, fast_open: false, disable_loss_compensation: false,
  };
  const omhyFalseForm = parseWizardJson(JSON.stringify(omhyExplicitFalse));
  assert.ok(omhyFalseForm);
  assert.deepEqual(JSON.parse(buildWizardJson(omhyFalseForm)), omhyExplicitFalse);
  assert.equal(parseWizardJson(JSON.stringify({ ...omhy, tls: { ...omhy.tls, alpn: ['h3'] } })), null);
});

test('Hysteria wizard validates hopping, TLS, Gecko, Blink, and OMHY-only settings', () => {
  const baseFields = { serverPorts: '50000:60000', hopInterval: '5s', hopIntervalMax: '60s' };
  const builtBase = build(baseFields);
  assert.deepEqual(builtBase.server_ports, ['50000:60000']);
  assert.equal(builtBase.hop_interval, '5s');
  assert.equal(builtBase.hop_interval_max, '60s');
  assert.equal(build({ ...baseFields, hopInterval: '1m30s', hopIntervalMax: '24h' }).hop_interval_max, '24h');
  assert.equal(build({ ...baseFields, hopInterval: '1m', hopIntervalMax: '60s' }).hop_interval_max, '60s');
  assert.equal(build({ ...baseFields, tlsInsecure: true }).tls.insecure, true);
  assert.deepEqual(build({ alpn: 'h3, h3-29' }).tls.alpn, ['h3', 'h3-29']);
  assert.equal(omhy({ alpn: 'h3' }).tls.alpn, undefined);
  assert.deepEqual(build({ obfs: 'gecko', obfsPassword: 'secret', geckoMinPacketSize: '512', geckoMaxPacketSize: '1400' }).obfs, {
    type: 'gecko', password: 'secret', min_packet_size: 512, max_packet_size: 1400,
  });
  assert.deepEqual(omhy({ serverPorts: '50000:60000', hopInterval: '30s', hopIntervalMax: '60s', obfs: 'gecko', obfsPassword: 'secret', geckoMinPacketSize: '64', geckoMaxPacketSize: '2048' }), {
    type: 'oh-my-hysteria', server: 'edge.example', server_ports: ['50000:60000'], password: ' secret ',
    hop_interval: '30s', hop_interval_max: '60s', congestion: 'bbr',
    tls: { enabled: true, server_name: 'edge.example' },
    obfs: { type: 'gecko', password: 'secret', min_packet_size: 64, max_packet_size: 2048 },
  });
  const blinkOut = omhy({ obfs: 'blink', obfsPassword, blinkFragmentation: true, blinkMaxPacketSize: '1200', blinkPaddingMax: '0', blinkJunkPackets: '4', fastOpen: true, disableLossCompensation: true });
  assert.deepEqual(blinkOut, {
    type: 'oh-my-hysteria', server: 'edge.example', server_port: 443, password: ' secret ',
    tls: { enabled: true, server_name: 'edge.example' }, congestion: 'bbr',
    obfs: { type: 'blink', password: obfsPassword, fragmentation: true, max_packet_size: 1200, padding_max: 0, junk_packets: 4 },
    fast_open: true, disable_loss_compensation: true,
  });
  assert.deepEqual(JSON.parse(buildWizardJson(parseWizardJson(JSON.stringify(blinkOut)))), blinkOut);
  assert.equal(omhy({ tlsInsecure: true, pinSha256: 'ab'.repeat(32) }).tls.insecure, true);
  assert.equal(build({ fastOpen: true, disableLossCompensation: true }).fast_open, undefined);
  assert.equal(build({ fastOpen: true, disableLossCompensation: true }).disable_loss_compensation, undefined);
  for (const fields of [
    { hopInterval: '4s' }, { hopInterval: '24h1s' }, { hopInterval: '25h' }, { hopInterval: '30' }, { hopInterval: '-5s' }, { hopInterval: 'nonsense' },
    { hopInterval: '10s', hopIntervalMax: '5s' }, { obfs: 'gecko', obfsPassword: 'secret', geckoMinPacketSize: '1400', geckoMaxPacketSize: '512' },
    { obfs: 'gecko', obfsPassword: 'secret', geckoMinPacketSize: '63' }, { obfs: 'gecko', obfsPassword: 'secret', geckoMaxPacketSize: '2049' },
    { obfs: 'gecko', obfsPassword: 'secret', geckoMinPacketSize: '512.5' }, { alpn: 'h3,,h2' }, { alpn: Array(17).fill('h3').join(',') },
  ]) assert.throws(() => build(fields));
  for (const fields of [
    { hopInterval: '30s' }, { serverPorts: '50000:60000', hopIntervalMax: '60s' },
    { serverPorts: '50000:60000', hopInterval: '30s', hopIntervalMax: '20s' },
    { requireMldsa: true, tlsInsecure: true }, { mldsaCa: 'MAMCAQE=', tlsInsecure: true },
    { obfs: 'blink', obfsPassword, blinkMaxPacketSize: '1200', requireMldsa: true, tlsInsecure: true },
    { obfs: 'blink', obfsPassword, blinkMaxPacketSize: '1271' },
    { obfs: 'blink', obfsPassword, blinkFragmentation: true, blinkMaxPacketSize: '511' },
    { obfs: 'blink', obfsPassword, blinkMaxPacketSize: '1401' },
    { obfs: 'blink', obfsPassword, blinkPaddingMax: '129' },
    { obfs: 'blink', obfsPassword, blinkJunkPackets: '5' },
  ]) assert.throws(() => omhy(fields));
});

test('port hopping validates inclusive ranges, overlaps and expansion budgets for both protocols', () => {
  for (const builder of [build, omhy]) {
    for (const serverPorts of ['1:', '2:1', '0:1', '2:65536', '3,', '5,,6', '1:10,10:11', '443,443', '1:32769', '1:32768,65535', '2:3:4',
      Array.from({ length: 33 }, (_, index) => index + 1).join(',')]) {
      assert.throws(() => builder({ serverPorts }), /端口/);
    }
    assert.deepEqual(builder({ serverPorts: '1:32768', portText: 'invalid' }).server_ports, ['1:32768']);
  }
});

test('OMHY puts security and congestion settings in the backend-approved locations', () => {
  assert.deepEqual(omhy({
    serverPorts: '20000:30000', obfs: 'salamander', obfsPassword: 'abcd', congestion: 'bbr3', bbrProfile: 'aggressive',
    pinSha256: Array(32).fill('AB').join(':'), requirePqc: true, pqcGroup: 'X25519MLKEM768',
    requireMldsa: true, mldsaCa: 'MAMCAQE=', sni: 'edge.test',
  }), {
    type: 'oh-my-hysteria', server: 'edge.example', server_ports: ['20000:30000'], password: ' secret ',
    tls: { enabled: true, server_name: 'edge.test', pin_sha256: 'ab'.repeat(32), require_mldsa: true, mldsa_ca: 'MAMCAQE=' },
    obfs: { type: 'salamander', password: 'abcd' }, congestion: 'bbr3', bbr_profile: 'aggressive',
    require_pqc: true, pqc_group: 'X25519MLKEM768',
  });
  assert.equal(omhy({ pqcGroup: 'SecP384r1MLKEM1024' }).pqc_group, 'SecP384r1MLKEM1024');
  for (const fields of [{ pinSha256: 'g'.repeat(64) }, { pinSha256: 'a'.repeat(63) }, { pqcGroup: 'invalid' },
    { mldsaCa: 'C:/private.key' }, { mldsaCa: 'AAAA' }, { mldsaCa: 'MAMCAQ==' }, { mldsaCa: 'MAMCAQEA' },
    { congestion: 'invalid' }, { congestion: 'reno', slowStart: 'bad' }]) {
    assert.throws(() => omhy(fields));
  }
});

test('OMHY supports exactly 19 obfuscators and enforces fixed-port and byte length rules', () => {
  const kinds = 'salamander gecko goanna blink presto prestolite prestokmac prestolitekmac prestoaegis prestoliteaegis prestoaegiskmac prestoliteaegiskmac netfront netfrontlite trident carakan servo tasman mariner'.split(' ');
  assert.deepEqual([...OMHY_OBFS].sort(), kinds.sort());
  for (const obfs of kinds) {
    const fields = { obfs, obfsPassword, extraPorts: '1, 65535', targetEntropy: '7.50' };
    const expected = { type: obfs, password: obfsPassword };
    if (obfs.startsWith('netfront')) expected.extra_ports = [1, 65535];
    if (obfs === 'carakan') expected.target_entropy = 7.5;
    assert.deepEqual(omhy(fields).obfs, expected);
    const hopping = () => omhy({ ...fields, serverPorts: '500:600' });
    if (['gecko', 'salamander'].includes(obfs)) assert.equal(hopping().server_port, undefined);
    else assert.throws(hopping, /端口/);
  }
  assert.equal(omhy({ obfs: 'blink', obfsPassword: '密码'.repeat(3) }).obfs.type, 'blink');
  for (const [obfs, length] of [['gecko', 3], ['blink', 15], ['servo', 31], ['servo', 1025], ['unknown', 32]]) {
    assert.throws(() => omhy({ obfs, obfsPassword: 'a'.repeat(length) }));
  }
  for (const extraPorts of ['', '1', '1,1', '443,2', '1,2,3,4', '0,1', '2,4x']) {
    assert.throws(() => omhy({ obfs: 'netfrontlite', obfsPassword, extraPorts }));
  }
  for (const targetEntropy of ['0.99', '7.51', '2.345', '1e0']) {
    assert.throws(() => omhy({ obfs: 'carakan', obfsPassword, targetEntropy }));
  }
});

test('switching between six congestion modes omits incompatible hidden fields', () => {
  assert.deepEqual(CONGESTIONS, ['bbr', 'bbr3', 'reno', 'cubic', 'copa', 'geodesic']);
  for (const congestion of CONGESTIONS) {
    const result = omhy({ congestion, bbrProfile: 'standard', slowStart: 'hystart++' });
    assert.equal(result.congestion, congestion);
    assert.equal(result.bbr_profile, congestion.startsWith('bbr') ? 'standard' : undefined);
    assert.equal(result.slow_start, ['reno', 'cubic'].includes(congestion) ? 'hystart++' : undefined);
  }
});
