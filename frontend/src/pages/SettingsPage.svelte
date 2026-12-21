<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { CAP_AUTOMATION, CAP_PERSIST, cloneSettings, type SettingsValue } from '../lib/api';
  import EmptyState from '../lib/components/EmptyState.svelte';
  import Icon from '../lib/components/Icon.svelte';
  import LazyView from '../lib/components/LazyView.svelte';
  import { i18n, tr } from '../lib/i18n/index.svelte';
  import { lazyComponent } from '../lib/lazy-component';
  import { watchSections } from '../lib/scrollspy';
  import { isOMHYBridgeActive, isValidMtu, parsePort, sameSettings, userAgentError, withAutomationOff } from '../lib/settings-view';
  import { caps } from '../lib/stores/caps.svelte';
  import { connection } from '../lib/stores/connection.svelte';
  import { core } from '../lib/stores/core.svelte';
  import { nodes } from '../lib/stores/nodes.svelte';
  import { settings } from '../lib/stores/settings.svelte';
  import { subs } from '../lib/stores/subs.svelte';
  import { toasts } from '../lib/stores/toasts.svelte';
  import { persistenceNote } from '../lib/system-view';
  import AboutRows from './settings/AboutRows.svelte';
  import BackupRows from './settings/BackupRows.svelte';
  import CoreRows from './settings/CoreRows.svelte';
  import DevImport from './settings/DevImport.svelte';
  import GeneralRows from './settings/GeneralRows.svelte';
  import SaveBar from './settings/SaveBar.svelte';
  import SettingSection from './settings/SettingSection.svelte';
  import SubsRows from './settings/SubsRows.svelte';

  const loadDnsRows = lazyComponent(() => import('./settings/DnsRows.svelte'));
  const loadNetworkRows = lazyComponent(() => import('./settings/NetworkRows.svelte'));
  const loadScenesRows = lazyComponent(() => import('./settings/ScenesRows.svelte'));
  const loadTunRows = lazyComponent(() => import('./settings/TunRows.svelte'));

  interface SectionLink {
    readonly id: string;
    readonly label: string;
  }

  const sections = $derived<readonly SectionLink[]>([
    { id: 'set-general', label: tr('常规与外观', 'General & UI') },
    { id: 'set-network', label: tr('代理与入站', 'Proxy & Inbounds') },
    { id: 'set-dns', label: tr('DNS 与分流', 'DNS & Split') },
    { id: 'set-tun', label: tr('TUN 与服务', 'TUN & Service') },
    { id: 'set-subs', label: tr('场景与订阅', 'Scenes & Subs') },
    { id: 'set-backup', label: tr('备份、诊断与关于', 'Backup & About') },
  ]);
  const SECTION_IDS: readonly string[] = [
    'set-general',
    'set-network',
    'set-dns',
    'set-tun',
    'set-subs',
    'set-backup',
  ];
  /** 点击目录后的一小段时间内不让滚动定位改写高亮，等平滑滚动结束。 */
  const PIN_MS = 600;

  let pageEl = $state<HTMLElement | null>(null);
  /** 页面内的草稿；保存前不会影响后端。 */
  let draft = $state.raw<SettingsValue | null>(null);
  /** 端口输入框的原始文本，允许暂时不合法。 */
  let portText = $state('');
  let saveError = $state('');
  let active = $state('set-general');
  // 只在滚动回调里比较时间，不参与渲染，所以不做成响应式状态。
  let pinnedUntil = 0;

  const loaded = $derived(draft !== null);
  const port = $derived(parsePort(portText));
  const portInvalid = $derived(loaded && port === null);
  const mtuInvalid = $derived(draft !== null && !isValidMtu(draft.tun.mtu));
  const next = $derived.by<SettingsValue | null>(() =>
    draft === null || port === null ? null : { ...draft, mixedPort: port },
  );
  const dirty = $derived.by<boolean>(() => {
    const base = settings.value;
    if (draft === null || base === null) return false;
    return next === null || !sameSettings(next, base);
  });
  /** 仅在内核切换过渡态时短暂锁定保存；运行中支持热重载生效。 */
  const locked = $derived(core.transitioning);
  const uaError = $derived((void i18n.locale, draft === null ? '' : userAgentError(draft.subscriptionUA)));
  const canSave = $derived(dirty && next !== null && !locked && !mtuInvalid && uaError === '');
  /** 设置保存在哪里：由后端公布的能力决定，不靠猜。 */
  const storageNote = $derived(
    (void i18n.locale, persistenceNote({ capsLoaded: caps.loaded, persistent: caps.has(CAP_PERSIST), demo: connection.isDemo })),
  );

  // 后端取值变化时（首次读取、保存后重新读取、导入配置后）重建草稿。
  $effect(() => {
    void settings.revision;
    untrack(() => resetDraft(settings.value));
  });

  // 滚动时高亮当前分区。
  $effect(() => {
    if (!loaded || pageEl === null) return;
    const scroller = pageEl.closest<HTMLElement>('.content');
    if (scroller === null) return;
    return watchSections(scroller, SECTION_IDS, (id) => {
      if (performance.now() >= pinnedUntil) active = id;
    });
  });

  function resetDraft(value: SettingsValue | null): void {
    draft = value === null ? null : cloneSettings(value);
    portText = value === null ? '' : String(value.mixedPort);
    saveError = '';
  }

  function setDraft(value: SettingsValue): void {
    draft = value;
    saveError = '';
  }

  function setPortText(text: string): void {
    portText = text;
    saveError = '';
  }

  function jump(id: string): void {
    const section = document.getElementById(id);
    if (section === null) return;
    active = id;
    pinnedUntil = performance.now() + PIN_MS;
    const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    section.scrollIntoView({ behavior: reduceMotion ? 'auto' : 'smooth', block: 'start' });
    section.querySelector('h2')?.focus({ preventScroll: true });
  }

  /**
   * 保存栏里的按钮会随状态消失；键盘焦点原本在它上面时（此时落在 body 上），
   * 交给下一步最可能用到的位置，键盘用户不必从页面开头重新找回来。
   */
  async function refocus(target: () => HTMLElement | null | undefined): Promise<void> {
    await tick();
    if (document.activeElement === document.body) target()?.focus({ preventScroll: true });
  }

  /** 保存栏消失后回到正在查看的分区。 */
  function refocusSection(): Promise<void> {
    return refocus(() => document.getElementById(active)?.querySelector('h2'));
  }

  function reload(): void {
    if (settings.loading) return;
    void settings.load();
  }

  function revert(): void {
    resetDraft(settings.value);
    void refocusSection();
  }

  async function commitDraft(candidateValue?: SettingsValue): Promise<boolean> {
    const base = candidateValue ?? next;
    if (base === null || settings.saving || uaError !== '' || !isValidMtu(base.tun.mtu)) return false;
    const resolvedPort = port ?? base.mixedPort;
    if (!Number.isInteger(resolvedPort) || resolvedPort < 1 || resolvedPort > 65535) return false;
    if (settings.value !== null && sameSettings({ ...base, mixedPort: resolvedPort }, settings.value)) {
      return true;
    }
    saveError = '';
    const candidate: SettingsValue = { ...base, mixedPort: resolvedPort };
    const payload = caps.has(CAP_AUTOMATION) ? candidate : withAutomationOff(candidate);
    const bridgeChanged = isOMHYBridgeActive(payload) !== isOMHYBridgeActive(settings.value)
      || Boolean(payload.omhyBridge?.enabled) !== Boolean(settings.value?.omhyBridge?.enabled)
      || Boolean(payload.omhyBridge?.disabled) !== Boolean(settings.value?.omhyBridge?.disabled)
      || Boolean(payload.xrayBridge?.enabled) !== Boolean(settings.value?.xrayBridge?.enabled);
    const backend = connection.backend;
    const result = await settings.save(payload);
    if (backend !== connection.backend) return false;
    if (!result.ok) {
      saveError = result.message;
      toasts.error(result.message);
      return false;
    }
    if (bridgeChanged) await Promise.all([nodes.refresh(), subs.refresh()]);
    if (settings.error !== '') {
      saveError = tr(`设置已提交，但重新读取失败：${settings.error}`, `Settings saved, but reload failed: ${settings.error}`);
      return false;
    }
    toasts.ok(tr('设置已保存', 'Settings saved'));
    return true;
  }

  async function save(): Promise<void> {
    if (await commitDraft()) {
      await refocusSection();
    }
  }
</script>

<section class="page" aria-labelledby="settings-title" bind:this={pageEl}>
  <div class="page-head">
    <h1 id="settings-title">{tr('设置', 'Settings')}</h1>
  </div>

  {#if draft === null}
    <div class="card">
      {#if settings.error !== ''}
        <EmptyState icon="alert" tone="error" title={tr('无法读取设置', 'Failed to Load Settings')} description={settings.error}>
          <button type="button" class="btn" aria-disabled={settings.loading} onclick={reload}>
            {settings.loading ? tr('正在重试…', 'Retrying…') : tr('重试', 'Retry')}
          </button>
        </EmptyState>
      {:else}
        <EmptyState icon="settings" title={tr('正在读取设置…', 'Loading settings…')} description={tr('正在向桌面后端请求当前设置。', 'Requesting settings from backend.')} />
      {/if}
    </div>
  {:else}
    {@const value = draft}
    {#if storageNote !== ''}
      <div class="inline-note session" data-note="storage">
        <Icon name="info" />
        <span>{storageNote}</span>
      </div>
    {/if}

    <div class="set-wrap">
      <nav class="set-nav" aria-label={tr('设置分区', 'Settings sections')}>
        {#each sections as section (section.id)}
          <button
            type="button"
            class="nav-item"
            class:on={active === section.id}
            aria-current={active === section.id ? 'true' : undefined}
            onclick={() => jump(section.id)}
          >
            {section.label}
          </button>
        {/each}
      </nav>

      <div class="set-body">
        <SettingSection id="set-general" title={tr('常规与外观', 'General & Appearance')}>
          <GeneralRows {value} disabled={settings.saving} onChange={setDraft} />
          <CoreRows {value} disabled={settings.saving} onChange={setDraft} />
        </SettingSection>
        <SettingSection id="set-network" title={tr('代理与入站', 'Proxy & Inbounds')}>
          <LazyView load={loadNetworkRows} title={tr('网络与代理设置', 'Network and Proxy Settings')} variant="inline">
            {#snippet children(NetworkRows)}
              <NetworkRows
                {value}
                {portText}
                {portInvalid}
                disabled={settings.saving}
                onChange={setDraft}
                onPortText={setPortText}
                onCommit={commitDraft}
                commitError={saveError}
              />
            {/snippet}
          </LazyView>
        </SettingSection>
        <SettingSection id="set-dns" title={tr('DNS 与分流', 'DNS & Split Resolution')}>
          <LazyView load={loadDnsRows} title={tr('DNS 设置', 'DNS Settings')} variant="inline">
            {#snippet children(DnsRows)}<DnsRows {value} disabled={settings.saving} onChange={setDraft} onCommit={commitDraft} />{/snippet}
          </LazyView>
        </SettingSection>
        <SettingSection id="set-tun" title={tr('TUN 与系统服务', 'TUN & System Service')}>
          <LazyView load={loadTunRows} title={tr('TUN 与系统服务', 'TUN and System Service')} variant="inline">
            {#snippet children(TunRows)}<TunRows {value} disabled={settings.saving} onChange={setDraft} onCommit={commitDraft} />{/snippet}
          </LazyView>
        </SettingSection>
        <SettingSection id="set-subs" title={tr('网络场景与订阅', 'Network Scenes & Subscriptions')}>
          <LazyView load={loadScenesRows} title={tr('网络场景', 'Network Scenes')} variant="inline">
            {#snippet children(ScenesRows)}<ScenesRows {value} disabled={settings.saving} onChange={setDraft} onCommit={commitDraft} />{/snippet}
          </LazyView>
          <SubsRows {value} {uaError} disabled={settings.saving} onChange={setDraft} />
        </SettingSection>
        <SettingSection id="set-backup" title={tr('备份、诊断与关于', 'Backup, Diagnostics & About')}>
          <BackupRows />
          <DevImport />
          <AboutRows channel={value.updateChannel} onChannel={(ch) => setDraft({ ...value, updateChannel: ch })} />
        </SettingSection>
      </div>
    </div>

    {#if dirty || saveError !== ''}
      <SaveBar
        {saveError}
        {portInvalid}
        {mtuInvalid}
        {locked}
        {canSave}
        saving={settings.saving}
        onRevert={revert}
        onSave={() => void save()}
      />
    {/if}
  {/if}
</section>

<style>
  .session {
    margin-bottom: 14px;
  }

  .set-wrap {
    display: grid;
    grid-template-columns: 168px minmax(0, 1fr);
    gap: 18px;
    align-items: start;
  }

  .set-nav {
    display: flex;
    flex-direction: column;
    gap: 2px;
    position: sticky;
    top: 0;
  }

  .nav-item {
    padding: 7px 10px;
    border: 0;
    border-radius: 7px;
    background: none;
    color: var(--text-2);
    text-align: left;
    cursor: pointer;
    transition:
      background var(--dur) var(--ease),
      color var(--dur) var(--ease);
  }

  .nav-item:hover,
  .nav-item.on {
    background: var(--muted-soft);
    color: var(--text);
  }

  .nav-item.on {
    font-weight: 500;
  }

  .set-body {
    min-width: 0;
  }

  @container content (max-width: 720px) {
    .set-wrap {
      grid-template-columns: minmax(0, 1fr);
      gap: 12px;
    }

    .set-nav {
      position: static;
      flex-direction: row;
      flex-wrap: wrap;
    }
  }
</style>
