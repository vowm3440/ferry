<script lang="ts" generics="T">
  import type { Snippet } from 'svelte';
  import { tr } from '../i18n/index.svelte';
  import type { ComponentLoader } from '../lazy-component';
  import Dialog from './Dialog.svelte';

  interface Props {
    load: ComponentLoader<T>;
    title: string;
    onclose?: () => void;
    children: Snippet<[T]>;
  }
  let { load, title, onclose, children }: Props = $props();
  let attempt = $state(0);
  const view = $derived.by(() => {
    void attempt;
    return load();
  });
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
    <Dialog open {title} {onclose}>
      {@render notice(failed)}
    </Dialog>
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
  p { margin: 0; color: var(--text-2); }
  .btn { margin-top: 12px; }
</style>
