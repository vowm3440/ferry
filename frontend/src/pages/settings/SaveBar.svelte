<script lang="ts">
  import { reserveBottom } from '../../lib/bottom-inset';
  import { tr } from '../../lib/i18n/index.svelte';

  interface Props {
    /** 保存失败时后端给出的说明；非空时整条变成错误样式。 */
    saveError: string;
    portInvalid: boolean;
    mtuInvalid?: boolean;
    /** 内核正处于启动/停止过渡态，稍后可保存。 */
    locked: boolean;
    canSave: boolean;
    saving: boolean;
    onRevert: () => void;
    onSave: () => void;
  }

  let { saveError, portInvalid, mtuInvalid = false, locked, canSave, saving, onRevert, onSave }: Props = $props();

  let saveButton = $state<HTMLButtonElement | null>(null);

  /** 「停止内核」按钮消失后，把键盘焦点交给「保存」。 */
  export function focusSave(): void {
    saveButton?.focus({ preventScroll: true });
  }
</script>

<div class="savebar" class:failed={saveError !== ''} use:reserveBottom>
  <div class="msg">
    {#if saveError !== ''}
      <span class="selectable" role="alert">{saveError}</span>
    {:else if portInvalid}
      <span>{tr('端口无效，修正后才能保存。', 'Invalid port; fix it before saving.')}</span>
    {:else if mtuInvalid}
      <span>{tr('TUN MTU 须在 1280 到 65535 之间。', 'TUN MTU must be between 1280 and 65535.')}</span>
    {:else if locked}
      <span>{tr('内核正在切换状态，请稍候再保存。', 'Core is transitioning; please wait to save.')}</span>
    {:else}
      <span>{tr('有未保存的修改（运行中保存会自动热重载生效）。', 'You have unsaved changes (saving hot-reloads active core).')}</span>
    {/if}
  </div>
  <button type="button" class="btn ghost" disabled={saving} onclick={onRevert}>{tr('还原', 'Revert')}</button>
  <button type="button" class="btn primary" bind:this={saveButton} disabled={!canSave} aria-disabled={saving} onclick={onSave}>
    {saving ? tr('保存中…', 'Saving…') : tr('保存', 'Save')}
  </button>
</div>

<style>
  .savebar {
    position: sticky;
    bottom: 0;
    z-index: 2;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 10px 12px 10px 14px;
    border: 1px solid var(--border-strong);
    border-radius: var(--r-lg);
    background: var(--surface);
    box-shadow: 0 8px 24px rgba(0, 0, 0, 0.18);
  }

  .savebar.failed {
    border-color: var(--err);
  }

  .msg {
    flex: 1 1 200px;
    min-width: 0;
    font-size: 12.5px;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }

  .failed .msg {
    color: var(--err);
  }
</style>
