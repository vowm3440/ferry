<script lang="ts">
  import { onMount } from 'svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { rules } from '../../lib/stores/rules.svelte';
  import { adModeLabel } from '../../lib/ad-filter-view';

  let { onopen }: { onopen: () => void } = $props();
  onMount(() => {
    void rules.loadAdFiltering();
    const refresh = (): void => {
      if (document.visibilityState === 'visible' && !rules.adLoading && !rules.busy) void rules.loadAdFiltering();
    };
    const timer = window.setInterval(refresh, 5000);
    document.addEventListener('visibilitychange', refresh);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', refresh);
      rules.releaseAdFiltering();
    };
  });
</script>

<div class="card summary" data-ad-summary>
  <div class="grow">
    <b>{tr('去广告', 'Ad Filtering')}</b>
    <span class="muted">{rules.adConfig === null ? tr('正在读取…', 'Loading…') : adModeLabel(rules.adConfig.mode)}</span>
    {#if rules.adSnapshot !== null}
      <span class="num">{tr(`本次运行已拦截 ${rules.adSnapshot.totalBlocked}`, `${rules.adSnapshot.totalBlocked} blocked this session`)}</span>
    {/if}
    {#if rules.adError}<span class="error" role="status">{rules.adError}</span>{/if}
  </div>
  <button type="button" class="btn" data-ad-open onclick={onopen}>{tr('管理去广告', 'Manage Ad Filtering')}</button>
</div>

<style>
  .summary { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; padding: 12px 14px; margin-bottom: 12px; }
  .grow { flex: 1; min-width: 160px; display: flex; align-items: baseline; gap: 12px; flex-wrap: wrap; }
  .error { color: var(--text); font-size: 12px; }
</style>
