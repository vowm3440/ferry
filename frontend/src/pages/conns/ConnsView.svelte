<!--
  连接页的内容区。放在 CapGate 里面：能渲染到这里，说明后端公布了 connections 能力。
  挂载期间才让 conns store 工作，离开页面就停。
-->
<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import EmptyState from '../../lib/components/EmptyState.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import { CAP_RULES, CAP_TELEMETRY_STREAM, type Connection } from '../../lib/api';
  import { tr } from '../../lib/i18n/index.svelte';
  import {
    filterConnections,
    rateText,
    sortConnections,
    totalRates,
    type ActionFilter,
    type ConnSortKey,
    type SortDir,
  } from '../../lib/conns-view';
  import { caps } from '../../lib/stores/caps.svelte';
  import { conns } from '../../lib/stores/conns.svelte';
  import { core } from '../../lib/stores/core.svelte';
  import { nav } from '../../lib/stores/nav.svelte';
  import { ruleDraft } from '../../lib/stores/rule-draft.svelte';
  import { rules } from '../../lib/stores/rules.svelte';
  import { system } from '../../lib/stores/system.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import ConnRuleDialog from './ConnRuleDialog.svelte';
  import ConnTable from './ConnTable.svelte';

  interface Props {
    query: string;
    action: ActionFilter;
    onclearfilter: () => void;
  }

  let { query, action, onclearfilter }: Props = $props();

  /** 正在为它预填规则的连接 id。 */
  let drafting = $state('');
  let quickConn = $state.raw<Connection | null>(null);
  let sortKey = $state<ConnSortKey>('time');
  let sortDir = $state<SortDir>('desc');
  let hoverFreeze = $state(false);
  let frozenOrder = $state.raw<readonly string[]>([]);

  const filtering = $derived(query.trim() !== '' || action !== 'all');
  const sorted = $derived(sortConnections(filterConnections(conns.list, query, action), sortKey, sortDir, conns.rates));
  const matched = $derived.by<readonly Connection[]>(() => {
    if (!hoverFreeze || frozenOrder.length === 0) return sorted;
    const byId = new Map(sorted.map((item) => [item.id, item]));
    const kept: Connection[] = [];
    for (const id of frozenOrder) {
      const item = byId.get(id);
      if (item !== undefined) {
        kept.push(item);
        byId.delete(id);
      }
    }
    for (const extra of byId.values()) kept.push(extra);
    return kept;
  });
  const totals = $derived(totalRates(conns.rates));
  const coreBusy = $derived(system.serviceBusy);

  function toggleSort(key: ConnSortKey): void {
    hoverFreeze = false;
    frozenOrder = [];
    if (sortKey === key) {
      sortDir = sortDir === 'desc' ? 'asc' : 'desc';
    } else {
      sortKey = key;
      sortDir = key === 'process' ? 'asc' : 'desc';
    }
  }

  function handleHoverChange(hovering: boolean): void {
    hoverFreeze = hovering;
    frozenOrder = hovering ? sorted.map((item) => item.id) : [];
  }

  onMount(() => {
    conns.activate();
    return () => conns.deactivate();
  });

  const canReadRules = $derived(caps.has(CAP_RULES));
  $effect(() => {
    if (canReadRules) rules.ensureLoaded();
  });

  // 内核启停之后重新读取一次：停止后后端不再推送，列表不能停在旧数据上。
  let seenRunning: boolean | null = null;
  $effect(() => {
    const running = core.running;
    untrack(() => {
      if (seenRunning !== null && seenRunning !== running && !caps.has(CAP_TELEMETRY_STREAM)) void conns.refresh();
      seenRunning = running;
    });
  });

  async function closeOne(conn: Connection): Promise<void> {
    if (conns.closing.has(conn.id)) return;
    const result = await conns.close(conn.id);
    if (!result.ok) toasts.error(result.message);
  }

  async function createRule(conn: Connection): Promise<void> {
    if (drafting !== '') return;
    drafting = conn.id;
    try {
      const result = await conns.ruleFromConnection(conn.id);
      if (!result.ok) {
        toasts.error(result.message);
        return;
      }
      ruleDraft.offer(result.rule);
      nav.go('rules');
    } finally {
      drafting = '';
    }
  }

  function jumpToRule(ruleId: string): void {
    ruleDraft.focusRule(ruleId);
    nav.go('rules');
  }

  async function startCore(): Promise<void> {
    if (coreBusy) return;
    const result = await core.start();
    if (!result.ok) toasts.error(result.message);
  }
</script>

{#if canReadRules && rules.error !== ''}
  <div class="inline-error gap" role="alert">
    <Icon name="alert" />
    <span class="grow">{tr(`读取规则失败：${rules.error}`, `Failed to load rules: ${rules.error}`)}</span>
    <button type="button" class="btn sm" disabled={rules.loading} onclick={() => void rules.refresh()}>{tr('重试', 'Retry')}</button>
  </div>
{/if}

{#if !core.running}
  <div class="card">
    <EmptyState icon="conns" title={tr('内核未运行', 'Core Stopped')} description={tr('启动内核后，这里会实时显示经过 Ferry 的活动连接。', 'Start core to view real-time active connections routed through Ferry.')}>
      <button
        type="button"
        class="btn"
        disabled={core.state === null}
        aria-disabled={coreBusy}
        onclick={() => void startCore()}
      >
        {core.transitioning ? tr('处理中…', 'Working…') : tr('启动内核', 'Start Core')}
      </button>
    </EmptyState>
  </div>
{:else if !conns.loaded}
  <div class="card">
    {#if conns.error !== ''}
      <EmptyState icon="alert" tone="error" title={tr('无法读取连接', 'Failed to Load Connections')} description={conns.error}>
        <button type="button" class="btn" onclick={() => void conns.refresh()}>{tr('重试', 'Retry')}</button>
      </EmptyState>
    {:else}
      <EmptyState icon="conns" title={tr('正在读取连接…', 'Loading connections…')} description={tr('正在向桌面后端请求活动连接。', 'Requesting active connections from backend.')} />
    {/if}
  </div>
{:else}
  {#if conns.error !== ''}
    <div class="inline-error gap" role="alert">
      <Icon name="alert" />
      <span class="grow">{tr(`刷新连接失败：${conns.error}`, `Failed to refresh connections: ${conns.error}`)}</span>
      <button type="button" class="btn sm" onclick={() => void conns.refresh()}>{tr('重试', 'Retry')}</button>
    </div>
  {/if}

  <div class="summary" aria-live="off">
    <b class="num">{tr(`${conns.list.length} 个活动连接`, `${conns.list.length} active connections`)}</b>
    <span class="num" title={tr('全部连接的下载速率', 'Total download speed')}><span class="down" aria-hidden="true">↓</span><span class="sr-only">{tr('下载', 'Download')}</span> {rateText(totals?.down)}</span>
    <span class="num" title={tr('全部连接的上传速率', 'Total upload speed')}><span class="up" aria-hidden="true">↑</span><span class="sr-only">{tr('上传', 'Upload')}</span> {rateText(totals?.up)}</span>
    {#if filtering}
      <span class="num">{tr(`匹配 ${matched.length} 条`, `${matched.length} matched`)}</span>
    {/if}
    {#if conns.paused}
      <span class="pill warn">{tr('已暂停刷新', 'Paused')}</span>
    {/if}
  </div>

  {#if conns.list.length === 0}
    <div class="card">
      <EmptyState icon="conns" title={tr('当前没有活动连接', 'No Active Connections')} description={tr('有应用通过 Ferry 联网时，连接会出现在这里。', 'Active connections routed through Ferry will appear here.')} />
    </div>
  {:else if matched.length === 0}
    <div class="card">
      <EmptyState icon="search" title={tr('没有匹配的连接', 'No Matching Connections')} description={tr('换一个关键词，或清除筛选条件后再试。', 'Try another keyword or clear your filters.')}>
        <button type="button" class="btn" onclick={onclearfilter}>{tr('清除筛选', 'Clear Filters')}</button>
      </EmptyState>
    </div>
  {:else}
    <div class="card table-card">
      <ConnTable
        rows={matched}
        rates={conns.rates}
        now={conns.now}
        closing={conns.closing}
        {drafting}
        canCreateRule={caps.has(CAP_RULES)}
        {sortKey}
        {sortDir}
        onsort={toggleSort}
        onhoverchange={handleHoverChange}
        onclose={(conn: Connection) => void closeOne(conn)}
        oncreaterule={(conn: Connection) => void createRule(conn)}
        onquickrule={(conn: Connection) => (quickConn = conn)}
        onallowad={(conn: Connection) => {
          if (conn.host) void rules.allowAdDomain(conn.host).then((result) => result.ok
            ? toasts.ok(tr(`已放行 ${conn.host}`, `Allowed ${conn.host}`))
            : toasts.error(result.message));
        }}
        onjumprule={jumpToRule}
      />
    </div>
    {#if quickConn !== null}
      <ConnRuleDialog conn={quickConn} onclose={() => (quickConn = null)} onjumprule={jumpToRule} />
    {/if}
  {/if}
{/if}

<style>
  .gap {
    align-items: center;
    margin-bottom: 12px;
  }

  .grow {
    flex: 1;
    min-width: 0;
  }

  .summary {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 18px;
    min-height: 20px;
    margin-bottom: 10px;
    font-size: 12px;
    color: var(--text-2);
  }

  .summary b {
    font-weight: 600;
  }

  .down {
    color: var(--accent-strong);
  }

  .up {
    color: var(--chart-up);
  }

  .table-card {
    padding: 4px 6px;
  }
</style>
