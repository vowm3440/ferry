/* 全局提示。错误提示停留更久，重复文案不叠加；悬停或聚焦时暂停自动消失计时。 */

export type ToastKind = 'info' | 'ok' | 'error';

export interface Toast {
  readonly id: number;
  readonly kind: ToastKind;
  readonly message: string;
}

const DURATION_MS: Record<ToastKind, number> = {
  info: 4000,
  ok: 3200,
  error: 7000,
};

const MAX_VISIBLE = 4;

interface TimerState {
  timer: number | null;
  remaining: number;
  startedAt: number;
}

class ToastStore {
  items = $state.raw<Toast[]>([]);
  #nextId = 1;
  #timers = new Map<number, TimerState>();

  #push(kind: ToastKind, message: string): void {
    const text = message.trim();
    if (text === '') return;
    if (this.items.some((item) => item.kind === kind && item.message === text)) return;

    const id = this.#nextId;
    this.#nextId += 1;
    const next = [...this.items, { id, kind, message: text }];
    if (next.length > MAX_VISIBLE) {
      const dropped = next.slice(0, next.length - MAX_VISIBLE);
      for (const item of dropped) this.#clearTimer(item.id);
    }
    this.items = next.slice(-MAX_VISIBLE);
    this.#schedule(id, DURATION_MS[kind]);
  }

  #schedule(id: number, duration: number): void {
    this.#clearTimer(id);
    const delay = Math.max(400, duration);
    const timer = window.setTimeout(() => this.dismiss(id), delay);
    this.#timers.set(id, { timer, remaining: delay, startedAt: Date.now() });
  }

  #clearTimer(id: number): void {
    const state = this.#timers.get(id);
    if (state !== undefined && state.timer !== null) {
      window.clearTimeout(state.timer);
    }
    this.#timers.delete(id);
  }

  pause(id: number): void {
    const state = this.#timers.get(id);
    if (state === undefined || state.timer === null) return;
    window.clearTimeout(state.timer);
    const elapsed = Date.now() - state.startedAt;
    state.remaining = Math.max(400, state.remaining - elapsed);
    state.timer = null;
  }

  resume(id: number): void {
    const state = this.#timers.get(id);
    if (state === undefined || state.timer !== null) return;
    state.startedAt = Date.now();
    state.timer = window.setTimeout(() => this.dismiss(id), state.remaining);
  }

  info(message: string): void {
    this.#push('info', message);
  }

  ok(message: string): void {
    this.#push('ok', message);
  }

  error(message: string): void {
    this.#push('error', message);
  }

  dismiss(id: number): void {
    this.#clearTimer(id);
    this.items = this.items.filter((item) => item.id !== id);
  }
}

export const toasts = new ToastStore();
