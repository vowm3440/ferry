<!-- 导入预览：将要写入的规则与后端给出的提示。只是展示；可以把某一条从这次导入里拿掉。 -->
<script lang="ts">
  import { APP_GROUP_PREFIX, DEFAULT_TARGET_ID, type Rule } from '../../lib/api';
  import Icon from '../../lib/components/Icon.svelte';
  import { i18n, tr } from '../../lib/i18n/index.svelte';
  import { actionLabel } from '../../lib/rules-view';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { rules as store } from '../../lib/stores/rules.svelte';
  import { virtualRange } from '../../lib/virtual';
  import RuleChips from './RuleChips.svelte';

  interface Props {
    /** 这次要写入的规则（已经去掉了用户不要的）。 */
    rules: readonly Rule[];
    warnings: readonly string[];
    /** 解析出来的规则总数。 */
    total: number;
    busy: boolean;
    /** 不导入第 index 条（rules 里的下标）。 */
    onremove: (index: number) => void;
  }

  let { rules, warnings, total, busy, onremove }: Props = $props();

  const ROW_PX = 36;
  let listEl = $state<HTMLDivElement | null>(null);
  let scrollTop = $state(0);
  let viewHeight = $state(264);

  const targetNames = $derived(new Map([
    ...nodes.list.groups.map((group) => [group.id, group.name] as const),
    ...nodes.list.nodes.map((node) => [node.id, node.name] as const),
  ]));
  const appGroupNames = $derived(new Map(store.groups.map((group) => [group.id, group.name] as const)));
  const range = $derived(virtualRange(rules.length, scrollTop, viewHeight, ROW_PX, 6, 50));
  const visibleRules = $derived(rules.slice(range.start, range.end));

  function updateScroll(): void {
    if (listEl === null) return;
    scrollTop = listEl.scrollTop;
    viewHeight = listEl.clientHeight || 264;
  }

  $effect(() => {
    const element = listEl;
    if (element === null) return;
    updateScroll();
    const observer = new ResizeObserver(updateScroll);
    observer.observe(element);
    return () => observer.disconnect();
  });

  function appLabel(app: string): string {
    void i18n.locale;
    if (app.startsWith(APP_GROUP_PREFIX)) {
      const id = app.slice(APP_GROUP_PREFIX.length);
      const name = appGroupNames.get(id);
      return name === undefined ? tr(`分组：${id}（不存在）`, `Group: ${id} (missing)`) : tr(`分组：${name}`, `Group: ${name}`);
    }
    const cut = Math.max(app.lastIndexOf('\\'), app.lastIndexOf('/'));
    return cut >= 0 && cut < app.length - 1 ? app.slice(cut + 1) : app;
  }

  function actionText(rule: Rule): string {
    void i18n.locale;
    if (rule.action !== 'proxy') return actionLabel(rule.action);
    const id = rule.targetId === undefined || rule.targetId === '' ? DEFAULT_TARGET_ID : rule.targetId;
    const name = targetNames.get(id);
    return name ?? (id === DEFAULT_TARGET_ID ? tr('默认代理', 'Default Proxy') : id);
  }

  function pillTone(action: string): string {
    return action === 'proxy' || action === 'direct' || action === 'block' ? action : '';
  }
</script>

<p class="summary" data-import-summary>
  {#if total === 0}
    {tr('没有解析出可以导入的规则。', 'No importable rules were parsed.')}
  {:else if rules.length === total}
    {#if i18n.isEnglish}
      Parsed <b class="num">{total}</b> rules (not saved yet). Confirm to commit atomically.
    {:else}
      解析出 <b class="num">{total}</b> 条规则，尚未写入。确认后一次写入：全部通过才生效，否则一条都不写。
    {/if}
  {:else if i18n.isEnglish}
    Parsed <b class="num">{total}</b> rules, skipped <b class="num">{total - rules.length}</b>, importing <b class="num">{rules.length}</b>.
  {:else}
    解析出 <b class="num">{total}</b> 条规则，已拿掉 <b class="num">{total - rules.length}</b> 条，将导入 <b class="num">{rules.length}</b> 条。
  {/if}
</p>

{#if rules.length > 0}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <div class="tbl-wrap list" bind:this={listEl} onscroll={updateScroll} role="region" aria-label={tr('导入规则预览', 'Import preview rules')} tabindex="0">
    <table class="tbl" aria-label={tr('将要导入的规则', 'Rules to import')}>
      <thead>
        <tr>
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
        {#if range.topPx > 0}
          <tr class="spacer" aria-hidden="true"><td colspan="7" style:height={`${range.topPx}px`}></td></tr>
        {/if}
        {#each visibleRules as rule, visibleIndex (rule.id === '' ? range.start + visibleIndex : rule.id)}
          {@const index = range.start + visibleIndex}
          <tr class:off={!rule.enabled}>
            <td class="idx num">{index + 1}</td>
            <td class="name" title={rule.name}>{rule.name}</td>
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
            <td class="drop">
              <button type="button" class="icon-btn" data-drop aria-label={tr(`不导入「${rule.name}」`, `Exclude "${rule.name}"`)} title={tr('不导入这一条', 'Exclude this rule')} aria-disabled={busy} onclick={() => !busy && onremove(index)}>
                <Icon name="trash" />
              </button>
            </td>
          </tr>
        {/each}
        {#if range.bottomPx > 0}
          <tr class="spacer" aria-hidden="true"><td colspan="7" style:height={`${range.bottomPx}px`}></td></tr>
        {/if}
      </tbody>
    </table>
  </div>
{/if}

{#if warnings.length > 0}
  <div class="warnings" role="group" aria-label={tr('导入提示', 'Import warnings')}>
    <div class="warn-title"><Icon name="alert" />{tr(`有 ${warnings.length} 条提示（这些内容没有或没有完整转换）`, `${warnings.length} warning(s) (skipped or partially converted items)`)}</div>
    <ul class="selectable">
      {#each warnings as warning, index (index)}
        <li>{warning}</li>
      {/each}
    </ul>
  </div>
{/if}

<style>
  .summary {
    margin: 0 0 10px;
    color: var(--text-2);
  }

  .summary b {
    color: var(--text);
  }

  .list {
    max-height: 264px;
    overflow-y: auto;
    scrollbar-width: thin;
    scrollbar-color: var(--border-strong) transparent;
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  .tbl th {
    position: sticky;
    top: 0;
    z-index: 1;
    background: var(--surface);
  }

  .tbl td {
    height: 36px;
  }

  .tbl tr.spacer td {
    height: auto;
    padding: 0;
    border: 0;
  }

  .tbl tr.off td {
    opacity: 0.45;
  }

  .drop {
    width: 36px;
    text-align: right;
  }

  .tbl tr.off td.drop {
    opacity: 1;
  }

  .idx {
    width: 30px;
    font-size: 12px;
    color: var(--text-3);
  }

  .name {
    max-width: 170px;
    overflow: hidden;
    text-overflow: ellipsis;
    font-weight: 500;
  }

  .ports {
    display: inline-block;
    max-width: 110px;
    overflow: hidden;
    text-overflow: ellipsis;
    vertical-align: middle;
  }

  .warnings {
    margin-top: 12px;
    padding: 10px 12px;
    border-radius: 8px;
    background: var(--warn-soft, var(--muted-soft));
    font-size: 12.5px;
  }

  .warn-title {
    display: flex;
    align-items: center;
    gap: 6px;
    font-weight: 500;
  }

  .warn-title :global(svg) {
    width: 14px;
    height: 14px;
    flex: none;
    color: var(--warn);
  }

  ul {
    margin: 6px 0 0;
    padding-left: 20px;
    max-height: 120px;
    overflow-y: auto;
    color: var(--text-2);
  }
</style>
