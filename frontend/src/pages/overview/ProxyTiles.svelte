<script lang="ts">
  import { CAP_SYS_PROXY, CAP_TUN } from '../../lib/api';
  import Icon from '../../lib/components/Icon.svelte';
  import Switch from '../../lib/components/Switch.svelte';
  import { i18n, tr } from '../../lib/i18n/index.svelte';
  import { caps } from '../../lib/stores/caps.svelte';
  import { core } from '../../lib/stores/core.svelte';
  import { settings } from '../../lib/stores/settings.svelte';
  import { system } from '../../lib/stores/system.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import { sysProxyTile, tunTile } from '../../lib/system-view';
  import TunControls from './TunControls.svelte';

  const tile = $derived(
    (void i18n.locale,
    sysProxyTile({
      capsLoaded: caps.loaded,
      capable: caps.has(CAP_SYS_PROXY),
      status: system.proxy,
      error: system.proxyError,
      running: core.running,
      busy: false,
      mixedPort: settings.value?.mixedPort ?? 0,
    })),
  );

  const failed = $derived(caps.has(CAP_SYS_PROXY) && system.proxyError !== '');
  const canTun = $derived(caps.has(CAP_TUN));
  const tun = $derived((void i18n.locale, tunTile(system.service, system.tun)));
  const tunRunning = $derived(tun.action === 'toggle' && system.tun?.running === true);

  async function toggle(next: boolean): Promise<void> {
    if (system.proxyBusy) return;
    const result = await system.setSysProxy(next);
    if (result.ok) toasts.ok(next ? tr('系统代理已开启', 'System proxy enabled') : tr('系统代理已关闭', 'System proxy disabled'));
    else toasts.error(result.message);
  }
</script>

<div class="toggles">
  <div class="tile" class:on={tile.on} data-tile="sysproxy">
    <div class="ic"><Icon name="sysproxy" /></div>
    <div class="grow">
      <div class="t">{tr('系统代理', 'System Proxy')}</div>
      <div class="d">
        {#if tile.address !== ''}
          <span class="mono selectable">{tile.address}</span>
          <span class="sep" aria-hidden="true">·</span>
        {/if}
        <span class:bad={failed}>{tile.detail}</span>
      </div>
    </div>
    {#if failed}
      <button type="button" class="btn sm" onclick={() => void system.refresh()}>{tr('重试', 'Retry')}</button>
    {:else}
      <Switch
        checked={tile.on}
        disabled={!tile.canToggle}
        label={tile.canToggle ? tr('系统代理', 'System Proxy') : tr(`系统代理（${tile.detail}）`, `System Proxy (${tile.detail})`)}
        onchange={(next) => void toggle(next)}
      />
    {/if}
  </div>

  {#if canTun}
    <div class="tile" class:on={tunRunning} class:off={tun.action !== 'toggle'} data-tile="tun">
      <div class="ic"><Icon name="shield" /></div>
      <div class="grow">
        <div class="t">{tr('TUN 模式', 'TUN Mode')}</div>
        <div class="d">{tun.detail}</div>
      </div>
      <TunControls action={tun.action} />
    </div>
  {:else}
    <div class="tile off" data-tile="tun">
      <div class="ic"><Icon name="shield" /></div>
      <div class="grow">
        <div class="t">{tr('TUN 模式', 'TUN Mode')} <span class="pill">{tr('未开放', 'Unavailable')}</span></div>
        <div class="d">{tr('需要特权服务，当前版本不提供', 'Requires privileged service; unavailable in this backend')}</div>
      </div>
    </div>
  {/if}
</div>

<style>
  .toggles {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 10px;
  }

  .tile {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px;
    min-width: 0;
    border-radius: var(--r);
    border: 1px solid var(--border);
    background: var(--surface);
    transition:
      border-color var(--dur) var(--ease),
      background var(--dur) var(--ease);
  }

  .tile.on {
    border-color: var(--accent-ring);
    background: linear-gradient(0deg, var(--accent-soft), var(--accent-soft)), var(--surface);
  }

  .tile.off {
    flex-wrap: wrap;
    background: var(--surface-2);
  }

  .tile.off .grow {
    flex-basis: 130px;
  }

  .ic {
    width: 30px;
    height: 30px;
    flex: none;
    border-radius: 8px;
    display: grid;
    place-items: center;
    background: var(--surface-3);
    color: var(--text-2);
  }

  .tile.on .ic {
    background: var(--accent);
    color: #fff;
  }

  .grow {
    flex: 1;
    min-width: 0;
  }

  .t {
    font-weight: 600;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }

  .tile.off .t {
    color: var(--text-2);
  }

  .d {
    font-size: 12px;
    color: var(--text-3);
    overflow-wrap: anywhere;
  }

  .sep {
    margin: 0 2px;
  }

  .bad {
    color: var(--err);
  }

  @container content (max-width: 720px) {
    .toggles {
      grid-template-columns: 1fr;
    }
  }
</style>
