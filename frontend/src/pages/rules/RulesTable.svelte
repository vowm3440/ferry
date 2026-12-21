<!--
  路由规则表格：自上而下匹配。固定的首尾两条规则带锁，不能编辑、停用、移动或删除。
  支持搜索过滤、拖拽排序以及键盘友好的上移 / 下移按钮（连续调整自动防抖合并提交）；
  规则数量超过 80 条时启用虚拟滚动。
-->
<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import { APP_GROUP_PREFIX, DEFAULT_TARGET_ID, type Rule } from '../../lib/api';
  import Icon from '../../lib/components/Icon.svelte';
  import Switch from '../../lib/components/Switch.svelte';
  import { i18n, tr } from '../../lib/i18n/index.svelte';
  import { actionLabel, networkLabel } from '../../lib/rules-view';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { rules } from '../../lib/stores/rules.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import { virtualRange } from '../../lib/virtual';
  import RuleChips from './RuleChips.svelte';

  interface Props {
    highlightedId?: string;
    onedit: (rule: Rule) => void;
    onremove: (rule: Rule) => void;
  }

  let { highlightedId = '', onedit, onremove }: Props = $props();

  const ROW_PX = 42;

  let host = $state<HTMLElement | null>(null);
  let wrapEl = $state<HTMLDivElement | null>(null);
  let query = $state('');
  let searchQuery = $state('');
  let queryTimer: ReturnType<typeof setTimeout> | null = null;
  let dragId = $state('');
  let dropId = $state('');
  let scrollTop = $state(0);
  let viewHeight = $state(520);

  /** 分组与节点的 id → 名称。 */
  const targetNames = $derived(
    new Map<string, string>([
      ...nodes.list.nodes.map((node): [string, string] => [node.id, node.name]),
      ...nodes.list.groups.map((group): [string, string] => [group.id, group.name]),
    ]),
  );

  const filtering = $derived(query.trim() !== '');
  const groupNames = $derived(new Map(rules.groups.map((group) => [group.id, group.name] as const)));
  const searchIndex = $derived.by(() => rules.list.map((rule, index) => ({
    rule,
    index,
    searchable: [rule.name, rule.action, ...rule.apps, ...rule.hosts, ...rule.ports].join('\n').toLowerCase(),
  })));
  const indexedRules = $derived.by(() => {
    const needle = searchQuery.trim().toLowerCase();
    return needle === '' ? searchIndex : searchIndex.filter(({ searchable }) => searchable.includes(needle));
  });

  const range = $derived(virtualRange(indexedRules.length, scrollTop, viewHeight, ROW_PX, 12, 50));
  const visibleRows = $derived(indexedRules.slice(range.start, range.end));
  // 虚拟滚动开启且正在拖拽时，如果被拖拽行滚出视窗，保留一个隐藏锚点避免浏览器中断 HTML5 拖拽会话。
  const offscreenDragged = $derived.by(() => {
    if (dragId === '') return null;
    if (visibleRows.some(({ rule }) => rule.id === dragId)) return null;
    return indexedRules.find(({ rule }) => rule.id === dragId) ?? null;
  });

  function setQuery(value: string): void {
    query = value;
    if (queryTimer !== null) clearTimeout(queryTimer);
    if (value.trim() === '') {
      queryTimer = null;
      searchQuery = '';
      return;
    }
    queryTimer = setTimeout(() => {
      searchQuery = query;
      queryTimer = null;
    }, 100);
  }

  function clearQuery(): void {
    if (queryTimer !== null) clearTimeout(queryTimer);
    queryTimer = null;
    query = '';
    searchQuery = '';
  }

  onDestroy(() => {
    if (queryTimer !== null) clearTimeout(queryTimer);
  });

  function updateScroll(): void {
    if (wrapEl === null) return;
    scrollTop = wrapEl.scrollTop;
    viewHeight = wrapEl.clientHeight || 520;
  }

  $effect(() => {
    const el = wrapEl;
    if (el === null) return;
    updateScroll();
    const ro = new ResizeObserver(updateScroll);
    ro.observe(el);
    return () => ro.disconnect();
  });

  // 虚拟滚动启用时，命中规则高亮前先按行索引定位容器，保证目标行已挂载到 DOM。
  $effect(() => {
    const id = highlightedId;
    const el = wrapEl;
    if (id === '' || el === null) return;
    const pos = indexedRules.findIndex(({ rule }) => rule.id === id);
    if (pos < 0) return;
    if (indexedRules.length > 50) {
      const targetTop = Math.max(0, pos * ROW_PX - Math.floor(viewHeight / 2));
      el.scrollTop = targetTop;
      scrollTop = targetTop;
    }
    void tick().then(() => {
      host?.querySelector<HTMLElement>(`[data-rule-id="${CSS.escape(id)}"]`)?.scrollIntoView({ behavior: 'smooth', block: 'center' });
    });
  });

  function actionText(rule: Rule): string {
    void i18n.locale;
    if (rule.action !== 'proxy') return actionLabel(rule.action);
    const id = rule.targetId === undefined || rule.targetId === '' ? DEFAULT_TARGET_ID : rule.targetId;
    if (id === DEFAULT_TARGET_ID) return targetNames.get(id) ?? tr('默认代理', 'Default Proxy');
    return targetNames.get(id) ?? (nodes.loaded ? tr(`${id}（暂不可用，已拦截）`, `${id} (unavailable, blocked)`) : id);
  }

  function appLabel(app: string): string {
    void i18n.locale;
    if (app.startsWith(APP_GROUP_PREFIX)) {
      const id = app.slice(APP_GROUP_PREFIX.length);
      const name = groupNames.get(id);
      return name === undefined ? tr(`分组：${id}（不存在）`, `Group: ${id} (missing)`) : tr(`分组：${name}`, `Group: ${name}`);
    }
    const cut = Math.max(app.lastIndexOf('\\'), app.lastIndexOf('/'));
    return cut >= 0 && cut < app.length - 1 ? app.slice(cut + 1) : app;
  }

  function pillTone(action: string): string {
    return action === 'proxy' || action === 'direct' || action === 'block' ? action : '';
  }

  function canMoveIndex(index: number, delta: -1 | 1): boolean {
    const next = index + delta;
    return index > 0 && index < rules.list.length - 1 && next > 0 && next < rules.list.length - 1;
  }

  async function move(rule: Rule, index: number, delta: -1 | 1): Promise<void> {
    if (rules.busy || !canMoveIndex(index, delta)) return;
    const promise = rules.move(rule.id, delta);
    // 乐观更新后立刻保持键盘焦点在同方向的移动按钮上，方便连续按回车调整。
    await tick();
    if (document.activeElement === null || document.activeElement === document.body) {
      host?.querySelector<HTMLElement>(`[data-rule-id="${CSS.escape(rule.id)}"] [data-move="${delta}"]`)?.focus();
    }
    const result = await promise;
    if (!result.ok) toasts.error(result.message);
  }

  function onDragStart(event: DragEvent, rule: Rule): void {
    if (rule.pinned === true || filtering || rules.busy) {
      event.preventDefault();
      return;
    }
    dragId = rule.id;
    event.dataTransfer?.setData('text/plain', rule.id);
    if (event.dataTransfer !== null) event.dataTransfer.effectAllowed = 'move';
  }

  function onDragOver(event: DragEvent, target: Rule): void {
    if (dragId === '' || dragId === target.id || target.pinned === true) return;
    event.preventDefault();
    dropId = target.id;
  }

  async function onDrop(event: DragEvent, target: Rule): Promise<void> {
    event.preventDefault();
    const fromId = dragId;
    dragId = '';
    dropId = '';
    if (fromId === '' || fromId === target.id || target.pinned === true || rules.busy) return;
    const ids = rules.list.map((r) => r.id);
    const fromIdx = ids.indexOf(fromId);
    const toIdx = ids.indexOf(target.id);
    if (fromIdx < 0 || toIdx < 0) return;
    ids.splice(fromIdx, 1);
    ids.splice(toIdx, 0, fromId);
    const result = await rules.reorder(ids, fromId);
    if (!result.ok) toasts.error(result.message);
  }

  function onDragEnd(): void {
    dragId = '';
    dropId = '';
  }

  async function setEnabled(rule: Rule, on: boolean): Promise<void> {
    if (rules.busy) return;
    const result = await rules.setEnabled(rule.id, on);
    if (!result.ok) toasts.error(result.message);
  }

  function act(run: (rule: Rule) => void, rule: Rule): void {
    if (!rules.busy) run(rule);
  }
</script>

<div class="card table-card" bind:this={host}>
  {#if rules.list.length > 5}
    <div class="filter-bar">
      <label class="input filter-in">
        <Icon name="search" />
        <input
          type="search"
          aria-label={tr('搜索路由规则', 'Filter routing rules')}
          placeholder={tr('搜索规则名称、应用、域名、IP 或端口…', 'Filter by name, app, host, IP, or port…')}
          value={query}
          oninput={(event) => setQuery(event.currentTarget.value)}
        />
      </label>
      {#if filtering}
        <span class="muted num">{tr(`匹配 ${indexedRules.length} / ${rules.list.length} 条`, `${indexedRules.length} / ${rules.list.length} matched`)}</span>
        <button type="button" class="btn sm ghost" onclick={clearQuery}>{tr('清除', 'Clear')}</button>
      {/if}
    </div>
  {/if}

  <div class="tbl-wrap" class:virtualized={indexedRules.length > 50} bind:this={wrapEl} onscroll={updateScroll}>
    <table class="tbl" aria-label={tr('路由规则', 'Routing rules')} aria-busy={rules.busy}>
      <thead>
        <tr>
          <th><span class="sr-only">{tr('顺序', 'Order')}</span></th>
          <th><span class="sr-only">{tr('启用', 'Enabled')}</span></th>
          <th>#</th>
          <th>{tr('名称', 'Name')}</th>
          <th>{tr('应用程序', 'Apps')}</th>
          <th>{tr('目标主机', 'Hosts')}</th>
          <th>{tr('端口', 'Ports')}</th>
          <th>{tr('动作', 'Action')}</th>
          <th><span class="sr-only">{tr('操作', 'Actions')}</span></th>
        </tr>
      </thead>
      <tbody>
        {#if offscreenDragged !== null}
          <tr
            class="drag-anchor"
            data-rule-id={offscreenDragged.rule.id}
            draggable="true"
            ondragend={onDragEnd}
            aria-hidden="true"
          ><td colspan="9"></td></tr>
        {/if}
        {#if range.topPx > 0}
          <tr class="spacer" aria-hidden="true"><td colspan="9" style:height={`${range.topPx}px`}></td></tr>
        {/if}
        {#each visibleRows as { rule, index } (rule.id)}
          {@const pinned = rule.pinned === true}
          {@const canMoveUp = index > 1}
          {@const canMoveDown = index < rules.list.length - 2}
          <tr
            class:pinned
            class:off={!rule.enabled}
            class:highlighted={highlightedId !== '' && highlightedId === rule.id}
            class:dragging={dragId === rule.id}
            class:drop-target={dropId === rule.id}
            data-rule-id={rule.id}
            draggable={!pinned && !filtering}
            ondragstart={(event) => onDragStart(event, rule)}
            ondragover={(event) => onDragOver(event, rule)}
            ondrop={(event) => void onDrop(event, rule)}
            ondragend={onDragEnd}
          >
            <td class="order keep">
              {#if pinned}
                <span class="lock" title={tr('固定规则：不能编辑、停用或移动', 'Pinned rule: cannot edit, disable, or move')}><Icon name="lock" /><span class="sr-only">{tr('固定规则', 'Pinned rule')}</span></span>
              {:else}
                <span class="moves">
                  {#if !filtering}
                    <span class="grip" title={tr('拖拽调整顺序', 'Drag to reorder')} aria-hidden="true"><Icon name="grip" size={14} /></span>
                  {/if}
                  <button
                    type="button"
                    class="icon-btn"
                    aria-label={tr(`上移「${rule.name}」`, `Move up "${rule.name}"`)}
                    title={tr('上移', 'Move up')}
                    data-move="-1"
                    aria-disabled={rules.busy || !canMoveUp}
                    onclick={() => void move(rule, index, -1)}
                  >
                    <Icon name="chev-up" />
                  </button>
                  <button
                    type="button"
                    class="icon-btn flip"
                    aria-label={tr(`下移「${rule.name}」`, `Move down "${rule.name}"`)}
                    title={tr('下移', 'Move down')}
                    data-move="1"
                    aria-disabled={rules.busy || !canMoveDown}
                    onclick={() => void move(rule, index, 1)}
                  >
                    <Icon name="chev-up" />
                  </button>
                </span>
              {/if}
            </td>
            <td class="toggle keep">
              {#if !pinned}
                <Switch checked={rule.enabled} label={tr(`启用「${rule.name}」`, `Enable "${rule.name}"`)} onchange={(next) => void setEnabled(rule, next)} />
              {/if}
            </td>
            <td class="idx num">{index + 1}</td>
            <td class="name" title={rule.name}>
              <b>{rule.name}</b>
              {#if rule.network !== 'any'}
                <span class="chip">{(void i18n.locale, networkLabel(rule.network))}</span>
              {/if}
            </td>
            <td><RuleChips items={rule.apps} text={appLabel} /></td>
            <td><RuleChips items={rule.hosts} /></td>
            <td>
              {#if rule.ports.length === 0}
                <span class="muted">{tr('任意', 'Any')}</span>
              {:else}
                <span class="mono ports" title={rule.ports.join(', ')}>{rule.ports.join(', ')}</span>
              {/if}
            </td>
            <td><span class={`pill ${pillTone(rule.action)}`}>{actionText(rule)}</span></td>
            <td class="ops keep">
              {#if !pinned}
                <button
                  type="button"
                  class="icon-btn"
                  data-row-focus
                  aria-label={tr(`编辑「${rule.name}」`, `Edit "${rule.name}"`)}
                  title={tr('编辑', 'Edit')}
                  aria-disabled={rules.busy}
                  onclick={() => act(onedit, rule)}
                >
                  <Icon name="edit" />
                </button>
                <button
                  type="button"
                  class="icon-btn"
                  aria-label={tr(`删除「${rule.name}」`, `Remove "${rule.name}"`)}
                  title={tr('删除', 'Remove')}
                  aria-disabled={rules.busy}
                  onclick={() => act(onremove, rule)}
                >
                  <Icon name="trash" />
                </button>
              {/if}
            </td>
          </tr>
        {/each}
        {#if range.bottomPx > 0}
          <tr class="spacer" aria-hidden="true"><td colspan="9" style:height={`${range.bottomPx}px`}></td></tr>
        {/if}
      </tbody>
    </table>
  </div>
</div>

<style>
  .filter-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 8px 10px 6px;
    font-size: 12px;
  }

  .filter-in {
    flex: 1 1 220px;
    max-width: 340px;
  }

  /* 表头里只给读屏用的文字是绝对定位的：让它跟着滚动容器走，否则表格横向滚动时会把整页撑宽。 */
  .tbl-wrap {
    position: relative;
    scrollbar-width: thin;
    scrollbar-color: var(--border-strong) transparent;
  }

  .tbl-wrap.virtualized {
    max-height: 540px;
    overflow-y: auto;
  }

  .tbl-wrap.virtualized thead th {
    position: sticky;
    top: 0;
    z-index: 2;
    background: var(--surface);
  }

  tr.drag-anchor {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    opacity: 0;
    pointer-events: none;
  }

  tr.spacer td {
    padding: 0;
    border: 0;
    background: transparent !important;
  }

  .table-card {
    padding: 4px 6px;
    overflow: hidden;
  }

  .tbl tr.pinned td {
    background: var(--muted-soft);
  }

  .tbl tr.highlighted td {
    background: var(--accent-soft);
    transition: background 0.3s ease;
  }

  .tbl tr.dragging {
    opacity: 0.4;
  }

  .tbl tr.drop-target td {
    box-shadow: inset 0 2px 0 var(--accent);
  }

  .tbl tr.off td:not(.keep) {
    opacity: 0.45;
  }

  .order {
    width: 78px;
    padding-right: 0;
  }

  .lock {
    display: inline-grid;
    place-items: center;
    width: 26px;
    color: var(--text-3);
  }

  .grip {
    display: inline-grid;
    place-items: center;
    width: 18px;
    color: var(--text-3);
    cursor: grab;
  }

  .moves,
  .ops {
    white-space: nowrap;
  }

  .moves {
    display: inline-flex;
    align-items: center;
    gap: 2px;
  }

  .flip :global(svg) {
    transform: rotate(180deg);
  }

  .toggle {
    width: 44px;
  }

  .idx {
    width: 26px;
    font-size: 12px;
    color: var(--text-3);
  }

  .name {
    max-width: 220px;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .name b {
    font-weight: 500;
  }

  .name .chip {
    margin-left: 6px;
  }

  .ports {
    display: inline-block;
    max-width: 140px;
    overflow: hidden;
    text-overflow: ellipsis;
    vertical-align: middle;
  }

  .ops {
    width: 72px;
    text-align: right;
  }

  /* .icon-btn 默认是块级的 grid：在单元格里并排要改成行内。 */
  .ops .icon-btn {
    display: inline-grid;
    vertical-align: middle;
  }
</style>
