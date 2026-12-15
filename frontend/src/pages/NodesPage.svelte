<script lang="ts">
  import { CAP_LATENCY, CAP_NODE_DETOUR, CAP_NODE_GROUPS, LATENCY_TIMEOUT, type Group, type Node } from '../lib/api';
  import ConfirmDialog from '../lib/components/ConfirmDialog.svelte';
  import EmptyState from '../lib/components/EmptyState.svelte';
  import Icon from '../lib/components/Icon.svelte';
  import LazyView from '../lib/components/LazyView.svelte';
  import Segmented from '../lib/components/Segmented.svelte';
  import Switch from '../lib/components/Switch.svelte';
  import { i18n, tr } from '../lib/i18n/index.svelte';
  import { lazyComponent } from '../lib/lazy-component';
  import { buildGroupViews, latencyTargets, type MemberView, type NodeFilter, type NodeSort } from '../lib/nodes-view';
  import { caps } from '../lib/stores/caps.svelte';
  import { core } from '../lib/stores/core.svelte';
  import { nav } from '../lib/stores/nav.svelte';
  import { nodes } from '../lib/stores/nodes.svelte';
  import { system } from '../lib/stores/system.svelte';
  import { toasts } from '../lib/stores/toasts.svelte';
  import GroupDialog from './nodes/GroupDialog.svelte';
  import GroupSection from './nodes/GroupSection.svelte';
  import NodeDetourDialog from './nodes/NodeDetourDialog.svelte';
  const loadEditor = lazyComponent(() => import('./nodes/NodeEditorDialog.svelte'));
  const loadInspector = lazyComponent(() => import('./nodes/NodeInspectDialog.svelte'));

  let query = $state('');
  let sort = $state<NodeSort>('default');
  let viewMode = $state<'grid' | 'list'>('grid');
  let latencyMode = $state<'http' | 'tcp'>('http');
  let favoritesOnly = $state(false);
  /** 用户显式展开/折叠覆盖的分组状态。超过 2 个分组时默认仅展开主分组与含收藏节点的分组。 */
  let openOverrides = $state.raw<Readonly<Record<string, boolean>>>({});
  let groupDialogOpen = $state(false);
  let editingGroup = $state.raw<Group | null>(null);
  let detourDialogOpen = $state(false);
  let editingDetourNode = $state.raw<Node | null>(null);
  let nodeDialogOpen = $state(false);
  let editingNode = $state.raw<Node | null>(null);
  let cloneMode = $state(false);
  let inspectDialogOpen = $state(false);
  let inspectingNode = $state.raw<Node | null>(null);
  let confirmPrune = $state(false);

  const filter = $derived<NodeFilter>({ query, favoritesOnly, sort });
  const groups = $derived((void i18n.locale, buildGroupViews(nodes.list, filter)));
  const hasNodes = $derived(nodes.list.groups.length > 0 || nodes.list.nodes.length > 0);
  const missingBridges = $derived.by(() => {
    const names = new Set<string>();
    for (const node of nodes.list.nodes) {
      if (node.bridgeMissing) names.add(node.needsBridge === 'omhy' ? 'oh-my-hysteria' : 'Xray');
    }
    return [...names].join(' / ');
  });
  const filtering = $derived(query.trim() !== '' || favoritesOnly);
  const noMatch = $derived(filtering && groups.every((group) => group.members.length === 0));
  const selectable = $derived(!core.transitioning);
  /** 内核正在处理别的操作：相关按钮暂不响应，但不禁用，以免丢掉键盘焦点。 */
  const coreBusy = $derived(system.serviceBusy);
  const canLatency = $derived(caps.has(CAP_LATENCY));
  const canEditGroups = $derived(caps.has(CAP_NODE_GROUPS));
  const canDetour = $derived(caps.has(CAP_NODE_DETOUR));
  const sortOptions = $derived<ReadonlyArray<{ value: NodeSort; label: string }>>([
    { value: 'default', label: tr('默认', 'Default') },
    ...(canLatency ? [{ value: 'latency' as const, label: tr('延迟', 'Latency') }] : []),
    { value: 'name', label: tr('名称', 'Name') },
  ]);
  const viewOptions = $derived<ReadonlyArray<{ value: 'grid' | 'list'; label: string }>>([
    { value: 'grid', label: tr('卡片', 'Cards') },
    { value: 'list', label: tr('列表', 'List') },
  ]);
  const latencyModeOptions = $derived<ReadonlyArray<{ value: 'http' | 'tcp'; label: string }>>([
    { value: 'http', label: 'HTTP' },
    { value: 'tcp', label: 'TCP' },
  ]);
  const timedOutCount = $derived(
    nodes.list.nodes.filter((n) => n.latencyStatus === LATENCY_TIMEOUT && n.latencySource !== 'tcp').length,
  );
  const summary = $derived(
    tr(
      `共 ${nodes.list.nodes.length} 个节点 · ${nodes.list.groups.length} 个分组`,
      `${nodes.list.nodes.length} nodes · ${nodes.list.groups.length} groups`,
    ),
  );

  function isGroupOpen(group: (typeof groups)[number], index: number): boolean {
    if (filtering) return group.members.length > 0;
    const override = openOverrides[group.id];
    if (override !== undefined) return override;
    if (groups.length <= 2) return true;
    return index === 0 || group.members.some((m) => m.favorite);
  }

  function toggleGroup(group: (typeof groups)[number], index: number): void {
    const next = !isGroupOpen(group, index);
    openOverrides = { ...openOverrides, [group.id]: next };
  }

  function clearFilter(): void {
    query = '';
    favoritesOnly = false;
  }

  function refresh(): void {
    if (nodes.loading) return;
    void nodes.refresh();
  }

  async function selectMember(groupId: string, member: MemberView): Promise<void> {
    const result = await nodes.select(groupId, member.id);
    if (result.ok) toasts.ok(tr(`已切换到「${member.name}」`, `Switched to "${member.name}"`));
    else toasts.error(result.message);
  }

  async function setFavorite(member: MemberView, next: boolean): Promise<void> {
    const result = await nodes.setFavorite(member.id, next);
    if (!result.ok) toasts.error(result.message);
  }

  /** 测速：HTTP 经运行中的内核 204 测速，TCP 直接测量握手 RTT（停核亦可测）。 */
  async function testLatency(groupId?: string): Promise<void> {
    if (nodes.testing) return;
    if (latencyMode === 'http' && !core.running) {
      toasts.info(tr('请先启动内核再测速（或切换为 TCP 模式）', 'Start core before testing latency (or switch to TCP mode)'));
      return;
    }
    const result = await nodes.testLatency(latencyTargets(nodes.list, groupId), latencyMode);
    if (!result.ok) toasts.error(result.message);
  }

  function openNewNode(): void {
    editingNode = null;
    cloneMode = false;
    nodeDialogOpen = true;
  }

  function openEditNode(member: MemberView): void {
    const found = nodes.list.nodes.find((n) => n.id === member.id) ?? null;
    if (found === null) return;
    editingNode = found;
    cloneMode = false;
    nodeDialogOpen = true;
  }

  function openCloneNode(member: MemberView): void {
    const found = nodes.list.nodes.find((n) => n.id === member.id) ?? null;
    if (found === null) return;
    editingNode = found;
    cloneMode = true;
    nodeDialogOpen = true;
  }

  function openInspectNode(member: MemberView): void {
    const found = nodes.list.nodes.find((n) => n.id === member.id) ?? null;
    if (found === null) return;
    inspectingNode = found;
    inspectDialogOpen = true;
  }

  async function pruneTimedOut(): Promise<void> {
    confirmPrune = false;
    const res = await nodes.pruneTimedOut();
    if (!res.ok) {
      toasts.error(res.message);
      return;
    }
    if (res.result.removed === 0) {
      toasts.info(tr('没有可清理的未引用超时节点', 'No unreferenced timed-out nodes to remove'));
      return;
    }
    const skipNote = res.result.skipped > 0 ? tr(`（保留 ${res.result.skipped} 个被引用的节点）`, ` (${res.result.skipped} referenced kept)`) : '';
    toasts.ok(tr(`已清理 ${res.result.removed} 个超时失效节点${skipNote}`, `Removed ${res.result.removed} timed-out nodes${skipNote}`));
  }

  async function startCore(): Promise<void> {
    if (coreBusy) return;
    const result = await core.start();
    if (!result.ok) toasts.error(result.message);
  }

  function openNewGroup(): void {
    editingGroup = null;
    groupDialogOpen = true;
  }

  function openEditGroup(groupId: string): void {
    const found = nodes.list.groups.find((g) => g.id === groupId) ?? null;
    if (found === null) return;
    editingGroup = found;
    groupDialogOpen = true;
  }

  function openNodeDetour(member: MemberView): void {
    const found = nodes.list.nodes.find((n) => n.id === member.id) ?? null;
    if (found === null) return;
    editingDetourNode = found;
    detourDialogOpen = true;
  }
</script>

<section class="page" aria-labelledby="nodes-title">
  <div class="page-head">
    <h1 id="nodes-title">{tr('节点', 'Proxies')}</h1>
    {#if nodes.loaded && hasNodes}
      <span class="sub num">{summary}</span>
    {/if}
    <div class="actions">
      {#if nodes.loaded}
        <button type="button" class="btn ghost" onclick={openNewNode}>
          <Icon name="plus" />{tr('新建节点', 'New Node')}
        </button>
      {/if}
      {#if canEditGroups && nodes.loaded && nodes.list.nodes.length > 0}
        <button type="button" class="btn" onclick={openNewGroup}>
          <Icon name="layers" />{tr('新建分组', 'New Group')}
        </button>
      {/if}
      {#if timedOutCount > 0}
        <button type="button" class="btn ghost" onclick={() => (confirmPrune = true)}>
          <Icon name="trash" />{tr(`清理超时 (${timedOutCount})`, `Prune (${timedOutCount})`)}
        </button>
      {/if}
      {#if canLatency && nodes.loaded && nodes.list.nodes.length > 0}
        <Segmented options={latencyModeOptions} value={latencyMode} label={tr('测速模式', 'Latency mode')} onchange={(m) => (latencyMode = m)} />
        <button
          type="button"
          class="btn"
          aria-disabled={nodes.testing}
          title={latencyMode === 'tcp' ? tr('TCP 握手测速（停核可用）', 'TCP handshake RTT test') : core.running ? tr('HTTP 204 真连接测速', 'HTTP 204 proxy latency test') : tr('内核运行后才能 HTTP 测速，或切换 TCP 模式', 'Start core for HTTP test or switch to TCP')}
          onclick={() => void testLatency()}
        >
          <Icon name="zap" />{nodes.testing ? tr('测速中…', 'Testing…') : tr('全部测速', 'Test All')}
        </button>
      {/if}
      <button
        type="button"
        class="icon-btn"
        class:spin={nodes.loading}
        aria-disabled={nodes.loading}
        aria-label={tr('刷新节点列表', 'Refresh node list')}
        title={tr('刷新节点列表', 'Refresh node list')}
        onclick={refresh}
      >
        <Icon name="refresh" />
      </button>
    </div>
  </div>

  {#if !nodes.loaded}
    <div class="card">
      {#if nodes.error !== ''}
        <EmptyState icon="alert" tone="error" title={tr('无法读取节点', 'Failed to Load Nodes')} description={nodes.error}>
          <button type="button" class="btn" onclick={() => void nodes.refresh()}>{tr('重试', 'Retry')}</button>
        </EmptyState>
      {:else}
        <EmptyState icon="nodes" title={tr('正在读取节点…', 'Loading nodes…')} description={tr('正在向桌面后端请求节点与分组列表。', 'Requesting nodes and proxy groups from backend.')} />
      {/if}
    </div>
  {:else if !hasNodes}
    <div class="card">
      <EmptyState
        icon="nodes"
        title={tr('尚未导入节点', 'No Nodes Imported')}
        description={tr('在「订阅」页导入节点后，会显示在这里。', 'Nodes imported in Subscriptions will appear here.')}
      >
        <button type="button" class="btn primary" onclick={() => nav.go('subs')}>{tr('前往订阅', 'Subscriptions')}</button>
      </EmptyState>
    </div>
  {:else}
    {#if nodes.error !== ''}
      <div class="inline-error gap" role="alert">
        <Icon name="alert" />
        <span class="grow">{tr(`刷新节点失败：${nodes.error}`, `Failed to refresh nodes: ${nodes.error}`)}</span>
        <button type="button" class="btn sm" onclick={() => void nodes.refresh()}>{tr('重试', 'Retry')}</button>
      </div>
    {/if}

    {#if !core.running}
      <div class="inline-note gap">
        <Icon name="info" />
        <span class="grow">
          {canLatency
            ? tr('内核未运行：已支持预先切换出口节点（启动后自动生效），测速需先启动内核。', 'Core stopped: you can pre-select exit nodes (applied on start); start core to test latency.')
            : tr('内核未运行：已支持预先切换出口节点（启动后自动生效）。', 'Core stopped: you can pre-select exit nodes (applied on start).')}
        </span>
        <button
          type="button"
          class="btn sm"
          disabled={core.state === null}
          aria-disabled={coreBusy}
          onclick={() => void startCore()}
        >
          {core.transitioning ? tr('处理中…', 'Working…') : tr('启动内核', 'Start Core')}
        </button>
      </div>
    {/if}

    {#if missingBridges}
      <div class="inline-note gap" role="status">
        <Icon name="alert" />
        <span class="grow">{tr(`部分节点需要 ${missingBridges} 辅核桥接。请在「设置 → 代理与入站」中配置并启用。`, `Some nodes require ${missingBridges}. Configure and enable the bridge in Settings → Proxy & Inbounds.`)}</span>
        <button type="button" class="btn sm" onclick={() => nav.go('settings')}>{tr('前往设置', 'Open Settings')}</button>
      </div>
    {/if}

    <div class="toolbar">
      <label class="input search">
        <Icon name="search" />
        <input type="search" placeholder={tr('搜索名称、协议或地址', 'Search name, protocol, or host')} aria-label={tr('搜索节点', 'Search nodes')} bind:value={query} />
      </label>
      <div class="field">
        <span class="muted" aria-hidden="true">{tr('排序', 'Sort')}</span>
        <Segmented options={sortOptions} value={sort} label={tr('排序方式', 'Sort order')} onchange={(next) => (sort = next)} />
      </div>
      <div class="field">
        <Switch checked={favoritesOnly} label={tr('只看收藏', 'Favorites only')} onchange={(next: boolean) => (favoritesOnly = next)} />
        <span aria-hidden="true">{tr('只看收藏', 'Favorites only')}</span>
      </div>
      <div class="field view-pick">
        <Segmented options={viewOptions} value={viewMode} label={tr('视图布局', 'View layout')} onchange={(next) => (viewMode = next)} />
      </div>
    </div>

    {#if noMatch}
      <div class="card">
        <EmptyState icon="search" title={tr('没有匹配的节点', 'No Matching Nodes')} description={tr('换一个关键词，或清除筛选条件后再试。', 'Try another keyword or clear your filters.')}>
          <button type="button" class="btn" onclick={clearFilter}>{tr('清除筛选', 'Clear Filters')}</button>
        </EmptyState>
      </div>
    {:else}
      <div class="groups">
        {#each groups as group, index (group.id)}
          <GroupSection
            {group}
            {viewMode}
            open={isGroupOpen(group, index)}
            {selectable}
            onToggle={() => toggleGroup(group, index)}
            onSelect={(member: MemberView) => selectMember(group.id, member)}
            onFavorite={(member: MemberView, next: boolean) => void setFavorite(member, next)}
            onDetour={canDetour ? openNodeDetour : undefined}
            onEditNode={openEditNode}
            onCloneNode={openCloneNode}
            onInspectNode={openInspectNode}
            onTest={canLatency ? () => void testLatency(group.id) : undefined}
            onEdit={canEditGroups && group.id !== '' ? () => openEditGroup(group.id) : undefined}
            testing={nodes.testing}
          />
        {/each}
      </div>
    {/if}
  {/if}
</section>

{#if groupDialogOpen}
  <GroupDialog
    open={groupDialogOpen}
    target={editingGroup}
    list={nodes.list}
    onclose={() => (groupDialogOpen = false)}
  />
{/if}

{#if detourDialogOpen}
  <NodeDetourDialog
    open={detourDialogOpen}
    target={editingDetourNode}
    list={nodes.list}
    onclose={() => (detourDialogOpen = false)}
  />
{/if}

{#if nodeDialogOpen}
  <LazyView load={loadEditor} title={tr('节点编辑器', 'Node Editor')} onclose={() => (nodeDialogOpen = false)}>
    {#snippet children(NodeEditorDialog)}
      <NodeEditorDialog open target={editingNode} {cloneMode} list={nodes.list} onclose={() => (nodeDialogOpen = false)} />
    {/snippet}
  </LazyView>
{/if}

{#if inspectDialogOpen}
  <LazyView load={loadInspector} title={tr('节点检查', 'Node Inspector')} onclose={() => (inspectDialogOpen = false)}>
    {#snippet children(NodeInspectDialog)}
      <NodeInspectDialog open target={inspectingNode} onclose={() => (inspectDialogOpen = false)} />
    {/snippet}
  </LazyView>
{/if}

<ConfirmDialog
  open={confirmPrune}
  title={tr('清理超时失效节点', 'Prune Timed-Out Nodes')}
  message={tr(`确认删除当前测速超时的 ${timedOutCount} 个节点？被规则、额外入站或前置链引用的节点会自动保留。`, `Remove ${timedOutCount} timed-out nodes? Nodes referenced by rules, inbounds, or detours will be preserved.`)}
  confirmLabel={tr('确认清理', 'Prune')}
  danger
  busy={nodes.savingGroup}
  onconfirm={() => void pruneTimedOut()}
  oncancel={() => (confirmPrune = false)}
/>

<style>
  .gap {
    align-items: center;
    margin-bottom: 12px;
  }

  .grow {
    flex: 1;
    min-width: 0;
  }

  .toolbar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px 14px;
    margin-bottom: 12px;
  }

  .search {
    flex: 1 1 240px;
    max-width: 360px;
  }

  .field {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 12.5px;
  }

  .view-pick {
    margin-left: auto;
  }

  .groups {
    display: grid;
    gap: 12px;
  }

  .spin :global(svg.i) {
    animation: spin 0.9s linear infinite;
  }

  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
