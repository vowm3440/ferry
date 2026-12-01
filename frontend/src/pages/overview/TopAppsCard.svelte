<script lang="ts">
  import { formatBytes } from '../../lib/format';
  import { appName } from '../../lib/conns-view';
  import { tr } from '../../lib/i18n/index.svelte';
  import { conns } from '../../lib/stores/conns.svelte';
  import { core } from '../../lib/stores/core.svelte';
  import { nav } from '../../lib/stores/nav.svelte';

  interface AppTrafficRow {
    readonly name: string;
    readonly total: number;
    readonly conns: number;
    readonly ratio: number;
  }

  const topApps = $derived.by<readonly AppTrafficRow[]>(() => {
    if (!core.running || conns.list.length === 0) return [];
    const map = new Map<string, { total: number; conns: number }>();
    for (const item of conns.list) {
      const name = appName(item);
      const prev = map.get(name);
      const bytes = Math.max(0, item.up) + Math.max(0, item.down);
      if (prev === undefined) {
        map.set(name, { total: bytes, conns: 1 });
      } else {
        prev.total += bytes;
        prev.conns += 1;
      }
    }
    const sorted = [...map.entries()]
      .sort((a, b) => b[1].total - a[1].total || b[1].conns - a[1].conns)
      .slice(0, 5);
    const maxBytes = sorted[0]?.[1].total ?? 0;
    return sorted.map(([name, stat]) => ({
      name,
      total: stat.total,
      conns: stat.conns,
      ratio: maxBytes > 0 ? Math.max(4, Math.round((stat.total / maxBytes) * 100)) : 0,
    }));
  });
</script>

<section class="card" aria-labelledby="top-apps-title">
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
