<!-- 配置包工坊（.ferry-pack.json）：无凭据导出/分享/预览/覆写导入规则集、前后置规则、动态正则策略组与 Hosts。 -->
<script lang="ts">
  import { copyText, messageOfError, type PackExportReview, type PackPreview } from '../../lib/api';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import Segmented from '../../lib/components/Segmented.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { connection } from '../../lib/stores/connection.svelte';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { rules } from '../../lib/stores/rules.svelte';
  import { settings } from '../../lib/stores/settings.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';

  interface Props {
    onclose: () => void;
  }

  let { onclose }: Props = $props();

  let tab = $state<'import' | 'export'>('import');
  let packName = $state(tr('我的 Ferry 分流方案', 'My Ferry Routing Pack'));
  let packDesc = $state('');
  let exportedText = $state('');
  let exportReview = $state.raw<PackExportReview | null>(null);
  let replacements = $state<Record<string, string>>({});
  let importText = $state('');
  let importMode = $state<'prepend' | 'append' | 'replace'>('prepend');
  let preview = $state.raw<PackPreview | null>(null);
  let busy = $state(false);
  let error = $state('');

  const tabOptions = $derived([
    { value: 'import' as const, label: tr('导入配置包', 'Import Pack') },
    { value: 'export' as const, label: tr('导出分享包', 'Export Pack') },
  ]);
  const modeOptions = $derived([
    { value: 'prepend' as const, label: tr('前置覆写', 'Prepend') },
    { value: 'append' as const, label: tr('后置追加', 'Append') },
    { value: 'replace' as const, label: tr('替换规则', 'Replace') },
  ]);

  async function doExport(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || busy) return;
    busy = true;
    error = '';
    try {
      exportedText = '';
      let review = exportReview;
      if (review === null) {
        review = await backend.rulesPreviewPackExport();
        if (review.ruleSets.length || review.probeGroups.length) {
          replacements = Object.fromEntries(review.ruleSets.map((item) => [item.id, '']));
          exportReview = review;
          return;
        }
      }
      exportedText = await backend.rulesExportPackWithOptions(packName, packDesc, {
        revision: review.revision, ruleSetURLs: { ...replacements },
      });
      toasts.ok(tr('已生成不含节点凭据的 .ferry-pack.json 配置包', 'Generated credential-free .ferry-pack.json'));
    } catch (e: unknown) {
      exportReview = null;
      replacements = {};
      error = messageOfError(e);
    } finally {
      busy = false;
    }
  }

  async function copyExport(): Promise<void> {
    if (exportedText === '') return;
    try {
      await copyText(exportedText);
      toasts.ok(tr('已复制配置包内容', 'Copied pack JSON'));
    } catch {
      toasts.error(tr('复制失败', 'Copy failed'));
    }
  }

  async function doPreview(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || busy) return;
    busy = true;
    error = '';
    preview = null;
    try {
      preview = await backend.rulesPreviewPack(importText);
    } catch (e: unknown) {
      error = messageOfError(e);
    } finally {
      busy = false;
    }
  }

  async function doImport(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || busy) return;
    busy = true;
    error = '';
    try {
      const res = await backend.rulesImportPack(importText, importMode);
      await Promise.all([rules.refresh(), nodes.refresh(), settings.load()]);
      toasts.ok(
        tr(
          `导入成功：${res.addedRules} 条规则、${res.addedGroups} 个动态分组、${res.addedHosts} 条 Hosts`,
          `Imported ${res.addedRules} rules, ${res.addedGroups} groups, ${res.addedHosts} hosts`,
        ),
      );
      onclose();
    } catch (e: unknown) {
      error = messageOfError(e);
    } finally {
      busy = false;
    }
  }
</script>

<Dialog open title={tr('配置包工坊 (.ferry-pack.json)', 'Ferry Pack Workshop (.ferry-pack.json)')} {busy} width={580} onclose={onclose}>
  <div class="box">
    <Segmented options={tabOptions} value={tab} label={tr('配置包操作', 'Pack action')} onchange={(v) => { tab = v; error = ''; exportReview = null; replacements = {}; exportedText = ''; }} />

    {#if tab === 'export'}
      <p class="muted desc">{tr('导出当前自定义规则、规则集、应用分组、动态正则策略组模板、分流 DNS 与 Hosts（绝不包含任何节点地址或密码）。', 'Exports custom rules, rule-sets, app groups, dynamic regex groups, split DNS, and hosts (zero node credentials).')}</p>
      <div class="row2">
        <label class="field">
          <span class="label">{tr('方案名称', 'Pack Name')}</span>
          <input class="control" type="text" maxlength="128" bind:value={packName} oninput={() => { exportedText = ''; }} />
        </label>
        <label class="field">
          <span class="label">{tr('简短说明（可选）', 'Description (optional)')}</span>
          <input class="control" type="text" maxlength="256" bind:value={packDesc} oninput={() => { exportedText = ''; }} />
        </label>
      </div>
      {#if exportReview !== null}
        <div class="preview" role="group" aria-label={tr('私有链接导出范围', 'Private link export choices')}>
          <p>{tr('输入无查询串的公开替代地址，或留空以排除该规则集及整条关联规则。', 'Enter a public replacement without a query, or leave it blank to omit the set and every dependent rule.')}</p>
          {#each exportReview.ruleSets as item (item.id)}
            <label class="field">
              <span class="label">{item.id} · {tr(`路由 ${item.routeRules} 条，DNS ${item.dnsRules} 条`, `${item.routeRules} routing and ${item.dnsRules} DNS rules`)}</span>
              <input class="control" type="url" autocomplete="off" maxlength="2048" placeholder="https://example.org/public.srs"
                bind:value={replacements[item.id]} oninput={() => { exportedText = ''; }} />
            </label>
          {/each}
          {#if exportReview.probeGroups.length}
            <p>{tr('这些组将使用默认测速地址', 'These groups will use the default probe URL')} · {exportReview.probeGroups.join(', ')}</p>
          {/if}
        </div>
      {/if}
      {#if exportedText !== ''}
        <textarea class="control mono area" rows="9" readonly value={exportedText}></textarea>
      {/if}
    {:else}
      <label class="field">
        <span class="label">{tr('粘贴 .ferry-pack.json 内容', 'Paste .ferry-pack.json content')}</span>
        <textarea class="control mono area" rows="7" spellcheck="false" placeholder={'{"format": "ferry-pack-v1", ...}'} bind:value={importText} oninput={() => (preview = null)}></textarea>
      </label>
      <div class="field">
        <span class="label">{tr('规则合并方式', 'Rule Merge Mode')}</span>
        <Segmented options={modeOptions} value={importMode} label={tr('合并方式', 'Merge mode')} onchange={(v) => (importMode = v)} />
      </div>
      {#if preview !== null}
        <div class="preview">
          <b>{preview.name}</b>
          {#if preview.description}<p class="muted">{preview.description}</p>{/if}
          <div class="chips">
            <span class="chip">{tr(`规则 ${preview.preRuleCount + preview.postRuleCount}`, `${preview.preRuleCount + preview.postRuleCount} rules`)}</span>
            <span class="chip">{tr(`规则集 ${preview.ruleSetCount}`, `${preview.ruleSetCount} sets`)}</span>
            <span class="chip">{tr(`动态组 ${preview.groupCount}`, `${preview.groupCount} groups`)}</span>
            <span class="chip">{tr(`Hosts ${preview.hostCount}`, `${preview.hostCount} hosts`)}</span>
            <span class="chip">{tr(`DNS 规则 ${preview.dnsRuleCount}`, `${preview.dnsRuleCount} DNS`)}</span>
          </div>
          {#each preview.warnings ?? [] as w (w)}
            <div class="muted warn-line">• {w}</div>
          {/each}
        </div>
      {/if}
    {/if}

    {#if error !== ''}
      <div class="inline-error" role="alert"><Icon name="alert" /><span>{error}</span></div>
    {/if}
  </div>

  {#snippet footer()}
    <button type="button" class="btn" disabled={busy} onclick={onclose}>{tr('关闭', 'Close')}</button>
    {#if tab === 'export'}
      {#if exportedText !== ''}
        <button type="button" class="btn" onclick={() => void copyExport()}><Icon name="copy" />{tr('复制 JSON', 'Copy JSON')}</button>
      {/if}
      <button type="button" class="btn primary" disabled={busy} onclick={() => void doExport()}><Icon name="export" />{exportReview ? tr('确认范围并生成', 'Confirm and Generate') : tr('生成配置包', 'Generate Pack')}</button>
    {:else}
      <button type="button" class="btn" disabled={busy || importText.trim() === ''} onclick={() => void doPreview()}>{tr('校验预览', 'Preview')}</button>
      <button type="button" class="btn primary" disabled={busy || importText.trim() === ''} onclick={() => void doImport()}><Icon name="import" />{tr('安全导入并应用', 'Import & Apply')}</button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .box {
    display: grid;
    gap: 12px;
  }

  .desc {
    margin: 0;
    font-size: 12.5px;
  }

  .row2 {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 10px;
  }

  .area {
    font-size: 12px;
    line-height: 1.45;
  }

  .preview {
    padding: 10px 12px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid var(--border);
    display: grid;
    gap: 6px;
    font-size: 12.5px;
  }

  .preview p {
    margin: 0;
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .warn-line {
    font-size: 12px;
  }
</style>
