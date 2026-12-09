<script lang="ts">
  import {
    CAP_SCENES_AUTO,
    messageOfError,
    type NetworkFingerprint,
    type NetworkScene,
    type SettingsValue,
  } from '../../lib/api';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import Switch from '../../lib/components/Switch.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { nodeDisplayName } from '../../lib/nodes-view';
  import { caps } from '../../lib/stores/caps.svelte';
  import { connection } from '../../lib/stores/connection.svelte';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { scenes as sceneStore } from '../../lib/stores/scenes.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import SettingRow from './SettingRow.svelte';

  interface Props {
    value: SettingsValue;
    disabled: boolean;
    onChange: (next: SettingsValue) => void;
    onCommit?: (next: SettingsValue) => Promise<boolean>;
  }

  let { value, disabled, onChange, onCommit }: Props = $props();

  let scenesDialogOpen = $state(false);
  let currentNet = $state.raw<NetworkFingerprint | null>(null);
  let loadingNet = $state(false);
  let newName = $state('');
  let newSsids = $state('');
  let newSubnets = $state('');
  let newGateways = $state('');
  let newProxyMode = $state('');
  let newOutbound = $state('');
  let newIntranetDns = $state<'keep' | 'on' | 'off'>('keep');
  let newRuleSets = $state('');
  let newIsDefault = $state(false);
  let sceneError = $state('');

  const canScenes = $derived(caps.has(CAP_SCENES_AUTO));
  const list = $derived(value.scenes ?? []);

  function splitCSV(text: string): string[] {
    return text
      .split(/[,;\n]/)
      .map((s) => s.trim())
      .filter((s) => s !== '');
  }

  async function refreshNetwork(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || loadingNet) return;
    loadingNet = true;
    try {
      currentNet = await backend.scenesCurrentNetwork();
    } catch (cause: unknown) {
      toasts.error(messageOfError(cause));
    } finally {
      loadingNet = false;
    }
  }

  function fillFromCurrentNetwork(): void {
    const net = currentNet ?? sceneStore.status?.network ?? null;
    if (net === null) {
      void refreshNetwork();
      return;
    }
    if (net.ssid !== '') newSsids = net.ssid;
    if (net.subnets.length > 0) newSubnets = net.subnets.join(', ');
    if (net.gateways.length > 0) newGateways = net.gateways.join(', ');
  }

  function addScene(): void {
    sceneError = '';
    if (list.length >= 32) {
      sceneError = tr('最多支持 32 条网络场景', 'Maximum 32 network scenes');
      return;
    }
    const name = newName.trim();
    if (name === '') {
      sceneError = tr('请填写场景名称（如「公司内网」）', 'Enter a scene name (e.g. "Office LAN")');
      return;
    }
    if (newIsDefault && list.some((s) => s.isDefault)) {
      sceneError = tr('最多只能设置一个默认兜底场景', 'Only one default fallback scene is allowed');
      return;
    }
    const ssids = splitCSV(newSsids);
    const subnets = splitCSV(newSubnets);
    const gateways = splitCSV(newGateways);
    if (!newIsDefault && ssids.length === 0 && subnets.length === 0 && gateways.length === 0) {
      sceneError = tr('非默认场景须至少填写 Wi-Fi SSID、网段或网关中的一项', 'Non-default scenes require at least one SSID, subnet, or gateway');
      return;
    }
    const item: NetworkScene = {
      id: `sc-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`,
      name,
      enabled: true,
      isDefault: newIsDefault,
      ssids,
      subnets,
      gateways,
      ...(newProxyMode === '' ? {} : { proxyMode: newProxyMode }),
      ...(newOutbound === '' ? {} : { primaryOutbound: newOutbound }),
      toggleRuleSetIds: splitCSV(newRuleSets),
      enableIntranetDns: newIntranetDns === 'keep' ? null : newIntranetDns === 'on',
    };
    onChange({ ...value, scenes: [...list, item] });
    newName = '';
    newSsids = '';
    newSubnets = '';
    newGateways = '';
    newProxyMode = '';
    newOutbound = '';
    newIntranetDns = 'keep';
    newRuleSets = '';
    newIsDefault = false;
  }

  function updateScene(id: string, patch: Partial<NetworkScene>): void {
    onChange({ ...value, scenes: list.map((s) => (s.id === id ? { ...s, ...patch } : s)) });
  }

  function removeScene(id: string): void {
    onChange({ ...value, scenes: list.filter((s) => s.id !== id) });
  }

  function moveScene(index: number, delta: number): void {
    const nextIdx = index + delta;
    if (nextIdx < 0 || nextIdx >= list.length) return;
    const copy = [...list];
    const [item] = copy.splice(index, 1);
    if (item !== undefined) {
      copy.splice(nextIdx, 0, item);
      onChange({ ...value, scenes: copy });
    }
  }

  function proxyModeLabel(mode?: string): string {
    if (mode === 'system') return tr('系统代理', 'System Proxy');
    if (mode === 'tun') return 'TUN';
    if (mode === 'direct') return tr('直连模式', 'Direct');
    return tr('保持现状', 'Unchanged');
  }

  const displayedNet = $derived(currentNet ?? sceneStore.status?.network ?? null);
</script>

{#if !canScenes}
  <SettingRow title={tr('网络场景自动切换', 'Auto Network Scenes')} tag={tr('未开放', 'Unavailable')} />
{:else}
  <SettingRow
    title={tr('按网络环境自动切换场景', 'Auto-Switch by Network')}
    desc={tr('根据当前 Wi-Fi SSID、活跃默认路由网段或网关自动调整代理模式、出口、规则集与内网 DNS（手动修改后会锁定当前网络防抖覆盖）', 'Automatically switch proxy mode, primary outbound, rule-sets, and intranet DNS by Wi-Fi SSID, subnet, or gateway (with manual override protection)')}
  >
    <Switch
      checked={value.autoSceneEnabled}
      {disabled}
      label={tr('启用网络场景自动切换', 'Enable Auto Network Scenes')}
      onchange={(on: boolean) => onChange({ ...value, autoSceneEnabled: on })}
    />
  </SettingRow>

  {#snippet netDetails()}
    {#if displayedNet !== null}
      <div class="net-panel">
        <div class="net-kv">
          <span class="net-k">SSID</span>
          <div class="net-v">
            {#if displayedNet.ssid !== ''}
              <span class="fp-chip">{displayedNet.ssid}</span>
            {:else}
              <span class="fp-empty">{tr('无（有线 / 未连 Wi-Fi）', 'None (Wired / No Wi-Fi)')}</span>
            {/if}
          </div>
        </div>
        {#if displayedNet.subnets.length > 0}
          <div class="net-kv">
            <span class="net-k">{tr('网段', 'Subnets')}</span>
            <div class="net-v">
              {#each displayedNet.subnets as subnet, i (`${subnet}-${i}`)}
                <span class="fp-chip mono">{subnet}</span>
              {/each}
            </div>
          </div>
        {/if}
        {#if displayedNet.gateways.length > 0}
          <div class="net-kv">
            <span class="net-k">{tr('网关', 'Gateway')}</span>
            <div class="net-v">
              {#each displayedNet.gateways as gw, i (`${gw}-${i}`)}
                <span class="fp-chip mono">{gw}</span>
              {/each}
            </div>
          </div>
        {/if}
      </div>
    {/if}
  {/snippet}

  <SettingRow
    title={tr('当前网络指纹', 'Current Network')}
    desc={tr('当前识别到的 Wi-Fi、局域网网段与默认网关', 'Detected Wi-Fi SSID, active subnets, and default gateways')}
    wide
    below={displayedNet !== null ? netDetails : undefined}
  >
    <button type="button" class="btn sm" aria-disabled={loadingNet} onclick={() => void refreshNetwork()}>
      <Icon name="refresh" size={13} />{loadingNet ? tr('检测中…', 'Detecting…') : tr('检测当前网络', 'Detect Network')}
    </button>
  </SettingRow>

  <SettingRow title={tr('场景规则列表', 'Scene Rules')} desc={tr('按优先级匹配 Wi-Fi SSID、局域网网段或默认网关', 'Matched top-down by Wi-Fi SSID, subnet CIDR, or default gateway')}>
    <div class="net-bar">
      <span class="chip num">{tr(`${list.length} 条场景`, `${list.length} scenes`)}</span>
      <button type="button" class="btn sm" onclick={() => (scenesDialogOpen = true)}>
        {tr('管理场景…', 'Manage…')}
      </button>
    </div>
  </SettingRow>

  <Dialog open={scenesDialogOpen} title={tr('管理网络场景规则', 'Manage Network Scene Rules')} width={640} onclose={() => (scenesDialogOpen = false)}>
    <div class="scene-box">
      <div class="scene-form">
        <div class="row2">
          <label class="input grow">
            <input type="text" placeholder={tr('场景名称（如：公司内网）', 'Scene Name (e.g. Office)')} {disabled} bind:value={newName} />
          </label>
          <label class="chk">
            <input type="checkbox" {disabled} bind:checked={newIsDefault} />
            <span>{tr('设为默认兜底场景', 'Default Fallback')}</span>
          </label>
          <button type="button" class="btn sm" {disabled} onclick={fillFromCurrentNetwork}>
            {tr('填入当前网络', 'Fill Current')}
          </button>
        </div>

        {#if !newIsDefault}
          <div class="row3">
            <label class="input">
              <input type="text" placeholder={tr('Wi-Fi SSID（支持 * 通配，逗号分隔）', 'SSIDs (supports *, comma-separated)')} {disabled} bind:value={newSsids} />
            </label>
            <label class="input">
              <input class="mono" type="text" placeholder={tr('网段 CIDR（如 10.20.0.0/16）', 'Subnets (e.g. 10.20.0.0/16)')} {disabled} bind:value={newSubnets} />
            </label>
            <label class="input">
              <input class="mono" type="text" placeholder={tr('默认网关 IP（可选）', 'Gateways (optional)')} {disabled} bind:value={newGateways} />
            </label>
          </div>
        {/if}

        <div class="row3">
          <select class="select" aria-label={tr('触发代理模式', 'Target Proxy Mode')} {disabled} bind:value={newProxyMode}>
            <option value="">{tr('代理模式：保持现状', 'Mode: Keep Current')}</option>
            <option value="system">{tr('系统代理 (规则模式)', 'System Proxy (Rule)')}</option>
            <option value="tun">{tr('TUN 模式', 'TUN Mode')}</option>
            <option value="direct">{tr('直连模式', 'Direct Mode')}</option>
          </select>
          <select class="select" aria-label={tr('默认出口', 'Primary Outbound')} {disabled} bind:value={newOutbound}>
            <option value="">{tr('默认出口：保持现状', 'Exit: Keep Current')}</option>
            {#if nodes.list.groups.length > 0}
              <optgroup label={tr('代理分组', 'Proxy Groups')}>
                {#each nodes.list.groups.filter((g) => g.id !== 'proxy') as g (g.id)}
                  <option value={g.id}>[{tr('组', 'GRP')}] {g.name}</option>
                {/each}
              </optgroup>
            {/if}
            {#if nodes.list.nodes.length > 0}
              <optgroup label={tr('节点', 'Nodes')}>
                {#each nodes.list.nodes as n (n.id)}
                  <option value={n.id}>{nodeDisplayName(n)}</option>
                {/each}
              </optgroup>
            {/if}
          </select>
          <select class="select" aria-label={tr('内网/分流 DNS', 'Intranet DNS')} {disabled} bind:value={newIntranetDns}>
            <option value="keep">{tr('分流 DNS：保持现状', 'Split DNS: Unchanged')}</option>
            <option value="on">{tr('开启分流/内网 DNS', 'Enable Split DNS')}</option>
            <option value="off">{tr('关闭分流/内网 DNS', 'Disable Split DNS')}</option>
          </select>
        </div>

        <div class="row2">
          <label class="input grow">
            <input class="mono" type="text" placeholder={tr('规则集开关 ID（可选，前缀 - 表示关闭，如 geosite-cn, -custom-id）', 'Rule-set toggle IDs (optional, -id to disable)')} {disabled} bind:value={newRuleSets} />
          </label>
          <button type="button" class="btn sm primary" {disabled} onclick={addScene}>
            <Icon name="plus" />{tr('添加场景', 'Add Scene')}
          </button>
        </div>
      </div>
      {#if sceneError !== ''}
        <div class="inline-error" role="alert"><Icon name="alert" /><span>{sceneError}</span></div>
      {/if}

      {#if list.length > 0}
        <ul class="scene-list">
          {#each list as sc, idx (sc.id)}
            <li class="scene-card">
              <div class="scene-head">
                <Switch
                  checked={sc.enabled}
                  {disabled}
                  label={tr(`启用场景 ${sc.name}`, `Enable scene ${sc.name}`)}
                  onchange={(on: boolean) => updateScene(sc.id, { enabled: on })}
                />
                <span class="scene-name">{sc.name}</span>
                {#if sc.isDefault}
                  <span class="pill proxy">{tr('默认兜底', 'Default')}</span>
                {/if}
                <span class="pill">{proxyModeLabel(sc.proxyMode)}</span>
                {#if nodes.loaded && sc.primaryOutbound && !nodes.list.groups.some((g) => g.type === 'select' && g.members.includes(sc.primaryOutbound ?? ''))}
                  <span class="pill">{tr('指定出口暂不可用', 'Selected exit unavailable')}</span>
                {/if}
                {#if sc.enableIntranetDns === true}
                  <span class="pill">{tr('开内网DNS', 'DNS On')}</span>
                {:else if sc.enableIntranetDns === false}
                  <span class="pill">{tr('关内网DNS', 'DNS Off')}</span>
                {/if}
                <div class="sc-acts">
                  <button type="button" class="icon-btn mini" disabled={disabled || idx === 0} aria-label={tr('上移', 'Move Up')} onclick={() => moveScene(idx, -1)}>
                    <Icon name="up" size={13} />
                  </button>
                  <button type="button" class="icon-btn mini" disabled={disabled || idx === list.length - 1} aria-label={tr('下移', 'Move Down')} onclick={() => moveScene(idx, 1)}>
                    <Icon name="down" size={13} />
                  </button>
                  <button type="button" class="icon-btn mini" {disabled} aria-label={tr('删除', 'Delete')} onclick={() => removeScene(sc.id)}>
                    <Icon name="trash" size={13} />
                  </button>
                </div>
              </div>
              <div class="scene-meta">
                {#if sc.ssids.length > 0}
                  <span>SSID: <code class="mono">{sc.ssids.join(', ')}</code></span>
                {/if}
                {#if sc.subnets.length > 0}
                  <span>{tr('网段', 'Subnets')}: <code class="mono">{sc.subnets.join(', ')}</code></span>
                {/if}
                {#if sc.gateways.length > 0}
                  <span>{tr('网关', 'GW')}: <code class="mono">{sc.gateways.join(', ')}</code></span>
                {/if}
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
          if (onCommit === undefined || (await onCommit(value))) scenesDialogOpen = false;
        }}
      >
        {disabled ? tr('保存中…', 'Saving…') : tr('保存并应用', 'Save & Apply')}
      </button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .net-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .net-panel {
    display: grid;
    gap: 8px;
    padding: 10px 12px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid var(--border);
    min-width: 0;
  }

  .net-kv {
    display: grid;
    grid-template-columns: 56px minmax(0, 1fr);
    align-items: baseline;
    gap: 4px 10px;
    min-width: 0;
  }

  .net-k {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--text-3);
    white-space: nowrap;
  }

  .net-v {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }

  .fp-chip {
    display: inline-flex;
    align-items: center;
    max-width: 100%;
    min-height: 22px;
    padding: 2px 8px;
    border-radius: 6px;
    background: var(--muted-soft);
    color: var(--text-2);
    font-size: 11.5px;
    font-weight: 500;
    line-height: 1.4;
    overflow-wrap: anywhere;
    user-select: text;
  }

  .fp-empty {
    font-size: 12px;
    color: var(--text-3);
    line-height: 1.5;
  }

  @container content (max-width: 480px) {
    .net-kv {
      grid-template-columns: minmax(0, 1fr);
      gap: 4px;
    }
  }

  .scene-box {
    display: grid;
    gap: 10px;
    width: 100%;
    max-width: 580px;
  }

  .scene-form {
    display: grid;
    gap: 6px;
    padding: 10px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid var(--border);
  }

  .row2,
  .row3 {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .row3 > * {
    flex: 1 1 150px;
    min-width: 130px;
  }

  .grow {
    flex: 1 1 160px;
    min-width: 140px;
  }

  .chk {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 12px;
    color: var(--text-2);
    cursor: pointer;
  }

  .scene-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 8px;
  }

  .scene-card {
    display: grid;
    gap: 5px;
    padding: 8px 10px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid var(--border);
  }

  .scene-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .scene-name {
    font-weight: 600;
    font-size: 13px;
  }

  .sc-acts {
    margin-left: auto;
    display: flex;
    align-items: center;
    gap: 2px;
  }

  .scene-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    font-size: 11.5px;
    color: var(--text-3);
  }
</style>
