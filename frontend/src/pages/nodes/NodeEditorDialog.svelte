<!-- 单节点工坊：自建节点向导（表单 + 受控 JSON 双视图）、编辑别名与克隆改链。 -->
<script lang="ts">
  import type { Node, NodeList } from '../../lib/api';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import Segmented from '../../lib/components/Segmented.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { buildWizardJson, createWizard, parseWizardJson } from '../../lib/node-wizard';
  import { nodeDisplayName, validDetourCandidates } from '../../lib/nodes-view';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import HysteriaFields from './HysteriaFields.svelte';

  interface Props {
    open: boolean;
    /** null 表示新建节点；非 null 表示编辑已有节点。 */
    target: Node | null;
    /** true 表示基于 target 执行一键克隆（生成副本并可挂前置代理）。 */
    cloneMode?: boolean;
    list: NodeList;
    onclose: () => void;
  }

  let { open, target, cloneMode = false, list, onclose }: Props = $props();

  let tab = $state<'form' | 'json'>('form');
  let tag = $state('');
  let alias = $state('');
  let detour = $state('');
  let wizard = $state(createWizard());
  let jsonText = $state('');
  let generated = '';
  let canEditForm = $state(false);
  let confirmDiscard = $state(false);
  let loadingDetail = $state(false);
  let detailFailed = $state(false);
  let error = $state('');
  let confirmDelete = $state(false);
  let syncedKey = '';

  const busy = $derived(nodes.savingGroup || loadingDetail);
  const isHysteria = $derived(wizard.proto === 'hysteria2' || wizard.proto === 'oh-my-hysteria');
  const hopping = $derived(isHysteria && wizard.serverPorts.trim() !== '');
  const noDetour = $derived.by(() => {
    if (cloneMode || loadingDetail) return target?.type === 'oh-my-hysteria';
    if (tab === 'form') return wizard.proto === 'oh-my-hysteria';
    try {
      return JSON.parse(jsonText)?.type === 'oh-my-hysteria';
    } catch {
      return false;
    }
  });
  const tabOptions = $derived([
    { value: 'form' as const, label: tr('向导表单', 'Wizard Form') },
    { value: 'json' as const, label: tr('安全 JSON', 'Safe JSON') },
  ]);
  const detourCandidates = $derived.by(() => {
    if (!cloneMode && target !== null) {
      return validDetourCandidates(list, target.id);
    }
    return {
      groups: list.groups.filter((g) => g.id !== 'proxy'),
      nodes: list.nodes,
    };
  });

  function generate(): string | null {
    try {
      return buildWizardJson(wizard);
    } catch (cause) {
      error = cause instanceof Error ? cause.message : tr('请检查节点参数。', 'Check the node settings.');
      return null;
    }
  }

  $effect(() => {
    const key = open ? `${cloneMode ? 'clone' : 'edit'}:${target?.id ?? '__new__'}` : '';
    if (key === syncedKey) return;
    syncedKey = key;
    if (!open) return;
    error = '';
    confirmDelete = false;
    confirmDiscard = false;
    detailFailed = false;
    loadingDetail = false;
    jsonText = generated = '';
    canEditForm = target === null;
    if (target === null) {
      tab = 'form';
      tag = '';
      alias = '';
      detour = '';
      wizard = createWizard();
      return;
    }
    tag = cloneMode ? `${nodeDisplayName(target)} (${tr('副本', 'Copy')})` : target.tag;
    alias = cloneMode ? '' : (target.alias ?? '');
    detour = target.detour ?? '';
    tab = cloneMode ? 'form' : 'json';
    if (!cloneMode) {
      loadingDetail = true;
      void nodes.getNode(target.id).then((res) => {
        if (key !== syncedKey) return;
        loadingDetail = false;
        if (res.ok) {
          jsonText = res.detail.outboundJson;
          const parsed = parseWizardJson(jsonText);
          if (parsed) {
            wizard = parsed;
            generated = jsonText;
            canEditForm = true;
          }
        } else {
          detailFailed = true;
          error = res.message;
        }
      });
    }
  });

  function switchTab(next: 'form' | 'json'): void {
    if (busy || !canEditForm || next === tab) return;
    error = '';
    if (next === 'json') {
      const text = generate();
      if (text === null) return;
      jsonText = generated = text;
    } else if (jsonText !== generated) {
      const parsed = parseWizardJson(jsonText);
      if (!parsed) {
        confirmDiscard = true;
        return;
      }
      wizard = parsed;
    }
    tab = next;
  }

  function close(): void {
    if (!busy) onclose();
  }

  async function remove(): Promise<void> {
    if (target === null || busy) return;
    confirmDelete = false;
    const res = await nodes.removeNode(target.id);
    if (!res.ok) {
      error = res.message;
      return;
    }
    toasts.ok(tr(`已删除节点「${nodeDisplayName(target)}」`, `Deleted node "${nodeDisplayName(target)}"`));
    onclose();
  }

  async function submit(event?: SubmitEvent): Promise<void> {
    event?.preventDefault();
    if (busy || detailFailed) return;
    const cleanTag = tag.trim();
    if (cleanTag === '') {
      error = tr('请填写节点名称', 'Please enter a node name');
      return;
    }
    error = '';
    if (cloneMode && target !== null) {
      const res = await nodes.cloneNode(target.id, cleanTag, detour);
      if (!res.ok) {
        error = res.message;
        return;
      }
      toasts.ok(tr(`已克隆节点「${cleanTag}」`, `Cloned node "${cleanTag}"`));
      onclose();
      return;
    }
    const outboundJson = tab === 'form' ? generate() : jsonText;
    if (outboundJson === null) return;
    const res = await nodes.saveNode({
      id: target?.id ?? '',
      tag: cleanTag,
      alias: alias.trim(),
      detour: noDetour ? '' : detour,
      outboundJson,
    });
    if (!res.ok) {
      error = res.message;
      return;
    }
    toasts.ok(target === null ? tr(`已创建节点「${cleanTag}」`, `Created node "${cleanTag}"`) : tr(`已保存节点「${cleanTag}」`, `Saved node "${cleanTag}"`));
    onclose();
  }
</script>

<Dialog
  {open}
  title={cloneMode ? tr('克隆节点并改链', 'Clone & Chain Node') : target === null ? tr('新建单节点', 'New Manual Node') : tr('编辑单节点 / 别名', 'Edit Node & Alias')}
  {busy}
  width={620}
  backdropClose={false}
  onclose={close}
>
  <form id="node-workshop-form" class="form" novalidate onsubmit={(e) => void submit(e)}>
    <div class="row2">
      <label class="field">
        <span class="label">{cloneMode ? tr('副本节点名称', 'Cloned Node Name') : tr('节点名称 (Tag)', 'Node Tag')}</span>
        <input class="control" type="text" maxlength="128" data-autofocus bind:value={tag} />
      </label>
      {#if !cloneMode}
        <label class="field">
          <span class="label">{tr('自定义别名（订阅更新不覆盖）', 'Custom Alias (Kept on Sub Update)')}</span>
          <input class="control" type="text" maxlength="128" placeholder={tr('留空使用原名', 'Blank = original tag')} bind:value={alias} />
        </label>
      {/if}
    </div>

    <label class="field">
      <span class="label">{tr('前置中转代理（可选，实现链式落地）', 'Upstream Pre-Proxy (Optional Chain)')}</span>
      <select class="select" disabled={noDetour} bind:value={detour}>
        <option value="">{tr('无（直连服务器）', 'None (Direct to server)')}</option>
        {#if detourCandidates.groups.length > 0}
          <optgroup label={tr('策略组', 'Proxy Groups')}>
            {#each detourCandidates.groups as grp (grp.id)}
              <option value={grp.id}>[{tr('组', 'GRP')}] {grp.name}</option>
            {/each}
          </optgroup>
        {/if}
        {#if detourCandidates.nodes.length > 0}
          <optgroup label={tr('代理节点', 'Proxy Nodes')}>
            {#each detourCandidates.nodes as opt (opt.id)}
              <option value={opt.id}>{nodeDisplayName(opt)}</option>
            {/each}
          </optgroup>
        {/if}
      </select>
      {#if noDetour}<small class="muted">{tr('OMHY 不支持前置代理。', 'OMHY does not support an upstream proxy.')}</small>{/if}
    </label>

    {#if !cloneMode}
      {#if canEditForm}
        <div class="field">
          <Segmented options={tabOptions} value={tab} label={tr('编辑模式', 'Editor mode')} disabled={busy} onchange={switchTab} />
        </div>
      {/if}

      {#if tab === 'form'}
        <div class="row2">
          <label class="field">
            <span class="label">{tr('协议', 'Protocol')}</span>
            <select class="select" name="protocol" bind:value={wizard.proto} onchange={(event) => {
              if (event.currentTarget.value === 'oh-my-hysteria') detour = '';
              if (event.currentTarget.value === 'hysteria2' && !['salamander', 'gecko'].includes(wizard.obfs)) wizard.obfs = '';
              error = '';
            }}>
              <option value="vless">VLESS</option>
              <option value="trojan">Trojan</option>
              <option value="shadowsocks">Shadowsocks / SS2022</option>
              <option value="hysteria2">Hysteria2</option>
              <option value="oh-my-hysteria">oh-my-hysteria (OMHY)</option>
              <option value="socks">SOCKS5</option>
              <option value="http">HTTP</option>
            </select>
          </label>
          <label class="field">
            <span class="label">{hopping ? tr('端口（已使用跳跃端口）', 'Port (hopping active)') : tr('端口', 'Port')}</span>
            <input class="control num" name="port" type="text" inputmode="numeric" disabled={hopping} bind:value={wizard.portText} />
          </label>
        </div>
        <div class="row2">
          <label class="field">
            <span class="label">{tr('服务器地址', 'Server')}</span>
            <input class="control mono" name="server" type="text" placeholder="node.example.com" bind:value={wizard.server} />
          </label>
          <label class="field">
            <span class="label">{wizard.proto === 'vless' ? 'UUID' : tr('密码 / 密钥', 'Password / Key')}</span>
            <input class="control mono" name="secret" type={wizard.proto === 'vless' ? 'text' : 'password'} autocomplete="off" bind:value={wizard.secret} />
          </label>
        </div>
        {#if wizard.proto === 'shadowsocks'}
          <label class="field">
            <span class="label">{tr('加密方式', 'Cipher')}</span>
            <select class="select mono" bind:value={wizard.method}>
              <option value="2022-blake3-aes-128-gcm">2022-blake3-aes-128-gcm</option>
              <option value="2022-blake3-aes-256-gcm">2022-blake3-aes-256-gcm</option>
              <option value="aes-256-gcm">aes-256-gcm</option>
              <option value="chacha20-ietf-poly1305">chacha20-ietf-poly1305</option>
            </select>
          </label>
        {:else if wizard.proto === 'vless' || wizard.proto === 'trojan' || isHysteria}
          <label class="field">
            <span class="label">SNI ({tr('可选', 'Optional')})</span>
            <input class="control mono" name="sni" type="text" placeholder="example.com" bind:value={wizard.sni} />
          </label>
        {/if}
        {#if isHysteria}<HysteriaFields bind:form={wizard} />{/if}
        {#if !wizard.server && !wizard.secret}
          <button class="btn sm" type="button" onclick={() => { tab = 'json'; jsonText = generated = ''; error = ''; }}>
            {tr('直接输入已有 JSON', 'Enter existing JSON directly')}
          </button>
        {/if}
      {:else}
        <label class="field">
          <span class="label">{tr('受控 sing-box Outbound JSON（保存时经过白名单安全净化）', 'Controlled sing-box Outbound JSON (Sanitized on Save)')}</span>
          <textarea class="control mono json-area" rows="10" disabled={busy || detailFailed} spellcheck="false" bind:value={jsonText}></textarea>
        </label>
      {/if}
    {/if}

  </form>

  {#snippet footer()}
    {#if error !== ''}
      <div class="inline-error" role="alert"><Icon name="alert" /><span>{error}</span></div>
    {/if}
    {#if target !== null && !cloneMode}
      <button type="button" class="btn danger mr-auto" aria-disabled={busy} onclick={() => { if (!busy) confirmDelete = true; }}>
        <Icon name="trash" />{tr('删除节点', 'Delete')}
      </button>
    {/if}
    <button type="button" class="btn" aria-disabled={busy} onclick={close}>{tr('取消', 'Cancel')}</button>
    <button type="submit" form="node-workshop-form" class="btn primary" disabled={detailFailed} aria-disabled={busy}>
      {busy ? tr('处理中…', 'Saving…') : cloneMode ? tr('创建副本', 'Create Clone') : tr('保存节点', 'Save Node')}
    </button>
  {/snippet}
</Dialog>

{#if confirmDiscard}
<ConfirmDialog
  open={confirmDiscard}
  title={tr('返回向导表单？', 'Return to the wizard?')}
  message={tr('表单保留切换前的内容。返回会丢弃手动修改的 JSON，包括仅 JSON 支持的字段。', 'The wizard retains the previous form values. Returning discards manual JSON changes, including JSON-only fields.')}
  confirmLabel={tr('丢弃修改并返回', 'Discard edits and return')}
  cancelLabel={tr('继续编辑 JSON', 'Keep editing JSON')}
  danger
  onconfirm={() => { confirmDiscard = false; tab = 'form'; }}
  oncancel={() => (confirmDiscard = false)}
/>
{/if}

{#if confirmDelete && target !== null}
<ConfirmDialog
  open={confirmDelete && target !== null}
  title={tr('删除节点', 'Delete Node')}
  message={target === null ? '' : tr(`确认删除节点「${nodeDisplayName(target)}」？`, `Delete node "${nodeDisplayName(target)}"?`)}
  confirmLabel={tr('确认删除', 'Delete')}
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
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px;
  }

  .json-area {
    min-height: 180px;
    font-size: 12px;
    line-height: 1.45;
  }

  .inline-error {
    flex-basis: 100%;
    max-height: 20vh;
    overflow: auto;
    overflow-wrap: anywhere;
  }

  .mr-auto {
    margin-right: auto;
  }
</style>
