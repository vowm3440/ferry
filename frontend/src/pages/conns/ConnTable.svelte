<!--
  活动连接表格。数据与速率由上层给出，这里只负责展示和行内操作。
  行内操作一直可见（不靠悬停），窄窗口横向滚动时贴在右侧，键盘可以直接到达。
-->
<script lang="ts">
  import Icon from '../../lib/components/Icon.svelte';
  import type { Connection } from '../../lib/api';
  import { formatBytes } from '../../lib/format';
  import { i18n, tr } from '../../lib/i18n/index.svelte';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { rules } from '../../lib/stores/rules.svelte';
import { virtualRange } from '../../lib/virtual';
import { normalizeAdDomain, validAdDomain } from '../../lib/ad-filter';
  import {
    actionKind,
    actionLabel,
    appHue,
    appInitial,
    appName,
    durationText,
    outboundText,
    rateText,
    ruleText,
    targetText,
    type ConnSortKey,
    type RateMap,
    type SortDir,
  } from '../../lib/conns-view';

  interface Props {
    rows: readonly Connection[];
    rates: RateMap;
    /** 最近一次快照的时刻，用来算时长。 */
    now: number;
    /** 正在关闭的连接 id。 */
    closing: ReadonlySet<string>;
    /** 正在为它预填规则的连接 id；没有时为空串。 */
    drafting: string;
    /** 后端是否提供规则功能；没有时不显示「据此创建规则」。 */
    canCreateRule: boolean;
    sortKey?: ConnSortKey;
    sortDir?: SortDir;
    onsort?: (key: ConnSortKey) => void;
    onhoverchange?: (hovering: boolean) => void;
    onclose: (conn: Connection) => void;
    oncreaterule: (conn: Connection) => void;
    onquickrule?: (conn: Connection) => void;
    onallowad?: (conn: Connection) => void;
    onjumprule?: (ruleId: string) => void;
  }

  let {
    rows,
    rates,
    now,
    closing,
    drafting,
    canCreateRule,
    sortKey = 'time',
    sortDir = 'desc',
    onsort,
    onhoverchange,
    onclose,
    oncreaterule,
    onquickrule,
    onallowad,
    onjumprule,
  }: Props = $props();

  const ROW_PX = 42;
  let wrapEl = $state<HTMLDivElement | null>(null);
  let scrollTop = $state(0);
  let viewHeight = $state(520);
  let hasRightShadow = $state(false);

  const range = $derived(virtualRange(rows.length, scrollTop, viewHeight, ROW_PX, 12, 50));
  const visibleRows = $derived(rows.slice(range.start, range.end));
  const ruleNumbers = $derived(new Map(rules.list.map((rule, index) => [rule.id, index + 1] as const)));

  function updateScroll(): void {
    if (wrapEl === null) return;
    scrollTop = wrapEl.scrollTop;
    viewHeight = wrapEl.clientHeight || 520;
    hasRightShadow = wrapEl.scrollWidth - wrapEl.scrollLeft - wrapEl.clientWidth > 2;
  }

  $effect(() => {
    const el = wrapEl;
    if (el === null) return;
    updateScroll();
    const ro = new ResizeObserver(updateScroll);
    ro.observe(el);
    return () => ro.disconnect();
  });

  function sortMark(key: ConnSortKey): string {
    if (sortKey !== key) return '';
    return sortDir === 'asc' ? ' ▲' : ' ▼';
  }

  function ariaSort(key: ConnSortKey): 'ascending' | 'descending' | 'none' {
    if (sortKey !== key) return 'none';
    return sortDir === 'asc' ? 'ascending' : 'descending';
  }

  /** 出站 tag、节点 id、分组 id → 名称：内核报的是内部 tag，界面上显示用户认得的名字。 */
  const outboundNames = $derived(
    new Map<string, string>([
      ...nodes.list.nodes.flatMap((node): Array<[string, string]> => [[node.tag, node.name], [node.id, node.name]]),
      ...nodes.list.groups.map((group): [string, string] => [group.id, group.name]),
    ]),
  );
</script>

<div
  class="tbl-wrap conn-wrap"
  class:virtualized={rows.length > 50}
  class:right-shadow={hasRightShadow}
  bind:this={wrapEl}
  onscroll={updateScroll}
>
  <table class="tbl" aria-label={tr('活动连接', 'Active connections')}>
    <thead>
      <tr>
        <th scope="col" aria-sort={ariaSort('process')}>
          <button type="button" class="sort-btn" onclick={() => onsort?.('process')}>
            {tr('应用', 'App')}{sortMark('process')}
          </button>
        </th>
        <th scope="col">{tr('目标', 'Target')}</th>
        <th scope="col">{tr('规则', 'Rule')}</th>
        <th scope="col">{tr('出站', 'Outbound')}</th>
        <th scope="col" class="r" aria-sort={ariaSort('down')} title={tr('按下载速率排序', 'Sort by download speed')}>
          <button type="button" class="sort-btn r" aria-label={tr('下载速率', 'Download speed')} onclick={() => onsort?.('down')}>
            ↓{sortMark('down')}
          </button>
        </th>
        <th scope="col" class="r" aria-sort={ariaSort('up')} title={tr('按上传速率排序', 'Sort by upload speed')}>
          <button type="button" class="sort-btn r" aria-label={tr('上传速率', 'Upload speed')} onclick={() => onsort?.('up')}>
            ↑{sortMark('up')}
          </button>
        </th>
        <th scope="col" class="r" aria-sort={ariaSort('total')} title={tr('按总流量排序', 'Sort by total traffic')}>
          <button type="button" class="sort-btn r" aria-label={tr('总流量', 'Total traffic')} onclick={() => onsort?.('total')}>
            {tr('总流量', 'Total')}{sortMark('total')}
          </button>
        </th>
        <th scope="col" aria-sort={ariaSort('duration')}>
          <button type="button" class="sort-btn" onclick={() => onsort?.('duration')}>
            {tr('时长', 'Duration')}{sortMark('duration')}
          </button>
        </th>
        <th scope="col" class="act" aria-label={tr('操作', 'Actions')}></th>
      </tr>
    </thead>
    <tbody
      onpointerenter={() => onhoverchange?.(true)}
      onpointerleave={() => onhoverchange?.(false)}
    >
      {#if range.topPx > 0}
        <tr class="spacer" aria-hidden="true"><td colspan="9" style:height={`${range.topPx}px`}></td></tr>
      {/if}
      {#each visibleRows as conn (conn.id)}
        {@const name = (void i18n.locale, appName(conn))}
        {@const target = targetText(conn)}
        {@const kind = actionKind(conn.action)}
        {@const outbound = outboundText(conn, outboundNames)}
        {@const rate = rates.get(conn.id)}
        {@const busy = closing.has(conn.id)}
        {@const hitNo = conn.ruleId ? (ruleNumbers.get(conn.ruleId) ?? 0) : 0}
        <tr>
          <td>
            <div class="app" title={conn.processPath || name}>
              <span class="avatar" style:--hue={appHue(conn)} aria-hidden="true">{appInitial(conn)}</span>
              <span class="clip name">{name}</span>
            </div>
          </td>
          <td><span class="clip host selectable" title={target}>{target}</span></td>
          <td>
            {#if canCreateRule && conn.ruleId && onjumprule}
              <button
                type="button"
                class="rule-link clip"
                title={conn.ruleDetail ? `${conn.ruleName}\n${conn.ruleDetail}` : conn.ruleName}
                onclick={() => onjumprule(conn.ruleId!)}
              >
                {#if hitNo > 0}<span class="num">#{hitNo}</span> {/if}{ruleText(conn)}
              </button>
            {:else}
              <span class="clip rule" title={conn.ruleDetail ? `${conn.ruleName}\n${conn.ruleDetail}` : conn.ruleName}>{ruleText(conn)}</span>
            {/if}
          </td>
          <td>
            <div class="chain">
              <span class="pill" class:proxy={kind === 'proxy'} class:direct={kind === 'direct'} class:block={kind === 'block'}>
                {(void i18n.locale, actionLabel(conn.action))}
              </span>
              {#if outbound !== ''}
                <Icon name="arrow" size={12} />
                <span class="clip node" title={outbound}>{outbound}</span>
              {/if}
            </div>
          </td>
          <td class="r num">{rateText(rate?.down)}</td>
          <td class="r num">{rateText(rate?.up)}</td>
          <td class="r num muted total">{formatBytes(Math.max(0, conn.up) + Math.max(0, conn.down))}</td>
          <td class="num muted">{durationText(conn.startAt, now)}</td>
          <td class="act">
            <div class="ops">
              {#if canCreateRule}
                {#if onallowad && validAdDomain(normalizeAdDomain(conn.host))}
                  <button
                    type="button"
                    class="icon-btn"
                    aria-label={tr(`放行广告域名：${conn.host}`, `Allow ad-filter domain: ${conn.host}`)}
                    title={tr('将域名加入去广告放行名单', 'Add domain to ad-filter allowlist')}
                    onclick={() => onallowad(conn)}
                  ><Icon name="check" /></button>
                {/if}
                {#if onquickrule}
                  <button
                    type="button"
                    class="icon-btn"
                    aria-label={tr(`快捷分流：${name} → ${target}`, `Quick route: ${name} -> ${target}`)}
                    title={tr('一键建规则 / 加入应用组', 'Quick Rule / Add to App Group')}
                    onclick={() => onquickrule(conn)}
                  >
                    <Icon name="zap" />
                  </button>
                {/if}
                <button
                  type="button"
                  class="icon-btn"
                  aria-disabled={drafting !== ''}
                  aria-label={tr(`据此创建规则：${name} → ${target}`, `Create rule from connection: ${name} -> ${target}`)}
                  title={tr('据此创建规则', 'Create Rule')}
                  onclick={() => oncreaterule(conn)}
                >
                  <Icon name="rules" />
                </button>
              {/if}
              <button
                type="button"
                class="icon-btn"
                aria-disabled={busy}
                aria-label={tr(`关闭连接：${name} → ${target}`, `Close connection: ${name} -> ${target}`)}
                title={tr('关闭连接', 'Close Connection')}
                onclick={() => onclose(conn)}
              >
                <Icon name="close" />
              </button>
            </div>
          </td>
        </tr>
      {/each}
      {#if range.bottomPx > 0}
        <tr class="spacer" aria-hidden="true"><td colspan="9" style:height={`${range.bottomPx}px`}></td></tr>
      {/if}
    </tbody>
  </table>
</div>

<style>
  /* 窄窗口横向滚动时，系统默认的滚动条在深色主题下是一条白带，改成跟随主题的细滚动条。 */
  .conn-wrap {
    scrollbar-width: thin;
    scrollbar-color: var(--border-strong) transparent;
  }

  .conn-wrap.virtualized {
    max-height: calc(100vh - 230px);
    overflow-y: auto;
  }

  .conn-wrap.virtualized thead th {
    position: sticky;
    top: 0;
    z-index: 2;
    background: var(--surface);
  }

  .conn-wrap.virtualized thead th.act {
    z-index: 3;
  }

  tr.spacer td {
    padding: 0;
    border: 0;
    background: transparent !important;
  }

  .conn-wrap.right-shadow th.act,
  .conn-wrap.right-shadow td.act {
    box-shadow: -8px 0 12px -8px rgba(0, 0, 0, 0.35);
  }

  .app {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .avatar {
    flex: none;
    width: 22px;
    height: 22px;
    display: grid;
    place-items: center;
    border-radius: 6px;
    background: hsl(var(--hue) 52% 46%);
    color: #fff;
    font-size: 11px;
    font-weight: 700;
  }

  .clip {
    display: block;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .name {
    max-width: 150px;
    font-weight: 500;
  }

  .host {
    max-width: 230px;
    font-family: var(--font-mono);
    font-size: 12px;
  }

  .rule {
    max-width: 150px;
  }

  .rule-link {
    max-width: 160px;
    padding: 2px 6px;
    border: 0;
    border-radius: 5px;
    background: var(--muted-soft);
    color: var(--text);
    font-size: 12px;
    text-align: left;
    cursor: pointer;
  }

  .rule-link:hover {
    background: var(--accent-soft);
    color: var(--accent-strong);
  }

  .chain {
    display: flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    color: var(--text-2);
    white-space: nowrap;
  }

  .node {
    max-width: 170px;
  }

  th.act,
  td.act {
    position: sticky;
    right: 0;
    width: 1%;
    padding: 0 4px;
    background-color: var(--surface);
  }

  /* 贴边的单元格要用不透明底色盖住滚到它下面的内容，悬停色叠在底色之上。 */
  .tbl tbody tr:hover td.act {
    background-color: var(--surface);
    background-image: linear-gradient(var(--muted-soft), var(--muted-soft));
  }

  .ops {
    display: flex;
    justify-content: flex-end;
    gap: 2px;
  }

  .ops .icon-btn {
    width: 26px;
    height: 26px;
  }

  .sort-btn {
    border: 0;
    padding: 0;
    background: none;
    color: inherit;
    font: inherit;
    font-weight: inherit;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    gap: 2px;
  }

  .sort-btn:hover {
    color: var(--text);
  }
</style>
