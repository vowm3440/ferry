<script lang="ts">
  import { formatBytes } from '../../lib/format';
  import { tr } from '../../lib/i18n/index.svelte';
  import { core } from '../../lib/stores/core.svelte';
  import { nav } from '../../lib/stores/nav.svelte';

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
          </div>
          <div class="bar"><i style:width="{row.ratio}%"></i></div>
        </li>
      {/each}
    </ul>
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
