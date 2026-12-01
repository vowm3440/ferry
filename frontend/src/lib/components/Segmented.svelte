<script lang="ts" generics="T extends string">
  interface Option {
    readonly value: T;
    readonly label: string;
  }

  interface Props {
    options: ReadonlyArray<Option>;
    value: T;
    /** 无障碍名称，例如「代理模式」。 */
    label: string;
    disabled?: boolean;
    /** 提交中：保持焦点但暂不响应。 */
    busy?: boolean;
    onchange?: (next: T) => void;
  }

  let { options, value, label, disabled = false, busy = false, onchange }: Props = $props();

  let group = $state<HTMLDivElement | null>(null);
  let thumb = $state({ left: 0, width: 0, ready: false });

  const activeIndex = $derived(options.findIndex((option) => option.value === value));

  function measureThumb(): void {
    if (group === null || activeIndex < 0) {
      thumb = { left: 0, width: 0, ready: false };
      return;
    }
    const buttons = group.querySelectorAll<HTMLButtonElement>('button[role="radio"]');
    const activeBtn = buttons[activeIndex];
    if (activeBtn === undefined) {
      thumb = { left: 0, width: 0, ready: false };
      return;
    }
    thumb = { left: activeBtn.offsetLeft, width: activeBtn.offsetWidth, ready: activeBtn.offsetWidth > 0 };
  }

  $effect(() => {
    void activeIndex;
    void options;
    const el = group;
    if (el === null) return;
    measureThumb();
    const ro = new ResizeObserver(measureThumb);
    ro.observe(el);
    return () => ro.disconnect();
  });

  function choose(next: T): void {
    if (disabled || busy || next === value) return;
    onchange?.(next);
  }

  function focusAt(index: number): void {
    group?.querySelectorAll<HTMLButtonElement>('button')[index]?.focus();
  }

  /** 单选组的键盘约定：方向键移动并选中，Home/End 跳到两端。 */
  function onKeydown(event: KeyboardEvent, index: number): void {
    const last = options.length - 1;
    let target = -1;
    if (event.key === 'ArrowRight' || event.key === 'ArrowDown') target = index === last ? 0 : index + 1;
    else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') target = index === 0 ? last : index - 1;
    else if (event.key === 'Home') target = 0;
    else if (event.key === 'End') target = last;
    if (target < 0) return;

    event.preventDefault();
    focusAt(target);
    const option = options[target];
    if (option !== undefined) choose(option.value);
  }
</script>

<div class="seg" role="radiogroup" aria-label={label} aria-busy={busy} bind:this={group}>
  {#each options as option, index (option.value)}
    {@const active = index === activeIndex}
    <button
      type="button"
      role="radio"
      aria-checked={active}
      tabindex={active || (activeIndex < 0 && index === 0) ? 0 : -1}
      class:on={active}
      class:sliding={thumb.ready}
      {disabled}
      onclick={() => choose(option.value)}
      onkeydown={(event) => onKeydown(event, index)}
    >
      {option.label}
    </button>
  {/each}
  {#if thumb.ready}
    <span
      class="thumb"
      style:transform={`translateX(${thumb.left - 2}px)`}
      style:width={`${thumb.width}px`}
      aria-hidden="true"
    ></span>
  {/if}
</div>

<style>
  .seg {
    position: relative;
    display: inline-flex;
    padding: 2px;
    border-radius: 9px;
    background: var(--surface-2);
    border: 1px solid var(--border);
  }

  .seg[aria-busy='true'] {
    opacity: 0.7;
  }

  .thumb {
    position: absolute;
    top: 2px;
    bottom: 2px;
    left: 2px;
    border-radius: 7px;
    background: var(--surface-3);
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.18);
    transition:
      transform 180ms var(--ease),
      width 180ms var(--ease);
    pointer-events: none;
  }

  :global([data-theme='light']) .thumb {
    background: #fff;
  }

  button {
    position: relative;
    z-index: 1;
    height: 26px;
    padding: 0 14px;
    border: 0;
    border-radius: 7px;
    background: transparent;
    color: var(--text-2);
    cursor: pointer;
    font-size: 12.5px;
    white-space: nowrap;
    transition: color var(--dur);
  }

  @media (hover: hover) and (pointer: fine) {
    button:hover:not(:disabled):not(.on) {
      color: var(--text);
    }
  }

  button.on {
    color: var(--text);
  }

  button.on:not(.sliding) {
    background: var(--surface-3);
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.18);
  }

  :global([data-theme='light']) button.on:not(.sliding) {
    background: #fff;
  }

  button:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }
</style>
