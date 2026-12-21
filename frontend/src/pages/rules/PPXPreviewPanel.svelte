<script lang="ts">
import type { PPXImportPreview, PPXPreviewItem } from '../../lib/api';
  import Icon from '../../lib/components/Icon.svelte';
  import { i18n, tr } from '../../lib/i18n/index.svelte';
  import {
    countPPXSelection,
    type PPXDependencyConflict,
    isPPXItemSelectable,
    ppxReasonText,
  } from '../../lib/ppx-view';
  import { virtualRange } from '../../lib/virtual';

  interface Props {
    profile: PPXImportPreview;
    warnings: readonly string[];
    selectedIDs: readonly string[];
    conflicts: readonly PPXDependencyConflict[];
    busy: boolean;
    onselectionchange: (ids: string[]) => void;
  }

  let { profile, warnings, selectedIDs, conflicts, busy, onselectionchange }: Props = $props();

  const ROW_PX = 124;
  const SECTION_ORDER = ['proxies', 'chains', 'rules', 'options'];
  let listEl = $state<HTMLDivElement | null>(null);
  let scrollTop = $state(0);
  let viewHeight = $state(380);
  let query = $state('');
  let sectionFilter = $state('all');
  let statusFilter = $state('all');

  const language = $derived(i18n.isEnglish ? 'en' : 'zh');
  const selected = $derived(new Set(selectedIDs));
  const counts = $derived(countPPXSelection(profile.items, selectedIDs));
  const conflictByID = $derived(new Map(conflicts.map((conflict) => [conflict.item.id, conflict.missingIDs])));
  const normalizedQuery = $derived(query.trim().toLowerCase());
  const searchIndex = $derived(profile.items.map((item) => ({
    item,
    searchable: [item.name, item.summary, item.reasonCode ?? '', ...(item.dependsOn ?? [])].join('\n').toLowerCase(),
  })));
  const itemNames = $derived(new Map(profile.items.map((item) => [item.id, item.name])));
  const sections = $derived.by(() => {
    const byID = new Map(profile.sections.map((section) => [section.id, section]));
    return SECTION_ORDER.map((id) => byID.get(id)).filter((section) => section !== undefined);
  });
  const additionalWarnings = $derived(warnings.filter((warning) => !warning.startsWith('PPX ')));
  const filteredItems = $derived.by(() => {
    return searchIndex
      .filter(({ item, searchable }) =>
        (sectionFilter === 'all' || item.section === sectionFilter)
          && (statusFilter === 'all' || item.status === statusFilter)
          && (normalizedQuery === '' || searchable.includes(normalizedQuery)),
      )
      .map(({ item }) => item);
  });
  const range = $derived(virtualRange(filteredItems.length, scrollTop, viewHeight, ROW_PX, 8, 50));
  const visibleItems = $derived(filteredItems.slice(range.start, range.end));

  function updateScroll(): void {
    if (listEl === null) return;
    scrollTop = listEl.scrollTop;
    viewHeight = listEl.clientHeight || 380;
  }

  $effect(() => {
    const element = listEl;
    if (element === null) return;
    updateScroll();
    const observer = new ResizeObserver(updateScroll);
    observer.observe(element);
    return () => observer.disconnect();
  });

  function resetList(): void {
    scrollTop = 0;
    if (listEl !== null) listEl.scrollTop = 0;
  }

  function toggle(item: PPXPreviewItem, checked: boolean): void {
    if (busy || !isPPXItemSelectable(item)) return;
    const next = new Set(selectedIDs);
    if (checked) next.add(item.id);
    else next.delete(item.id);
    onselectionchange([...next]);
  }

  function sectionLabel(section: string): string {
    if (section === 'proxy') return tr('代理', 'Proxy');
    if (section === 'chain') return tr('链', 'Chain');
    if (section === 'rule') return tr('规则', 'Rule');
    if (section === 'option') return tr('选项', 'Option');
    return section;
  }

  function summarySectionLabel(section: string): string {
    if (section === 'proxies') return tr('代理', 'Proxies');
    if (section === 'chains') return tr('代理链', 'Chains');
    if (section === 'rules') return tr('规则', 'Rules');
    if (section === 'options') return tr('系统选项', 'System options');
    return section;
  }

  function statusLabel(status: string): string {
    if (status === 'preserved') return tr('保留', 'Preserved');
    if (status === 'adapted') return tr('已适配', 'Adapted');
    if (status === 'partial') return tr('部分适配', 'Partial');
    if (status === 'skipped') return tr('跳过', 'Skipped');
    return status;
  }

  function reasonText(code: string): string {
    return ppxReasonText(code, language);
  }

  function dependencyNames(item: PPXPreviewItem): string {
    return (item.dependsOn ?? []).map((id) => itemNames.get(id) ?? id).join(', ');
  }

  function missingNames(ids: readonly string[]): string {
    return ids.map((id) => itemNames.get(id) ?? id).join(', ');
  }
</script>

<section class="ppx-preview" aria-label={tr('PPX 导入预览', 'PPX import preview')}>
  <dl class="overview" data-ppx-summary>
    <div><dt>{tr('总计', 'Total')}</dt><dd class="num">{profile.summary.total}</dd></div>
    <div><dt>{tr('保留', 'Preserved')}</dt><dd class="num tone-ok">{profile.summary.preserved}</dd></div>
    <div><dt>{tr('适配', 'Adapted')}</dt><dd class="num tone-warn">{profile.summary.adapted}</dd></div>
    <div><dt>{tr('跳过', 'Skipped')}</dt><dd class="num tone-muted">{profile.summary.skipped}</dd></div>
  </dl>

  <div class="selection" aria-label={tr('当前选择数量', 'Current selection counts')}>
    <span class="version">{tr('版本', 'Version')}: <b>{profile.version || tr('未知', 'Unknown')}</b></span>
    <span>{tr('已选节点', 'Selected nodes')} <b class="num">{counts.nodes}</b></span>
    <span>{tr('已选链', 'Selected chains')} <b class="num">{counts.chains}</b></span>
    <span>{tr('已选规则', 'Selected rules')} <b class="num">{counts.rules}</b></span>
  </div>

  <section class="matrix" aria-label={tr('区段处理情况', 'Section processing summary')}>
    <table class="tbl" aria-label={tr('PPX 区段状态与计数', 'PPX section status and counts')}>
      <thead><tr>
        <th>{tr('区段', 'Section')}</th><th>{tr('状态', 'Status')}</th><th>{tr('总计', 'Total')}</th>
        <th>{tr('保留', 'Preserved')}</th><th>{tr('适配', 'Adapted')}</th><th>{tr('跳过', 'Skipped')}</th><th>{tr('原因', 'Reasons')}</th>
      </tr></thead>
      <tbody>
        {#each sections as section (section.id)}
          <tr data-ppx-section={section.id}>
            <th scope="row">{summarySectionLabel(section.id)}</th>
            <td><span class={`status ${section.status}`}>{statusLabel(section.status)}</span></td>
            <td class="num">{section.total}</td><td class="num">{section.preserved}</td>
            <td class="num">{section.adapted}</td><td class="num">{section.skipped}</td>
            <td class="reasons">
              {#if section.reasonCodes.length === 0}<span class="muted">{tr('无', 'None')}</span>
              {:else}{#each section.reasonCodes as code (code)}<span class="reason">{reasonText(code)}</span>{/each}{/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </section>

  {#if additionalWarnings.length > 0}
    <div class="warnings" role="note" aria-label={tr('其他导入提示', 'Additional import notes')}>
      <Icon name="alert" />
      <ul>{#each additionalWarnings as warning, index (index)}<li>{warning}</li>{/each}</ul>
    </div>
  {/if}

  <div class="filters" role="group" aria-label={tr('筛选预览条目', 'Filter preview items')}>
    <label class="search">
      <span class="sr-only">{tr('搜索名称、摘要和依赖', 'Search names, summaries and dependencies')}</span>
      <input class="control" type="search" value={query} placeholder={tr('搜索条目', 'Search items')} oninput={(event) => { query = event.currentTarget.value; resetList(); }} />
    </label>
    <label>
      <span class="sr-only">{tr('按区段筛选', 'Filter by section')}</span>
      <select class="control" bind:value={sectionFilter} onchange={resetList}>
        <option value="all">{tr('全部区段', 'All sections')}</option>
        <option value="proxy">{tr('代理', 'Proxies')}</option>
        <option value="chain">{tr('代理链', 'Chains')}</option>
        <option value="rule">{tr('规则', 'Rules')}</option>
        <option value="option">{tr('系统选项', 'System options')}</option>
      </select>
    </label>
    <label>
      <span class="sr-only">{tr('按状态筛选', 'Filter by status')}</span>
      <select class="control" bind:value={statusFilter} onchange={resetList}>
        <option value="all">{tr('全部状态', 'All statuses')}</option>
        <option value="preserved">{tr('保留', 'Preserved')}</option>
        <option value="adapted">{tr('已适配', 'Adapted')}</option>
        <option value="skipped">{tr('跳过', 'Skipped')}</option>
      </select>
    </label>
  </div>

  {#if conflicts.length > 0}
    <div class="conflicts" role="alert" aria-label={tr('依赖冲突', 'Dependency conflicts')}>
      <div class="conflict-title"><Icon name="alert" />{tr(`${conflicts.length} 个已选项目缺少依赖`, `${conflicts.length} selected item(s) have missing dependencies`)}</div>
      <ul>
        {#each conflicts as conflict (conflict.item.id)}
          <li><b>{conflict.item.name}</b>: {tr('缺少', 'Missing')} {missingNames(conflict.missingIDs)}</li>
        {/each}
      </ul>
    </div>
  {/if}

  <div class="list-head">
    <span>{tr('预览条目', 'Preview items')}</span>
    <span class="muted num">{filteredItems.length} / {profile.items.length}</span>
  </div>
  <div class="item-list" bind:this={listEl} onscroll={updateScroll} role="list" aria-label={tr('PPX 导入项目', 'PPX import items')}>
    {#if range.topPx > 0}<div class="spacer" style={`height:${range.topPx}px`} aria-hidden="true"></div>{/if}
    {#each visibleItems as item (item.id)}
      {@const selectable = isPPXItemSelectable(item)}
      {@const missing = conflictByID.get(item.id) ?? []}
      <article class="item-row" class:conflict={missing.length > 0} class:unselectable={!selectable} data-ppx-item={item.id} role="listitem">
        <input
          class="check"
          type="checkbox"
          checked={selected.has(item.id)}
          disabled={!selectable || busy}
          aria-label={tr(`导入「${item.name}」`, `Import "${item.name}"`)}
          onchange={(event) => toggle(item, event.currentTarget.checked)}
        />
        <div class="item-content">
          <div class="item-title">
            <span class="name" title={item.name}>{item.name}</span>
            <span class="section-label">{sectionLabel(item.section)}</span>
            <span class={`status ${item.status}`}>{statusLabel(item.status)}</span>
            {#if item.hasAuth === true}<span class="auth">{tr('含认证', 'Auth')}</span>{/if}
          </div>
          <div class="summary" title={item.summary}>{item.summary || tr('无摘要', 'No summary')}</div>
          {#if item.dependsOn !== undefined && item.dependsOn.length > 0}
            <div class="dependency" title={dependencyNames(item)}><span>{tr('依赖', 'Depends on')}:</span> {dependencyNames(item)}</div>
          {/if}
          {#if item.reasonCode !== undefined && item.reasonCode !== ''}
            <div class="reason-line"><Icon name="alert" /><span>{reasonText(item.reasonCode)}</span></div>
          {/if}
          {#if missing.length > 0}
            <div class="missing-line"><span>{tr('缺少依赖', 'Missing dependencies')}:</span> {missingNames(missing)}</div>
          {/if}
        </div>
      </article>
    {:else}
      <div class="empty">{tr('没有匹配的条目', 'No matching items')}</div>
    {/each}
    {#if range.bottomPx > 0}<div class="spacer" style={`height:${range.bottomPx}px`} aria-hidden="true"></div>{/if}
  </div>
</section>

<style>
  .ppx-preview { display: grid; gap: 12px; min-width: 0; }
  .overview { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); margin: 0; border-bottom: 1px solid var(--border); }
  .overview > div { display: grid; gap: 3px; padding: 0 10px 9px; border-right: 1px solid var(--border); }
  .overview > div:first-child { padding-left: 0; }
  .overview > div:last-child { border-right: 0; }
  dt { color: var(--text-2); font-size: 12px; }
  dd { margin: 0; color: var(--text); font-size: 18px; font-weight: 600; }
  .tone-ok, .tone-warn { color: var(--text); }
  .tone-muted { color: var(--text-2); }
  .selection { display: flex; flex-wrap: wrap; align-items: center; gap: 7px 16px; color: var(--text-2); font-size: 12px; }
  .selection b { color: var(--text); }
  .version { margin-right: auto; }
  .matrix { min-width: 0; overflow-x: auto; border: 1px solid var(--border); border-radius: 8px; }
  .matrix .tbl { min-width: 680px; }
  .matrix th, .matrix td { padding: 7px 9px; font-size: 11.5px; vertical-align: top; }
  .matrix thead th { white-space: nowrap; }
  .matrix tbody th { text-align: left; font-weight: 500; white-space: nowrap; }
  .matrix td.num { min-width: 38px; text-align: right; }
  .reasons { max-width: 240px; }
  .reason { display: inline; color: var(--text-2); }
  .reason + .reason::before { content: ' / '; color: var(--text-3); }
  .status, .auth, .section-label { display: inline-flex; align-items: center; min-height: 19px; padding: 1px 6px; border-radius: 6px; font-size: 10.5px; line-height: 1.2; white-space: nowrap; }
  .status.preserved { color: var(--ok); background: var(--ok-soft); }
  .status.adapted, .status.partial { color: var(--text); background: var(--warn-soft); }
  .status.skipped { color: var(--text-2); background: var(--muted-soft); }
  .auth { color: var(--accent-strong); background: var(--accent-soft); }
  .section-label { padding-inline: 0; color: var(--text-2); }
  .warnings { display: flex; align-items: flex-start; gap: 7px; padding: 8px 10px; border-radius: 8px; color: var(--text-2); background: var(--warn-soft); font-size: 11.5px; }
  .warnings :global(svg) { width: 14px; height: 14px; flex: none; color: var(--warn); }
  .warnings ul { margin: 0; padding-left: 16px; }

  .filters { display: grid; grid-template-columns: minmax(120px, 1fr) minmax(125px, 0.7fr) minmax(125px, 0.7fr); gap: 8px; }
  .filters label, .search { min-width: 0; }
  .filters .control { width: 100%; min-width: 0; height: 34px; }
  .conflicts { padding: 9px 11px; border-radius: 8px; color: var(--text); background: var(--err-soft); font-size: 12px; }
  .conflict-title { display: flex; align-items: center; gap: 6px; color: var(--err); font-weight: 600; }
  .conflict-title :global(svg), .reason-line :global(svg) { width: 14px; height: 14px; flex: none; color: var(--err); }
  .conflicts ul { margin: 5px 0 0; padding-left: 20px; color: var(--text-2); }
  .list-head { display: flex; justify-content: space-between; color: var(--text-2); font-size: 12px; }
  .item-list { height: 348px; overflow: auto; border: 1px solid var(--border); border-radius: 8px; scrollbar-width: thin; scrollbar-color: var(--border-strong) transparent; }
  .item-row { box-sizing: border-box; display: grid; grid-template-columns: 22px minmax(0, 1fr); align-items: center; gap: 10px; height: 124px; padding: 9px 11px; border-bottom: 1px solid var(--border); }
  .item-row:last-of-type { border-bottom: 0; }
  .item-row.conflict { background: var(--err-soft); box-shadow: inset 3px 0 var(--err); }
  .item-row.unselectable .item-content { opacity: 0.75; }
  .check { width: 16px; height: 16px; margin: 0; accent-color: var(--accent); }
  .item-content { display: grid; gap: 3px; min-width: 0; overflow: hidden; }
  .item-title { display: flex; align-items: center; gap: 7px; min-width: 0; overflow: hidden; }
  .name { min-width: 36px; overflow: hidden; color: var(--text); font-size: 12.5px; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
  .summary, .dependency, .reason-line, .missing-line { min-width: 0; overflow: hidden; font-size: 11.5px; line-height: 17px; text-overflow: ellipsis; white-space: nowrap; }
  .summary { color: var(--text-2); }
  .dependency { color: var(--text-3); }
  .dependency span, .missing-line span { color: var(--text-2); }
  .reason-line { display: flex; align-items: center; gap: 5px; color: var(--text-2); }
  .reason-line :global(svg) { width: 12px; height: 12px; }
  .missing-line { color: var(--err); }
  .empty { display: grid; place-items: center; height: 100%; color: var(--text-2); font-size: 12px; }
  .spacer { pointer-events: none; }
  @media (max-width: 560px) {
    .overview > div { padding-inline: 6px; }
    .overview > div:first-child { padding-left: 0; }
    .overview dt { font-size: 10.5px; }
    .overview dd { font-size: 16px; }
    .filters { grid-template-columns: 1fr 1fr; }
    .search { grid-column: 1 / -1; }
    .selection { gap: 6px 10px; }
    .version { flex-basis: 100%; }
    .item-row { gap: 7px; padding-inline: 8px; }
    .item-title { gap: 5px; }
  }
</style>
