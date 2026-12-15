import assert from 'node:assert/strict';
import { test } from 'node:test';
import { setImmediate } from 'node:timers/promises';

import { ConnectionStream } from '../src/lib/connection-stream.ts';
import { ViewDemandController } from '../src/lib/view-demand.ts';

const demand = { lease: 'document-a', revision: 8, page: 'conns', connsActive: true, logsActive: false };
const cursor = { lease: demand.lease, revision: demand.revision, epoch: 11, seq: 0 };
const row = (slot, id, up = 0, down = 0) => ({
  slot, id, up, down, host: 'example.com', port: 443, process: 'app', processPath: '', action: 'proxy',
  ruleName: '', outboundTag: 'p', chain: [], startAt: 123,
});
const delta = (seq, fields) => ({ ...cursor, seq, sampleMs: 2000, ...fields });

test('installs the returned empty baseline before Ready, applies deltas once, and ACKs duplicates', async () => {
  const published = [], acks = [];
  const stream = new ConnectionStream((list, rates) => published.push({ list, rates }), assert.fail, assert.fail);
  const api = {
    open: async () => ({ ...cursor, items: [] }),
    ack: async ack => { assert.ok(published.length > 0, 'Ready before baseline installation'); acks.push(ack.seq); },
  };
  await stream.open(api, demand);
  assert.deepEqual(published[0].list, []);
  stream.receive(delta(1, { upsert: [row(1, 'uuid-a', 10, 30), row(2, 'uuid-b', 20, 3)] }));
  stream.receive(delta(2, { counters: [[1, 30, 40], [2, 26, 5]] }));
  stream.receive(delta(2, { counters: [[1, 30, 40], [2, 26, 5]] }));
  await setImmediate();
  assert.equal(published.length, 3);
  assert.deepEqual(published.at(-1).rates.get('uuid-a'), { up: 10, down: 5 });
  assert.ok(acks.includes(2));
  const unchanged = published.at(-1).list[1];
  stream.receive(delta(3, { counters: [[1, 32, 42]], sampleMs: 1000 }));
  assert.equal(published.at(-1).list[1], unchanged);
  assert.deepEqual(published.at(-1).rates.get('uuid-b'), { up: 0, down: 0 });
  const idleRate = published.at(-1).rates.get('uuid-b');
  stream.receive(delta(4, { settled: true, sampleMs: 5100 }));
  assert.deepEqual(published.at(-1).rates.get('uuid-a'), { up: 0, down: 0 });
  assert.equal(published.at(-1).rates.get('uuid-b'), idleRate);
  const count = published.length;
  stream.receive(delta(4, { settled: true }));
  assert.equal(published.length, count);
  await setImmediate();
  assert.equal(acks.at(-1), 4);
});

test('rejects missing authoritative items, gaps, retired slots and unknown patches atomically', async () => {
  const api = { open: async () => ({ ...cursor, items: [row(1, 'a'), row(2, 'b')] }), ack: async () => {} };
  const publications = [];
  let resyncs = 0;
  const stream = new ConnectionStream(list => publications.push(list), () => {resyncs++;}, assert.fail);
  await assert.rejects(stream.open({ ...api, open: async () => cursor }, demand));
  await stream.open(api, demand);
  stream.receive(delta(2, { counters: [[1, 10, 0]] }));
  stream.receive(delta(3, { counters: [[2, 10, 0]] }));
  assert.equal(resyncs, 1);
  assert.equal(publications.length, 1);
  await stream.open(api, demand);
  stream.receive(delta(1, { removed: [2] }));
  stream.receive(delta(2, { upsert: [row(2, 'c')] }));
  assert.equal(resyncs, 2);
  assert.deepEqual(publications.at(-1).map(i => i.id), ['a']);
  await stream.open(api, demand);
  stream.receive(delta(1, { counters: [[1, 123, 456], [99, 10, 9]] }));
  assert.equal(resyncs, 3);
  assert.equal(publications.at(-1)[0].up, 0);
});

test('discard delayed baselines and events from an obsolete document, revision or epoch', async () => {
  const results = [], acks = [];
  const stream = new ConnectionStream(list => results.push(list), assert.fail, assert.fail);
  const late = Promise.withResolvers();
  const ack = async c => {acks.push(c);};
  const first = stream.open({ open: () => late.promise, ack }, demand);
  stream.invalidate();
  const newDemand = { ...demand, lease: 'document-b', revision: 1 };
  const newCursor = { ...cursor, lease: newDemand.lease, revision: 1, epoch: 19 };
  await stream.open({ open: async () => ({ ...newCursor, items: [row(1,'new')] }), ack }, newDemand);
  late.resolve({ ...cursor, items: [row(1, 'stale')] });
  await first;
  stream.receive(delta(1, { removed: [1] }));
  stream.receive({ ...newCursor, epoch: 18, seq: 1, removed: [1] });
  assert.equal(results.length, 1);
  assert.equal(results[0][0].id, 'new');
  assert.deepEqual(acks, [newCursor]);
});

test('a mounted listener and acknowledged latest demand are prerequisites to OpenStream', async () => {
  const requests = [], opens = [];
  const first = Promise.withResolvers();
  let resume;
  const api = { setDemand: async intent => { requests.push(intent); if (requests.length === 1) await first.promise; } };
  const backend = { connectionStream: api, on: (_event, cb) => {resume=cb;return () => {}; } };
  const view = new ViewDemandController();
  view.configure(backend, 'v2', 'conns', 'running:one', 'doc');
  await setImmediate();
  assert.equal(requests[0].connsActive, false);
  view.connections({ open: async (_api, intent) => opens.push(intent), invalidate() {}, failed: assert.fail });
  view.configure(backend, 'v2', 'logs', 'running:one', 'doc');
  view.logsMounted(true);
  view.configure(backend, 'v2', 'conns', 'running:one', 'doc');
  assert.equal(requests.length, 1);
  first.resolve();
  await setImmediate();
  assert.equal(requests.length, 2);
  assert.equal(requests[1].connsActive, true);
  assert.equal(requests[1].logsActive, false);
  assert.deepEqual(opens, [requests[1]]);
  view.visibility(false);
  await setImmediate();
  assert.equal(requests.at(-1).connsActive, false);
  view.visibility(true);
  await setImmediate();
  const visibleRevision = requests.at(-1).revision;
  resume('old-document');
  await setImmediate();
  assert.equal(requests.at(-1).revision, visibleRevision);
  resume('doc');
  await setImmediate();
  assert.ok(requests.at(-1).revision > visibleRevision);
  view.configure(backend, 'v2', 'conns', 'running:two', 'doc');
  await setImmediate();
  assert.equal(opens.length, 4);
});

test('demand RPC failures retry with a bound, and a restore retries exhausted current intent', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  let failed = true;
  const attempts = [];
  const backend = {
    on: () => () => {},
    connectionStream: { setDemand: async intent => { attempts.push(intent); if (failed) throw Error('offline'); } },
  };
  const opens = [];
  const view = new ViewDemandController();
  view.connections({ open: async (_api, intent) => opens.push(intent), invalidate() {}, failed() {} });
  view.configure(backend, 'v2', 'conns', 'running', 'doc');
  for (let i=0;i<12;i++) { await setImmediate(); t.mock.timers.tick(60_000); }
  assert.ok(attempts.length >= 2 && attempts.length <= 6);
  assert.equal(new Set(attempts.map(i => i.revision)).size, 1);
  assert.equal(opens.length, 0);
  failed = false;
  view.resend();
  await setImmediate();
  assert.equal(opens.length, 1);
  assert.equal(opens[0].connsActive, true);
});

test('an uncertain Open or Ready reply retries under a newer ordered demand', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const requests = [], opens = [];
  const api = { setDemand: async intent => {requests.push(intent.revision);} };
  const view = new ViewDemandController();
  view.connections({
    invalidate() {}, failed() {},
    async open(_api, intent) {
      opens.push(intent.revision);
      if (opens.length === 1) throw Error('lost Ready reply');
    },
  });
  view.configure({ connectionStream: api, on: () => () => {} }, 'v2', 'conns', 'running', 'doc');
  await setImmediate();
  t.mock.timers.tick(60_000);
  await setImmediate();
  assert.equal(opens.length, 2);
  assert.ok(opens[1] > opens[0], 'a delayed Open could replace a working retry');
  assert.deepEqual(requests, opens);
});
