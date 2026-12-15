/*
 * 前端侧的设置默认值，仅在「演示模式」中使用。真实后端始终以
 * Settings.Get() 的返回值为准，这里不参与判断后端是否已配置。
 */

import type { SettingsValue } from './types';

/** 深拷贝设置。对 Svelte 的 $state 代理同样有效，返回普通对象。 */
export function cloneSettings(value: SettingsValue): SettingsValue {
  return {
    ...value,
    extraInbounds: (value.extraInbounds ?? []).map((b) => ({ ...b })),
    tun: { ...value.tun, excludes: [...value.tun.excludes] },
    dns: {
      ...value.dns,
      servers: (value.dns.servers ?? []).map((srv) => ({ ...srv })),
      rules: (value.dns.rules ?? []).map((rule) => ({ ...rule, domains: [...rule.domains] })),
      hosts: (value.dns.hosts ?? []).map((entry) => ({ ...entry, ips: [...entry.ips] })),
      fakeIpFilter: [...(value.dns.fakeIpFilter ?? [])],
    },
    ...(value.xrayBridge ? { xrayBridge: { ...value.xrayBridge } } : {}),
    ...(value.omhyBridge ? { omhyBridge: { ...value.omhyBridge } } : {}),
    scenes: (value.scenes ?? []).map((sc) => ({
      ...sc,
      ssids: [...(sc.ssids ?? [])],
      subnets: [...(sc.subnets ?? [])],
      gateways: [...(sc.gateways ?? [])],
      toggleRuleSetIds: [...(sc.toggleRuleSetIds ?? [])],
    })),
  };
}

export function createDefaultSettings(): SettingsValue {
  return {
    autoStart: false,
    startMinimized: false,
    lightweight: false,
    language: 'zh-CN',
    theme: 'system',
    mixedPort: 7890,
    allowLan: false,
    extraInbounds: [],
    sysProxyOnStart: false,
    tun: {
      stack: 'mixed',
      strictRoute: true,
      dnsMode: '',
      excludes: [],
      mtu: 1500,
      fakeIp: true,
    },
    dns: {
      remote: 'https://1.1.1.1/dns-query',
      direct: 'https://223.5.5.5/dns-query',
      strategy: 'prefer_ipv4',
      servers: [],
      rules: [],
      hosts: [],
      fakeIpFilter: [],
      autoDhcpDns: false,
    },
    blockQuic: false,
    blockWebRtc: false,
    defaultInterface: '',
    xrayBridge: { enabled: false, binaryPath: '', sha256: '' },
    omhyBridge: { enabled: false, binaryPath: '', sha256: '' },
    autoSceneEnabled: false,
    scenes: [],
    ruleSetAutoUpdate: false,
    ruleSetUpdateHours: 24,
    githubMirror: '',
    subscriptionUA: 'clash.meta',
    subscriptionUpdateHours: 24,
    logLevel: 'info',
    updateChannel: 'stable',
    clashApiMode: 'random',
  };
}

/** 与 internal/convert.MaxBytes 一致：粘贴导入的大小上限。 */
export const MAX_IMPORT_BYTES = 10 << 20;
