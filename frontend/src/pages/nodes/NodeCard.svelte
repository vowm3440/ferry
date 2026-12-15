<script lang="ts">
  import { tick } from 'svelte';
  import { CAP_SHARE } from '../../lib/api';
  import Icon from '../../lib/components/Icon.svelte';
  import { i18n, tr } from '../../lib/i18n/index.svelte';
  import { latencyView, type MemberView } from '../../lib/nodes-view';
  import { caps } from '../../lib/stores/caps.svelte';
  import { nav } from '../../lib/stores/nav.svelte';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { shareRequest } from '../../lib/stores/share-request.svelte';

  interface Props {
    member: MemberView;
    groupId: string;
    compact?: boolean;
    /** 所在分组支持手动选择。 */
    manual: boolean;
    /** 当前可以切换（内核运行中且没有其他操作在进行）。 */
    selectable: boolean;
    /** 切换结束后兑现（无论成功与否），用来在按钮消失时安置键盘焦点。 */
    onSelect: (member: MemberView) => Promise<void>;
    onFavorite: (member: MemberView, next: boolean) => void;
    onDetour?: (member: MemberView) => void;
    onEdit?: (member: MemberView) => void;
    onClone?: (member: MemberView) => void;
    onInspect?: (member: MemberView) => void;
  }

  let { member, groupId, compact = false, manual, selectable, onSelect, onFavorite, onDetour, onEdit, onClone, onInspect }: Props = $props();

  const isNode = $derived(member.kind === 'node');
  const busy = $derived(nodes.isSwitching(groupId, member.id));
  /** 任意一次切换进行中时所有「使用」按钮都暂不响应；用 aria-disabled 才不会丢掉键盘焦点。 */
  const waiting = $derived(nodes.switching !== '');
  const canChoose = $derived(!member.bridgeMissing && manual && (isNode || member.kind === 'builtin') && (!member.selected || member.implicitBlock === true));
  const canClickCard = $derived(canChoose && selectable && !waiting);
  const favoriteLabel = $derived(
    member.favorite ? tr(`取消收藏 ${member.name}`, `Unfavorite ${member.name}`) : tr(`收藏 ${member.name}`, `Favorite ${member.name}`),
  );
  /** 右侧一栏是否有内容；没有内容时不渲染，窄屏下才不会多出一行空白。 */
  const hasTail = $derived(isNode || member.kind === 'unknown' || manual);
  const latency = $derived((void i18n.locale, latencyView(member.latencyMs, member.latencyStatus)));

  let favoriteButton = $state<HTMLButtonElement | null>(null);

  /**
   * 切换成功后本行的「使用」按钮会变成「当前」，键盘焦点所在的按钮随之消失；
   * 这时候把焦点交还给同一行的收藏按钮，键盘用户不必从页面开头重新找回位置。
   */
  async function use(): Promise<void> {
    if (!canClickCard) return;
    await onSelect(member);
    await tick();
    if (document.activeElement === document.body) favoriteButton?.focus();
  }

  function onCardClick(event: MouseEvent): void {
    if (!canClickCard) return;
    const target = event.target as HTMLElement | null;
    if (target?.closest('button, a, input, select') !== null) return;
    // 用户正在拖选文字时不误触切换。
    if (window.getSelection()?.toString() !== '') return;
    void use();
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions, a11y_click_events_have_key_events -->
<li
  class="row"
  class:compact
  class:selected={member.selected}
  class:clickable={canClickCard}
  onclick={onCardClick}
>
  <div class="lead">
    {#if member.region !== ''}
      <span class="cc region">{member.region}</span>
    {/if}
    {#if member.bridgeMissing}
      {@const bridge = member.needsBridge === 'omhy' ? 'OMHY' : 'Xray'}
      <span class="pill warn" title={tr(`请在「设置 → 代理与入站」启用 ${bridge} 辅核桥接。`, `Enable the ${bridge} bridge in Settings → Proxy & Inbounds.`)}>{bridge} · {tr('需启用桥接', 'Enable bridge')}</span>
    {:else if member.needsBridge === 'omhy'}
      <span class="pill" title={tr('使用 oh-my-hysteria 辅核桥接。支持 19 种混淆、6 种拥塞控制、PQC、ML-DSA 和 pinSHA256。', 'Uses the oh-my-hysteria bridge. Supports 19 obfuscators, 6 congestion controls, PQC, ML-DSA and pinSHA256.')}>OMHY</span>
    {:else}
      <span class="cc proto">{member.badge}</span>
    {/if}
    <div class="meta">
      <div class="name">
        <span class="selectable clip" title={member.name}>{member.name}</span>
        {#if member.selected}
          <span class="pill proxy"><Icon name="check" size={11} />{tr('当前', 'Active')}</span>
        {/if}
        {#if member.needsBridge === 'xray' && !member.bridgeMissing}
          <span class="pill" title={tr('此节点使用 Xray 专属协议（XHTTP / VLESS-Encryption），需启用 Xray 辅核桥接', 'Uses Xray-only protocol (XHTTP / VLESS-Encryption); requires Xray auxiliary bridge')}>Xray</span>
        {/if}
        {#if member.detour !== ''}
          <button
            type="button"
            class="pill chain"
            disabled={onDetour === undefined}
            title={tr(`点击修改前置代理：${member.detourName || member.detour}`, `Click to change pre-proxy: ${member.detourName || member.detour}`)}
            onclick={() => onDetour?.(member)}
          >
            <Icon name="link" size={11} />{tr(`经由: ${member.detourName || member.detour}`, `Via: ${member.detourName || member.detour}`)}
          </button>
        {/if}
      </div>
      <div class="desc">
        {#if member.address !== ''}
          <span class="mono selectable clip" title={member.address}>{member.address}</span>
        {:else}
          <span>{member.protocol}</span>
        {/if}
      </div>
    </div>
  </div>

  {#if hasTail}
    <div class="tail">
      {#if isNode}
        <span class="lat {latency.level}" class:busy={latency.busy}>{latency.text}</span>
        <div class="ops">
          {#if onInspect !== undefined}
            <button
              type="button"
              class="icon-btn mini"
              aria-label={tr('体检节点出口 ' + member.name, 'Inspect exit IP for ' + member.name)}
              title={tr('检测真实落地出口 IP / ASN', 'Inspect real exit IP & ASN')}
              onclick={() => onInspect(member)}
            >
              <Icon name="activity" size={14} />
            </button>
          {/if}
          {#if onClone !== undefined}
            <button
              type="button"
              class="icon-btn mini"
              aria-label={tr('克隆节点 ' + member.name, 'Clone node ' + member.name)}
              title={tr('克隆节点并改链', 'Clone & chain node')}
              onclick={() => onClone(member)}
            >
              <Icon name="copy" size={14} />
            </button>
          {/if}
          {#if onEdit !== undefined}
            <button
              type="button"
              class="icon-btn mini"
              aria-label={tr('编辑节点 ' + member.name, 'Edit node ' + member.name)}
              title={tr('编辑节点配置 / 别名', 'Edit node / alias')}
              onclick={() => onEdit(member)}
            >
              <Icon name="edit" size={14} />
            </button>
          {/if}
          {#if onDetour !== undefined}
            <button
              type="button"
              class="icon-btn mini"
              class:chain-on={member.detour !== ''}
              aria-label={tr('设置前置代理 ' + member.name, 'Set pre-proxy for ' + member.name)}
              title={tr('设置前置中转代理（链式代理）', 'Set upstream pre-proxy (chain)')}
              onclick={() => onDetour(member)}
            >
              <Icon name="link" size={14} />
            </button>
          {/if}
          {#if caps.has(CAP_SHARE)}
            <button
              type="button"
              class="icon-btn mini"
              aria-label={tr('分享节点 ' + member.name, 'Share node ' + member.name)}
              title={tr('分享', 'Share')}
              onclick={() => shareRequest.open({ kind: 'node', id: member.id, name: member.name })}
            >
              <Icon name="share" size={14} />
            </button>
          {/if}
          <button
            type="button"
            class="icon-btn mini star"
            class:on={member.favorite}
            bind:this={favoriteButton}
            aria-pressed={member.favorite}
            aria-label={favoriteLabel}
            title={member.favorite ? tr('取消收藏', 'Unfavorite') : tr('收藏', 'Favorite')}
            onclick={() => onFavorite(member, !member.favorite)}
          >
            <Icon name="star" filled={member.favorite} size={14} />
          </button>
        </div>
      {/if}

      {#if manual && member.kind === 'group'}
        <span class="pill" title={tr('这是一个被引用为成员的分组，不能在这里手动指定', 'Referenced group member; select inside its own group')}>{tr('嵌套分组', 'Subgroup')}</span>
      {:else if member.kind === 'unknown'}
        <span class="pill" title={tr('分组里引用了不存在的成员 id', 'Group references a missing member ID')}>{tr('未识别', 'Missing')}</span>
      {/if}

      {#if member.bridgeMissing}
        <button type="button" class="btn sm" onclick={() => nav.go('settings')}>{tr('配置辅核', 'Set up bridge')}</button>
      {:else if canChoose}
        <button
          type="button"
          class="btn sm use"
          disabled={!selectable}
          aria-disabled={waiting}
          aria-label={member.implicitBlock ? tr('保持拦截', 'Keep blocking') : tr(`使用节点 ${member.name}`, `Use node ${member.name}`)}
          onclick={() => void use()}
        >
          {busy ? tr('切换中…', 'Switching…') : member.implicitBlock ? tr('保持拦截', 'Keep blocking') : tr('使用', 'Use')}
        </button>
      {/if}
    </div>
  {/if}
</li>

<style>
  .row {
    --row-gap: 8px;
    display: flex;
    align-items: center;
    gap: var(--row-gap);
    padding: 8px 12px;
    border-radius: var(--r);
    border: 1px solid var(--border);
    background: var(--surface);
    transition:
      background var(--dur) var(--ease),
      border-color var(--dur) var(--ease);
  }

  .row.compact {
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
    padding: 10px 12px;
    background: var(--surface-2);
  }

  .row.clickable {
    cursor: pointer;
  }

  @media (hover: hover) and (pointer: fine) {
    .row:hover {
      background: var(--surface-2);
      border-color: var(--border-strong);
    }

    .row.compact:hover {
      background: var(--surface-3);
    }

    .row .ops .mini:not(.on, .chain-on) {
      opacity: 0.55;
      transition: opacity var(--dur) var(--ease);
    }

    .row:hover .ops .mini,
    .row:focus-within .ops .mini {
      opacity: 1;
    }
  }

  .row.selected {
    background: var(--accent-soft);
    border-color: var(--accent-ring);
    box-shadow: inset 3px 0 0 var(--accent);
  }

  .lead {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .cc.proto {
    min-width: 44px;
  }

  .cc.region {
    min-width: 26px;
    background: var(--accent-soft);
    color: var(--accent-strong);
  }

  .meta {
    flex: 1;
    min-width: 0;
  }

  .tail {
    flex: none;
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .row.compact .tail {
    flex-wrap: wrap;
    padding-top: 2px;
    border-top: 1px solid var(--border);
  }

  .ops {
    display: inline-flex;
    align-items: center;
    gap: 2px;
  }

  .row.compact .ops {
    margin-left: auto;
  }

  .name {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    font-weight: 600;
    min-width: 0;
  }

  .clip {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 100%;
  }

  .desc {
    font-size: 11.5px;
    color: var(--text-3);
    display: flex;
    min-width: 0;
  }

  .lat {
    flex: none;
    min-width: 48px;
    text-align: right;
    white-space: nowrap;
  }

  .row.compact .lat {
    text-align: left;
  }

  .lat.busy {
    color: var(--text-3);
  }

  .mini {
    width: 24px;
    height: 24px;
    flex: none;
    color: var(--text-3);
  }

  .star.on {
    color: var(--warn);
  }

  .chain-on {
    color: var(--accent-strong);
    background: var(--accent-soft);
  }

  .pill.chain {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    border: 0;
    cursor: pointer;
    color: var(--accent-strong);
    background: var(--accent-soft);
  }

  .pill.chain:disabled {
    cursor: default;
  }

  .use {
    flex: none;
    min-width: 50px;
  }

  @container content (max-width: 560px) {
    .row:not(.compact) {
      flex-wrap: wrap;
      row-gap: 6px;
    }

    .row:not(.compact) .tail {
      flex-basis: 100%;
      justify-content: space-between;
    }

    .row:not(.compact) .lat {
      text-align: left;
    }
  }
</style>
