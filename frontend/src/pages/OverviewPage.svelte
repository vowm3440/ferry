<script lang="ts">
  import Icon from '../lib/components/Icon.svelte';
  import { tr } from '../lib/i18n/index.svelte';
  import { core } from '../lib/stores/core.svelte';
  import { scenes } from '../lib/stores/scenes.svelte';
  import { toasts } from '../lib/stores/toasts.svelte';
  import HeroCard from './overview/HeroCard.svelte';
  import StatTiles from './overview/StatTiles.svelte';
  import TopAppsCard from './overview/TopAppsCard.svelte';
  import TrafficCard from './overview/TrafficCard.svelte';
  import UsageCard from './overview/UsageCard.svelte';

  const sceneStatus = $derived(scenes.status);

  async function toggleScenePause(): Promise<void> {
    if (sceneStatus === null || scenes.busy) return;
    const result = await scenes.setPaused(!sceneStatus.paused);
    if (!result.ok) toasts.error(result.message);
  }
</script>

<section class="page" aria-labelledby="overview-title">
  <div class="page-head">
    <h1 id="overview-title">{tr('概览', 'Overview')}</h1>
    {#if sceneStatus !== null && sceneStatus.autoEnabled}
      <div class="actions">
        <div class="scene-pill" title={sceneStatus.network.ssid || ''}>
          <Icon name="wifi" size={13} />
          <span>{sceneStatus.activeSceneName || tr('未命中场景', 'No Scene')}</span>
          {#if sceneStatus.paused}
            <span class="pill">{tr('已暂停', 'Paused')}</span>
          {:else if sceneStatus.manualOverride}
            <span class="pill">{tr('手动覆盖', 'Override')}</span>
          {/if}
          <button type="button" class="btn sm ghost" aria-disabled={scenes.busy} onclick={() => void toggleScenePause()}>
            {sceneStatus.paused ? tr('恢复', 'Resume') : tr('暂停', 'Pause')}
          </button>
        </div>
      </div>
    {/if}
  </div>

  {#if core.loadError !== ''}
    <div class="inline-error load-error" role="alert">
      <Icon name="alert" />
      <span class="grow selectable">{tr(`读取内核状态失败：${core.loadError}`, `Failed to load core status: ${core.loadError}`)}</span>
      <button type="button" class="btn sm" onclick={() => void core.refresh()}>{tr('重试', 'Retry')}</button>
    </div>
  {/if}

  <div class="ov">
    <HeroCard />
    <TrafficCard />
    <div class="span2"><StatTiles /></div>
    <UsageCard />
    <TopAppsCard />
  </div>
</section>

<style>
  .ov {
    display: grid;
    grid-template-columns: minmax(0, 1.3fr) minmax(0, 1fr);
    gap: 12px;
  }

  .span2 {
    grid-column: span 2;
  }

  .load-error {
    align-items: center;
    margin-bottom: 12px;
  }

  .grow {
    flex: 1;
    min-width: 0;
  }

  .scene-pill {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 3px 6px 3px 10px;
    border-radius: 999px;
    background: var(--surface);
    border: 1px solid var(--border);
    font-size: 12px;
    color: var(--text-2);
  }

  @container content (max-width: 860px) {
    .ov {
      grid-template-columns: minmax(0, 1fr);
    }

    .span2 {
      grid-column: auto;
    }
  }
</style>
