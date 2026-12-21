<script lang="ts">
  import { onDestroy, type Component } from 'svelte';
  import { formatBytes } from '../../lib/format';
  import Icon from '../../lib/components/Icon.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { lazyComponent } from '../../lib/lazy-component';
  import { connection } from '../../lib/stores/connection.svelte';
  import { core } from '../../lib/stores/core.svelte';
  import { nav } from '../../lib/stores/nav.svelte';
  const loadApplicationPicker = lazyComponent(() => import('../rules/ApplicationPickerDialog.svelte'));
  let bindingQuery = $state('');
  let ApplicationPicker = $state<Component<{ mode: 'bind'; initialQuery: string; onclose: () => void }> | null>(null);
  let pickerLoading = $state(false);
  let pickerError = $state('');
  let pickerRules: typeof import('../../lib/stores/rules.svelte').rules | null = null;
  let ownsPickerRules = false;
  let alive = true;

  function closePicker(): void {
    bindingQuery = '';
    if (ownsPickerRules && nav.current !== 'rules' && nav.current !== 'conns') pickerRules?.detach();
    ownsPickerRules = false;
    pickerRules = null;
  }

  onDestroy(() => {
    alive = false;
    closePicker();
  });

  async function openPicker(query: string): Promise<void> {
    bindingQuery = query;
    pickerError = '';
    if (ApplicationPicker !== null || pickerLoading) return;
    pickerLoading = true;
    try {
      const [component, { rules }] = await Promise.all([
        loadApplicationPicker(),
        import('../../lib/stores/rules.svelte'),
      ]);
      if (!alive) return;
      const backend = connection.backend;
      if (backend === null) throw new Error(tr('桌面后端尚未就绪', 'Desktop backend is not ready'));
      pickerRules = rules;
      if (!rules.attached) {
        ownsPickerRules = true;
        await rules.attach(backend);
      }
      if (!alive) {
        closePicker();
        return;
      }
      ApplicationPicker = component;
    } catch (error: unknown) {
      pickerError = error instanceof Error ? error.message : tr('无法加载应用选择器', 'Unable to load application picker');
    } finally {
      pickerLoading = false;
    }
  }

  interface AppTrafficRow {
    readonly name: string;
    readonly total: number;
    readonly conns: number;
    readonly ratio: number;
  }

  const topApps = $derived.by<readonly AppTrafficRow[]>(() => {
    const raw = core.traffic?.topApps;
    if (!core.running || raw === undefined || raw.length === 0) return [];
    const maxBytes = raw[0]?.totalBytes ?? 0;
    return raw.slice(0, 5).map((item) => ({
      name: item.name || tr('未知应用', 'Unknown App'),
      total: Math.max(0, item.totalBytes),
      conns: Math.max(0, item.conns),
      ratio: maxBytes > 0 ? Math.max(4, Math.round((Math.max(0, item.totalBytes) / maxBytes) * 100)) : 0,
    }));
  });
</script>

<section class="card top-apps" aria-labelledby="top-apps-title">
  <div class="card-head">
    <span id="top-apps-title">{tr('活跃应用 Top 5', 'Top 5 Active Apps')}</span>
    <button type="button" class="btn sm right" onclick={() => nav.go('conns')}>{tr('查看连接', 'Connections')}</button>
  </div>

  {#if !core.running}
    <div class="empty">{tr('启动内核后，这里将按活跃连接实时统计进程流量排行。', 'Start core to see live per-process traffic rankings.')}</div>
  {:else if topApps.length === 0}
    <div class="empty">{tr('当前暂无活跃应用连接。', 'No active app connections yet.')}</div>
  {:else}
    <ul class="list">
      {#each topApps as row (row.name)}
        <li class="item">
          <div class="row-top">
            <span class="name" title={row.name}>{row.name}</span>
            <span class="meta num">{row.conns} {tr('连接', 'conns')} · <b>{formatBytes(row.total)}</b></span>
            <button type="button" class="btn sm quick-bind" aria-label={tr(`为 ${row.name} 按应用添加规则`, `Add an application rule for ${row.name}`)} title={tr('按应用添加规则', 'Add app rule')} aria-busy={pickerLoading} onclick={() => void openPicker(row.name)}><Icon name="plus" /></button>
          </div>
          <div class="bar"><i style:width="{row.ratio}%"></i></div>
        </li>
      {/each}
    </ul>
  {/if}
  {#if pickerError !== ''}
    <div class="picker-error" role="alert">
      <span>{pickerError}</span>
      <button type="button" class="btn sm" onclick={() => void openPicker(bindingQuery)}>{tr('重试', 'Retry')}</button>
    </div>
  {/if}
  {#if bindingQuery !== '' && ApplicationPicker !== null}
    <ApplicationPicker mode="bind" initialQuery={bindingQuery} onclose={closePicker} />
  {/if}
</section>

<style>
  .top-apps {
    contain: layout paint;
  }

  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 10px;
  }

  .item {
    display: grid;
    gap: 5px;
  }

  .row-top {
    display: flex;
    align-items: baseline;
    gap: 8px;
    font-size: 12.5px;
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 500;
  }

  .quick-bind { flex: none; width: 28px; height: 28px; padding: 0; }
  .picker-error { display: flex; align-items: center; gap: 8px; margin-top: 8px; color: var(--err); font-size: 12px; }

  .meta {
    flex: none;
    font-size: 12px;
    color: var(--text-3);
  }

  .meta b {
    color: var(--text);
    font-weight: 600;
  }

  .empty {
    font-size: 12px;
    color: var(--text-3);
    padding: 6px 0;
  }
</style>
