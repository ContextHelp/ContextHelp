import { createMemoryStorageAdapter } from '@exo/testing';
import type { LookupResponse } from '../api/client';
import { createLookupStore } from '../models/lookups';
import { LookupWorker, type LookupContext } from './lookup';

const LOCAL = 'http://localhost:8080';
const PAGE = 'https://example.com/a';

type Answer = Partial<LookupResponse> | Error;

/** A server that answers lookups; the probe and URL lookups are both GET /search. */
function fakeApi(answer: (q: string) => Answer = () => ({})) {
  return {
    lookup: jest.fn(async (q: string, _opts?: { limit?: number; profile?: string }): Promise<LookupResponse> => {
      const a = answer(q);
      if (a instanceof Error) throw a;
      return { data: [], total: 0, historyOff: true, ...a };
    }),
  };
}

const isProbe = (q: string) => !q.includes('example.com');

function world(over: Partial<LookupContext> = {}) {
  const adapter = createMemoryStorageAdapter();
  const store = createLookupStore({ adapter, now: () => 1000 });
  const api = fakeApi((q) =>
    isProbe(q) ? {} : { total: 3, data: [{ id: 'o1' }, { id: 'o2' }, { id: 'o3' }] as LookupResponse['data'] },
  );
  const ctx: LookupContext = {
    serverUrl: LOCAL,
    profile: '',
    lookupsEnabled: true,
    domainAllow: [],
    domainDeny: [],
    api,
    ...over,
  };
  const worker = new LookupWorker({ store, context: async () => ctx, nonce: () => 'n0nce' });
  const urlCalls = () => api.lookup.mock.calls.filter(([q]) => !isProbe(q));
  const probeCalls = () => api.lookup.mock.calls.filter(([q]) => isProbe(q));
  return { adapter, store, api, ctx, worker, urlCalls, probeCalls };
}

describe('lookup worker', () => {
  it('resolves a cache hit from IndexedDB alone: no request, not even the probe', async () => {
    const w = world();
    await w.store.put({
      urlNormalized: PAGE,
      total: 2,
      objectIds: ['o1', 'o2'],
      fetchedAt: 1000,
      serverOrigin: LOCAL,
      profile: '',
    });
    // A worker started afresh over the same database.
    const fresh = new LookupWorker({
      store: createLookupStore({ adapter: w.adapter, now: () => 2000 }),
      context: async () => w.ctx,
    });
    await expect(fresh.forUrl(PAGE)).resolves.toEqual({ url: PAGE, total: 2 });
    expect(w.api.lookup).not.toHaveBeenCalled();
  });

  it('on a miss probes once, then looks the canonical URL up once and caches it', async () => {
    const w = world();
    await expect(w.worker.forUrl('https://Example.com/a/?utm_source=x#frag')).resolves.toEqual({ url: PAGE, total: 3 });
    expect(w.probeCalls()).toHaveLength(1);
    expect(w.probeCalls()[0][0]).toContain('n0nce');
    expect(w.urlCalls()).toEqual([['source=="https://example.com/a"', { limit: 5 }]]);

    await expect(w.worker.forUrl(PAGE)).resolves.toEqual({ url: PAGE, total: 3 });
    expect(w.api.lookup).toHaveBeenCalledTimes(2);
    await expect(w.store.fresh(PAGE, { serverOrigin: LOCAL, profile: '' })).resolves.toMatchObject({
      objectIds: ['o1', 'o2', 'o3'],
    });
  });

  it('sends one request for two lookups of the same URL at once', async () => {
    const w = world();
    const [a, b] = await Promise.all([w.worker.forUrl(PAGE), w.worker.forUrl(PAGE)]);
    expect(a).toEqual({ url: PAGE, total: 3 });
    expect(b).toEqual(a);
    expect(w.urlCalls()).toHaveLength(1);
    expect(w.probeCalls()).toHaveLength(1);
  });

  it('sends the active profile, to the server it is bound to, and refetches when it changes', async () => {
    const w = world({ profile: 'work' });
    await w.worker.forUrl(PAGE);
    expect(w.urlCalls()[0][1]).toEqual({ limit: 5, profile: 'work' });

    // Switched profile: the cached count was for another profile.
    w.ctx.profile = 'home';
    await w.worker.forUrl(PAGE);
    expect(w.urlCalls()).toHaveLength(2);
    expect(w.urlCalls()[1][1]).toEqual({ limit: 5, profile: 'home' });

    // Another server: its own client, its own probe, no reuse of the cache.
    const other = fakeApi();
    w.ctx.serverUrl = 'http://127.0.0.1:9000';
    w.ctx.api = other;
    await w.worker.forUrl(PAGE);
    expect(other.lookup).toHaveBeenCalledTimes(2);
    expect(w.urlCalls()).toHaveLength(2);
  });

  describe('off by default and gated at the point of sending', () => {
    it('sends nothing while lookups are off (the default)', async () => {
      const w = world({ lookupsEnabled: false });
      await expect(w.worker.forUrl(PAGE)).resolves.toBeNull();
      expect(w.api.lookup).not.toHaveBeenCalled();
    });

    it('sends nothing to a remote server', async () => {
      const w = world({ serverUrl: 'https://ctxt.example.test' });
      await expect(w.worker.forUrl(PAGE)).resolves.toBeNull();
      expect(w.api.lookup).not.toHaveBeenCalled();
      await expect(w.worker.active()).resolves.toBe(false);
    });

    it('sends nothing for a denied or not allowed domain', async () => {
      const denied = world({ domainDeny: ['*.example.com'] });
      await expect(denied.worker.forUrl(PAGE)).resolves.toBeNull();
      const notAllowed = world({ domainAllow: ['other.test'] });
      await expect(notAllowed.worker.forUrl(PAGE)).resolves.toBeNull();
      expect(denied.api.lookup).not.toHaveBeenCalled();
      expect(notAllowed.api.lookup).not.toHaveBeenCalled();
    });

    it.each([
      'https://example.com/a?token=abc',
      'https://example.com/a?code=1&state=2',
      'https://example.com/a?sig=x',
      'https://example.com/f?X-Amz-Signature=deadbeef',
      'https://example.com/a?Password=hunter2',
    ])('never looks up a credential-shaped URL: %s', async (url) => {
      const w = world();
      await expect(w.worker.forUrl(url)).resolves.toBeNull();
      expect(w.api.lookup).not.toHaveBeenCalled();
    });

    it('never looks up a page that is not http(s)', async () => {
      const w = world();
      await expect(w.worker.forUrl('chrome://settings')).resolves.toBeNull();
      await expect(w.worker.forUrl('not a url')).resolves.toBeNull();
      expect(w.api.lookup).not.toHaveBeenCalled();
    });
  });

  describe('history probe', () => {
    it('sends no URL when the probe is not confirmed, and says why', async () => {
      const w = world();
      w.api.lookup.mockImplementation(async () => ({ data: [], total: 0, historyOff: false }));
      await expect(w.worker.forUrl(PAGE)).resolves.toBeNull();
      await expect(w.worker.forUrl('https://example.com/b')).resolves.toBeNull();
      expect(w.probeCalls()).toHaveLength(1);
      expect(w.urlCalls()).toHaveLength(0);
      await expect(w.worker.status()).resolves.toBe('history-recorded');
    });

    it('probes again after a server change', async () => {
      const w = world();
      await w.worker.forUrl(PAGE);
      await w.worker.forUrl('https://example.com/b');
      expect(w.probeCalls()).toHaveLength(1);

      w.worker.serverChanged();
      await w.worker.forUrl('https://example.com/c');
      expect(w.probeCalls()).toHaveLength(2);
    });

    it('retries a probe that did not reach the server', async () => {
      const w = world();
      w.api.lookup.mockRejectedValueOnce(new Error('unreachable'));
      await expect(w.worker.forUrl(PAGE)).resolves.toBeNull();
      await expect(w.worker.status()).resolves.toBe('unchecked');
      await expect(w.worker.forUrl(PAGE)).resolves.toEqual({ url: PAGE, total: 3 });
      expect(w.probeCalls()).toHaveLength(2);
    });

    it('turns lookups off for the server when a lookup answer lacks the header', async () => {
      const w = world();
      w.api.lookup.mockImplementation(async (q) => ({ data: [], total: 4, historyOff: isProbe(q) }));
      await expect(w.worker.forUrl(PAGE)).resolves.toBeNull();
      await expect(w.store.fresh(PAGE, { serverOrigin: LOCAL, profile: '' })).resolves.toBeNull();
      await expect(w.worker.forUrl('https://example.com/b')).resolves.toBeNull();
      expect(w.urlCalls()).toHaveLength(1);
      await expect(w.worker.status()).resolves.toBe('history-recorded');
    });

    it('reports lookups on once confirmed, and off while not in effect', async () => {
      const w = world();
      await expect(w.worker.status()).resolves.toBe('unchecked');
      await w.worker.forUrl(PAGE);
      await expect(w.worker.status()).resolves.toBe('on');
      w.ctx.lookupsEnabled = false;
      await expect(w.worker.status()).resolves.toBe('off');
    });
  });

  describe('invalidation', () => {
    it('drops the canonical entry for a URL', async () => {
      const w = world();
      await w.worker.forUrl(PAGE);
      await w.worker.invalidate(`${PAGE}#x`);
      await w.worker.forUrl(PAGE);
      expect(w.urlCalls()).toHaveLength(2);
    });

    it('drops the entry an object.ingested event names by source', async () => {
      const w = world();
      await w.worker.forUrl(PAGE);
      const urls = await w.worker.onServerEvent({
        id: 'e1',
        type: 'ctxt.runtime.object.ingested',
        data: { object_id: 'o9', source: 'https://example.com/a/?utm_medium=y' },
      });
      expect(urls).toEqual([PAGE]);
      await expect(w.store.fresh(PAGE, { serverOrigin: LOCAL, profile: '' })).resolves.toBeNull();
    });

    it('drops the entries holding an object an object.updated event names', async () => {
      const w = world();
      await w.worker.forUrl(PAGE);
      const urls = await w.worker.onServerEvent({ id: 'e1', type: 'object.updated', data: { object_id: 'o2' } });
      expect(urls).toEqual([PAGE]);
      await expect(w.store.fresh(PAGE, { serverOrigin: LOCAL, profile: '' })).resolves.toBeNull();
    });

    it('ignores other events and unrelated sources', async () => {
      const w = world();
      await w.worker.forUrl(PAGE);
      await expect(
        w.worker.onServerEvent({ id: 'e1', type: 'object.ingested', data: { object_id: 'x', source: 'https://other.test/' } }),
      ).resolves.toEqual([]);
      await expect(w.worker.onServerEvent({ id: 'e1', type: 'job.completed', data: { job_id: 'j' } })).resolves.toEqual([]);
      await expect(w.store.fresh(PAGE, { serverOrigin: LOCAL, profile: '' })).resolves.not.toBeNull();
    });
  });
});
