<script lang="ts">
  import { CAP_SERVICE, CAP_TUN, CAP_TUN_SELFHEAL, messageOfError, type LanInterface, type SettingsValue, type VirtualAdapter } from '../../lib/api';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import Switch from '../../lib/components/Switch.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { DEFAULT_TUN_EXCLUDES, checkCidr, isValidMtu } from '../../lib/settings-view';
  import { caps } from '../../lib/stores/caps.svelte';
  import { connection } from '../../lib/stores/connection.svelte';
  import { system, type ServiceAction } from '../../lib/stores/system.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import SettingRow from './SettingRow.svelte';

  const DOCKER_TUN_EXCLUDES: readonly string[] = ['172.17.0.0/16', '192.168.65.0/24'];

  interface Props {
    value: SettingsValue;
    disabled?: boolean;
    onChange?: (next: SettingsValue) => void;
    onCommit?: (next: SettingsValue) => Promise<boolean>;
  }

  let { value, disabled = false, onChange, onCommit }: Props = $props();

  let cidrDialogOpen = $state(false);
  let cidrInput = $state('');
  let cidrError = $state('');
  let scanningAdapters = $state(false);
  let detectedAdapters = $state.raw<VirtualAdapter[]>([]);
  let scanAttempted = $state(false);
  let loadingNics = $state(false);
  let physicalNics = $state.raw<LanInterface[]>([]);
  let confirmUninstall = $state(false);
  let confirmClearCidrs = $state(false);
  const mtuError = $derived(isValidMtu(value.tun.mtu) ? '' : tr('MTU 须为 1280 到 65535 之间的整数', 'MTU must be an integer between 1280 and 65535'));

  const canService = $derived(caps.has(CAP_SERVICE));
  const canTun = $derived(caps.has(CAP_TUN));
  const canSelfHeal = $derived(caps.has(CAP_TUN_SELFHEAL));
  const svc = $derived(system.service);
  const busy = $derived(system.serviceBusy);

  const svcLabel = $derived.by<string>(() => {
    if (svc === null) return tr('检测中…', 'Checking…');
    if (svc.installed && svc.needsRepair) return tr('需更新', 'Update Required');
    if (svc.installed && svc.running) return tr('运行中', 'Running');
    if (svc.installed) return tr('已停止', 'Stopped');
    return tr('未安装', 'Not Installed');
  });

  function updateTun(patch: Partial<SettingsValue['tun']>): void {
    onChange?.({ ...value, tun: { ...value.tun, ...patch } });
  }

  function addCidr(): void {
    const trimmed = cidrInput.trim();
    if (trimmed === '') return;
    const problem = checkCidr(trimmed);
    if (problem !== '') {
      cidrError = problem;
      return;
    }
    if (value.tun.excludes.includes(trimmed)) {
      cidrError = tr('该网段已在排除列表中', 'CIDR is already in the exclude list');
      return;
    }
    if (value.tun.excludes.length >= 256) {
      cidrError = tr('排除网段最多支持 256 条', 'Maximum of 256 excluded CIDRs');
      return;
    }
    cidrError = '';
    cidrInput = '';
    updateTun({ excludes: [...value.tun.excludes, trimmed] });
  }

  function removeCidr(target: string): void {
    cidrError = '';
    updateTun({ excludes: value.tun.excludes.filter((item) => item !== target) });
  }

  function mergeCidrs(extra: readonly string[]): void {
    cidrError = '';
    const merged = [...new Set([...value.tun.excludes, ...extra])].slice(0, 256);
    updateTun({ excludes: merged });
  }

  function fillDefaults(): void {
    mergeCidrs(DEFAULT_TUN_EXCLUDES);
  }

  function fillDocker(): void {
    mergeCidrs(DOCKER_TUN_EXCLUDES);
  }

  async function scanAdapters(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || scanningAdapters) return;
    scanningAdapters = true;
    cidrError = '';
    try {
      detectedAdapters = await backend.detectVirtualAdapters();
      scanAttempted = true;
    } catch (cause: unknown) {
      cidrError = messageOfError(cause);
    } finally {
      scanningAdapters = false;
    }
  }

  async function refreshPhysicalNics(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || loadingNics) return;
    loadingNics = true;
    try {
      physicalNics = await backend.physicalInterfaces();
      if (physicalNics.length === 0) {
        toasts.info(tr('未检测到活跃的物理网卡', 'No active physical interfaces found'));
      }
    } catch (cause: unknown) {
      toasts.error(messageOfError(cause));
    } finally {
      loadingNics = false;
    }
  }

  function toggleAdapterCidrs(adapter: VirtualAdapter, include: boolean): void {
    if (include) {
      mergeCidrs(adapter.cidrs);
    } else {
      const removeSet = new Set(adapter.cidrs);
      updateTun({ excludes: value.tun.excludes.filter((c) => !removeSet.has(c)) });
    }
  }

  function adapterIncluded(adapter: VirtualAdapter): boolean {
    return adapter.cidrs.length > 0 && adapter.cidrs.every((c) => value.tun.excludes.includes(c));
  }

  function clearExcludes(): void {
    confirmClearCidrs = false;
    cidrError = '';
    updateTun({ excludes: [] });
  }

  async function confirmRunUninstall(): Promise<void> {
    confirmUninstall = false;
    await runService('uninstall');
  }

  async function runService(action: Exclude<ServiceAction, ''>): Promise<void> {
    if (busy) return;
    const result = await system.runServiceAction(action);
    if (!result.ok) {
      toasts.error(result.message);
      return;
    }
    if (action === 'install' || action === 'repair') {
      toasts.ok(tr('系统服务已就绪，正在重启软件与内核…', 'Service ready; restarting Ferry and core…'));
    } else {
      toasts.ok(tr('系统服务已卸载', 'Service uninstalled'));
    }
  }
</script>

{#if !canService}
  <div class="sec-note">
    {tr(
      'TUN 模式与特权服务在当前版本未开放：不能安装服务，也不能启用 TUN。以下是为它保留的取值，不会生效，也不能修改。',
      'TUN mode and privileged service are unavailable in this backend: service installation and TUN cannot be enabled.',
    )}
  </div>
  <SettingRow title={tr('特权服务', 'Privileged Service')} desc={tr('TUN 需要一个以管理员权限运行的后台服务；当前版本不提供安装', 'TUN requires an elevated background service; unavailable here')} tag={tr('未开放', 'Unavailable')} />
  <SettingRow title={tr('协议栈', 'TUN Stack')} desc={tr('mixed：TCP 走系统栈，UDP 走 gVisor', 'mixed: system TCP + gVisor UDP')}>
    <span class="chip mono">{value.tun.stack === '' ? '—' : value.tun.stack}</span>
  </SettingRow>
  <SettingRow title={tr('严格路由', 'Strict Route')} desc={tr('防止 DNS 泄漏，阻断绕过 TUN 的流量', 'Prevent DNS leaks and block bypass traffic')}>
    <Switch checked={value.tun.strictRoute} disabled label={tr('严格路由（未开放）', 'Strict Route (Unavailable)')} />
  </SettingRow>
  <SettingRow title={tr('排除网段', 'Excluded CIDRs')} desc={tr('局域网、组播及自定义网段不进入 TUN', 'LAN, multicast, and custom CIDRs bypassing TUN')}>
    <span class="chip num">{tr(`${value.tun.excludes.length} 条`, `${value.tun.excludes.length} CIDRs`)}</span>
  </SettingRow>
  <SettingRow title="MTU">
    <span class="chip num">{value.tun.mtu}</span>
  </SettingRow>
{:else}
  <SettingRow title={tr('系统服务', 'System Service')} wide>
    <div class="svc-actions">
      <span class="chip">{svcLabel}</span>
      {#if svc === null}
        <button type="button" class="btn sm" disabled={busy} onclick={() => void system.refresh()}>
          {tr('重新检测', 'Check again')}
        </button>
      {:else if !svc.installed}
        <button type="button" class="btn sm primary" aria-disabled={busy} onclick={() => void runService('install')}>
          {system.serviceAction === 'install' ? tr('安装中…', 'Installing…') : tr('安装服务', 'Install Service')}
        </button>
      {:else}
        <button type="button" class="btn sm" aria-disabled={busy} onclick={() => void runService('repair')}>
          {system.serviceAction === 'repair' ? tr('修复中…', 'Repairing…') : tr('修复服务', 'Repair')}
        </button>
        <button type="button" class="btn sm danger" aria-disabled={busy} onclick={() => { if (!busy) confirmUninstall = true; }}>
          {system.serviceAction === 'uninstall' ? tr('卸载中…', 'Uninstalling…') : tr('卸载服务', 'Uninstall')}
        </button>
      {/if}
    </div>
  </SettingRow>
  <SettingRow title={tr('协议栈', 'TUN Stack')} desc={tr('推荐 system 或 mixed 原生高性能栈；上游 sing-box 1.15+ 计划逐步弱化 gvisor 栈', 'Prefer system or mixed native stack; upstream sing-box 1.15+ plans to deprecate gvisor')}>
    <select
      class="select"
      aria-label={tr('协议栈', 'TUN Stack')}
      value={value.tun.stack || 'mixed'}
      disabled={!canTun || disabled}
      onchange={(event) => updateTun({ stack: event.currentTarget.value })}
    >
      <option value="mixed">{tr('mixed（推荐 · 平衡兼容）', 'mixed (Recommended)')}</option>
      <option value="system">{tr('system（原生高性能）', 'system (Native High-Perf)')}</option>
      <option value="gvisor">{tr('gvisor（兼容模式 · 上游将废弃）', 'gvisor (Legacy · Deprecating)')}</option>
    </select>
  </SettingRow>
  <SettingRow title={tr('严格路由', 'Strict Route')}>
    <Switch
      checked={value.tun.strictRoute}
      disabled={!canTun || disabled}
      label={tr('严格路由', 'Strict Route')}
      onchange={(next: boolean) => updateTun({ strictRoute: next })}
    />
  </SettingRow>
  <SettingRow
    title={tr('TUN DNS 模式', 'TUN DNS Mode')}
    desc={tr('hijack（默认）由内核劫持 53 端口；与企业 VPN 共存时可尝试 native 或 disabled', 'hijack (default) intercepts port 53; try native or disabled when coexisting with corporate VPNs')}
  >
    <select
      class="select"
      aria-label={tr('TUN DNS 模式', 'TUN DNS Mode')}
      value={value.tun.dnsMode || 'hijack'}
      disabled={!canTun || disabled}
      onchange={(event) => updateTun({ dnsMode: event.currentTarget.value === 'hijack' ? '' : event.currentTarget.value })}
    >
      <option value="hijack">{tr('hijack（默认 · 强制接管）', 'hijack (Default)')}</option>
      <option value="native">{tr('native（系统原生 DNS）', 'native (OS Native)')}</option>
      <option value="disabled">{tr('disabled（不劫持 DNS）', 'disabled (No Hijack)')}</option>
    </select>
  </SettingRow>
  <SettingRow
    title={tr('物理出口网卡绑定', 'Default Outbound Interface')}
    desc={tr('留空则自动探测。运行企业 VPN（AnyConnect / EasyConnect / WireGuard）导致路由环路时，可显式锁定物理 WLAN / 以太网卡', 'Leave blank for auto-detect. Bind your physical WLAN/Ethernet NIC to avoid routing loops with corporate VPNs')}
  >
    <div class="svc-actions">
      <select
        class="select"
        aria-label={tr('物理出口网卡绑定', 'Default Outbound Interface')}
        value={value.defaultInterface ?? ''}
        disabled={!canTun || disabled}
        onchange={(event) => onChange?.({ ...value, defaultInterface: event.currentTarget.value })}
      >
        <option value="">{tr('自动探测（推荐）', 'Auto-detect (Recommended)')}</option>
        {#if (value.defaultInterface ?? '') !== '' && !physicalNics.some((n) => n.name === value.defaultInterface)}
          <option value={value.defaultInterface}>{value.defaultInterface}</option>
        {/if}
        {#each physicalNics as nic (nic.name)}
          <option value={nic.name}>{nic.name}{nic.ip ? ` (${nic.ip})` : ''}</option>
        {/each}
      </select>
      <button type="button" class="btn sm" disabled={!canTun || disabled || loadingNics} onclick={() => void refreshPhysicalNics()}>
        <Icon name="refresh" size={14} />{loadingNics ? tr('检测中…', 'Scanning…') : tr('刷新网卡', 'Refresh NICs')}
      </button>
    </div>
  </SettingRow>
  <SettingRow title={tr('排除网段', 'Excluded CIDRs')} desc={tr('局域网、Docker / WSL 虚拟网卡或自定义网段不进入 TUN', 'LAN, Docker/WSL adapters, and custom CIDRs bypassing TUN')}>
    <div class="svc-actions">
      <span class="chip num">{tr(`${value.tun.excludes.length} 条`, `${value.tun.excludes.length} CIDRs`)}</span>
      <button type="button" class="btn sm" disabled={!canTun || disabled} onclick={() => (cidrDialogOpen = true)}>
        {tr('管理网段…', 'Manage…')}
      </button>
    </div>
  </SettingRow>

  <Dialog open={cidrDialogOpen} title={tr('管理 TUN 排除网段', 'Manage TUN Excluded CIDRs')} width={580} onclose={() => (cidrDialogOpen = false)}>
    <div class="cidr-box">
      <div class="cidr-bar">
        <label class="input cidr-in" class:invalid={cidrError !== ''}>
          <input
            class="mono"
            type="text"
            placeholder="192.168.0.0/16"
            aria-label={tr('新增排除网段', 'New Excluded CIDR')}
            disabled={!canTun || disabled}
            bind:value={cidrInput}
            onkeydown={(event) => {
              if (event.key === 'Enter') {
                event.preventDefault();
                addCidr();
              }
            }}
          />
        </label>
        <button type="button" class="btn sm primary" disabled={!canTun || disabled} onclick={addCidr}>
          <Icon name="plus" />{tr('添加', 'Add')}
        </button>
        <button type="button" class="btn sm" disabled={!canTun || disabled} onclick={fillDefaults}>
          {tr('局域网预设', 'LAN Preset')}
        </button>
        <button type="button" class="btn sm" disabled={!canTun || disabled} onclick={fillDocker}>
          {tr('Docker 网段', 'Docker Preset')}
        </button>
        <button type="button" class="btn sm" disabled={!canTun || disabled || scanningAdapters} onclick={() => void scanAdapters()}>
          {scanningAdapters ? tr('探测中…', 'Scanning…') : tr('探测虚拟网卡', 'Scan Virtual NICs')}
        </button>
        {#if value.tun.excludes.length > 0}
          <button type="button" class="btn sm danger" disabled={!canTun || disabled} onclick={() => (confirmClearCidrs = true)}>
            {tr('清空', 'Clear')}
          </button>
        {/if}
      </div>
      {#if cidrError !== ''}
        <div class="inline-error" role="alert"><Icon name="alert" /><span>{cidrError}</span></div>
      {/if}
      {#if scanAttempted}
        <div class="nic-box">
          {#if detectedAdapters.length === 0}
            <span class="nic-empty">{tr('未检测到活跃的 WSL / Hyper-V / Docker / Tailscale / ZeroTier 虚拟网卡。', 'No active WSL / Hyper-V / Docker / Tailscale / ZeroTier virtual adapters detected.')}</span>
          {:else}
            {#each detectedAdapters as adapter (adapter.name)}
              <label class="nic-item">
                <input
                  type="checkbox"
                  checked={adapterIncluded(adapter)}
                  disabled={!canTun || disabled}
                  onchange={(e) => toggleAdapterCidrs(adapter, e.currentTarget.checked)}
                />
                <span class="pill">{adapter.category}</span>
                <span class="nic-name">{adapter.name}</span>
                <span class="mono nic-cidrs">{adapter.cidrs.join(', ')}</span>
              </label>
            {/each}
          {/if}
        </div>
      {/if}
      {#if value.tun.excludes.length > 0}
        <div class="cidr-chips">
          {#each value.tun.excludes as cidr (cidr)}
            <span class="cidr-chip mono">
              {cidr}
              <button
                type="button"
                class="cidr-del"
                aria-label={tr(`移除 ${cidr}`, `Remove ${cidr}`)}
                disabled={!canTun || disabled}
                onclick={() => removeCidr(cidr)}
              >
                <Icon name="close" size={12} />
              </button>
            </span>
          {/each}
        </div>
      {/if}
    </div>
    {#snippet footer()}
      <button
        type="button"
        class="btn primary"
        {disabled}
        onclick={async () => {
          if (onCommit === undefined || (await onCommit(value))) cidrDialogOpen = false;
        }}
      >
        {disabled ? tr('保存中…', 'Saving…') : tr('保存并应用', 'Save & Apply')}
      </button>
    {/snippet}
  </Dialog>
  <SettingRow title="MTU" error={mtuError}>
    <label class="input mtu" class:invalid={mtuError !== ''}>
      <input
        class="num"
        type="number"
        min="1280"
        max="65535"
        aria-label="MTU"
        aria-invalid={mtuError !== ''}
        value={value.tun.mtu}
        disabled={!canTun || disabled}
        oninput={(event) => {
          const n = Number.parseInt(event.currentTarget.value, 10);
          if (Number.isFinite(n)) updateTun({ mtu: n });
        }}
      />
    </label>
  </SettingRow>
  {#if canSelfHeal}
    <SettingRow
      title={tr('休眠唤醒与网络自愈', 'Sleep/Wake & Network Self-Heal')}
      desc={tr('TUN 运行时自动监听休眠唤醒与路由/网卡变化，经防抖冷却后自动恢复 TUN 与 IPv4/IPv6 探测状态', 'Automatically recovers TUN and re-probes IPv4/IPv6 on power resume or route changes with debounce & cooldown')}
    >
      <span class="pill ok">{tr('已内置启用', 'Built-in Active')}</span>
    </SettingRow>
  {/if}
{/if}

{#if confirmUninstall}
<ConfirmDialog
  open={confirmUninstall}
  title={tr('卸载系统服务', 'Uninstall System Service')}
  message={tr('卸载特权系统服务后将无法使用 TUN 虚拟网卡模式，当前 TUN 连接也会立即中断。确认卸载？', 'Uninstalling the privileged service disables TUN mode and drops active TUN connections. Continue?')}
  confirmLabel={tr('确认卸载', 'Uninstall')}
  busyLabel={tr('卸载中…', 'Uninstalling…')}
  danger
  busy={system.serviceAction === 'uninstall'}
  onconfirm={() => void confirmRunUninstall()}
  oncancel={() => (confirmUninstall = false)}
/>
{/if}

{#if confirmClearCidrs}
<ConfirmDialog
  open={confirmClearCidrs}
  title={tr('清空排除网段', 'Clear Excluded CIDRs')}
  message={tr(`确认清空全部 ${value.tun.excludes.length} 条 TUN 排除网段？清空后局域网或虚拟网卡流量将进入 TUN。`, `Clear all ${value.tun.excludes.length} TUN excluded CIDRs? LAN or virtual adapter traffic may route into TUN.`)}
  confirmLabel={tr('确认清空', 'Clear All')}
  danger
  onconfirm={clearExcludes}
  oncancel={() => (confirmClearCidrs = false)}
/>
{/if}

<style>
  .sec-note {
    padding: 10px 16px;
    font-size: 12px;
    color: var(--text-2);
    background: var(--surface-2);
    border-bottom: 1px solid var(--border);
    border-radius: var(--r-lg) var(--r-lg) 0 0;
  }

  .svc-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }

  .cidr-box {
    display: grid;
    gap: 8px;
    width: 100%;
    max-width: 480px;
  }

  .cidr-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .cidr-in {
    flex: 1 1 160px;
    min-width: 140px;
  }

  .cidr-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .cidr-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 6px 2px 8px;
    font-size: 12px;
    border-radius: 6px;
    background: var(--surface-2);
    border: 1px solid var(--border);
  }

  .cidr-del {
    display: grid;
    place-items: center;
    padding: 2px;
    border: 0;
    border-radius: 4px;
    background: transparent;
    color: var(--text-3);
    cursor: pointer;
  }

  .cidr-del:hover:not(:disabled) {
    color: var(--err);
    background: var(--muted-soft);
  }

  .mtu {
    width: 100px;
    min-width: 90px;
  }

  .nic-box {
    display: grid;
    gap: 6px;
    padding: 8px 10px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid var(--border);
  }

  .nic-empty {
    font-size: 12px;
    color: var(--text-3);
  }

  .nic-item {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    font-size: 12.5px;
    cursor: pointer;
  }

  .nic-name {
    font-weight: 500;
  }

  .nic-cidrs {
    font-size: 11.5px;
    color: var(--text-3);
  }
</style>
