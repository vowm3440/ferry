<script lang="ts">
  import type { Node, NodeList } from '../../lib/api';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import { tr } from '../../lib/i18n/index.svelte';
  import { nodeDisplayName, validDetourCandidates } from '../../lib/nodes-view';
  import { nodes } from '../../lib/stores/nodes.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';

  interface Props {
    open: boolean;
    target: Node | null;
    list: NodeList;
    onclose: () => void;
  }

  let { open, target, list, onclose }: Props = $props();

  let selected = $state('');
  let error = $state('');

  $effect(() => {
    if (open && target !== null) {
      selected = target.detour ?? '';
      error = '';
    }
  });

  const candidates = $derived(
    target === null ? { nodes: [], groups: [] } : validDetourCandidates(list, target.id),
  );

  async function save(): Promise<void> {
    if (target === null || nodes.savingGroup) return;
    error = '';
    const result = await nodes.setDetour(target.id, selected);
    if (!result.ok) {
      error = result.message;
      return;
    }
    toasts.ok(
      selected === ''
        ? tr('已取消链式前置代理', 'Cleared upstream pre-proxy')
        : tr('已更新链式前置代理', 'Updated upstream pre-proxy'),
    );
    onclose();
  }
</script>

<Dialog
  {open}
  title={target === null
    ? tr('前置代理（链式代理）', 'Upstream Pre-Proxy (Detour)')
    : tr(`设置前置代理 · ${nodeDisplayName(target)}`, `Set Pre-Proxy · ${nodeDisplayName(target)}`)}
  {onclose}
>
  <div class="form">
    <p class="hint">
      {tr(
        '选择前置中转节点或策略组后，连接此落地节点时会先经由前置代理转发（自动过滤会导致环路或超过 4 跳的候选项）。',
        'Traffic to this exit node will dial through the selected pre-proxy node or group (candidates forming cycles or exceeding 4 hops are hidden).',
      )}
    </p>

    <label class="field">
      <span class="lbl">{tr('前置代理（Detour）', 'Pre-Proxy (Detour)')}</span>
      <select class="select" bind:value={selected} aria-label={tr('前置代理', 'Pre-Proxy')}>
        <option value="">{tr('无（直连此落地节点）', 'None (Direct to Exit Node)')}</option>
        {#if candidates.groups.length > 0}
          <optgroup label={tr('策略组', 'Proxy Groups')}>
            {#each candidates.groups as grp (grp.id)}
              <option value={grp.id}>{grp.name}</option>
            {/each}
          </optgroup>
        {/if}
        {#if candidates.nodes.length > 0}
          <optgroup label={tr('代理节点', 'Proxy Nodes')}>
            {#each candidates.nodes as node (node.id)}
              <option value={node.id}>{nodeDisplayName(node)} ({node.type})</option>
            {/each}
          </optgroup>
        {/if}
      </select>
    </label>

    {#if error !== ''}
      <div class="inline-error" role="alert">
        <Icon name="alert" />
        <span>{error}</span>
      </div>
    {/if}

    <div class="foot">
      <button type="button" class="btn" onclick={onclose}>{tr('取消', 'Cancel')}</button>
      <button type="button" class="btn primary" aria-disabled={nodes.savingGroup} onclick={() => void save()}>
        {nodes.savingGroup ? tr('保存中…', 'Saving…') : tr('保存', 'Save')}
      </button>
    </div>
  </div>
</Dialog>

<style>
  .form {
    display: grid;
    gap: 12px;
  }

  .hint {
    margin: 0;
    font-size: 12.5px;
    color: var(--text-2);
    line-height: 1.55;
  }

  .field {
    display: grid;
    gap: 6px;
  }

  .lbl {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--text-2);
  }

  .foot {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 4px;
  }
</style>
