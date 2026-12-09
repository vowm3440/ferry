import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { runInNewContext } from 'node:vm';

const script = readFileSync(new URL('../../cmd/ferry/legacy-boot.js', import.meta.url), 'utf8');

async function inspect(read, options = {}) {
  const posts = [], navigations = [];
  const location = { origin: options.origin ?? 'http://wails.localhost', replace: url => navigations.push(url) };
  await runInNewContext(script, {
    location, AbortSignal,
    document: { currentScript: { dataset: { legacyRead: 'document-receipt' } } },
    localStorage: { getItem: read },
    fetch: async (url, request) => {
      posts.push({ url, token: request.headers['X-Ferry-Migration'], data: JSON.parse(request.body) });
      if (options.reject) throw Error('synthetic write failure');
      return { ok: true };
    },
  });
  assert.deepEqual(navigations, ['/']);
  return posts;
}

test('eligible old-profile document reports both observed keys including absence', async () => {
  assert.deepEqual(await inspect(k => k === 'ferry.theme' ? 'dark' : null), [{
    url: '/legacy-boot', token: 'document-receipt', data: { theme: 'dark', language: null },
  }]);
  assert.deepEqual((await inspect(() => 'invalid'))[0].data, { theme: null, language: null });
});

test('partial legacy read and wrong origin never acknowledge migration', async () => {
  assert.deepEqual(await inspect(k => { if (k === 'ferry.language') throw Error('denied'); return 'dark'; }), []);
  assert.deepEqual(await inspect(() => { throw Error('foreign profile read'); }, { origin: 'http://localhost' }), []);
});

test('failed legacy POST still opens the application', async () => {
  assert.equal((await inspect(() => null, { reject: true })).length, 1);
});
