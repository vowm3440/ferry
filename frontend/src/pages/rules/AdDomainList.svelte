<script lang="ts">
  import { tick } from 'svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { virtualRange } from '../../lib/virtual';

  let { domains, busy = false, onremove }: { domains: readonly string[]; busy?: boolean; onremove: (domain: string) => void } = $props();
  let query = $state('');
  let scrollTop = $state(0);
  let list = $state<HTMLDivElement | null>(null);
  const filtered = $derived(domains.filter((domain) => domain.includes(query.trim().toLowerCase())));
  const range = $derived(virtualRange(filtered.length, scrollTop, 200, 40, 4, 50));

  async function remove(domain: string): Promise<void> {
    const index = filtered.indexOf(domain);
    await onremove(domain);
    await tick();
    const buttons = list?.querySelectorAll<HTMLButtonElement>('button');
    buttons?.[Math.max(0, Math.min(index - range.start, buttons.length - 1))]?.focus();
  }
</script>

<label class="field"><span class="label">{tr(`搜索放行列表（${domains.length}）`, `Search allowlist (${domains.length})`)}</span><input class="control" type="search" bind:value={query} oninput={() => { scrollTop = 0; if (list) list.scrollTop = 0; }} /></label>
<div class="list" data-ad-allow-list bind:this={list} onscroll={(event) => (scrollTop = event.currentTarget.scrollTop)} role="region" aria-label={tr('放行域名', 'Allowed domains')}>
  {#if range.topPx > 0}<div style:height={`${range.topPx}px`} aria-hidden="true"></div>{/if}
  {#each filtered.slice(range.start, range.end) as domain (domain)}
    <div class="row"><code title={domain}>{domain}</code><button type="button" class="btn sm" disabled={busy} aria-label={tr(`移除放行 ${domain}`, `Remove allowance for ${domain}`)} onclick={() => void remove(domain)}>{tr('移除', 'Remove')}</button></div>
  {/each}
  {#if range.bottomPx > 0}<div style:height={`${range.bottomPx}px`} aria-hidden="true"></div>{/if}
  {#if filtered.length === 0}<p class="muted">{tr('没有匹配的放行域名', 'No matching allowed domains')}</p>{/if}
</div>

<style>
  .list { max-height: 200px; overflow: auto; scrollbar-width: thin; }
  .row { height: 40px; display: flex; align-items: center; gap: 10px; }
  code { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
