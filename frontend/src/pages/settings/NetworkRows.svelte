<script lang="ts">
  import {
    CAP_AUTOMATION,
    CAP_EXTRA_INBOUNDS,
    CAP_SYSTEM_TOOLS,
    copyText,
    messageOfError,
    type PortBinding,
    type SettingsValue,
  } from '../../lib/api';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import LazyView from '../../lib/components/LazyView.svelte';
  import Switch from '../../lib/components/Switch.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { lazyComponent } from '../../lib/lazy-component';
  import { nodeDisplayName } from '../../lib/nodes-view';
  import { omhyBridgeStatusLabel, terminalProxyEnvCommand, type TerminalShellKind } from '../../lib/settings-view';
  import { caps } from '../../lib/stores/caps.svelte';
  import { connection } from '../../lib/stores/connection.svelte';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import SettingRow from './SettingRow.svelte';

  const loadLeakInspector = lazyComponent(() => import('./PrivacyLeakDialog.svelte'));
  const loadUwp = lazyComponent(() => import('./UwpLoopbackDialog.svelte'));
  const loadXray = lazyComponent(() => import('./XrayBridgeDialog.svelte'));
  const loadOMHY = lazyComponent(() => import('./OMHYBridgeDialog.svelte'));

  interface Props {
    value: SettingsValue;
    /** 端口输入框里的原始文本（可能暂时不合法）。 */
    portText: string;
    portInvalid: boolean;
    disabled: boolean;
    onChange: (next: SettingsValue) => void;
    onPortText: (text: string) => void;
    onCommit: (next: SettingsValue) => Promise<boolean>;
    commitError: string;
  }

  let { value, portText, portInvalid, disabled, onChange, onPortText, onCommit, commitError }: Props = $props();

  let probing = $state(false);
  let extraDialogOpen = $state(false);
  let leakDialogOpen = $state(false);
  let uwpDialogOpen = $state(false);
  let xrayDialogOpen = $state(false);
  let omhyDialogOpen = $state(false);
  let newName = $state('');
  let newPort = $state('7891');
  let newTarget = $state('direct');
  let newAllowLan = $state(false);
  let bindError = $state('');

  const canAutomate = $derived(caps.has(CAP_AUTOMATION));
  const canTools = $derived(caps.has(CAP_SYSTEM_TOOLS));
  const canExtraInbounds = $derived(caps.has(CAP_EXTRA_INBOUNDS));
  const bindings = $derived(value.extraInbounds ?? []);

  const portConflicts = $derived.by<Set<string>>(() => {
    const conflicts = new Set<string>();
    const mainPort = Number.parseInt(portText.trim(), 10);
    const used = new Map<number, string>();
    if (Number.isInteger(mainPort)) used.set(mainPort, '__main');
    for (const b of bindings) {
      if (!b.enabled) continue;
      if (b.port < 1024 || b.port > 65535) {
        conflicts.add(b.id);
        continue;
      }
      const prev = used.get(b.port);
      if (prev !== undefined) {
        conflicts.add(b.id);
        if (prev !== '__main') conflicts.add(prev);
      } else {
        used.set(b.port, b.id);
      }
    }
    return conflicts;
  });

  async function probeInbound(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || probing) return;
    probing = true;
    try {
      const ms = await backend.testInbound();
      toasts.ok(ms === 0 ? tr('混合端口空闲可用', 'Mixed port is available') : tr(`混合入站连通正常（${ms} ms）`, `Mixed inbound reachable (${ms} ms)`));
    } catch (cause: unknown) {
      toasts.error(messageOfError(cause));
    } finally {
      probing = false;
    }
  }

  function addBinding(): void {
    bindError = '';
    if (bindings.length >= 16) {
      bindError = tr('最多支持 16 条多入站端口绑定', 'Maximum 16 extra port bindings');
      return;
    }
    const name = newName.trim();
    if (name === '') {
      bindError = tr('请填写用途备注（如「日本固定出口」）', 'Enter a label (e.g. "Japan Fixed Exit")');
      return;
    }
    const port = Number.parseInt(newPort.trim(), 10);
    if (!Number.isInteger(port) || port < 1024 || port > 65535) {
      bindError = tr('额外入站端口必须在 1024 到 65535 之间', 'Extra port must be between 1024 and 65535');
      return;
    }
    const mainPort = Number.parseInt(portText.trim(), 10);
    if (port === mainPort || bindings.some((b) => b.enabled && b.port === port)) {
      bindError = tr('端口与主混合端口或其他已启用端口冲突', 'Port conflicts with mixed port or another enabled binding');
      return;
    }
    const item: PortBinding = {
      id: `p-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`,
      name,
      port,
      allowLan: newAllowLan,
      target: newTarget || 'direct',
      enabled: true,
    };
    onChange({ ...value, extraInbounds: [...bindings, item] });
    newName = '';
    newPort = String(Math.min(65535, port + 1));
  }

  function updateBinding(id: string, patch: Partial<PortBinding>): void {
    onChange({
      ...value,
      extraInbounds: bindings.map((b) => (b.id === id ? { ...b, ...patch } : b)),
    });
  }

  function removeBinding(id: string): void {
    onChange({
      ...value,
      extraInbounds: bindings.filter((b) => b.id !== id),
    });
  }

  function targetLabel(target: string): string {
    if (target === 'direct') return tr('直连 (DIRECT)', 'Direct (DIRECT)');
    if (target === 'block') return tr('拦截 (BLOCK)', 'Block (BLOCK)');
    const grp = nodes.list.groups.find((g) => g.id === target);
    if (grp !== undefined) return `${tr('分组', 'Group')}: ${grp.name}`;
    const node = nodes.list.nodes.find((n) => n.id === target);
    if (node !== undefined) return nodeDisplayName(node);
    return nodes.loaded ? tr(`${target}（暂不可用，已拦截）`, `${target} (unavailable, blocked)`) : target;
  }

  async function copyAddr(scheme: 'http' | 'socks5', port: number): Promise<void> {
    const text = `${scheme}://127.0.0.1:${port}`;
    try {
      await copyText(text);
      toasts.ok(tr(`已复制 ${text}`, `Copied ${text}`));
    } catch (cause: unknown) {
      toasts.error(messageOfError(cause));
    }
  }

  async function copyTerminalEnv(shell: TerminalShellKind): Promise<void> {
    const parsed = Number.parseInt(portText.trim(), 10);
    const resolved = Number.isInteger(parsed) && parsed >= 1 && parsed <= 65535 ? parsed : value.mixedPort;
    const cmd = terminalProxyEnvCommand(shell, resolved);
    try {
      await copyText(cmd);
      const name = shell === 'powershell' ? 'PowerShell' : shell === 'cmd' ? 'CMD' : 'Bash';
      toasts.ok(tr(`已复制 ${name} 终端代理命令`, `Copied ${name} proxy command`));
    } catch (cause: unknown) {
      toasts.error(messageOfError(cause));
    }
  }
</script>

<SettingRow
  title={tr('混合端口', 'Mixed Port')}
  error={portInvalid ? tr('请输入 1 到 65535 之间的整数', 'Enter an integer between 1 and 65535') : ''}
>
  <div class="port-row">
    <label class="input port" class:invalid={portInvalid}>
      <input
        class="num"
        type="text"
        inputmode="numeric"
        maxlength="5"
        autocomplete="off"
        aria-label={tr('混合端口', 'Mixed Port')}
        aria-invalid={portInvalid}
        value={portText}
        {disabled}
        oninput={(event) => onPortText(event.currentTarget.value)}
      />
    </label>
    {#if canTools}
      <button type="button" class="btn sm" aria-disabled={probing} onclick={() => void probeInbound()}>
        {probing ? tr('探测中…', 'Testing…') : tr('探测端口', 'Test Port')}
      </button>
    {/if}
  </div>
</SettingRow>
<SettingRow
  title={tr('终端代理环境变量', 'Terminal Proxy Env')}
  desc={tr('一键复制当前混合端口的命令行环境变量（适用于 PowerShell / CMD / Git Bash / WSL）', 'Copy proxy environment commands for PowerShell, CMD, or Bash/WSL')}
>
  <div class="port-row wrap-row">
    <button type="button" class="btn sm" onclick={() => void copyTerminalEnv('powershell')}>
      <Icon name="copy" size={13} />PowerShell
    </button>
    <button type="button" class="btn sm" onclick={() => void copyTerminalEnv('cmd')}>
      <Icon name="copy" size={13} />CMD
    </button>
    <button type="button" class="btn sm" onclick={() => void copyTerminalEnv('bash')}>
      <Icon name="copy" size={13} />Bash
    </button>
  </div>
</SettingRow>
<SettingRow title={tr('允许局域网连接', 'Allow LAN Connections')}>
  <Switch
    checked={value.allowLan}
    label={tr('允许局域网连接', 'Allow LAN Connections')}
    {disabled}
    onchange={(next: boolean) => onChange({ ...value, allowLan: next })}
  />
</SettingRow>
<SettingRow
  title={tr('启动时设置系统代理', 'Set System Proxy on Start')}
  desc={canAutomate ? '' : tr('当前版本不提供', 'Unavailable in this backend')}
  tag={canAutomate ? '' : tr('未开放', 'Unavailable')}
>
  <Switch
    checked={value.sysProxyOnStart}
    disabled={!canAutomate || disabled}
    label={canAutomate ? tr('启动时设置系统代理', 'Set System Proxy on Start') : tr('启动时设置系统代理（未开放）', 'Set System Proxy on Start (Unavailable)')}
    onchange={(next: boolean) => onChange({ ...value, sysProxyOnStart: next })}
  />
</SettingRow>
<SettingRow
  title={tr('屏蔽 QUIC (UDP 443)', 'Block QUIC (UDP 443)')}
  desc={tr('对非局域网流量拦截 UDP 443，强制浏览器回落 HTTP/2 TCP，显著提升视频与网页稳定性', 'Rejects UDP 443 on non-LAN traffic so browsers fall back to TCP/HTTP2 for better stability')}
>
  <Switch
    checked={value.blockQuic === true}
    label={tr('屏蔽 QUIC (UDP 443)', 'Block QUIC (UDP 443)')}
    {disabled}
    onchange={(next: boolean) => onChange({ ...value, blockQuic: next })}
  />
</SettingRow>
<SettingRow
  title={tr('屏蔽 WebRTC STUN 泄漏', 'Block WebRTC STUN Leaks')}
  desc={tr('拦截常见 STUN/TURN 端口（UDP 3478 / 5349 / 19302），防止浏览器绕过代理暴露真实公网 IP', 'Blocks common STUN/TURN UDP ports (3478, 5349, 19302) to prevent real IP leaks in browsers')}
>
  <Switch
    checked={value.blockWebRtc === true}
    label={tr('屏蔽 WebRTC STUN 泄漏', 'Block WebRTC STUN Leaks')}
    {disabled}
    onchange={(next: boolean) => onChange({ ...value, blockWebRtc: next })}
  />
</SettingRow>
{#if canTools}
  <SettingRow
    title={tr('隐私防护与 Windows 工具', 'Privacy & Windows Tools')}
    desc={tr('一键检测 IPv4/IPv6 与 DNS/WebRTC 泄漏，或放行 Microsoft Store / Copilot / Xbox 等 UWP 应用回环访问', 'Run local leak diagnostics or exempt Windows Store / Copilot / Xbox UWP apps for loopback proxy')}
  >
    <div class="port-row wrap-row">
      <button type="button" class="btn sm" onclick={() => (leakDialogOpen = true)}>
        <Icon name="shield" size={14} />{tr('隐私泄漏自检…', 'Leak Inspector…')}
      </button>
      <button type="button" class="btn sm" onclick={() => (uwpDialogOpen = true)}>
        {tr('UWP 回环豁免…', 'UWP Loopback…')}
      </button>
    </div>
  </SettingRow>

  {#if leakDialogOpen}
    <LazyView load={loadLeakInspector} title={tr('隐私泄漏自检', 'Leak Inspector')} onclose={() => (leakDialogOpen = false)}>
      {#snippet children(PrivacyLeakDialog)}<PrivacyLeakDialog open onclose={() => (leakDialogOpen = false)} />{/snippet}
    </LazyView>
  {/if}
  {#if uwpDialogOpen}
    <LazyView load={loadUwp} title={tr('UWP 回环豁免', 'UWP Loopback')} onclose={() => (uwpDialogOpen = false)}>
      {#snippet children(UwpLoopbackDialog)}<UwpLoopbackDialog open onclose={() => (uwpDialogOpen = false)} />{/snippet}
    </LazyView>
  {/if}
  <SettingRow
    title={tr('Xray 辅核桥接 (XHTTP / VLESS-Encryption)', 'Xray Auxiliary Bridge (XHTTP / VLESS-Encryption)')}
    desc={tr('可选本地 xray.exe 桥接模式（SHA-256 锁定 + Windows Job 沙箱），由 sing-box 统一接管分流与 TUN', 'Optional SHA-256 pinned & sandboxed local xray.exe bridge for XHTTP/VLESS-Encryption while sing-box controls routing & TUN')}
  >
    <div class="port-row wrap-row">
      <span class="chip">
        {value.xrayBridge?.enabled
          ? tr('已启用（SHA-256 已锁定）', 'Enabled (SHA-256 Pinned)')
          : value.xrayBridge?.sha256
            ? tr('已锁定 · 未启用', 'Pinned · Disabled')
            : tr('未配置', 'Not Configured')}
      </span>
      <button type="button" class="btn sm" onclick={() => (xrayDialogOpen = true)}>
        {tr('配置桥接…', 'Configure…')}
      </button>
    </div>
  </SettingRow>
  {#if xrayDialogOpen}
    <LazyView load={loadXray} title={tr('Xray 辅核桥接', 'Xray Auxiliary Bridge')} onclose={() => (xrayDialogOpen = false)}>
      {#snippet children(XrayBridgeDialog)}
        <XrayBridgeDialog open {value} {disabled} {onChange} {onCommit} onclose={() => (xrayDialogOpen = false)} />
      {/snippet}
    </LazyView>
  {/if}
  <SettingRow
    title={tr('oh-my-hysteria 辅核桥接', 'oh-my-hysteria Auxiliary Bridge')}
    desc={tr('仅供 OMHY 节点使用，内置验证版开箱即用；原生 Hysteria2 无需辅核。', 'Used only by OMHY nodes with verified built-in support; native Hysteria2 runs independently.')}
  >
    <div class="port-row wrap-row">
      <span class="chip">
        {omhyBridgeStatusLabel(value)}
      </span>
      <button type="button" class="btn sm" {disabled} onclick={() => (omhyDialogOpen = true)}>
        {tr('配置 OMHY…', 'Configure OMHY…')}
      </button>
    </div>
  </SettingRow>
  {#if omhyDialogOpen}
    <LazyView load={loadOMHY} title={tr('oh-my-hysteria 辅核桥接', 'oh-my-hysteria Auxiliary Bridge')} onclose={() => (omhyDialogOpen = false)}>
      {#snippet children(OMHYBridgeDialog)}
        <OMHYBridgeDialog
          initial={value.omhyBridge}
          bundledReady={value.omhyBundledReady === true}
          {disabled}
          onCommit={async (omhyBridge) => {
            if (portInvalid) return tr('请先修正设置中的代理端口。', 'Correct the proxy port in Settings first.');
            if (await onCommit({ ...value, omhyBridge })) return '';
            return commitError || tr('请检查设置中的其他输入项。', 'Check the other fields in Settings.');
          }}
          onclose={() => (omhyDialogOpen = false)}
        />
      {/snippet}
    </LazyView>
  {/if}
{/if}

{#if canExtraInbounds}
  <SettingRow
    title={tr('多入站端口绑定', 'Extra Mixed Inbounds')}
    desc={tr('为不同本地端口绑定固定出口节点或策略组（端口 1024–65535，最多 16 条）', 'Bind additional local mixed ports to dedicated exit nodes or groups (1024–65535, max 16)')}
  >
    <div class="port-row">
      <span class="chip num">
        {bindings.length > 0
          ? tr(`已配置 ${bindings.length} 条`, `${bindings.length} configured`)
          : tr('未配置', 'None')}
      </span>
      <button type="button" class="btn sm" onclick={() => (extraDialogOpen = true)}>
        {tr('管理端口…', 'Manage…')}
      </button>
    </div>
  </SettingRow>

  <Dialog open={extraDialogOpen} title={tr('管理多入站端口绑定', 'Manage Extra Mixed Inbounds')} width={620} onclose={() => (extraDialogOpen = false)}>
    <div class="extra-box">
      <div class="extra-form">
        <label class="input name-in">
          <input
            type="text"
            placeholder={tr('备注（如：日本固定出口）', 'Label (e.g. Japan Fixed)')}
            aria-label={tr('额外入站备注', 'Extra inbound label')}
            {disabled}
            bind:value={newName}
          />
        </label>
        <label class="input port-in">
          <input
            class="num"
            type="text"
            inputmode="numeric"
            maxlength="5"
            placeholder="7891"
            aria-label={tr('额外入站端口', 'Extra inbound port')}
            {disabled}
            bind:value={newPort}
          />
        </label>
        <select class="select target-in" aria-label={tr('绑定出口', 'Bound exit')} {disabled} bind:value={newTarget}>
          <option value="direct">{tr('直连 (DIRECT)', 'Direct (DIRECT)')}</option>
          <option value="block">{tr('拦截 (BLOCK)', 'Block (BLOCK)')}</option>
          {#if nodes.list.groups.length > 0}
            <optgroup label={tr('策略组', 'Proxy Groups')}>
              {#each nodes.list.groups as g (g.id)}
                <option value={g.id}>{g.name}</option>
              {/each}
            </optgroup>
          {/if}
          {#if nodes.list.nodes.length > 0}
            <optgroup label={tr('代理节点', 'Proxy Nodes')}>
              {#each nodes.list.nodes as n (n.id)}
                <option value={n.id}>{nodeDisplayName(n)}</option>
              {/each}
            </optgroup>
          {/if}
        </select>
        <label class="lan-chk">
          <input type="checkbox" {disabled} bind:checked={newAllowLan} />
          <span>{tr('局域网', 'LAN')}</span>
        </label>
        <button type="button" class="btn sm primary" {disabled} onclick={addBinding}>
          <Icon name="plus" />{tr('添加', 'Add')}
        </button>
      </div>
      {#if bindError !== ''}
        <div class="inline-error" role="alert"><Icon name="alert" /><span>{bindError}</span></div>
      {/if}

      {#if bindings.length > 0}
        <ul class="bind-list">
          {#each bindings as b (b.id)}
            <li class="bind-item" class:conflict={portConflicts.has(b.id)}>
              <div class="bind-head">
                <Switch
                  checked={b.enabled}
                  {disabled}
                  label={tr(`启用 ${b.name}`, `Enable ${b.name}`)}
                  onchange={(on: boolean) => updateBinding(b.id, { enabled: on })}
                />
                <span class="bind-name">{b.name}</span>
                <span class="pill mono">:{b.port}</span>
                {#if b.allowLan}
                  <span class="pill">LAN</span>
                {/if}
                <span class="pill">{targetLabel(b.target)}</span>
                {#if portConflicts.has(b.id)}
                  <span class="pill err">{tr('端口冲突/无效', 'Port Conflict')}</span>
                {/if}
                <button
                  type="button"
                  class="icon-btn mini del-btn"
                  {disabled}
                  aria-label={tr(`删除 ${b.name}`, `Remove ${b.name}`)}
                  onclick={() => removeBinding(b.id)}
                >
                  <Icon name="trash" size={14} />
                </button>
              </div>
              <div class="bind-copy">
                <button type="button" class="btn xs" onclick={() => void copyAddr('http', b.port)}>
                  <Icon name="copy" size={12} />http://127.0.0.1:{b.port}
                </button>
                <button type="button" class="btn xs" onclick={() => void copyAddr('socks5', b.port)}>
                  <Icon name="copy" size={12} />socks5://127.0.0.1:{b.port}
                </button>
              </div>
            </li>
          {/each}
        </ul>
      {/if}
    </div>
    {#snippet footer()}
      <button
        type="button"
        class="btn primary"
        {disabled}
        onclick={async () => {
          if (await onCommit(value)) extraDialogOpen = false;
        }}
      >
        {disabled ? tr('保存中…', 'Saving…') : tr('保存并应用', 'Save & Apply')}
      </button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .port-row {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .wrap-row {
    flex-wrap: wrap;
    justify-content: flex-end;
  }

  .port {
    width: 90px;
    min-width: 90px;
  }

  .extra-box {
    display: grid;
    gap: 10px;
    width: 100%;
    max-width: 560px;
  }

  .extra-form {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .name-in {
    flex: 1 1 130px;
    min-width: 120px;
  }

  .port-in {
    width: 78px;
  }

  .target-in {
    flex: 1 1 140px;
    min-width: 130px;
  }

  .lan-chk {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    color: var(--text-2);
    cursor: pointer;
  }

  .bind-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 8px;
  }

  .bind-item {
    display: grid;
    gap: 6px;
    padding: 8px 10px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid var(--border);
  }

  .bind-item.conflict {
    border-color: var(--err);
  }

  .bind-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .bind-name {
    font-weight: 500;
    font-size: 13px;
  }

  .del-btn {
    margin-left: auto;
    color: var(--text-3);
  }

  .bind-copy {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .btn.xs {
    padding: 2px 7px;
    font-size: 11.5px;
    font-family: var(--font-mono);
  }

  .pill.err {
    color: var(--err);
    background: color-mix(in srgb, var(--err) 14%, transparent);
  }
</style>
