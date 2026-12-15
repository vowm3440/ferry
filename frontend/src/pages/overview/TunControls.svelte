<script lang="ts">
  import Switch from '../../lib/components/Switch.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { system } from '../../lib/stores/system.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import type { TunTile } from '../../lib/system-view';

  let { action }: Pick<TunTile, 'action'> = $props();
  const tunEnabled = $derived(system.tun?.enabled === true);
  const busy = $derived(system.serviceBusy);

  async function toggleTun(next: boolean): Promise<void> {
    if (busy) return;
    const result = await system.setTun(next);
    if (result.ok) toasts.ok(next ? tr('TUN 模式已启用', 'TUN mode enabled') : tr('TUN 模式已关闭', 'TUN mode disabled'));
    else toasts.error(result.message);
  }

  async function prepareService(): Promise<void> {
    if (busy) return;
    const result = await system.runServiceAction(action === 'install' ? 'install' : 'repair');
    if (result.ok) toasts.ok(tr('系统服务已就绪，正在重启软件与内核…', 'Service ready; restarting Ferry and core…'));
    else toasts.error(result.message);
  }
</script>

{#if action === 'toggle'}
  <Switch checked={tunEnabled} disabled={busy} label={tr('TUN 模式', 'TUN Mode')} onchange={(next) => void toggleTun(next)} />
{:else if action === 'retry'}
  <button type="button" class="btn sm" disabled={busy} onclick={() => void system.refresh()}>{tr('重新检测', 'Check again')}</button>
{:else}
  <div class="actions">
    <button type="button" class="btn sm" aria-disabled={busy} onclick={() => void prepareService()}>
      {#if system.serviceAction !== ''}
        {tr('处理中…', 'Working…')}
      {:else if action === 'install'}
        {tr('安装服务', 'Install')}
      {:else if action === 'repair'}
        {tr('修复服务', 'Repair')}
      {:else}
        {tr('启动服务', 'Start')}
      {/if}
    </button>
    {#if tunEnabled}
      <button type="button" class="btn sm ghost" aria-disabled={busy} onclick={() => void toggleTun(false)}>
        {tr('关闭 TUN', 'Disable TUN')}
      </button>
    {/if}
  </div>
{/if}

<style>
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    margin-left: auto;
    color: var(--text);
  }
</style>
