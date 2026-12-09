import type { Backend, Unsubscribe } from './api/backend';
import type { ConnectionStreamApi, ViewDemand } from './api/stream';
import { EVENT_TELEMETRY_RESUME } from './api/types';
import { t } from './i18n/locale';

type Version = 'v1' | 'v2' | null;
interface StreamListener {
  invalidate(): void;
  open(api: ConnectionStreamApi, intent: ViewDemand): Promise<void>;
  failed(error: unknown): void;
}

interface LogListener {
  ready(): void;
  invalidate(): void;
  failed(error: unknown): void;
}

interface OpenRequest {
  listener: StreamListener;
  api: ConnectionStreamApi;
  intent: ViewDemand;
}

const RETRY_DELAYS = [125, 250, 500, 1000];

export class ViewDemandController {
  #backend: Backend | null = null;
  #version: Version = null;
  #page = 'overview';
  #core = '';
  #lease = '';
  #visible = true;
  #logs = false;
  #logListener: LogListener | null = null;
  #listener: StreamListener | null = null;
  #off: Unsubscribe | null = null;
  #revision = 0;
  #sending = false;
  #scheduled = false;
  #opening = false;
  #openWanted: OpenRequest | null = null;
  #attempts = 0;
  #retry: ReturnType<typeof setTimeout> | null = null;

  configure(backend: Backend | null, version: Version, page: string, core: string, lease: string): void {
    if (backend === this.#backend && version === this.#version && page === this.#page &&
        core === this.#core && lease === this.#lease) return;
    if (backend !== this.#backend || version !== this.#version || lease !== this.#lease) {
      this.#off?.();
      this.#off = version === 'v2' && backend ? backend.on(EVENT_TELEMETRY_RESUME, (currentLease) => {
        if (currentLease === lease && lease === this.#lease) this.resend();
      }) : null;
    }
    this.#backend = backend;
    this.#version = version;
    this.#page = page;
    this.#core = core;
    this.#lease = lease;
    this.resend();
  }

  connections(listener: StreamListener | null): void {
    if (listener === this.#listener) return;
    this.#listener?.invalidate();
    this.#listener = listener;
    this.resend();
  }

  logsMounted(on: boolean, listener: LogListener | null = null): void {
    if (this.#logListener !== listener) this.#logListener?.invalidate();
    this.#logListener = listener;
    if (on === this.#logs) return;
    this.#logs = on;
    if (this.#version === 'v2') this.resend();
  }

  visibility(visible: boolean): void {
    if (this.#visible === visible) return;
    this.#visible = visible;
    this.resend();
  }

  /** Every local change immediately revokes the consumer, including an Open
   * still awaiting its baseline. Pending RPCs can only finish their own intent. */
  resend(): void {
    this.#revision++;
    this.#listener?.invalidate();
    this.#logListener?.invalidate();
    this.#openWanted = null;
    this.#attempts = 0;
    if (this.#retry !== null) clearTimeout(this.#retry);
    this.#retry = null;
    this.#schedule();
  }

  #schedule(): void {
    if (this.#scheduled || this.#sending || !this.#backend || !this.#version) return;
    this.#scheduled = true;
    queueMicrotask(() => {
      this.#scheduled = false;
      void this.#send();
    });
  }

  #intent(): ViewDemand {
    const legacy = this.#version === 'v1';
    return {
      lease: this.#lease,
      revision: this.#revision,
      page: this.#page,
      connsActive: this.#visible && this.#page === 'conns' && (legacy || this.#listener !== null),
      logsActive: this.#visible && this.#page === 'logs' && (legacy || this.#logs),
    };
  }

  async #send(): Promise<void> {
    const backend = this.#backend;
    const version = this.#version;
    if (!backend || !version) return;
    const intent = this.#intent();
    this.#sending = true;
    try {
      if (version === 'v1') {
        await backend.windowSetViewState(intent.page, intent.connsActive, intent.logsActive);
      } else {
        const api = backend.connectionStream;
        if (!api || !intent.lease) throw new Error(t('无法确认当前遥测窗口', 'The telemetry window could not be verified.'));
        await api.setDemand(intent);
        if (intent.revision === this.#revision && intent.logsActive) this.#logListener?.ready();
        if (intent.revision === this.#revision && intent.connsActive && this.#listener) {
          this.#openWanted = { api, intent, listener: this.#listener };
          if (!this.#opening) void this.#open();
        }
      }
    } catch (error) {
      this.#retryCurrent(intent, error, false);
    } finally {
      this.#sending = false;
      if (intent.revision !== this.#revision) this.#schedule();
    }
  }

  async #open(): Promise<void> {
    this.#opening = true;
    while (this.#openWanted) {
      const { api, intent, listener } = this.#openWanted;
      this.#openWanted = null;
      try {
        await listener.open(api, intent);
      } catch (error) {
        this.#retryCurrent(intent, error, true);
      }
    }
    this.#opening = false;
  }

  #retryCurrent(intent: ViewDemand, error: unknown, reopen: boolean): void {
    if (intent.revision !== this.#revision) return;
    if (intent.connsActive) this.#listener?.failed(error);
    if (intent.logsActive) this.#logListener?.failed(error);
    const delay = RETRY_DELAYS[this.#attempts++];
    if (delay === undefined) return;
    this.#retry = setTimeout(() => {
      this.#retry = null;
      if (intent.revision !== this.#revision) return;
      // A lost Open/Ready reply may already own the acknowledged epoch.
      // Retire it through a newer intent before trying another Open.
      if (reopen) {
        this.#revision++;
        this.#listener?.invalidate();
      }
      this.#schedule();
    }, delay);
  }
}

export const viewDemand = new ViewDemandController();
