<script lang="ts" generics="T">
  import type { Action } from 'svelte/action';
  import type { Snippet } from 'svelte';
  import { tr } from '../i18n/index.svelte';
  import type { ComponentLoader } from '../lazy-component';
  import { modal } from '../stores/modal.svelte';
  import Icon from './Icon.svelte';

  interface Props {
    load: ComponentLoader<T>;
    title: string;
    onclose?: () => void;
    variant?: 'page' | 'inline';
    children: Snippet<[T]>;
  }
  let { load, title, onclose, variant = 'page', children }: Props = $props();
  let attempt = $state(0);
  let pressedBackdrop = false;
  const uid = $props.id();
  const titleId = `${uid}-title`;
  const view = $derived.by(() => {
    void attempt;
    return load();
  });
  const TABBABLE = 'a[href], button, input, select, textarea, [tabindex]';

  function tabbables(panel: HTMLElement): HTMLElement[] {
    return [...panel.querySelectorAll<HTMLElement>(TABBABLE)].filter(
      (element) => element.tabIndex >= 0 && !element.hasAttribute('disabled') && element.getClientRects().length > 0,
    );
  }

  const dialogLayer: Action<HTMLElement> = (node) => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    document.body.append(node);
    const token = modal.push();
    const panel = node.querySelector<HTMLElement>('[role="dialog"]');
    panel?.focus();
    const onKeydown = (event: KeyboardEvent): void => {
      if (panel === null || !modal.isTop(token) || event.defaultPrevented || event.isComposing) return;
      if (event.key === 'Escape') {
        event.preventDefault();
        onclose?.();
        return;
      }
      if (event.key !== 'Tab') return;
      const items = tabbables(panel);
      const first = items[0];
      const last = items[items.length - 1];
      if (first === undefined || last === undefined) {
        event.preventDefault();
        panel.focus();
      } else if (!(document.activeElement instanceof Node) || !panel.contains(document.activeElement)) {
        event.preventDefault();
        (event.shiftKey ? last : first).focus();
      } else if (event.shiftKey && (document.activeElement === first || document.activeElement === panel)) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    };
    document.addEventListener('keydown', onKeydown);
    return {
      destroy(): void {
        document.removeEventListener('keydown', onKeydown);
        modal.remove(token);
        node.remove();
        if (opener !== null && opener.isConnected) opener.focus();
      },
    };
  };

  function onBackdropClick(event: MouseEvent): void {
    const hit = pressedBackdrop && event.target === event.currentTarget;
    pressedBackdrop = false;
    if (hit) onclose?.();
  }
</script>

{#snippet notice(failed: boolean)}
  {#if failed}
    <p role="alert">{tr(`无法加载「${title}」。`, `Could not load ${title}.`)}</p>
    <button type="button" class="btn" onclick={() => attempt++}>{tr('重试', 'Retry')}</button>
  {:else}
    <p role="status">{tr(`正在加载「${title}」…`, `Loading ${title}…`)}</p>
  {/if}
{/snippet}

{#snippet fallback(failed: boolean)}
  {#if onclose}
    <div
      class="overlay"
      role="presentation"
      use:dialogLayer
      onpointerdown={(event) => (pressedBackdrop = event.target === event.currentTarget)}
      onclick={onBackdropClick}
    >
      <!-- svelte-ignore a11y_no_noninteractive_element_to_interactive_role -->
      <section class="panel" role="dialog" aria-modal="true" aria-labelledby={titleId} tabindex="-1">
        <header class="head">
          <h2 id={titleId}>{title}</h2>
          <button type="button" class="icon-btn" aria-label={tr('关闭', 'Close')} title={tr('关闭', 'Close')} onclick={() => onclose?.()}>
            <Icon name="close" />
          </button>
        </header>
        <div class="body">{@render notice(failed)}</div>
      </section>
    </div>
  {:else if variant === 'inline'}
    <div class="inline" aria-label={title}>{@render notice(failed)}</div>
  {:else}
    <section class="page" aria-label={title}>
      <div class="page-head"><h1>{title}</h1></div>
      <div class="card notice">{@render notice(failed)}</div>
    </section>
  {/if}
{/snippet}

{#await view}
  {@render fallback(false)}
{:then component}
  {@render children(component)}
{:catch}
  {@render fallback(true)}
{/await}

<style>
  .notice { padding: 20px; }
  .inline { padding: 10px 0; border-block: 1px solid var(--border); }
  p { margin: 0; color: var(--text-2); }
  .btn { margin-top: 12px; }
  .overlay {
    position: fixed;
    inset: var(--titlebar-h, 40px) 0 0;
    z-index: 40;
    display: grid;
    place-items: center;
    padding: 16px;
    background: rgba(6, 7, 9, 0.68);
  }
  :global([data-theme='light']) .overlay { background: rgba(30, 40, 60, 0.48); }
  .panel {
    display: flex;
    flex-direction: column;
    width: min(480px, 100%);
    max-width: 100%;
    max-height: calc(100vh - 72px);
    min-height: 0;
    border: 1px solid var(--border-strong);
    border-radius: var(--r-lg);
    background: var(--surface);
    box-shadow: var(--shadow);
  }
  .panel:focus-visible { outline: none; }
  .head { flex: none; display: flex; align-items: center; gap: 10px; padding: 12px 10px 8px 18px; }
  h2 { flex: 1; min-width: 0; margin: 0; font-size: 15px; font-weight: 600; overflow-wrap: anywhere; }
  .body { flex: 1; min-height: 0; overflow: auto; padding: 4px 18px 18px; }
  @media (forced-colors: active) {
    .overlay { background: CanvasText; }
    .panel { border-color: CanvasText; }
  }
</style>
