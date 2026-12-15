import { parseConnection } from './api/parse-inspect';
import type { ConnectionStreamApi, StreamCursor, ViewDemand } from './api/stream';
import type { Connection } from './api/types-inspect';
import type { ConnRates, RateMap } from './conns-view';
import { isRecord } from './guard';
import { t } from './i18n/locale';

type Rows = Map<number, Connection>;

function invalidFrame(): never {
  throw new Error(t('连接流数据无效，正在重新同步', 'Invalid connection stream data. Resynchronizing.'));
}

function positive(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0;
}

function counter(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0;
}

function optionalList(value: unknown): unknown[] {
  if (value === undefined) return [];
  if (!Array.isArray(value)) invalidFrame();
  return value;
}

function streamItem(raw: unknown): [number, Connection] {
  if (!isRecord(raw) || !positive(raw.slot) || typeof raw.id !== 'string' || !raw.id || !counter(raw.up) || !counter(raw.down)) invalidFrame();
  return [raw.slot, parseConnection(raw)];
}

function uniqueIDs(rows: Rows): void {
  const ids = new Set<string>();
  for (const item of rows.values()) {
    if (ids.has(item.id)) invalidFrame();
    ids.add(item.id);
  }
}

function applyChanges(previous: Rows, maxSlot: number, f: Record<string, unknown>): [Rows, number] {
  const rows = new Map(previous);
  const touched = new Set<number>();
  let highest = maxSlot;
  for (const slot of optionalList(f.removed)) {
    if (!positive(slot) || !rows.delete(slot)) invalidFrame();
    touched.add(slot);
  }
  for (const raw of optionalList(f.upsert)) {
    const [slot, item] = streamItem(raw);
    const old = previous.get(slot);
    if (touched.has(slot) || (old ? old.id !== item.id : slot <= maxSlot)) invalidFrame();
    highest = Math.max(highest, slot);
    rows.set(slot, item);
    touched.add(slot);
  }
  for (const patch of optionalList(f.counters)) {
    if (!Array.isArray(patch) || patch.length !== 3) invalidFrame();
    const [slot, up, down] = patch;
    const old = rows.get(slot);
    if (!old || touched.has(slot) || !counter(up) || !counter(down)) invalidFrame();
    rows.set(slot, { ...old, up, down });
    touched.add(slot);
  }
  if (f.settled !== undefined && typeof f.settled !== 'boolean') invalidFrame();
  if ((f.settled === true) !== (touched.size === 0)) invalidFrame();
  if (f.upsert !== undefined) uniqueIDs(rows);
  return [rows, highest];
}

function ratesOver(rows: Rows, previous: Rows, ms: number): RateMap {
  const rates = new Map<string, ConnRates>();
  for (const [slot, item] of rows) {
    const old = previous.get(slot);
    if (!old) continue;
    const up = Math.max(0, item.up - old.up) * 1000 / ms;
    const down = Math.max(0, item.down - old.down) * 1000 / ms;
    rates.set(item.id, up === 0 && down === 0 ? ZERO_RATE : { up, down });
  }
  return rates;
}

const ZERO_RATE: ConnRates = Object.freeze({ up: 0, down: 0 });

interface InstalledStream {
  api: ConnectionStreamApi;
  cursor: StreamCursor;
  rows: Rows;
  maxSlot: number;
  ackWanted: StreamCursor | null;
  acknowledging: boolean;
}

export class ConnectionStream {
  readonly #publish: (list: readonly Connection[], rates: RateMap) => void;
  readonly #resync: () => void;
  readonly failed: (error: unknown) => void;
  #generation = 0;
  #installed: InstalledStream | null = null;

  constructor(publish: (list: readonly Connection[], rates: RateMap) => void, resync: () => void, failed: (error: unknown) => void) {
    this.#publish = publish;
    this.#resync = resync;
    this.failed = failed;
  }

  invalidate(): void {
    this.#generation++;
    this.#installed = null;
  }

  async open(api: ConnectionStreamApi, intent: ViewDemand): Promise<void> {
    this.invalidate();
    const generation = this.#generation;
    const raw = await api.open(intent.lease, intent.revision);
    if (generation !== this.#generation) return;
    if (!isRecord(raw) || raw.lease !== intent.lease || raw.revision !== intent.revision ||
        !positive(raw.epoch) || raw.seq !== 0 || !Array.isArray(raw.items)) invalidFrame();
    const rows: Rows = new Map();
    let maxSlot = 0;
    for (const item of raw.items) {
      const [slot, connection] = streamItem(item);
      if (rows.has(slot)) invalidFrame();
      rows.set(slot, connection);
      maxSlot = Math.max(maxSlot, slot);
    }
    uniqueIDs(rows);
    const cursor = { lease: intent.lease, revision: intent.revision, epoch: raw.epoch, seq: 0 };
    this.#installed = { api, cursor, rows, maxSlot, ackWanted: null, acknowledging: false };
    this.#publish([...rows.values()], new Map());
    await api.ack(cursor);
  }

  receive(raw: unknown): void {
    const s = this.#installed;
    if (!s || !isRecord(raw) || raw.lease !== s.cursor.lease || raw.revision !== s.cursor.revision) return;
    if (positive(raw.epoch) && raw.epoch < s.cursor.epoch) return;
    try {
      if (raw.epoch !== s.cursor.epoch || !positive(raw.seq) || raw.seq > s.cursor.seq + 1) invalidFrame();
      if (raw.seq === s.cursor.seq + 1) {
        if (!positive(raw.sampleMs)) invalidFrame();
        const [rows, highest] = applyChanges(s.rows, s.maxSlot, raw);
        const rates = ratesOver(rows, s.rows, raw.sampleMs);
        s.rows = rows;
        s.maxSlot = highest;
        s.cursor = { ...s.cursor, seq: raw.seq };
        this.#publish([...rows.values()], rates);
      }
    } catch {
      this.invalidate();
      this.#resync();
      return;
    }
    s.ackWanted = s.cursor;
    if (!s.acknowledging) void this.#ack(s);
  }

  async #ack(s: InstalledStream): Promise<void> {
    s.acknowledging = true;
    while (s === this.#installed && s.ackWanted) {
      const wanted = s.ackWanted;
      s.ackWanted = null;
      // When an ACK or its reply is lost, the host repeats the same frame.
      try { await s.api.ack(wanted); } catch { /* the duplicate will re-ACK */ }
    }
    s.acknowledging = false;
  }
}
