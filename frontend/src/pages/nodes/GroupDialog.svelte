<script lang="ts">
  import { tick } from 'svelte';
  import type { Group, NodeList } from '../../lib/api';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import Segmented from '../../lib/components/Segmented.svelte';
  import Switch from '../../lib/components/Switch.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { builtinMemberName, nodeDisplayName, protocolBadge } from '../../lib/nodes-view';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { subs } from '../../lib/stores/subs.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import { virtualRange } from '../../lib/virtual';

  interface Props {
    open: boolean;
    /** null 表示新建分组；非 null 表示编辑已有分组。 */
    target: Group | null;
    list: NodeList;
    onclose: () => void;
  }

  let { open, target, list, onclose }: Props = $props();

  let name = $state('');
  let kind = $state<'select' | 'urltest' | 'fallback'>('select');
  let memberMode = $state<'manual' | 'regex'>('manual');
  let members = $state.raw<readonly string[]>([]);
  let testUrl = $state('https://cp.cloudflare.com/generate_204');
  let intervalText = $state('5');
  let toleranceText = $state('100');
  let interruptExist = $state(false);
  let stickyFallback = $state(false);
  let matchRegex = $state('');
  let excludeRegex = $state('');
  let sourceSubIds = $state.raw<readonly string[]>([]);
  let search = $state('');
  let error = $state('');
  let confirmDelete = $state(false);
  let syncedKey = '';
  const rowHeight = 32;
  const viewport = 208;
  let memberList: HTMLDivElement | undefined = $state();
  let scrollTop = $state(0);
  let focusedMember = $state('');

  const busy = $derived(nodes.savingGroup);
  const typeOptions = $derived([
    { value: 'select' as const, label: tr('手动选择', 'Select') },
    { value: 'urltest' as const, label: tr('自动测速', 'URLTest') },
    { value: 'fallback' as const, label: tr('故障转移', 'Fallback') },
  ]);
  const modeOptions = $derived([
    { value: 'manual' as const, label: tr('手动挑选成员', 'Manual Pick') },
    { value: 'regex' as const, label: tr('正则自动匹配', 'Dynamic Regex') },
  ]);

  const regexPreview = $derived.by(() => {
    if (memberMode !== 'regex') return { valid: true, matches: [] as string[], msg: '' };
    let inc: RegExp | null = null;
    let exc: RegExp | null = null;
    try {
      if (matchRegex.trim() !== '') inc = new RegExp(matchRegex.trim());
      if (excludeRegex.trim() !== '') exc = new RegExp(excludeRegex.trim());
    } catch {
      return { valid: false, matches: [] as string[], msg: tr('正则表达式语法无效', 'Invalid regular expression') };
    }
    const matches = list.nodes
      .filter((n) => {
        const label = nodeDisplayName(n);
        if (inc && !inc.test(label) && !inc.test(n.tag)) return false;
        if (exc && (exc.test(label) || exc.test(n.tag))) return false;
        return true;
      })
      .map((n) => nodeDisplayName(n));
    return { valid: true, matches, msg: '' };
  });

  const candidates = $derived.by(() => {
    const q = search.trim().toLowerCase();
    const selfId = target?.id ?? '';
    const subGroups = list.groups
      .filter((g) => g.id !== selfId && g.id !== 'proxy')
      .map((g) => ({ id: g.id, label: g.name || g.id, badge: tr('组', 'GRP') }));
    const nodeItems = list.nodes.map((n) => ({
      id: n.id,
      label: nodeDisplayName(n),
      badge: protocolBadge(n.type),
    }));
    const visible = new Set([...subGroups, ...nodeItems].map((item) => item.id));
    const hidden = (target?.declaredMembers ?? []).filter((id) => !visible.has(id) && id !== '__direct' && id !== '__block');
    const unavailable = hidden.map((id) => ({ id, label: id, badge: tr('暂不可用', 'Unavailable') }));
    const builtinIds = new Set([...(target?.members ?? []), ...(target?.declaredMembers ?? [])].filter((id) => builtinMemberName(id) !== ''));
    const builtins = [...builtinIds].map((id) => ({ id, label: builtinMemberName(id), badge: tr('内置', 'Built-in') }));
    const all = [...subGroups, ...nodeItems, ...unavailable, ...builtins];
    return q === '' ? all : all.filter((item) => item.label.toLowerCase().includes(q) || item.badge.toLowerCase().includes(q));
  });

  $effect(() => {
    void search;
    scrollTop = 0;
    if (memberList) memberList.scrollTop = 0;
  });

  const mounted = $derived.by(() => {
    const top = Math.min(scrollTop, Math.max(0, candidates.length * rowHeight - viewport));
    const { start, end } = virtualRange(candidates.length, top, viewport, rowHeight, 6, 24);
    const indices = Array.from({ length: end - start }, (_, n) => start + n);
    const active = focusedMember ? candidates.findIndex((item) => item.id === focusedMember) : -1;
    // Keep the actual focused checkbox mounted when the user scrolls by pointer.
    if (active >= 0 && active < start) indices.unshift(active);
    if (active >= end && active >= 0) indices.push(active);
    return indices.map((index) => ({ index, item: candidates[index]! }));
  });

  async function memberKey(event: KeyboardEvent, index: number): Promise<void> {
    const listEl = memberList;
    if (!listEl || event.altKey || event.ctrlKey || event.metaKey) return;
    const step = Math.floor(viewport / rowHeight);
    const targets: Record<string, number> = {
      ArrowDown: index + 1, ArrowUp: index - 1, Home: 0, End: candidates.length - 1,
      PageDown: index + step, PageUp: index - step, Tab: index + (event.shiftKey ? -1 : 1),
    };
    const next = targets[event.key];
    if (next === undefined || next < 0 || next >= candidates.length) return;
    event.preventDefault();
    const y = next * rowHeight;
    if (y < listEl.scrollTop) listEl.scrollTop = y;
    else if (y + rowHeight > listEl.scrollTop + viewport) listEl.scrollTop = y + rowHeight - viewport;
    scrollTop = listEl.scrollTop;
    await tick();
    listEl.querySelector<HTMLInputElement>(`[data-index="${next}"]`)?.focus({ preventScroll: true });
  }

  $effect(() => {
    const key = open ? (target?.id ?? '__new__') : '';
    if (key === syncedKey) return;
    syncedKey = key;
    if (!open) return;
    if (target !== null) {
      name = target.name;
      kind = target.type === 'fallback' ? 'fallback' : target.type === 'urltest' ? 'urltest' : 'select';
      memberMode = target.matchRegex || target.excludeRegex || (target.sourceSubIds?.length ?? 0) > 0 ? 'regex' : 'manual';
      members = [...(target.declaredMembers ?? target.members)];
      testUrl = target.testUrl || 'https://cp.cloudflare.com/generate_204';
      intervalText = String(target.intervalMin > 0 ? target.intervalMin : 5);
      toleranceText = String(target.tolerance ?? 100);
      interruptExist = target.interruptExist === true;
      stickyFallback = target.stickyFallback === true;
      matchRegex = target.matchRegex ?? '';
      excludeRegex = target.excludeRegex ?? '';
      sourceSubIds = [...(target.sourceSubIds ?? [])];
    } else {
      name = '';
      kind = 'select';
      memberMode = 'manual';
      members = [];
      testUrl = 'https://cp.cloudflare.com/generate_204';
      intervalText = '5';
      toleranceText = '100';
      interruptExist = false;
      stickyFallback = false;
      matchRegex = '';
      excludeRegex = '';
      sourceSubIds = [];
    }
    search = '';
    error = '';
    confirmDelete = false;
  });

  function toggleMember(id: string): void {
    members = members.includes(id) ? members.filter((m) => m !== id) : [...members, id];
    error = '';
  }

  function toggleSourceSub(id: string): void {
    sourceSubIds = sourceSubIds.includes(id) ? sourceSubIds.filter((s) => s !== id) : [...sourceSubIds, id];
    error = '';
  }

  function selectAllVisible(): void {
    const ids = new Set(members);
    for (const item of candidates) ids.add(item.id);
    members = [...ids];
  }

  function close(): void {
    if (!busy) onclose();
  }

  async function remove(): Promise<void> {
    if (target === null || busy) return;
    confirmDelete = false;
    const res = await nodes.removeGroup(target.id);
    if (!res.ok) {
      error = res.message;
      return;
    }
    toasts.ok(tr(`已删除分组「${target.name}」`, `Deleted group "${target.name}"`));
    onclose();
  }

  async function submit(event?: SubmitEvent): Promise<void> {
    event?.preventDefault();
    if (busy) return;
    const trimmedName = name.trim();
    if (trimmedName === '') {
      error = tr('请填写分组名称', 'Please enter a group name');
      return;
    }
    if (memberMode === 'manual' && members.length === 0) {
      error = tr('请至少选择一个成员节点或子分组', 'Select at least one node or sub-group');
      return;
    }
    if (memberMode === 'regex') {
      if (matchRegex.trim() === '' && excludeRegex.trim() === '' && sourceSubIds.length === 0) {
        error = tr('请填写匹配/排除正则或限定来源订阅', 'Enter a match/exclude regex or select source subscriptions');
        return;
      }
      if (!regexPreview.valid) {
        error = regexPreview.msg;
        return;
      }
    }
    const isProbe = kind === 'urltest' || kind === 'fallback';
    const mins = Number.parseInt(intervalText.trim(), 10);
    if (isProbe && (!Number.isInteger(mins) || mins < 1 || mins > 1440)) {
      error = tr('测速间隔须为 1–1440 分钟的整数', 'Interval must be 1–1440 minutes');
      return;
    }
    const tol = Number.parseInt(toleranceText.trim(), 10);
    if (kind === 'urltest' && (!Number.isInteger(tol) || tol < 0 || tol > 60000)) {
      error = tr('容差须为 0–60000 毫秒的整数', 'Tolerance must be 0–60000 ms');
      return;
    }
    error = '';
    const payload: Group = {
      id: target?.id ?? '',
      name: trimmedName,
      type: kind,
      members: memberMode === 'manual' ? [...members] : [],
      testUrl: isProbe ? testUrl.trim() : '',
      intervalMin: isProbe ? mins : 0,
      ...(kind === 'urltest' ? { tolerance: tol, interruptExist } : {}),
      ...(kind === 'fallback' ? { interruptExist, ...(stickyFallback ? { stickyFallback: true } : {}) } : {}),
      ...(memberMode === 'regex'
        ? {
            matchRegex: matchRegex.trim(),
            excludeRegex: excludeRegex.trim(),
            ...(sourceSubIds.length > 0 ? { sourceSubIds: [...sourceSubIds] } : {}),
          }
        : {}),
    };
    const res = await nodes.saveGroup(payload);
    if (!res.ok) {
      error = res.message;
      return;
    }
    toasts.ok(target === null ? tr(`已创建分组「${trimmedName}」`, `Created group "${trimmedName}"`) : tr(`已保存分组「${trimmedName}」`, `Saved group "${trimmedName}"`));
    onclose();
  }
</script>

<Dialog
  {open}
  title={target === null ? tr('新建代理分组', 'New Proxy Group') : tr('编辑代理分组', 'Edit Proxy Group')}
  {busy}
  width={480}
  backdropClose={false}
  onclose={close}
>
  <form id="group-edit-form" class="form" novalidate onsubmit={(event) => void submit(event)}>
    <label class="field">
      <span class="label">{tr('分组名称', 'Group Name')}</span>
      <input class="control" type="text" maxlength="64" autocomplete="off" data-autofocus bind:value={name} />
    </label>

    <div class="field">
      <span class="label">{tr('策略类型', 'Strategy Type')}</span>
      <Segmented options={typeOptions} value={kind} label={tr('策略类型', 'Strategy Type')} onchange={(next) => {
        kind = next;
        if (next === 'fallback' && toleranceText === '100') toleranceText = '5000';
      }} />
    </div>

    {#if kind === 'urltest' || kind === 'fallback'}
      <div class="row2">
        <label class="field">
          <span class="label">{tr('健康检查 URL', 'Health Check URL')}</span>
          <input class="control mono" type="url" autocomplete="off" bind:value={testUrl} />
        </label>
        <label class="field">
          <span class="label">{tr('间隔（分）', 'Interval (m)')}</span>
          <input class="control num" type="number" min="1" max="1440" bind:value={intervalText} />
        </label>
      </div>
      <div class="row2">
        {#if kind === 'fallback'}
          <div class="field">
            <span class="label">{tr('强粘性保持（故障切走后不自动回切，防中途换 IP）', 'Stay Sticky (do not auto-revert on primary recovery)')}</span>
            <span style="display:flex;align-items:center;height:32px;">
              <Switch checked={stickyFallback} label={tr('强粘性保持', 'Stay sticky on healthy backup')} onchange={(v) => (stickyFallback = v)} />
            </span>
          </div>
        {:else}
          <label class="field">
            <span class="label">{tr('切换容差（ms）', 'Tolerance (ms)')}</span>
            <input class="control num" type="number" min="0" max="60000" bind:value={toleranceText} />
          </label>
        {/if}
        <div class="field">
          <span class="label">{tr('切换中断旧连接', 'Interrupt Old Conns')}</span>
          <span style="display:flex;align-items:center;height:32px;">
            <Switch checked={interruptExist} label={tr('切换时中断旧连接', 'Interrupt existing connections on switch')} onchange={(v) => (interruptExist = v)} />
          </span>
        </div>
      </div>
    {/if}

    <div class="field">
      <span class="label">{tr('成员来源', 'Membership Mode')}</span>
      <Segmented options={modeOptions} value={memberMode} label={tr('成员来源', 'Membership Mode')} onchange={(v) => (memberMode = v)} />
    </div>

    {#if memberMode === 'regex'}
      <label class="field">
        <span class="label">{tr('匹配正则（订阅更新自动纳管新节点）', 'Match Regex (Auto-synced on sub updates)')}</span>
        <input class="control mono" type="text" maxlength="256" placeholder="(?i)HK|香港|Hong Kong" bind:value={matchRegex} />
      </label>
      <label class="field">
        <span class="label">{tr('排除正则（可选）', 'Exclude Regex (Optional)')}</span>
        <input class="control mono" type="text" maxlength="256" placeholder="倍率|过期" bind:value={excludeRegex} />
      </label>
      {#if subs.list.length > 0}
        <div class="field">
          <span class="label">{tr('限定来源订阅（留空匹配全部订阅）', 'Limit to Subscriptions (blank = all)')}</span>
          <div class="sub-picks" role="group" aria-label={tr('限定来源订阅', 'Source Subscriptions')}>
            {#each subs.list as sub (sub.id)}
              <label class="sub-chip" class:checked={sourceSubIds.includes(sub.id)}>
                <input type="checkbox" checked={sourceSubIds.includes(sub.id)} onchange={() => toggleSourceSub(sub.id)} />
                <span>{sub.name}</span>
              </label>
            {/each}
          </div>
        </div>
      {/if}
      <div class="inline-note">
        <Icon name="filter" />
        <span>
          {#if !regexPreview.valid}
            {regexPreview.msg}
          {:else}
            {tr(`当前命中 ${regexPreview.matches.length} 个节点`, `Matches ${regexPreview.matches.length} nodes`)}
            {#if regexPreview.matches.length > 0}
              ：{regexPreview.matches.slice(0, 4).join('、')}{regexPreview.matches.length > 4 ? '…' : ''}
            {/if}
          {/if}
        </span>
      </div>
    {:else}
      <div class="field">
        <div class="mem-head">
          <span class="label">{tr(`成员（已选 ${members.length} 项）`, `Members (${members.length} selected)`)}</span>
          <button type="button" class="link-btn" onclick={selectAllVisible}>{tr('全选当前列表', 'Select visible')}</button>
        </div>
        <label class="input">
          <Icon name="search" />
          <input type="search" placeholder={tr('筛选节点或子分组', 'Filter nodes or groups')} bind:value={search} />
        </label>
        <div class="mem-list" role="group" aria-label={tr('分组成员', 'Group Members')}
          bind:this={memberList} onscroll={(e) => (scrollTop = e.currentTarget.scrollTop)}>
          <div class="mem-window" style:height={candidates.length ? `${candidates.length * rowHeight}px` : 'auto'}>
          {#each mounted as { item, index } (item.id)}
            {@const checked = members.includes(item.id)}
            <label class="mem-item" class:checked style:top={`${index * rowHeight}px`} style:height={`${rowHeight}px`}>
              <input type="checkbox" {checked} data-index={index} onchange={() => toggleMember(item.id)}
                onfocus={() => (focusedMember = item.id)} onblur={() => (focusedMember = '')}
                onkeydown={(e) => void memberKey(e, index)} />
              <span class="pill">{item.badge}</span>
              <span class="mem-name">{item.label}</span>
            </label>
          {:else}
            <div class="muted empty-mem">{tr('没有可选成员', 'No matching members')}</div>
          {/each}
          </div>
        </div>
      </div>
    {/if}

    {#if error !== ''}
      <div class="inline-error" role="alert"><Icon name="alert" /><span>{error}</span></div>
    {/if}
  </form>

  {#snippet footer()}
    {#if target !== null && target.id !== 'proxy'}
      <button type="button" class="btn danger mr-auto" aria-disabled={busy} onclick={() => { if (!busy) confirmDelete = true; }}>
        <Icon name="trash" />{tr('删除分组', 'Delete')}
      </button>
    {/if}
    <button type="button" class="btn" aria-disabled={busy} onclick={close}>{tr('取消', 'Cancel')}</button>
    <button type="submit" form="group-edit-form" class="btn primary" aria-disabled={busy}>
      {busy ? tr('保存中…', 'Saving…') : tr('保存', 'Save')}
    </button>
  {/snippet}
</Dialog>

{#if confirmDelete && target !== null}
<ConfirmDialog
  open={confirmDelete && target !== null}
  title={tr('删除代理分组', 'Delete Proxy Group')}
  message={target === null ? '' : tr(`确认删除分组「${target.name}」？此操作无法撤销。`, `Delete group "${target.name}"? This cannot be undone.`)}
  confirmLabel={tr('删除', 'Delete')}
  busyLabel={tr('删除中…', 'Deleting…')}
  danger
  {busy}
  onconfirm={() => void remove()}
  oncancel={() => (confirmDelete = false)}
/>
{/if}

<style>
  .form {
    display: grid;
    gap: 12px;
  }

  .row2 {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 110px;
    gap: 10px;
  }

  .mem-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }

  .link-btn {
    border: 0;
    background: none;
    color: var(--accent);
    font-size: 12px;
    cursor: pointer;
    padding: 0;
  }

  .mem-list {
    max-height: 210px;
    overflow-y: auto;
    border: 1px solid var(--border);
    border-radius: var(--r);
    padding: 0 4px;
    background: var(--surface-2);
  }

  .mem-window { position: relative; }

  .mem-item {
    position: absolute;
    inset-inline: 0;
    box-sizing: border-box;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 8px;
    border-radius: 6px;
    cursor: pointer;
    font-size: 13px;
  }

  .mem-item:hover,
  .mem-item.checked {
    background: var(--surface);
  }

  .mem-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .empty-mem {
    padding: 12px;
    text-align: center;
    font-size: 12px;
  }

  .mr-auto {
    margin-right: auto;
  }

  .sub-picks {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .sub-chip {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 4px 8px;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--surface-2);
    font-size: 12px;
    cursor: pointer;
  }

  .sub-chip.checked {
    border-color: var(--accent);
    background: var(--accent-soft);
  }
</style>
