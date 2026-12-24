<script lang="ts">
  import { tr } from '../../lib/i18n/index.svelte';
  import { rules } from '../../lib/stores/rules.svelte';
  import { virtualRange } from '../../lib/virtual';
  let { onallow }: { onallow: (domain: string) => void } = $props();
  let recent = $state(false);
  let scrollTop = $state(0);
  let list = $state<HTMLDivElement | null>(null);
  const snapshot = $derived(rules.adSnapshot);
  const rows = $derived(recent
    ? (snapshot?.recent ?? []).map((item) => ({ domain: item.domain, detail: `${item.layer.toUpperCase()} · ${new Date(item.time).toLocaleTimeString()}` }))
    : (snapshot?.topDomains ?? []).map((item) => ({ domain: item.domain, detail: String(item.count) })));
  const range = $derived(virtualRange(rows.length, scrollTop, 200, 40, 4, 50));
</script>

<section aria-label={tr('拦截统计', 'Blocking Statistics')}>
  <h3>{tr('拦截统计', 'Blocking Statistics')}</h3>
  <p class="muted">{tr('仅统计本次内核运行；停止后清零。', 'Counts cover the current core session and reset when stopped.')}</p>
  {#if snapshot}
    <p class="num">DNS: {snapshot.dnsBlocked} · {tr('路由', 'Route')}: {snapshot.routeBlocked} · {tr('总计', 'Total')}: {snapshot.totalBlocked}</p>
    {#if snapshot.overflowEvents > 0}<p class="muted">{tr(`已聚合 ${snapshot.overflowEvents} 条超出容量的事件`, `${snapshot.overflowEvents} overflow events aggregated`)}</p>{/if}
  {/if}
  <label class="toggle"><input type="checkbox" bind:checked={recent} onchange={() => { scrollTop = 0; if (list) list.scrollTop = 0; }} />{tr('显示最近拦截（取消勾选查看热门域名）', 'Show recent blocks (uncheck for top domains)')}</label>
  <div class="list" bind:this={list} onscroll={(event) => (scrollTop = event.currentTarget.scrollTop)} role="region" aria-label={recent ? tr('最近拦截', 'Recent blocks') : tr('热门拦截域名', 'Top blocked domains')}>
    {#if range.topPx > 0}<div aria-hidden="true" style:height={`${range.topPx}px`}></div>{/if}
    {#each rows.slice(range.start, range.end) as item, index (`${index + range.start}-${item.domain}`)}
      <div class="row"><code title={item.domain}>{item.domain}</code><span class="muted num">{item.detail}</span><button type="button" class="btn sm" disabled={rules.busy} aria-label={tr(`放行 ${item.domain}`, `Allow ${item.domain}`)} onclick={() => onallow(item.domain)}>{tr('放行', 'Allow')}</button></div>
    {/each}
    {#if range.bottomPx > 0}<div aria-hidden="true" style:height={`${range.bottomPx}px`}></div>{/if}
    {#if rows.length === 0}<p class="muted">{tr('本次运行暂无拦截记录', 'No blocks recorded this session')}</p>{/if}
  </div>
</section>

<style>
  h3 { margin: 0; font-size: 14px; }
  .toggle { display: flex; gap: 8px; align-items: center; }
  .list { max-height: 200px; overflow: auto; scrollbar-width: thin; }
  .row { height: 40px; display: flex; align-items: center; gap: 10px; }
  code { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .num { white-space: nowrap; }
</style>
