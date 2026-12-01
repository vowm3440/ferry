<!-- 节点落地出口体检箱：直接经该节点（含链式前置）探测真实出口 IP、国家地区与 ASN。 -->
<script lang="ts">
  import { copyText, type ExitInfo, type Node } from '../../lib/api';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { nodeDisplayName } from '../../lib/nodes-view';
  import { core } from '../../lib/stores/core.svelte';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';

  interface Props {
    open: boolean;
    target: Node | null;
    onclose: () => void;
  }

  let { open, target, onclose }: Props = $props();

  let probing = $state(false);
  let info = $state.raw<ExitInfo | null>(null);
  let error = $state('');
  let lastKey = '';

  async function probe(): Promise<void> {
    if (target === null || probing) return;
    if (!core.running) {
      error = tr('请先启动内核后再探测真实落地出口 IP', 'Start the core first to inspect real exit IP');
      return;
    }
    probing = true;
    error = '';
    info = null;
    const res = await nodes.inspectExit(target.id);
    probing = false;
    if (res.ok) info = res.info;
    else error = res.message;
  }

  $effect(() => {
    const key = open && target !== null ? target.id : '';
    if (key === lastKey) return;
    lastKey = key;
    info = null;
    error = '';
    if (key !== '') void probe();
  });

  async function copyIp(): Promise<void> {
    if (info === null || info.ip === '') return;
    try {
      await copyText(info.ip);
      toasts.ok(tr('已复制出口 IP', 'Copied exit IP'));
    } catch {
      toasts.error(tr('复制失败', 'Copy failed'));
    }
  }
</script>

<Dialog
  {open}
  title={target === null ? tr('节点出口体检', 'Exit IP Inspection') : tr(`出口体检 · ${nodeDisplayName(target)}`, `Exit Check · ${nodeDisplayName(target)}`)}
  busy={probing}
  width={460}
  onclose={onclose}
>
  <div class="box">
    {#if target !== null}
      <div class="meta-bar">
        <span class="chip mono">{target.type}</span>
        <span class="mono muted">{target.server}:{target.port}</span>
        {#if target.detour}
          <span class="pill proxy">{tr(`链式前置：${target.detourName || target.detour}`, `Chain via: ${target.detourName || target.detour}`)}</span>
        {/if}
      </div>
    {/if}

    {#if probing}
      <div class="inline-note">
        <Icon name="activity" />
        <span>{tr('正在直接经该节点出站探测真实落地 IP 与 ASN（不影响当前上网连接）…', 'Probing real egress IP & ASN directly via this outbound…')}</span>
      </div>
    {:else if error !== ''}
      <div class="inline-error" role="alert"><Icon name="alert" /><span>{error}</span></div>
    {:else if info !== null}
      <dl class="grid">
        <dt>{tr('落地出口 IP', 'Egress IP')}</dt>
        <dd class="ip-row">
          <b class="mono selectable">{info.ip}</b>
          <button type="button" class="btn sm ghost" onclick={() => void copyIp()}><Icon name="copy" size={13} />{tr('复制', 'Copy')}</button>
        </dd>
        <dt>{tr('国家 / 地区', 'Location')}</dt>
        <dd>{[info.countryCode, info.country, info.region, info.city].filter(Boolean).join(' · ') || '—'}</dd>
        <dt>ASN</dt>
        <dd class="mono">{info.asn || '—'}</dd>
        <dt>{tr('运营商 / 组织', 'ISP / Org')}</dt>
        <dd>{info.org || '—'}</dd>
        <dt>{tr('探测耗时', 'Probe RTT')}</dt>
        <dd class="num">{info.latencyMs} ms {info.source ? `(${info.source})` : ''}</dd>
      </dl>
    {/if}
  </div>

  {#snippet footer()}
    <button type="button" class="btn" disabled={probing} onclick={() => void probe()}>
      <Icon name="refresh" />{tr('重新探测', 'Re-probe')}
    </button>
    <button type="button" class="btn primary" onclick={onclose}>{tr('关闭', 'Close')}</button>
  {/snippet}
</Dialog>

<style>
  .box {
    display: grid;
    gap: 12px;
  }

  .meta-bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    font-size: 12px;
  }

  .grid {
    display: grid;
    grid-template-columns: 110px minmax(0, 1fr);
    gap: 8px 12px;
    margin: 0;
    padding: 12px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid var(--border);
    font-size: 13px;
  }

  dt {
    color: var(--text-3);
  }

  dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .ip-row {
    display: flex;
    align-items: center;
    gap: 8px;
  }
</style>
