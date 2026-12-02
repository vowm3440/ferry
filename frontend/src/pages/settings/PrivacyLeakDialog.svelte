<script lang="ts">
  import { messageOfError, type LeakEndpointResult, type LeakReport } from '../../lib/api';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { connection } from '../../lib/stores/connection.svelte';

  interface Props {
    open: boolean;
    onclose: () => void;
  }

  let { open, onclose }: Props = $props();

  let running = $state(false);
  let report = $state.raw<LeakReport | null>(null);
  let error = $state('');

  async function runCheck(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || running) return;
    running = true;
    error = '';
    try {
      report = await backend.inspectLeaks();
    } catch (cause: unknown) {
      error = messageOfError(cause);
    } finally {
      running = false;
    }
  }

  function overallLabel(level: string): string {
    if (level === 'safe') return tr('防护良好', 'Protected');
    if (level === 'leak') return tr('存在潜在泄漏风险', 'Leak Risk Detected');
    return tr('建议进一步加固', 'Review Recommended');
  }

  function endpointSummary(ep: LeakEndpointResult): string {
    if (!ep.ok) return ep.error || tr('未连通 / 已屏蔽', 'Unavailable / Blocked');
    const parts = [ep.ip ?? ''];
    if (ep.country) parts.push(ep.country);
    if (ep.org) parts.push(ep.org);
    if (ep.latencyMs) parts.push(`${ep.latencyMs} ms`);
    return parts.filter(Boolean).join(' · ');
  }
</script>

<Dialog {open} title={tr('隐私与泄漏自检', 'Privacy & Leak Inspector')} width={620} onclose={onclose}>
  <div class="leak-wrap">
    <div class="leak-head">
      <span class="muted">
        {tr(
          '并发比对直连与代理 IPv4 / IPv6 出口，并检查加密 DNS、TUN 严格路由、QUIC 与 WebRTC 防护状态。',
          'Concurrently compares direct vs. proxy IPv4/IPv6 exits and audits encrypted DNS, TUN strict route, QUIC, and WebRTC posture.',
        )}
      </span>
      <button type="button" class="btn sm primary" disabled={running} onclick={() => void runCheck()}>
        <Icon name="shield" size={14} />{running ? tr('检测中…', 'Inspecting…') : report === null ? tr('开始检测', 'Run Check') : tr('重新检测', 'Re-check')}
      </button>
    </div>

    {#if error !== ''}
      <div class="inline-error" role="alert"><Icon name="alert" /><span>{error}</span></div>
    {/if}

    {#if report !== null}
      <div class="overall" class:safe={report.overall === 'safe'} class:warn={report.overall === 'warn'} class:leak={report.overall === 'leak'}>
        <Icon name={report.overall === 'safe' ? 'check' : 'alert'} size={16} />
        <b>{overallLabel(report.overall)}</b>
        <span class="pill mono">{report.coreRunning ? tr(`运行中 · ${report.mode}`, `Running · ${report.mode}`) : tr('内核未运行', 'Core Stopped')}</span>
      </div>

      <div class="ep-grid">
        <div class="ep-card">
          <span class="ep-title">{tr('本地直连 IPv4', 'Direct IPv4')}</span>
          <span class="mono ep-val" class:muted={!report.directIpv4.ok}>{endpointSummary(report.directIpv4)}</span>
        </div>
        <div class="ep-card">
          <span class="ep-title">{tr('代理出口 IPv4', 'Proxy IPv4')}</span>
          <span class="mono ep-val" class:muted={!report.proxyIpv4.ok}>{endpointSummary(report.proxyIpv4)}</span>
        </div>
        <div class="ep-card">
          <span class="ep-title">{tr('本地直连 IPv6', 'Direct IPv6')}</span>
          <span class="mono ep-val" class:muted={!report.directIpv6.ok}>{endpointSummary(report.directIpv6)}</span>
        </div>
        <div class="ep-card">
          <span class="ep-title">{tr('代理出口 IPv6', 'Proxy IPv6')}</span>
          <span class="mono ep-val" class:muted={!report.proxyIpv6.ok}>{endpointSummary(report.proxyIpv6)}</span>
        </div>
      </div>

      <div class="findings">
        {#each report.findings as f, idx (idx)}
          <div class="finding" class:ok={f.level === 'ok'} class:warn={f.level === 'warn'} class:leak={f.level === 'leak'}>
            <span class="dot"></span>
            <div class="f-body">
              <b>{f.title}</b>
              <p class="muted">{f.detail}</p>
            </div>
          </div>
        {/each}
      </div>
    {:else if !running}
      <div class="empty-hint muted">
        {tr('点击右上角「开始检测」，结果仅在本地展示，不会上传任何配置。', 'Click "Run Check" to inspect locally. No config data is uploaded.')}
      </div>
    {/if}
  </div>

  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{tr('关闭', 'Close')}</button>
  {/snippet}
</Dialog>

<style>
  .leak-wrap {
    display: grid;
    gap: 12px;
  }

  .leak-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    font-size: 12.5px;
  }

  .leak-head span {
    flex: 1 1 280px;
  }

  .overall {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 10px 12px;
    border-radius: var(--r);
    border: 1px solid var(--border);
    background: var(--surface-2);
    font-size: 13px;
  }

  .overall.safe {
    border-color: color-mix(in srgb, var(--ok) 45%, transparent);
    color: var(--ok);
  }

  .overall.warn {
    border-color: color-mix(in srgb, var(--warn) 45%, transparent);
    color: var(--warn);
  }

  .overall.leak {
    border-color: color-mix(in srgb, var(--err) 50%, transparent);
    color: var(--err);
  }

  .overall .pill {
    margin-left: auto;
    color: var(--text-2);
  }

  .ep-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px;
  }

  .ep-card {
    display: grid;
    gap: 4px;
    padding: 8px 10px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid var(--border);
  }

  .ep-title {
    font-size: 11.5px;
    color: var(--text-2);
  }

  .ep-val {
    font-size: 12px;
    word-break: break-all;
  }

  .findings {
    display: grid;
    gap: 6px;
  }

  .finding {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 8px 10px;
    border-radius: var(--r);
    background: var(--muted-soft);
    font-size: 12.5px;
  }

  .dot {
    width: 8px;
    height: 8px;
    margin-top: 5px;
    border-radius: 50%;
    flex-shrink: 0;
    background: var(--text-3);
  }

  .finding.ok .dot {
    background: var(--ok);
  }

  .finding.warn .dot {
    background: var(--warn);
  }

  .finding.leak .dot {
    background: var(--err);
  }

  .f-body b {
    display: block;
    font-weight: 500;
  }

  .f-body p {
    margin: 2px 0 0;
    font-size: 12px;
  }

  .empty-hint {
    padding: 20px 12px;
    text-align: center;
    font-size: 12.5px;
    border-radius: var(--r);
    background: var(--muted-soft);
  }

  @media (max-width: 560px) {
    .ep-grid {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
