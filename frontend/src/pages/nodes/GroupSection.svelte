<script lang="ts">
  import Icon from '../../lib/components/Icon.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import type { GroupKind, GroupView, MemberView } from '../../lib/nodes-view';
  import { virtualRange } from '../../lib/virtual';
  import NodeCard from './NodeCard.svelte';

  interface Props {
    group: GroupView;
    open: boolean;
    viewMode?: 'grid' | 'list';
    /** 当前可以切换出口（内核运行中且没有其他操作在进行）。 */
    selectable: boolean;
    onToggle: () => void;
    onSelect: (member: MemberView) => Promise<void>;
    onFavorite: (member: MemberView, next: boolean) => void;
    onDetour?: (member: MemberView) => void;
    onEditNode?: (member: MemberView) => void;
    onCloneNode?: (member: MemberView) => void;
    onInspectNode?: (member: MemberView) => void;
    /** 给这个分组测速；不提供时不显示按钮（后端没有测速能力）。 */
    onTest?: () => void;
    /** 编辑自定义分组；不提供时不显示按钮。 */
    onEdit?: () => void;
    /** 有一次测速正在进行。 */
    testing?: boolean;
  }

  let {
    group,
    open,
    viewMode = 'grid',
    selectable,
    onToggle,
    onSelect,
    onFavorite,
    onDetour,
    onEditNode,
    onCloneNode,
    onInspectNode,
    onTest,
    onEdit,
    testing = false,
  }: Props = $props();

  const KIND_LABELS = $derived<Readonly<Record<GroupKind, string>>>({
    select: tr('手动选择', 'Select'),
    urltest: tr('自动测速', 'URLTest'),
    fallback: tr('故障转移', 'Fallback'),
    other: tr('内核分组', 'Core Group'),
    orphan: tr('未加入分组', 'Ungrouped'),
  });

  const manual = $derived(group.kind === 'select');
  const countText = $derived(
    group.members.length === group.total
      ? tr(`${group.total} 个节点`, `${group.total} nodes`)
      : tr(`显示 ${group.members.length} / ${group.total} 个节点`, `Showing ${group.members.length} / ${group.total} nodes`),
  );

  // 大分组（> 80 节点）启用虚拟滚动，避免 500+ 节点撑爆 DOM。
  const VIRTUAL_THRESHOLD = 80;
  let scrollEl = $state<HTMLDivElement | null>(null);
  let scrollTop = $state(0);
  let viewHeight = $state(480);
  let viewWidth = $state(800);

  const virtualized = $derived(group.members.length > VIRTUAL_THRESHOLD);
  const cols = $derived(viewMode === 'grid' ? Math.max(1, Math.floor((viewWidth + 8) / 268)) : 1);
  const rowCount = $derived(Math.ceil(group.members.length / cols));
  const rowPx = $derived(viewMode === 'grid' ? 88 : 58);
  const vRange = $derived(virtualized ? virtualRange(rowCount, scrollTop, viewHeight, rowPx, 4, 0) : { start: 0, end: rowCount, topPx: 0, bottomPx: 0 });
  const visibleMembers = $derived(
    virtualized ? group.members.slice(vRange.start * cols, Math.min(group.members.length, vRange.end * cols)) : group.members,
  );

  function syncViewport(): void {
    if (scrollEl === null) return;
    scrollTop = scrollEl.scrollTop;
    viewHeight = scrollEl.clientHeight || 480;
    viewWidth = scrollEl.clientWidth || 800;
  }

  $effect(() => {
    const el = scrollEl;
    if (!open || el === null) return;
    syncViewport();
    const ro = new ResizeObserver(syncViewport);
    ro.observe(el);
    return () => ro.disconnect();
  });
</script>

<section class="card group" aria-label={group.name}>
  <div class="bar-row">
    <h2>
      <button type="button" class="head" aria-expanded={open} onclick={onToggle}>
        <span class="chev" class:closed={!open}><Icon name="chev" size={14} /></span>
        <span class="gname">{group.name}</span>
        {#if group.kind !== 'orphan'}
          <span class="pill">{KIND_LABELS[group.kind]}</span>
        {/if}
        {#if group.dynamic}
          <span class="pill proxy">{tr('正则自动', 'Regex Auto')}</span>
        {/if}
        <span class="count muted">{countText}</span>
        <span class="sel muted">
          {#if manual && group.selectedName !== ''}
            {tr(`当前：${group.selectedName}`, `Current: ${group.selectedName}`)}
          {:else if group.kind === 'urltest'}
            {tr('出口由内核自动测速优选', 'Auto-selected by latency')}
          {:else if group.kind === 'fallback'}
            {tr('固定主出口，故障自动切换', 'Sticky failover')}
          {/if}
        </span>
      </button>
    </h2>
    {#if onEdit !== undefined}
      <button type="button" class="icon-btn sm" aria-label={tr(`编辑分组 ${group.name}`, `Edit group ${group.name}`)} title={tr('编辑分组', 'Edit Group')} onclick={onEdit}>
        <Icon name="edit" size={15} />
      </button>
    {/if}
    {#if onTest !== undefined && group.total > 0}
      <button type="button" class="btn sm test" aria-disabled={testing} aria-label={tr('测速分组 ' + group.name, 'Test group ' + group.name)} onclick={onTest}>
        <Icon name="zap" />{tr('测速', 'Test')}
      </button>
    {/if}
  </div>

  {#if open}
    {#if group.kind === 'orphan'}
      <p class="hint muted">{tr('这些节点没有被任何分组引用，不能在这里选为出口。', 'These nodes are not in any group and cannot be selected directly here.')}</p>
    {/if}
    <div class="rows-scroller" class:virtualized bind:this={scrollEl} onscroll={syncViewport}>
      {#if vRange.topPx > 0}
        <div style:height={`${vRange.topPx}px`} aria-hidden="true"></div>
      {/if}
      <ul class="rows" class:grid={viewMode === 'grid'} class:fixed-cols={viewMode === 'grid' && virtualized} style:--grid-cols={cols}>
        {#each visibleMembers as member (member.id)}
          <NodeCard {member} groupId={group.id} compact={viewMode === 'grid'} {manual} {selectable} {onSelect} {onFavorite} {onDetour} onEdit={onEditNode} onClone={onCloneNode} onInspect={onInspectNode} />
        {:else}
          <li class="no-match muted">{tr('没有匹配的节点', 'No matching nodes')}</li>
        {/each}
      </ul>
      {#if vRange.bottomPx > 0}
        <div style:height={`${vRange.bottomPx}px`} aria-hidden="true"></div>
      {/if}
    </div>
  {/if}
</section>

<style>
  .group {
    padding: 6px 8px 8px;
  }

  .bar-row {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  h2 {
    flex: 1;
    min-width: 0;
    font-size: inherit;
    font-weight: inherit;
  }

  .test {
    flex: none;
    margin-right: 4px;
  }

  .head {
    width: 100%;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 8px;
    border: 0;
    border-radius: var(--r);
    background: transparent;
    color: inherit;
    cursor: pointer;
    text-align: left;
  }

  @media (hover: hover) and (pointer: fine) {
    .head:hover {
      background: var(--muted-soft);
    }
  }

  .chev {
    display: grid;
    place-items: center;
    color: var(--text-3);
    transition: transform var(--dur) var(--ease);
  }

  .chev.closed {
    transform: rotate(-90deg);
  }

  .gname {
    font-weight: 600;
    overflow-wrap: anywhere;
  }

  .count {
    font-size: 12px;
    font-variant-numeric: tabular-nums;
  }

  .sel {
    margin-left: auto;
    font-size: 12px;
    overflow-wrap: anywhere;
  }

  .hint {
    font-size: 12px;
    padding: 0 8px 4px 32px;
  }

  .rows-scroller.virtualized {
    max-height: 520px;
    overflow-y: auto;
    scrollbar-width: thin;
    scrollbar-color: var(--border-strong) transparent;
  }

  .rows {
    list-style: none;
    margin: 4px 0 0;
    padding: 0;
    display: grid;
    gap: 4px;
  }

  .rows.grid {
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
    gap: 8px;
    padding: 2px;
  }

  .rows.grid.fixed-cols {
    grid-template-columns: repeat(var(--grid-cols, 1), minmax(0, 1fr));
  }

  .no-match {
    padding: 10px 12px;
    font-size: 12.5px;
  }

  @container content (max-width: 620px) {
    .count,
    .sel {
      display: none;
    }
  }
</style>
