/*
 * 演示后端：能力、系统代理、备份与诊断。
 * 系统代理只是内存里的一个开关，不会改动本机的任何设置。
 */

import type { ScenesApi, SystemApi } from './backend';
import { rejected, unsupported, type DemoWorld } from './demo-world';
import {
  CAP_APP_GROUPS,
  CAP_CONNECTIONS,
  CAP_EXTRA_INBOUNDS,
  CAP_LATENCY,
  CAP_LOGS,
  CAP_NODE_DETOUR,
  CAP_NODE_GROUPS,
  CAP_RULES,
  CAP_RULE_SETS,
  CAP_SCENES_AUTO,
  CAP_SHARE,
  CAP_SUBS_UA,
  CAP_SUBS_URL,
  CAP_SYS_PROXY,
} from './types-inspect';
import type { RunningApp } from './types-inspect';

const DEMO_CAPABILITIES: readonly string[] = [
  'subs.text',
  CAP_SUBS_URL,
  CAP_SUBS_UA,
  CAP_NODE_GROUPS,
  CAP_NODE_DETOUR,
  CAP_EXTRA_INBOUNDS,
  CAP_SCENES_AUTO,
  CAP_SHARE,
  CAP_RULES,
  CAP_APP_GROUPS,
  CAP_RULE_SETS,
  CAP_SYS_PROXY,
  CAP_LATENCY,
  CAP_CONNECTIONS,
  CAP_LOGS,
];

const BYPASS: readonly string[] = ['<local>', 'localhost', '127.*', '[::1]'];

const DEMO_RUNNING_APPS: readonly RunningApp[] = [
  { name: 'chrome.exe', path: 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe', title: 'Inbox - Google Chrome', productName: 'Google Chrome', pidCount: 9, hasWindow: true },
  { name: 'cursor.exe', path: 'C:\\Users\\demo\\AppData\\Local\\Programs\\cursor\\Cursor.exe', title: 'API workspace - Cursor', productName: 'Cursor', pidCount: 4, hasWindow: true },
  { name: 'code.exe', path: 'C:\\Program Files\\Microsoft VS Code\\Code.exe', title: 'Ferry project - Visual Studio Code', productName: 'Visual Studio Code', pidCount: 3, hasWindow: true },
  { name: 'code.exe', path: 'D:\\PortableApps\\VSCode\\Code.exe', title: 'Tools - Code OSS', productName: 'Code - OSS', pidCount: 2, hasWindow: true },
  ...Array.from({ length: 68 }, (_, index) => {
    const suffix = String(index + 1).padStart(3, '0');
    return {
      name: `demo-app-${suffix}.exe`,
      path: `C:\\Program Files\\Demo Apps\\demo-app-${suffix}.exe`,
      title: `Demo task ${suffix}`,
      productName: `Demo Utility ${suffix}`,
      pidCount: 1 + (index % 5),
      hasWindow: index % 3 !== 0,
    };
  }),
];

export function createDemoSystem(world: DemoWorld): SystemApi & ScenesApi {
  let sysProxy = false;
  let scenePaused = false;
  const demoNetwork = { ssid: 'Demo-WiFi', subnets: ['192.168.1.0/24'], gateways: ['192.168.1.1'], hash: 'demo-net' };

  // 与真实后端一致：停止内核会一并关闭系统代理。
  world.onCoreChange((running) => {
    if (!running) sysProxy = false;
  });

  const buildSceneStatus = () => ({
    autoEnabled: world.settings.autoSceneEnabled,
    paused: scenePaused,
    manualOverride: false,
    network: demoNetwork,
  });

  return {
    async capabilities() {
      return [...DEMO_CAPABILITIES];
    },

    async sysProxyStatus() {
      return {
        enabled: sysProxy,
        address: sysProxy ? `127.0.0.1:${world.settings.mixedPort}` : '',
        bypass: [...BYPASS],
      };
    },

    async setSysProxy(on) {
      if (on && !world.running) throw rejected('请先启动内核，再启用系统代理');
      sysProxy = on;
    },

    async serviceStatus() {
      return { installed: false, running: false, startType: 'disabled', version: '' };
    },

    async installService() {
      throw unsupported();
    },

    async uninstallService() {
      throw unsupported();
    },

    async repairService() {
      throw unsupported();
    },

    async tunStatus() {
      return { enabled: false, running: false, stack: 'mixed', strictRoute: true, excludes: [] };
    },

    async setTun() {
      throw unsupported();
    },

    async exportBackup() {
      throw unsupported();
    },

    async restoreBackup() {
      throw unsupported();
    },

    async inspectBackup() {
      throw unsupported();
    },

    async exportPortableBackup() {
      throw unsupported();
    },

    async restorePortableBackup() {
      throw unsupported();
    },

    async exportDiagnostics() {
      throw unsupported();
    },

    async detectVirtualAdapters() {
      return [];
    },

    async tunExcludePresets() {
      return [
        { id: 'lan', name: '局域网与保留网段', nameEn: 'LAN & Reserved', cidrs: ['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '169.254.0.0/16', 'fc00::/7', 'fe80::/10'] },
        { id: 'docker', name: 'Docker Desktop 常用网段', nameEn: 'Docker Desktop Subnets', cidrs: ['172.17.0.0/16', '192.168.65.0/24'] },
      ];
    },

    async physicalInterfaces() {
      return [
        { name: 'WLAN', ip: '192.168.1.24', primary: true },
        { name: 'Ethernet', ip: '192.168.10.8', primary: false },
      ];
    },

    async defaultFakeIpFilter() {
      return [
        '*.lan',
        '*.local',
        'time.windows.com',
        'dns.msftncsi.com',
        '*.msftconnecttest.com',
        'localhost.ptlogin2.qq.com',
        '*.weixin.qq.com',
        'stun.*',
      ];
    },

    async inspectLeaks() {
      return {
        checkedAt: Date.now(),
        coreRunning: world.running,
        mode: world.mode,
        directIpv4: { ok: true, ip: '203.0.113.10', country: 'CN', org: 'Demo ISP', latencyMs: 28 },
        proxyIpv4: world.running
          ? { ok: true, ip: '198.51.100.42', country: 'JP', org: 'Demo Edge', latencyMs: 64 }
          : { ok: false, error: '内核未运行' },
        directIpv6: { ok: false, error: '无 IPv6 连通性' },
        proxyIpv6: { ok: false, error: 'IPv6 已禁用' },
        overall: world.running ? 'safe' : 'warn',
        findings: [
          {
            level: world.running ? 'ok' : 'warn',
            title: world.running ? 'IPv4 出口已隔离' : '内核未运行',
            detail: world.running ? '代理出口 IP 与本地公网 IP 不一致，代理链路生效。' : '请先启动内核后再检测代理出口隔离。',
          },
          {
            level: 'ok',
            title: '远程 DNS 已加密',
            detail: `当前远程 DNS：${world.settings.dns.remote}`,
          },
        ],
      };
    },

    async listUwpApps() {
      return [
        { sid: 'S-1-15-2-1001', name: 'Microsoft.WindowsStore_8wekyb3d8bbwe', displayName: 'Microsoft Store', exempt: true, common: true },
        { sid: 'S-1-15-2-1002', name: 'Microsoft.Copilot_8wekyb3d8bbwe', displayName: 'Microsoft Copilot', exempt: false, common: true },
        { sid: 'S-1-15-2-1003', name: 'Microsoft.GamingApp_8wekyb3d8bbwe', displayName: 'Xbox', exempt: false, common: true },
      ];
    },

    async listRunningApps(query) {
      const needle = query.trim().toLowerCase();
      return DEMO_RUNNING_APPS
        .filter((app) => needle === '' || [app.name, app.path, app.title, app.productName].some((value) => value.toLowerCase().includes(needle)))
        .sort((left, right) => Number(right.hasWindow) - Number(left.hasWindow)
          || (left.productName || left.name).toLowerCase().localeCompare((right.productName || right.name).toLowerCase())
          || left.name.toLowerCase().localeCompare(right.name.toLowerCase())
          || left.path.toLowerCase().localeCompare(right.path.toLowerCase()))
        .map((app) => ({ ...app }));
    },

    async setUwpLoopback() {
      return;
    },

    async inspectXrayBinary(path) {
      return {
        exists: true,
        path,
        size: 18_432_000,
        sha256: 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855',
      };
    },

    async dhcpIntranetInfo() {
      return [{ interface: 'WLAN', serverIp: '10.0.0.53', suffixes: ['corp.internal'] }];
    },

    async testInbound() {
      return world.running ? 1 : 0;
    },

    async openConfigDir() {
      throw unsupported();
    },

    async openLogDir() {
      throw unsupported();
    },

    async parseDeepLink() {
      throw unsupported();
    },

    async deepLinkStatus() {
      return false;
    },

    async setDeepLinkRegistered() {
      throw unsupported();
    },

    async windowSetLightweight() {
      throw unsupported();
    },

    async windowSetViewState() {
      // Demo mode does not need backend view-state gating.
    },

    async updateGetState() {
      return { phase: 'unconfigured', version: '', progress: 0 };
    },

    async checkUpdate() {
      throw rejected('演示模式不支持在线更新检查');
    },

    async applyUpdate() {
      throw unsupported();
    },

    async installUpdate() {
      throw unsupported();
    },

    async scenesStatus() {
      return buildSceneStatus();
    },

    async scenesSetPaused(paused) {
      scenePaused = paused;
      return buildSceneStatus();
    },

    async scenesEvaluateNow() {
      return buildSceneStatus();
    },

    async scenesCurrentNetwork() {
      return demoNetwork;
    },
  };
}
