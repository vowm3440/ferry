<script lang="ts">
  import { onMount } from 'svelte';
  import { AD_FILTER_CATEGORIES, AD_FILTER_MODES, type AdFilterCategory, type AdFilterMode, type AdFilteringConfig, type AdListImportPreview } from '../../lib/api';
  import { adCategoryLabel, adModeLabel } from '../../lib/ad-filter-view';
  import { adCategoriesForMode, normalizeAdDomain, validAdDomain } from '../../lib/ad-filter';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { rules } from '../../lib/stores/rules.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import AdDomainList from './AdDomainList.svelte';
  import AdFilterActivity from './AdFilterActivity.svelte';
  import { virtualRange } from '../../lib/virtual';

  let { onclose }: { onclose: () => void } = $props();
  let config = $state<AdFilteringConfig>({ mode: 'off', categories: [], allowDomains: [], customBlockDomains: [], customLists: [] });
  let mode = $state<AdFilterMode>('off');
  let selectedCategories = $state<AdFilterCategory[]>([]);
  let domain = $state('');
  let listId = $state('');
  let listName = $state('');
  let listURL = $state('');
  let importText = $state('');
  let replaceImport = $state(false);
  let preview = $state<AdListImportPreview | null>(null);
  let error = $state('');
  let busy = $state(false);
  let actionBusy = $state(false);
  let loading = $state(true);
  let defaultCategories = $state(true);
  let customScrollTop = $state(0);
  const customRange = $derived(virtualRange(config.customLists.length, customScrollTop, 200, 42, 4, 50));

  onMount(() => {
    void rules.loadAdFiltering().then(() => {
      if (rules.adConfig) {
        config = structuredClone(rules.adConfig);
        mode = config.mode;
        selectedCategories = [...config.categories];
        defaultCategories = config.categories.join(',') === adCategoriesForMode(config.mode).join(',');
      }
      loading = false;
    });
  });

  function modeChanged(event: Event): void {
    mode = event.currentTarget instanceof HTMLSelectElement ? event.currentTarget.value as AdFilterMode : 'off';
    if (defaultCategories) selectedCategories = adCategoriesForMode(mode);
  }

  function categoryChanged(category: AdFilterCategory, checked: boolean): void {
    defaultCategories = false;
    selectedCategories = checked ? [...new Set([...selectedCategories, category])] : selectedCategories.filter((item) => item !== category);
  }

  async function addAllow(domainOverride = domain): Promise<void> {
    if (busy) return;
    const normalized = normalizeAdDomain(domainOverride);
    if (!validAdDomain(normalized)) { error = tr('请输入有效域名', 'Enter a valid domain'); return; }
    actionBusy = true;
    const result = await rules.allowAdDomain(normalized);
    actionBusy = false;
    if (!result.ok) { error = result.message; return; }
    if (rules.adConfig) config = { ...config, allowDomains: [...rules.adConfig.allowDomains] };
    domain = '';
    error = '';
    toasts.ok(tr(`已放行 ${normalized}`, `Allowed ${normalized}`));
  }

  async function removeAllow(value: string): Promise<void> {
    if (actionBusy) return;
    actionBusy = true;
    const result = await rules.removeAllowAdDomain(value);
    actionBusy = false;
    if (!result.ok) { error = result.message; return; }
    if (rules.adConfig) config = { ...config, allowDomains: [...rules.adConfig.allowDomains] };
  }

  async function previewImport(): Promise<void> {
    if (!importText.trim()) { error = tr('请粘贴广告列表内容', 'Paste an ad list first'); return; }
    const result = await rules.previewAdList(importText);
    if (!result.ok) { error = result.message; return; }
    preview = result.value;
    error = '';
  }

  async function importList(): Promise<void> {
    if (preview === null) return;
    const result = await rules.importAdList(importText, replaceImport);
    if (!result.ok) { error = result.message; return; }
    if (rules.adConfig) config = structuredClone(rules.adConfig);
    preview = null;
    importText = '';
    toasts.ok(tr(`已导入广告列表：拦截 ${result.value.blockImported}、放行 ${result.value.allowImported}`, `Imported ad list: ${result.value.blockImported} blocks, ${result.value.allowImported} allowances`));
  }

  async function save(event?: SubmitEvent): Promise<void> {
    event?.preventDefault();
    if (busy || loading) return;
    busy = true;
    error = '';
    const result = await rules.saveAdFiltering({ ...config, mode, categories: [...selectedCategories] });
    busy = false;
    if (!result.ok) { error = result.message; return; }
    toasts.ok(tr('去广告设置已保存', 'Ad filtering settings saved'));
    onclose();
  }
</script>

<Dialog open title={tr('去广告管理', 'Ad Filtering')} width={720} busy={busy} backdropClose={false} onclose={() => { if (!busy) onclose(); }}>
  <form class="form" onsubmit={(event) => void save(event)}>
    <label class="field"><span class="label">{tr('拦截模式', 'Blocking mode')}</span>
      <select class="control" name="ad-mode" value={mode} disabled={loading} onchange={modeChanged}>
        {#each AD_FILTER_MODES as mode}<option value={mode}>{adModeLabel(mode)}</option>{/each}
      </select>
    </label>
    <fieldset class="categories"><legend>{tr('分类', 'Categories')}</legend>
      {#each AD_FILTER_CATEGORIES as category}
        <label><input type="checkbox" checked={selectedCategories.includes(category)} onchange={(event) => categoryChanged(category, event.currentTarget.checked)} />{adCategoryLabel(category)}</label>
      {/each}
      <button type="button" class="btn sm" onclick={() => { defaultCategories = true; selectedCategories = adCategoriesForMode(mode); }}>{tr('恢复模式默认分类', 'Use mode defaults')}</button>
    </fieldset>

    <fieldset class="group"><legend>{tr('允许名单', 'Allowlist')}</legend>
      <div class="inline">
        <input class="control mono grow" name="ad-allow-domain" bind:value={domain} placeholder="safe.example.com" autocomplete="off" spellcheck="false" />
        <button type="button" class="btn" data-ad-allow-add disabled={actionBusy} onclick={() => void addAllow()}>{tr('放行域名', 'Allow domain')}</button>
      </div>
      <AdDomainList domains={config.allowDomains} busy={actionBusy} onremove={(value) => void removeAllow(value)} />
    </fieldset>

    <fieldset class="group"><legend>{tr('自定义 HTTPS 列表', 'Custom HTTPS lists')}</legend>
      <div class="inline wrap">
        <input class="control" bind:value={listId} aria-label={tr('列表标识', 'List ID')} placeholder="my-filter" />
        <input class="control" bind:value={listName} aria-label={tr('列表名称', 'List name')} placeholder={tr('名称', 'Name')} />
        <input class="control grow mono" bind:value={listURL} aria-label={tr('HTTPS 列表地址', 'HTTPS list URL')} placeholder="https://example.com/ads.txt" />
        <button type="button" class="btn" disabled={busy} onclick={() => {
          const next = [...config.customLists.filter((item) => item.id !== listId.trim()), { id: listId.trim(), name: listName.trim(), url: listURL.trim(), enabled: true }];
          config = { ...config, customLists: next }; listId = ''; listName = ''; listURL = '';
        }}>{tr('加入列表', 'Add list')}</button>
      </div>
      <div class="custom-list" onscroll={(event) => (customScrollTop = event.currentTarget.scrollTop)} role="region" aria-label={tr('自定义列表', 'Custom lists')}>
        {#if customRange.topPx > 0}<div aria-hidden="true" style:height={`${customRange.topPx}px`}></div>{/if}
        {#each config.customLists.slice(customRange.start, customRange.end) as item (item.id)}
          <div class="listrow"><label><input type="checkbox" checked={item.enabled} onchange={(event) => { item.enabled = event.currentTarget.checked; config = { ...config, customLists: [...config.customLists] }; }} />{item.name}</label><code title={item.url}>{item.url}</code><button type="button" class="btn sm" aria-label={tr(`删除列表 ${item.name}`, `Remove list ${item.name}`)} onclick={() => (config = { ...config, customLists: config.customLists.filter((list) => list.id !== item.id) })}>{tr('移除', 'Remove')}</button></div>
        {/each}
        {#if customRange.bottomPx > 0}<div aria-hidden="true" style:height={`${customRange.bottomPx}px`}></div>{/if}
      </div>
    </fieldset>

    <fieldset class="group"><legend>{tr('导入 ABP、AdGuard、hosts 规则', 'Import ABP, AdGuard or hosts rules')}</legend>
      <textarea class="control mono import" name="ad-import-text" bind:value={importText} maxlength="4194304" spellcheck="false" aria-label={tr('广告列表内容', 'Ad list content')} placeholder="||ads.example.com^&#10;0.0.0.0 tracker.example.com"></textarea>
      <div class="inline"><button type="button" class="btn" data-ad-preview disabled={busy} onclick={() => void previewImport()}>{tr('预览导入', 'Preview import')}</button>
        {#if preview}<span class="muted" data-ad-preview-result>{tr(`拦截 ${preview.blockImported} · 放行 ${preview.allowImported} · 忽略 ${preview.ignored} · 拒绝 ${preview.rejected}`, `Block ${preview.blockImported} · Allow ${preview.allowImported} · Ignored ${preview.ignored} · Rejected ${preview.rejected}`)}</span><button type="button" class="btn" data-ad-import disabled={busy || preview.blockImported + preview.allowImported === 0} onclick={() => void importList()}>{tr('导入并合并', 'Import and merge')}</button>{/if}
      </div>
      {#if preview}<label class="merge"><input type="checkbox" bind:checked={replaceImport} />{tr('替换现有手动拦截与放行域名', 'Replace current manual block and allow domains')}</label>{/if}
      {#if preview && preview.samples.length}<ul class="samples">{#each preview.samples as sample}<li>{sample}</li>{/each}</ul>{/if}
    </fieldset>

    <AdFilterActivity onallow={(value) => void addAllow(value)} />
    {#if error}<div class="inline-error" role="alert"><Icon name="alert" /><span class="selectable">{error}</span></div>{/if}
  </form>
  {#snippet footer()}
    <button type="button" class="btn" aria-disabled={busy} onclick={() => { if (!busy) onclose(); }}>{tr('取消', 'Cancel')}</button>
    <button type="button" class="btn primary" data-ad-save aria-disabled={busy || loading} onclick={() => void save()}><Icon name="check" />{busy ? tr('保存中…', 'Saving…') : tr('保存设置', 'Save settings')}</button>
  {/snippet}
</Dialog>

<style>
  .form { display: grid; gap: 14px; }
  .categories, .group { min-width: 0; margin: 0; padding: 10px 12px; border: 1px solid var(--border); border-radius: 8px; display: grid; gap: 8px; }
  legend { padding: 0 5px; color: var(--text-2); font-size: 12px; }
  .categories { grid-template-columns: repeat(auto-fit, minmax(145px, 1fr)); }
  .categories label, .listrow label { display: flex; align-items: center; gap: 7px; }
  input[type='checkbox'] { accent-color: var(--accent); }
  .inline { display: flex; align-items: center; gap: 8px; min-width: 0; }
  .wrap { flex-wrap: wrap; }
  .grow { flex: 1; min-width: 130px; }
  .listrow { display: flex; align-items: center; gap: 10px; min-width: 0; height: 42px; }
  .custom-list { max-height: 200px; overflow: auto; scrollbar-width: thin; }
  .listrow code { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .import { width: 100%; min-height: 90px; resize: vertical; }
  .samples { max-height: 100px; overflow: auto; margin: 0; padding-left: 24px; color: var(--text-2); font-size: 12px; }
</style>
