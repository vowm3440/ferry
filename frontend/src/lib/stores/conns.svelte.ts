/*
 * 活动连接。
 *
 * 只有连接页打开时才工作：页面挂载时 activate()，卸载时 deactivate()；
 * 其余时间不订阅事件、不调用后端，也不保留数据。
 * 页面放在 CapGate 里，所以 activate() 被调用就意味着后端公布了 connections 能力；这里仍然再确认一次。
 *
 * v2 在安装监听器之后才登记需求，安装基线之后才确认就绪。
 * 旧版后端仍使用 Snapshot、Pause 与 connections:snapshot。
 */

import {
  CAP_CONNECTIONS,
  CAP_TELEMETRY_DEMAND,
  CAP_TELEMETRY_STREAM,
  EVENT_CONNECTION_FRAME,
  EVENT_CONNECTIONS,
  mergeConnectionDelta,
  messageOfError,
  parseConnectionsDelta,
  type Backend,
  type Connection,
  type Rule,
  type Unsubscribe,
} from '../api';
import { ConnectionStream } from '../connection-stream';
import { extendSample, ratesBetween, sampleOf, type ConnSample, type RateMap } from '../conns-view';
import { tr } from '../i18n/index.svelte';
import { SUCCESS, failure, failureMessage, type ActionResult } from '../result';
import { viewDemand } from '../view-demand';
import { caps } from './caps.svelte';

export type RuleDraftResult =
  | { readonly ok: true; readonly rule: Rule }
  | { readonly ok: false; readonly message: string };

const NO_RATES: RateMap = new Map();
const NO_IDS: ReadonlySet<string> = new Set<string>();
const notConnected = (): string => tr('未连接到桌面后端', 'Not connected to desktop backend');
const busyMsg = (): string => tr('上一个操作还在进行中，请稍候', 'Previous operation in progress; please wait');
/** 两次快照离得太近（例如关闭连接后立刻重读）时不重新计算速率，避免把抖动放大成尖峰。 */
const MIN_SAMPLE_MS = 400;

class ConnsStore {
  list = $state.raw<readonly Connection[]>([]);
  /** 每条连接的速率；没有出现在里面的连接速率未知。 */
  rates = $state.raw<RateMap>(NO_RATES);
  /** 最近一次快照的时刻，用来算连接时长；暂停时随列表一起停住。 */
  now = $state(0);
  loaded = $state(false);
  error = $state('');
  /** 用户暂停了刷新。 */
  paused = $state(false);
  pausing = $state(false);
  closing = $state.raw<ReadonlySet<string>>(NO_IDS);
  closingAll = $state(false);

  #backend: Backend | null = null;
  #offs: Unsubscribe[] = [];
  #wanted = false;
  #live = false;
  #sample: ConnSample | null = null;
  #clock: number | null = null;
  #loadSeq = 0;
  #mount = 0;
  #stream: ConnectionStream | null = null;
  #legacyDemand = false;
  #changedDuringRead: Set<string> | null = null;

  get attached(): boolean {
    return this.#backend !== null;
  }

  async attach(backend: Backend): Promise<void> {
    this.detach();
    this.#backend = backend;
    if (this.#wanted) this.#start();
  }

  detach(): void {
    this.#stop();
    this.#backend = null;
  }

  /** 连接页挂载时调用。 */
  activate(): void {
    this.#wanted = true;
    this.#start();
  }

  /** 连接页卸载时调用。 */
  deactivate(): void {
    this.#wanted = false;
    this.#stop();
  }

  /** 重新读取。页面没有打开时什么都不做。 */
  async refresh(): Promise<void> {
    const backend = this.#backend;
    if (backend === null || !this.#live) return;
    if (this.#stream) {
      if (!this.paused) viewDemand.resend();
      return;
    }
    await this.#load(backend);
  }

  async setPaused(on: boolean): Promise<ActionResult> {
    const backend = this.#backend;
    if (backend === null || !this.#live) return failureMessage(notConnected());
    if (this.pausing) return failureMessage(busyMsg());
    if (this.#stream) {
      this.paused = on;
      this.#syncClock();
      viewDemand.connections(on ? null : this.#stream);
      return SUCCESS;
    }
    const mount = this.#mount;
    this.pausing = true;
    try {
      await backend.connsPause(on);
      if (mount !== this.#mount) return SUCCESS;
      this.paused = on;
      if (on) {
        if (this.#legacyDemand) this.#invalidateRead();
        this.#stopClock();
      } else {
        // 暂停期间的累计值不能拿来算速率：从头取样，第一秒显示「—」。
        this.#resetRates();
        this.#syncClock();
        await this.#load(backend);
      }
      return SUCCESS;
    } catch (error: unknown) {
      return failure(error);
    } finally {
      if (mount === this.#mount) this.pausing = false;
    }
  }

  async close(id: string): Promise<ActionResult> {
    const backend = this.#backend;
    if (backend === null || !this.#live) return failureMessage(notConnected());
    if (this.closing.has(id) || this.closingAll) return failureMessage(busyMsg());
    const mount = this.#mount;
    this.closing = new Set([...this.closing, id]);
    try {
      await backend.connsClose(id);
      if (mount === this.#mount) await this.#afterClose(backend, id);
      return SUCCESS;
    } catch (error: unknown) {
      return failure(error);
    } finally {
      if (mount === this.#mount) this.closing = new Set([...this.closing].filter((item) => item !== id));
    }
  }

  async closeAll(): Promise<ActionResult> {
    const backend = this.#backend;
    if (backend === null || !this.#live) return failureMessage(notConnected());
    if (this.closingAll) return failureMessage(busyMsg());
    const mount = this.#mount;
    this.closingAll = true;
    try {
      await backend.connsCloseAll();
      if (mount === this.#mount) await this.#afterClose(backend);
      return SUCCESS;
    } catch (error: unknown) {
      return failure(error);
    } finally {
      if (mount === this.#mount) this.closingAll = false;
    }
  }

  /** 让后端按这条连接预填一条规则（尚未保存）。连接已经结束时后端会如实拒绝。 */
  async ruleFromConnection(id: string): Promise<RuleDraftResult> {
    const backend = this.#backend;
    if (backend === null) return { ok: false, message: notConnected() };
    try {
      return { ok: true, rule: await backend.rulesCreateFromConnection(id) };
    } catch (error: unknown) {
      return { ok: false, message: messageOfError(error) };
    }
  }

  async #afterClose(backend: Backend, id?: string): Promise<void> {
    if (!this.#stream) {
      await this.#load(backend);
    } else if (!this.paused) {
      viewDemand.resend();
    } else {
      this.list = id === undefined ? [] : this.list.filter((c) => c.id !== id);
      this.rates = id === undefined ? NO_RATES : new Map([...this.rates].filter(([key]) => key !== id));
    }
  }

  #start(): void {
    const backend = this.#backend;
    if (this.#live || backend === null || !caps.has(CAP_CONNECTIONS)) return;
    this.#live = true;
    document.addEventListener('visibilitychange', this.#syncClock);
    if (caps.has(CAP_TELEMETRY_STREAM)) {
      const stream = new ConnectionStream(
        (list, rates) => {
          this.rates = rates;
          this.#display(list, Date.now());
        },
        () => viewDemand.resend(),
        (error) => { this.error = messageOfError(error); this.loaded = true; },
      );
      this.#stream = stream;
      this.#offs = [backend.on(EVENT_CONNECTION_FRAME, (frame) => stream.receive(frame))];
      viewDemand.connections(stream);
      return;
    }
    const mount = this.#mount;
    this.#offs = [
      backend.on(EVENT_CONNECTIONS, (payload) => {
        if (mount !== this.#mount || this.paused || (this.#legacyDemand && document.visibilityState !== 'visible')) return;
        const delta = parseConnectionsDelta(payload);
        const changed = this.#changedDuringRead;
        if (changed && delta.full) this.#invalidateRead();
        else if (changed) {
          for (const item of delta.added) changed.add(item.id);
          for (const item of delta.updated) changed.add(item.id);
          for (const id of delta.removed) changed.add(id);
        }
        this.#apply(mergeConnectionDelta(this.list, delta));
      }),
    ];
    this.#legacyDemand = caps.has(CAP_TELEMETRY_DEMAND);
    if (this.#legacyDemand) {
      let visible = document.visibilityState === 'visible';
      const resume = () => {
        const next = document.visibilityState === 'visible';
        if (next === visible || mount !== this.#mount) return;
        visible = next;
        this.#invalidateRead();
        if (visible && !this.paused) {
          this.#resetRates();
          void this.#load(backend);
        }
      };
      document.addEventListener('visibilitychange', resume);
      this.#offs.push(() => document.removeEventListener('visibilitychange', resume));
    }
    void this.#open(backend, mount);
  }

  #syncClock = (): void => {
    if (!this.#live || this.paused || this.list.length === 0 || document.visibilityState !== 'visible') {
      this.#stopClock();
    } else {
      this.#stopClock();
      this.now = Date.now();
      this.#clock = window.setTimeout(() => {
        this.#clock = null;
        this.now = Date.now();
        this.#syncClock();
      }, 1000);
    }
  };

  #stopClock(): void {
    if (this.#clock !== null) {
      window.clearTimeout(this.#clock);
      this.#clock = null;
    }
  }

  async #open(backend: Backend, mount: number): Promise<void> {
    try {
      // 暂停开关在后端是全局的，界面重新加载后可能还留着上一次的暂停。
      await backend.connsPause(false);
    } catch (error: unknown) {
      if (mount === this.#mount) this.error = messageOfError(error);
      return;
    }
    if (mount === this.#mount && (!this.#legacyDemand || document.visibilityState === 'visible')) await this.#load(backend);
  }

  async #load(backend: Backend): Promise<void> {
    const seq = ++this.#loadSeq;
    const changed = this.#legacyDemand ? new Set<string>() : null;
    this.#changedDuringRead = changed;
    try {
      const list = await backend.connsSnapshot();
      if (this.#backend !== backend || !this.#live || seq !== this.#loadSeq) return;
      if (changed?.size) {
        // v1 has no sequence numbers. Keep each UUID's latest delivered
        // change, while the authoritative read replaces all untouched rows.
        const displayed = new Map(this.list.map((item) => [item.id, item]));
        const rows = new Map(list.map((item) => [item.id, item]));
        for (const id of changed) {
          const item = displayed.get(id);
          if (item) rows.set(id, item);
          else rows.delete(id);
        }
        this.#apply([...rows.values()]);
      } else this.#apply(list);
    } catch (error: unknown) {
      if (this.#backend !== backend || !this.#live || seq !== this.#loadSeq) return;
      this.error = messageOfError(error);
      this.loaded = true;
    } finally {
      if (seq === this.#loadSeq) this.#changedDuringRead = null;
    }
  }

  #invalidateRead(): void {
    this.#loadSeq++;
    this.#changedDuringRead = null;
  }

  #apply(list: readonly Connection[]): void {
    const at = Date.now();
    if (this.#sample !== null && at - this.#sample.at < MIN_SAMPLE_MS) {
      const ids = new Set(list.map((item) => item.id));
      this.rates = new Map([...this.rates].filter(([id]) => ids.has(id)));
      this.#sample = extendSample(this.#sample, list);
    } else {
      this.rates = ratesBetween(this.#sample, list, at);
      this.#sample = sampleOf(list, at);
    }
    this.#display(list, at);
  }

  #display(list: readonly Connection[], at: number): void {
    this.list = list;
    this.now = at;
    this.loaded = true;
    this.error = '';
    this.#syncClock();
  }

  #resetRates(): void {
    this.#sample = null;
    this.rates = NO_RATES;
  }

  #stop(): void {
    this.#mount++;
    this.#legacyDemand = false;
    document.removeEventListener('visibilitychange', this.#syncClock);
    this.#stopClock();
    for (const off of this.#offs) off();
    this.#offs = [];
    const backend = this.#backend;
    if (this.#stream) {
      this.#stream.invalidate();
      viewDemand.connections(null);
      this.#stream = null;
    } else if (this.#live && this.paused && backend !== null) {
      // 离开页面时恢复后端的刷新。失败了也没有可以提示的地方，下次进入页面时会再取消一次暂停。
      void backend.connsPause(false).catch(() => undefined);
    }
    this.#live = false;
    this.#invalidateRead();
    this.#resetRates();
    this.list = [];
    this.now = 0;
    this.loaded = false;
    this.error = '';
    this.paused = false;
    this.pausing = false;
    this.closing = NO_IDS;
    this.closingAll = false;
  }
}

export const conns = new ConnsStore();
