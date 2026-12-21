<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import { CAP_APP_GROUPS, DEFAULT_TARGET_ID, messageOfError, type RunningApp } from '../../lib/api';
  import { hasFileDialogs, normalizeDirectoryGlob, pickDirectory, pickOpenFile } from '../../lib/api';
  import { appMatcher, appRuleDraft, filterRunningApps, sameNamePaths, type AppMatchMode, type AppRuleAction } from '../../lib/app-picker';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { virtualRange } from '../../lib/virtual';
  import { caps } from '../../lib/stores/caps.svelte';
  import { connection } from '../../lib/stores/connection.svelte';
  import { nav } from '../../lib/stores/nav.svelte';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { ruleDraft } from '../../lib/stores/rule-draft.svelte';
  import { rules } from '../../lib/stores/rules.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';

  interface Props {
    mode: 'pick' | 'bind';
    onclose: () => void;
    onpick?: (value: string) => void;
    initialQuery?: string;
  }

  let { mode, onclose, onpick, initialQuery = '' }: Props = $props();

  const ROW_HEIGHT = 78;
  const uid = $props.id();
  let query = $state(untrack(() => initialQuery));
  let apps = $state.raw<readonly RunningApp[]>([]);
  let selectedApp = $state.raw<RunningApp | null>(null);
  let manualMatcher = $state('');
  let matchMode = $state<AppMatchMode>('path');
  let action = $state<AppRuleAction>('default');
  let targetId = $state('');
  let loading = $state(false);
  let busy = $state(false);
  let error = $state('');
  let listEl = $state<HTMLDivElement | null>(null);
  let scrollTop = $state(0);

  const visibleApps = $derived(filterRunningApps(apps, query));
  const candidateName = $derived(query.trim());
  const ambiguousApps = $derived(sameNamePaths(apps, candidateName));
  const matcher = $derived(manualMatcher || appMatcher(selectedApp, matchMode));
  const targetGroups = $derived(nodes.list.groups.filter((group) => group.id !== DEFAULT_TARGET_ID));
  const targetNodes = $derived(nodes.list.nodes);
  const targetChoices = $derived.by(() => {
    const values = [
      ...targetGroups.map((group) => group.id),
      ...targetNodes.map((node) => node.id),
    ];
    if (targetId !== '' && !values.includes(targetId)) values.push(targetId);
    return values;
  });
  const range = $derived(virtualRange(visibleApps.length, scrollTop, listEl?.clientHeight ?? 300, ROW_HEIGHT, 6, 50));
  const shownApps = $derived(visibleApps.slice(range.start, range.end));
  const canSubmit = $derived(
    matcher !== '' &&
      (mode === 'pick' ||
        action === 'default' ||
        action === 'direct' ||
        action === 'block' ||
        (action === 'group' && targetGroups.some((group) => group.id === targetId)) ||
        (action === 'node' && targetNodes.some((node) => node.id === targetId))),
  );

  onMount(() => {
    if (caps.has(CAP_APP_GROUPS)) rules.ensureLoaded();
    void loadApps(initialQuery);
  });

  $effect(() => {
    const needle = query;
    const backend = connection.backend;
    if (backend === null) return;
    const timer = window.setTimeout(() => void loadApps(needle), needle === '' ? 0 : 300);
    return () => window.clearTimeout(timer);
  });

  async function loadApps(needle = query): Promise<void> {
    const backend = connection.backend;
    if (backend === null) {
      apps = [];
      error = tr('尚未连接桌面后端', 'Desktop backend is not connected');
      return;
    }
    loading = true;
    error = '';
    try {
      const result = await backend.listRunningApps(needle.trim());
      if (connection.backend === backend) apps = result;
    } catch (cause: unknown) {
      if (connection.backend === backend) error = messageOfError(cause);
    } finally {
      if (connection.backend === backend) loading = false;
    }
  }

  function changeQuery(value: string): void {
    query = value;
    selectedApp = null;
    manualMatcher = '';
  }

  function selectApp(app: RunningApp): void {
    selectedApp = app;
    manualMatcher = '';
  }

  function chooseNameMatch(): void {
    const match = ambiguousApps[0] ?? visibleApps[0];
    if (match === undefined) return;
    selectedApp = match;
    manualMatcher = '';
    matchMode = 'name';
  }

  async function browseExecutable(): Promise<void> {
    try {
      const path = await pickOpenFile({
        title: tr('选择应用程序', 'Select Application'),
        kinds: [{ name: tr('可执行文件', 'Executable files'), pattern: '*.exe' }],
      });
      if (path === null) return;
      selectedApp = null;
      manualMatcher = path.replaceAll('/', '\\');
      matchMode = 'path';
      error = '';
    } catch (cause: unknown) {
      error = messageOfError(cause);
    }
  }

  async function browseDirectory(): Promise<void> {
    try {
      const directory = await pickDirectory({ title: tr('选择应用目录', 'Select Application Directory') });
      if (directory === null) return;
      selectedApp = null;
      manualMatcher = normalizeDirectoryGlob(directory);
      matchMode = 'path';
      error = '';
    } catch (cause: unknown) {
      error = messageOfError(cause);
    }
  }

  function selectedDraft() {
    return appRuleDraft(matcher, action, targetId);
  }

  function close(): void {
    if (!busy) onclose();
  }

  function submitPick(): void {
    if (busy || matcher === '') return;
    onpick?.(matcher);
    onclose();
  }

  async function saveNow(): Promise<void> {
    if (busy || !canSubmit) return;
    const draft = selectedDraft();
    if (draft === null) return;
    busy = true;
    error = '';
    const result = await rules.save(draft);
    busy = false;
    if (!result.ok) {
      error = result.message;
      return;
    }
    toasts.ok(tr(`已为「${matcher}」创建规则并生效`, `Created and applied a rule for "${matcher}"`));
    onclose();
  }

  function openEditor(): void {
    if (busy || !canSubmit) return;
    const draft = selectedDraft();
    if (draft === null) return;
    ruleDraft.offer(draft);
    onclose();
    nav.go('rules');
  }

  async function addToGroup(groupId: string, groupName: string): Promise<void> {
    if (busy || matcher === '') return;
    busy = true;
    error = '';
    const result = await rules.addAppToGroup(groupId, matcher);
    busy = false;
    if (!result.ok) {
      error = result.message;
      return;
    }
    toasts.ok(tr(`已将「${matcher}」加入应用分组「${groupName}」`, `Added "${matcher}" to app group "${groupName}"`));
    onclose();
  }
</script>

<Dialog
  open
  title={mode === 'pick' ? tr('选择运行应用', 'Choose Running Application') : tr('按应用添加规则', 'Add Rule by Application')}
  {busy}
  width={680}
  backdropClose={false}
  onclose={close}
>
  <div class="picker-body">
    <div class="toolbar" role="group" aria-label={tr('搜索与浏览应用', 'Search and browse applications')}>
      <label class="search field">
        <span class="sr-only">{tr('搜索进程名、标题、产品名或路径', 'Search process, title, product, or path')}</span>
        <Icon name="search" />
        <input class="control" data-autofocus type="search" value={query} placeholder={tr('搜索进程名、窗口标题、产品名或路径', 'Search process, window title, product name, or path')} oninput={(event) => changeQuery(event.currentTarget.value)} />
      </label>
      <button type="button" class="btn sm" aria-label={tr('刷新运行应用', 'Refresh running applications')} title={tr('刷新', 'Refresh')} aria-disabled={loading} onclick={() => void loadApps()}><Icon name="refresh" /></button>
      <button type="button" class="btn sm" disabled={!hasFileDialogs()} title={!hasFileDialogs() ? tr('文件浏览只在桌面版可用', 'File browsing is available in the desktop app only') : undefined} onclick={() => void browseExecutable()}><Icon name="file" />{tr('浏览 .exe…', 'Browse .exe…')}</button>
      <button type="button" class="btn sm" disabled={!hasFileDialogs()} title={!hasFileDialogs() ? tr('目录浏览只在桌面版可用', 'Folder browsing is available in the desktop app only') : undefined} onclick={() => void browseDirectory()}><Icon name="folder" />{tr('浏览目录…', 'Browse Folder…')}</button>
    </div>

    {#if !hasFileDialogs()}
      <p class="muted small" role="note">{tr('演示模式不能打开本机文件或目录选择框。', 'Local file and folder pickers are unavailable in demo mode.')}</p>
    {/if}

    <div class="match-mode" role="group" aria-label={tr('应用匹配方式', 'Application match mode')}>
      <span class="label">{tr('匹配方式', 'Match by')}</span>
      <label><input type="radio" name={`${uid}-match`} value="name" checked={matchMode === 'name'} onchange={() => (matchMode = 'name')} />{tr('进程名', 'Process name')}</label>
      <label><input type="radio" name={`${uid}-match`} value="path" checked={matchMode === 'path'} onchange={() => (matchMode = 'path')} />{tr('完整路径', 'Full path')}</label>
      <span class="muted">{tr('完整路径适合区分同名应用', 'Full paths distinguish applications with the same name')}</span>
    </div>

    {#if ambiguousApps.length > 1 && selectedApp === null && manualMatcher === ''}
      <div class="ambiguity" role="alert">
        <Icon name="alert" />
        <span>{tr(`「${candidateName}」匹配到 ${ambiguousApps.length} 个不同路径。请点选具体路径，或明确选择按进程名匹配。`, `"${candidateName}" matches ${ambiguousApps.length} different paths. Select a path below or explicitly use the process name.`)}</span>
        <button type="button" class="btn sm" onclick={chooseNameMatch}>{tr(`按进程名匹配 ${candidateName}`, `Match process name ${candidateName}`)}</button>
      </div>
    {/if}

    <div class="list-head">
      <span>{tr('运行中的应用', 'Running Applications')}</span>
      <span class="muted num" aria-live="polite">{loading ? tr('正在刷新…', 'Refreshing…') : tr(`${visibleApps.length} 个应用`, `${visibleApps.length} apps`)}</span>
    </div>
    {#if error !== ''}
      <div class="inline-error" role="alert"><Icon name="alert" /><span class="selectable">{error}</span></div>
    {/if}
    {#if visibleApps.length === 0 && !loading}
      <div class="empty" role="status">{tr('没有找到运行中的应用', 'No running applications found')}</div>
    {:else}
      <div class="app-list" bind:this={listEl} role="listbox" aria-label={tr('运行中的应用', 'Running applications')} onscroll={(event) => (scrollTop = event.currentTarget.scrollTop)}>
        {#if range.topPx > 0}<div class="spacer" style:height={`${range.topPx}px`} aria-hidden="true"></div>{/if}
        {#each shownApps as app (app.path || `${app.name}-${app.title}`)}
          {@const selected = selectedApp?.path === app.path && manualMatcher === ''}
          <button type="button" role="option" aria-selected={selected} class="app-row" class:selected onclick={() => selectApp(app)}>
            <span class="app-main">
              <span class="app-title">{app.productName || app.title || app.name}</span>
              <span class="app-name mono">{app.name}</span>
              <span class="app-path mono" title={app.path}>{app.path || tr('路径不可用', 'Path unavailable')}</span>
            </span>
            <span class="app-meta">
              {#if app.hasWindow}<span class="window-tag">{tr('有窗口', 'Window')}</span>{/if}
              <span class="num">{app.pidCount} {tr('进程', 'processes')}</span>
              {#if selected}<Icon name="check" />{/if}
            </span>
          </button>
        {/each}
        {#if range.bottomPx > 0}<div class="spacer" style:height={`${range.bottomPx}px`} aria-hidden="true"></div>{/if}
      </div>
    {/if}

    {#if matcher !== ''}
      <div class="selection" role="status">
        <b>{tr('当前匹配', 'Current matcher')}</b>
        <code>{matcher}</code>
      </div>
    {/if}

    {#if mode === 'bind'}
      <div class="binding">
        <label class="field">
          <span class="label">{tr('目标动作', 'Target Action')}</span>
          <select class="select" value={action} onchange={(event) => {
            action = event.currentTarget.value as AppRuleAction;
            if (action === 'group' && !targetGroups.some((group) => group.id === targetId)) targetId = targetGroups[0]?.id ?? '';
            if (action === 'node' && !targetNodes.some((node) => node.id === targetId)) targetId = targetNodes[0]?.id ?? '';
          }}>
            <option value="default">{tr('默认代理', 'Default Proxy')}</option>
            <option value="group">{tr('指定策略分组', 'Select Policy Group')}</option>
            <option value="node">{tr('指定单个节点', 'Select Single Node')}</option>
            <option value="direct">{tr('直连', 'Direct')}</option>
            <option value="block">{tr('拦截', 'Block')}</option>
          </select>
        </label>
        {#if action === 'group' || action === 'node'}
          <label class="field">
            <span class="label">{action === 'group' ? tr('策略分组', 'Policy Group') : tr('代理节点', 'Proxy Node')}</span>
            <select class="select" value={targetId} onchange={(event) => {
              targetId = event.currentTarget.value;
              action = targetNodes.some((node) => node.id === targetId) ? 'node' : 'group';
            }}>
              <optgroup label={tr('策略分组', 'Policy Groups')}>
                {#each targetGroups as group (group.id)}<option value={group.id}>{group.name}</option>{/each}
              </optgroup>
              <optgroup label={tr('单个节点', 'Individual Nodes')}>
                {#each targetNodes as node (node.id)}<option value={node.id}>{node.name}</option>{/each}
              </optgroup>
            </select>
            {#if targetChoices.length === 0}<span class="hint err">{tr('没有可用的代理目标', 'No proxy targets available')}</span>{/if}
          </label>
        {/if}
      </div>
    {/if}

    {#if mode === 'bind' && caps.has(CAP_APP_GROUPS)}
      <div class="group-actions" aria-label={tr('加入应用分组', 'Add to app group')}>
        <span class="label">{tr('加入已有分组', 'Add to an existing group')}</span>
        {#if rules.groups.length === 0}
          <span class="muted small">{tr('暂无应用分组', 'No application groups yet')}</span>
        {:else}
          {#each rules.groups as group (group.id)}
            <button type="button" class="btn sm" aria-disabled={busy || matcher === '' || group.apps.includes(matcher)} onclick={() => void addToGroup(group.id, group.name)}><Icon name="plus" />{group.name}</button>
          {/each}
        {/if}
      </div>
    {/if}
  </div>

  {#snippet footer()}
    {#if mode === 'pick'}
      <button type="button" class="btn" aria-disabled={busy} onclick={close}>{tr('取消', 'Cancel')}</button>
      <button type="button" class="btn primary" aria-disabled={!canSubmit || busy} data-app-pick-confirm onclick={submitPick}>{tr('使用此应用', 'Use Application')}</button>
    {:else}
      <button type="button" class="btn" aria-disabled={busy} onclick={close}>{tr('取消', 'Cancel')}</button>
      <button type="button" class="btn" aria-disabled={!canSubmit || busy} data-app-edit onclick={openEditor}><Icon name="edit" />{tr('去规则编辑器微调', 'Fine-tune in Rule Editor')}</button>
      <button type="button" class="btn primary" aria-disabled={!canSubmit || busy} data-app-save onclick={() => void saveNow()}><Icon name="zap" />{busy ? tr('应用中…', 'Applying…') : tr('立即创建并生效', 'Create & Apply Now')}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .picker-body { display: grid; gap: 10px; min-width: 0; }
  .toolbar { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
  .search { position: relative; flex: 1 1 230px; min-width: 180px; }
  .search > :global(.ico) { position: absolute; z-index: 1; left: 9px; top: 8px; color: var(--text-2); }
  .search input { width: 100%; padding-left: 31px; }
  .match-mode { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; font-size: 12px; }
  .match-mode label { display: inline-flex; align-items: center; gap: 5px; cursor: pointer; }
  .match-mode input { accent-color: var(--accent); }
  .match-mode .muted { margin-left: auto; }
  .small { margin: 0; font-size: 12px; }
  .ambiguity { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 8px 10px; color: var(--text); background: var(--warn-soft); border: 1px solid var(--border-strong); border-radius: 6px; font-size: 12px; }
  .ambiguity > span { flex: 1 1 260px; }
  .list-head { display: flex; justify-content: space-between; align-items: center; font-size: 12px; font-weight: 600; }
  .app-list { height: min(38vh, 320px); min-height: 150px; overflow: auto; border: 1px solid var(--border); border-radius: 6px; overscroll-behavior: contain; }
  .spacer { pointer-events: none; }
  .app-row { display: flex; width: 100%; height: 78px; align-items: center; justify-content: space-between; gap: 10px; padding: 8px 10px; border: 0; border-bottom: 1px solid var(--border); border-radius: 0; background: var(--surface); color: var(--text); text-align: left; cursor: pointer; }
  .app-row:hover, .app-row:focus-visible { background: var(--surface-2); }
  .app-row.selected { box-shadow: inset 3px 0 var(--accent); background: var(--accent-soft); }
  .app-main { display: grid; gap: 2px; min-width: 0; flex: 1; }
  .app-title, .app-name, .app-path { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .app-title { font-size: 12.5px; font-weight: 600; }
  .app-name, .app-path { font-size: 11px; }
  .app-path { color: var(--text-2); }
  .app-meta { display: grid; justify-items: end; gap: 5px; flex: none; font-size: 10.5px; color: var(--text-2); }
  .window-tag { color: var(--text-2); }
  .empty { padding: 22px 12px; text-align: center; color: var(--text-2); font-size: 12px; }
  .selection { display: flex; align-items: baseline; gap: 8px; min-width: 0; font-size: 12px; }
  .selection code { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text); }
  .binding { display: grid; grid-template-columns: minmax(150px, 1fr) minmax(180px, 1fr); gap: 10px; }
  .select { width: 100%; height: 32px; }
  .group-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
  .group-actions > .label { flex-basis: 100%; }
  :global(.foot) { flex-wrap: wrap; }
  @media (max-width: 560px) {
    .binding { grid-template-columns: 1fr; }
    .match-mode .muted { flex-basis: 100%; margin-left: 0; }
  }
</style>
