<script lang="ts">
  import { messageOfError, type UWPApp } from '../../lib/api';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { connection } from '../../lib/stores/connection.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';

  interface Props {
    open: boolean;
    onclose: () => void;
  }

  let { open, onclose }: Props = $props();

  let apps = $state.raw<UWPApp[]>([]);
  let selected = $state<Set<string>>(new Set());
  let query = $state('');
  let loading = $state(false);
  let saving = $state(false);
  let loaded = $state(false);
  let error = $state('');

  const filtered = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (q === '') return apps;
    return apps.filter(
      (app) => app.displayName.toLowerCase().includes(q) || app.name.toLowerCase().includes(q),
    );
  });

  async function loadApps(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || loading) return;
    loading = true;
    error = '';
    try {
      const list = await backend.listUwpApps();
      apps = list;
      selected = new Set(list.filter((a) => a.exempt).map((a) => a.sid));
      loaded = true;
    } catch (cause: unknown) {
      error = messageOfError(cause);
    } finally {
      loading = false;
    }
  }

  function toggleSid(sid: string, checked: boolean): void {
    const next = new Set(selected);
    if (checked) next.add(sid);
    else next.delete(sid);
    selected = next;
  }

  function selectCommon(): void {
    const next = new Set(selected);
    for (const app of apps) {
      if (app.common) next.add(app.sid);
    }
    selected = next;
  }

  function selectAllFiltered(checked: boolean): void {
    const next = new Set(selected);
    for (const app of filtered) {
      if (checked) next.add(app.sid);
      else next.delete(app.sid);
    }
    selected = next;
  }

  async function save(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || saving) return;
    saving = true;
    error = '';
    try {
      await backend.setUwpLoopback([...selected]);
      apps = apps.map((a) => ({ ...a, exempt: selected.has(a.sid) }));
      toasts.ok(tr(`已更新 UWP 回环豁免（已放行 ${selected.size} 个应用）`, `Updated UWP loopback exemptions (${selected.size} allowed)`));
      onclose();
    } catch (cause: unknown) {
      error = messageOfError(cause);
    } finally {
      saving = false;
    }
  }
</script>

<Dialog {open} title={tr('UWP 应用回环豁免', 'UWP Loopback Exemption')} width={620} busy={saving} onclose={onclose}>
  <div class="uwp-wrap">
    <div class="uwp-note muted">
      {tr(
        'Windows 商店应用（Microsoft Store、Copilot、Xbox、邮件等）默认被禁止访问本机 127.0.0.1 代理端口。勾选应用并保存即可放行回环访问。',
        'Windows Store / UWP apps (Microsoft Store, Copilot, Xbox, Mail) are blocked from accessing 127.0.0.1 proxies by default. Check apps below to exempt them.',
      )}
    </div>

    <div class="uwp-bar">
      <label class="input search-in">
        <Icon name="search" size={14} />
        <input
          type="text"
          placeholder={tr('搜索应用名或包名…', 'Search app or package name…')}
          aria-label={tr('搜索 UWP 应用', 'Search UWP apps')}
          bind:value={query}
        />
      </label>
      <button type="button" class="btn sm" disabled={loading || saving} onclick={() => void loadApps()}>
        <Icon name="refresh" size={14} />{loading ? tr('读取中…', 'Loading…') : loaded ? tr('刷新列表', 'Refresh') : tr('读取应用列表', 'Load Apps')}
      </button>
      {#if loaded && apps.length > 0}
        <button type="button" class="btn sm" disabled={saving} onclick={selectCommon}>
          {tr('勾选常用系统应用', 'Select Common')}
        </button>
        <button type="button" class="btn sm" disabled={saving} onclick={() => selectAllFiltered(true)}>
          {tr('全选', 'All')}
        </button>
        <button type="button" class="btn sm" disabled={saving} onclick={() => selectAllFiltered(false)}>
          {tr('全不选', 'None')}
        </button>
      {/if}
    </div>

    {#if error !== ''}
      <div class="inline-error" role="alert"><Icon name="alert" /><span>{error}</span></div>
    {/if}

    {#if !loaded}
      <div class="uwp-empty muted">
        {tr('点击「读取应用列表」枚举本机已安装的 UWP / Microsoft Store 应用（通过 Windows 原生防火墙 API，无需外部工具）。', 'Click "Load Apps" to enumerate installed UWP apps via native Windows Firewall API.')}
      </div>
    {:else if filtered.length === 0}
      <div class="uwp-empty muted">
        {tr('没有匹配的 UWP 应用。', 'No matching UWP apps.')}
      </div>
    {:else}
      <div class="uwp-list" role="list">
        {#each filtered as app (app.sid)}
          <label class="uwp-row" role="listitem">
            <input
              type="checkbox"
              checked={selected.has(app.sid)}
              disabled={saving}
              onchange={(e) => toggleSid(app.sid, e.currentTarget.checked)}
            />
            <span class="uwp-info">
              <span class="uwp-title">
                <b>{app.displayName || app.name}</b>
                {#if app.common}<span class="pill">{tr('常用', 'Common')}</span>{/if}
              </span>
              <span class="mono muted uwp-pkg">{app.name}</span>
            </span>
          </label>
        {/each}
      </div>
    {/if}
  </div>

  {#snippet footer()}
    <span class="muted foot-note">
      {#if loaded}{tr(`已勾选 ${selected.size} / ${apps.length} 个应用`, `${selected.size} / ${apps.length} exempted`)}{/if}
    </span>
    <button type="button" class="btn" disabled={saving} onclick={onclose}>{tr('取消', 'Cancel')}</button>
    <button type="button" class="btn primary" disabled={!loaded || saving} onclick={() => void save()}>
      {saving ? tr('保存中…', 'Saving…') : tr('应用豁免', 'Apply Exemptions')}
    </button>
  {/snippet}
</Dialog>

<style>
  .uwp-wrap {
    display: grid;
    gap: 10px;
  }

  .uwp-note {
    font-size: 12.5px;
  }

  .uwp-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .search-in {
    flex: 1 1 180px;
    min-width: 150px;
  }

  .uwp-empty {
    padding: 20px 12px;
    text-align: center;
    font-size: 12.5px;
    border-radius: var(--r);
    background: var(--muted-soft);
  }

  .uwp-list {
    max-height: 320px;
    overflow: auto;
    display: grid;
    gap: 4px;
    padding: 4px;
    border-radius: var(--r);
    border: 1px solid var(--border);
    background: var(--surface-2);
  }

  .uwp-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 8px;
    border-radius: 6px;
    cursor: pointer;
  }

  .uwp-row:hover {
    background: var(--muted-soft);
  }

  .uwp-info {
    display: grid;
    min-width: 0;
    flex: 1;
  }

  .uwp-title {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 12.5px;
  }

  .uwp-title b {
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .uwp-pkg {
    font-size: 11px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .foot-note {
    margin-right: auto;
    font-size: 12px;
  }
</style>
