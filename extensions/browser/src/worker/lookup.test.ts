import type { KnowledgeObject } from '../api/types';
import { createMemoryStorageAdapter } from '@exo/testing';
import type { EntityStanceLookup, LookupResponse } from '../api/client';
import { LOOKUP_TTL_MS, createLookupStore } from '../models/lookups';
import { LookupWorker, lookupQuery, type LookupContext } from './lookup';
import { lookupsOnDisk } from './testing/lookups-on-disk';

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
    // The URL lookup never reads an object.
    object: jest.fn(async (): Promise<KnowledgeObject> => Promise.reject(new Error('not read by a URL lookup'))),
    // Repaint's lookup; never sent by URL lookups.
    pageCaptures: jest.fn(async () => ({ data: [], total: 0, next_cursor: null, historyOff: true })),
    // The sidebar's spread; never sent by URL lookups.
    entityStance: jest.fn(async (): Promise<EntityStanceLookup> => Promise.reject(new Error('not sent by a URL lookup'))),
  };
}

const isProbe = (q: string) => !q.includes('example.com');

function world(over: Partial<LookupContext> = {}) {
  const adapter = createMemoryStorageAdapter();
  const clock = { t: 1000 };
  const store = createLookupStore({ adapter, now: () => clock.t });
  const grant = { tabs: true };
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
  const worker = new LookupWorker({
    store,
    context: async () => ({ ...ctx }),
    tabsGranted: async () => grant.tabs,
    nonce: () => 'n0nce',
  });
  const urlCalls = () => api.lookup.mock.calls.filter(([q]) => !isProbe(q));
  const probeCalls = () => api.lookup.mock.calls.filter(([q]) => isProbe(q));
  const onDisk = () => lookupsOnDisk(adapter);
  return { adapter, clock, store, grant, api, ctx, worker, urlCalls, probeCalls, onDisk };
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
      tabsGranted: async () => true,
    });
    await expect(fresh.forUrl(PAGE)).resolves.toEqual({ url: PAGE, total: 2 });
    expect(w.api.lookup).not.toHaveBeenCalled();
  });

  it('on a miss probes once, then looks the canonical URL up once and caches it', async () => {
    const w = world();
    await expect(w.worker.forUrl('https://Example.com/a/?utm_source=x#frag')).resolves.toEqual({ url: PAGE, total: 3 });
    expect(w.probeCalls()).toHaveLength(1);
    expect(w.probeCalls()[0][0]).toContain('n0nce');
    expect(w.urlCalls()).toEqual([['source=="https://example.com/a",source_key=="https://example.com/a"', { limit: 5 }]]);

    await expect(w.worker.forUrl(PAGE)).resolves.toEqual({ url: PAGE, total: 3 });
    expect(w.api.lookup).toHaveBeenCalledTimes(2);
    await expect(w.store.fresh(PAGE, { serverOrigin: LOCAL, profile: '' })).resolves.toMatchObject({
      objectIds: ['o1', 'o2', 'o3'],
    });
  });

  describe('the page object: the one stored under the page as source key, in the profile looked up with', () => {
    const rows = (profile: string) =>
      [
        { id: 'h1', source: PAGE, source_key: `${PAGE}#sel:abc`, profile_id: profile },
        { id: 'p1', source: `${PAGE}?utm_source=x`, source_key: PAGE, profile_id: profile },
      ] as LookupResponse['data'];
    const keyedWorld = (profile: string, rowProfile: string) => {
      const w = world({ profile });
      w.api.lookup.mockImplementation(async (q: string) =>
        isProbe(q) ? { data: [], total: 0, historyOff: true } : { data: rows(rowProfile), total: 2, historyOff: true },
      );
      return w;
    };

    it('named in the answer and kept with it', async () => {
      const w = keyedWorld('work', 'work');
      await expect(w.worker.page(PAGE)).resolves.toEqual({ url: PAGE, total: 2, objectIds: ['h1', 'p1'], keyedId: 'p1' });
      await expect(w.store.fresh(PAGE, { serverOrigin: LOCAL, profile: 'work' })).resolves.toMatchObject({ keyedId: 'p1' });
      // From the cache, after a restart.
      const fresh = new LookupWorker({ store: createLookupStore({ adapter: w.adapter, now: () => 2000 }), context: async () => ({ ...w.ctx }), tabsGranted: async () => true });
      await expect(fresh.page(PAGE)).resolves.toMatchObject({ keyedId: 'p1' });
    });

    it('none when it is in another profile', async () => {
      const w = keyedWorld('work', 'home');
      const r = await w.worker.page(PAGE);
      expect(r).toEqual({ url: PAGE, total: 2, objectIds: ['h1', 'p1'] });
    });

    it('none when the lookup went with no profile: the server picks it, so it cannot be told', async () => {
      const w = keyedWorld('', 'work');
      const r = await w.worker.page(PAGE);
      expect(r).not.toHaveProperty('keyedId');
    });
  });

  it('asks for the canonical URL as source or as source key, the same value in both terms', async () => {
    const w = world();
    await w.worker.forUrl('https://Example.com/post/?utm_source=feed&id=7#comments');
    const [q] = w.urlCalls()[0];
    const terms = q.split(',');
    expect(terms).toEqual([
      'source=="https://example.com/post?id=7"',
      'source_key=="https://example.com/post?id=7"',
    ]);
    expect(q).toBe(lookupQuery('https://example.com/post?id=7'));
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

    it('a setting that cannot be read: not in effect, nothing sent', async () => {
      const w = world();
      const unread = new LookupWorker({
        store: w.store,
        context: () => Promise.reject(new Error('setting unreadable')),
        tabsGranted: async () => true,
      });
      await expect(unread.active()).resolves.toBe(false);
      // The badge gets no count; the sidebar's page read is refused.
      await expect(unread.forUrl(PAGE)).resolves.toBeNull();
      await expect(unread.page(PAGE)).rejects.toThrow('setting unreadable');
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

    it('sends nothing without the tabs grant, whichever page asks', async () => {
      const w = world();
      w.grant.tabs = false;
      await expect(w.worker.forUrl(PAGE)).resolves.toBeNull();
      expect(w.api.lookup).not.toHaveBeenCalled();
    });

    describe('settings read again after the probe, before the URL is sent', () => {
      /** A world whose first probe waits for `release`. */
      function pendingProbe() {
        const w = world();
        let release!: () => void;
        const gate = new Promise<void>((r) => (release = r));
        const answer = w.api.lookup.getMockImplementation()!;
        w.api.lookup.mockImplementation(async (q, opts) => {
          if (isProbe(q)) await gate;
          return answer(q, opts);
        });
        return { ...w, release };
      }

      it.each<[string, (w: ReturnType<typeof world>) => void]>([
        ['lookups turned off', (w) => (w.ctx.lookupsEnabled = false)],
        ['the domain denied', (w) => (w.ctx.domainDeny = ['example.com'])],
        ['the domain no longer allowed', (w) => (w.ctx.domainAllow = ['other.test'])],
        ['the server changed', (w) => (w.ctx.serverUrl = 'http://127.0.0.1:9000')],
        ['the server made remote', (w) => (w.ctx.serverUrl = 'https://ctxt.example.test')],
        ['the tabs grant lost', (w) => (w.grant.tabs = false)],
        ['the cache wiped', (w) => void w.worker.forget()],
      ])('sends no URL when, during the probe: %s', async (_, flip) => {
        const w = pendingProbe();
        const p = w.worker.forUrl(PAGE);
        await new Promise((r) => setTimeout(r, 0));
        expect(w.probeCalls()).toHaveLength(1);
        flip(w);
        w.release();
        await expect(p).resolves.toBeNull();
        expect(w.urlCalls()).toHaveLength(0);
        await expect(w.onDisk()).resolves.toEqual([]);
      });

      it('sends the URL when nothing changed meanwhile', async () => {
        const w = pendingProbe();
        const p = w.worker.forUrl(PAGE);
        await new Promise((r) => setTimeout(r, 0));
        w.release();
        await expect(p).resolves.toEqual({ url: PAGE, total: 3 });
      });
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

  describe('typed search (omnibox suggestions)', () => {
    const typed = (w: ReturnType<typeof world>) => w.api.lookup.mock.calls.filter(([q]) => q === 'rust notes');

    it('probes first, then sends the text with history=false through lookup(), with the profile', async () => {
      const w = world({ profile: 'work' });
      w.api.lookup.mockImplementation(async (q) => ({
        data: q === 'rust notes' ? ([{ id: 'o1' }] as LookupResponse['data']) : [],
        total: 1,
        historyOff: true,
      }));
      await expect(w.worker.search('rust notes', 5)).resolves.toEqual({ items: [{ id: 'o1' }] });
      expect(w.api.lookup.mock.calls.map(([q]) => q)).toEqual(['source=="ctxt-history-probe:n0nce"', 'rust notes']);
      expect(typed(w)[0][1]).toEqual({ limit: 5, profile: 'work' });
    });

    it('needs no tabs grant and no page: the page rules do not apply', async () => {
      const w = world({ domainAllow: ['other.test'] });
      w.grant.tabs = false;
      await expect(w.worker.search('rust notes', 5)).resolves.toEqual({ items: expect.any(Array) });
      expect(typed(w)).toHaveLength(1);
    });

    it.each<[string, Partial<LookupContext>, string]>([
      ['lookups off', { lookupsEnabled: false }, 'lookups-off'],
      ['a remote server', { serverUrl: 'https://ctxt.example.test' }, 'remote-server'],
    ])('sends nothing, not even the probe, with %s', async (_, over, blocked) => {
      const w = world(over);
      await expect(w.worker.search('rust notes', 5)).resolves.toEqual({ blocked });
      expect(w.api.lookup).not.toHaveBeenCalled();
    });

    it('sends no text to a server that did not confirm the probe, nor later', async () => {
      const w = world();
      w.api.lookup.mockImplementation(async () => ({ data: [], total: 0, historyOff: false }));
      await expect(w.worker.search('rust notes', 5)).resolves.toEqual({ blocked: 'history-recorded' });
      await expect(w.worker.search('rust notes', 5)).resolves.toEqual({ blocked: 'history-recorded' });
      expect(typed(w)).toHaveLength(0);
      expect(w.api.lookup).toHaveBeenCalledTimes(1);
    });

    it('drops an answer without the header and turns lookups off for the server', async () => {
      const w = world();
      w.api.lookup.mockImplementation(async (q) => ({ data: [{ id: 'o1' }] as LookupResponse['data'], total: 1, historyOff: q !== 'rust notes' }));
      await expect(w.worker.search('rust notes', 5)).resolves.toEqual({ blocked: 'history-recorded' });
      await expect(w.worker.status()).resolves.toBe('history-recorded');
      await expect(w.worker.search('rust notes', 5)).resolves.toEqual({ blocked: 'history-recorded' });
      expect(typed(w)).toHaveLength(1);
    });

    it('rejects while the probe cannot reach the server, and sends no text', async () => {
      const w = world();
      w.api.lookup.mockRejectedValueOnce(new Error('unreachable'));
      jest.spyOn(console, 'warn').mockImplementationOnce(() => {});
      await expect(w.worker.search('rust notes', 5)).rejects.toMatchObject({ name: 'Unreachable' });
      expect(typed(w)).toHaveLength(0);
    });

    it.each<[string, (w: ReturnType<typeof world>) => void]>([
      ['lookups turned off', (w) => (w.ctx.lookupsEnabled = false)],
      ['the server changed', (w) => (w.ctx.serverUrl = 'http://127.0.0.1:9000')],
      ['the server made remote', (w) => (w.ctx.serverUrl = 'https://ctxt.example.test')],
      ['the profile changed', (w) => (w.ctx.profile = 'home')],
      ['the cache wiped', (w) => void w.worker.forget()],
    ])('sends no text when, during the probe: %s', async (_, flip) => {
      const w = world();
      let release!: () => void;
      const gate = new Promise<void>((r) => (release = r));
      const answer = w.api.lookup.getMockImplementation()!;
      w.api.lookup.mockImplementation(async (q, opts) => {
        if (q.startsWith('source=="ctxt-history-probe:')) await gate;
        return answer(q, opts);
      });
      const p = w.worker.search('rust notes', 5);
      await new Promise((r) => setTimeout(r, 0));
      flip(w);
      release();
      await expect(p).resolves.toHaveProperty('blocked');
      expect(typed(w)).toHaveLength(0);
    });
  });

  describe('one request about a page through the gate (send)', () => {
    const pageCaptures = () => jest.fn(async (_url: string, _ctx: LookupContext) => ({ historyOff: true, rows: 2 }));

    it('probes first, then sends the canonical URL with the context of the same server and profile', async () => {
      const w = world({ profile: 'work' });
      const request = pageCaptures();
      const sent = await w.worker.send('https://Example.com/a/?utm_source=x#frag', request);
      expect(sent).toEqual({
        url: PAGE,
        scope: { serverOrigin: LOCAL, profile: 'work' },
        res: { historyOff: true, rows: 2 },
      });
      expect(w.probeCalls()).toHaveLength(1);
      expect(request).toHaveBeenCalledTimes(1);
      expect(request.mock.calls[0][0]).toBe(PAGE);
      expect(request.mock.calls[0][1]).toMatchObject({ serverUrl: LOCAL, profile: 'work' });
    });

    it('rejects with Unreachable when the probe cannot reach the server, and sends nothing about the page', async () => {
      const w = world();
      w.api.lookup.mockRejectedValueOnce(new Error('network down'));
      const request = pageCaptures();
      await expect(w.worker.send(PAGE, request)).rejects.toMatchObject({ name: 'Unreachable' });
      expect(request).not.toHaveBeenCalled();
      await expect(w.worker.status()).resolves.toBe('unchecked');
    });

    it('a server that refused the probe gets nothing about the page', async () => {
      const w = world();
      w.api.lookup.mockImplementation(async () => ({ data: [], total: 0, historyOff: false }));
      const request = pageCaptures();
      await expect(w.worker.send(PAGE, request)).resolves.toEqual({ blocked: 'history-recorded' });
      await expect(w.worker.send('https://example.com/b', request)).resolves.toEqual({ blocked: 'history-recorded' });
      expect(request).not.toHaveBeenCalled();
      expect(w.probeCalls()).toHaveLength(1);
    });

    it('an answer without the header is dropped and turns lookups off for the server', async () => {
      const w = world();
      const request = jest.fn(async () => ({ historyOff: false }));
      await expect(w.worker.send(PAGE, request)).resolves.toEqual({ blocked: 'history-recorded' });
      await expect(w.worker.status()).resolves.toBe('history-recorded');
      await expect(w.worker.send('https://example.com/b', request)).resolves.toEqual({ blocked: 'history-recorded' });
      expect(request).toHaveBeenCalledTimes(1);
    });

    it.each<[string, (w: ReturnType<typeof world>) => void, string]>([
      ['lookups off', (w) => (w.ctx.lookupsEnabled = false), 'lookups-off'],
      ['a remote server', (w) => (w.ctx.serverUrl = 'https://ctxt.example.test'), 'remote-server'],
      ['no tabs grant', (w) => (w.grant.tabs = false), 'no-grant'],
      ['a denied domain', (w) => (w.ctx.domainDeny = ['example.com']), 'domain'],
    ])('%s: blocked before any request, the probe included', async (_, close, reason) => {
      const w = world();
      close(w);
      const request = pageCaptures();
      await expect(w.worker.send(PAGE, request)).resolves.toEqual({ blocked: reason });
      await expect(w.worker.target(PAGE)).resolves.toEqual({ blocked: reason });
      expect(w.api.lookup).not.toHaveBeenCalled();
      expect(request).not.toHaveBeenCalled();
    });

    it('target names the canonical URL, server and profile without sending anything', async () => {
      const w = world({ profile: 'work' });
      await expect(w.worker.target('https://Example.com/a#x')).resolves.toEqual({
        url: PAGE,
        scope: { serverOrigin: LOCAL, profile: 'work' },
      });
      await expect(w.worker.target('chrome://settings')).resolves.toEqual({ blocked: 'not-lookable' });
      expect(w.api.lookup).not.toHaveBeenCalled();
    });

    it('an answer that lands after the kept answers were wiped is not used', async () => {
      const w = world();
      const request = jest.fn(async () => {
        await w.worker.forget();
        return { historyOff: true };
      });
      await expect(w.worker.send(PAGE, request)).resolves.toEqual({ blocked: 'changed' });
    });
  });

  describe('a server found recording history is announced', () => {
    it.each<[string, (w: ReturnType<typeof world>) => Promise<unknown>]>([
      [
        'the probe',
        async (w) => {
          w.api.lookup.mockImplementation(async () => ({ data: [], total: 0, historyOff: false }));
          await w.worker.forUrl(PAGE);
        },
      ],
      [
        'a URL lookup answer',
        async (w) => {
          w.api.lookup.mockImplementation(async (q) => ({ data: [], total: 0, historyOff: isProbe(q) }));
          await w.worker.forUrl(PAGE);
        },
      ],
      ['a send answer', (w) => w.worker.send(PAGE, async () => ({ historyOff: false }))],
      [
        'a typed search answer',
        async (w) => {
          w.api.lookup.mockImplementation(async (q) => ({ data: [], total: 0, historyOff: q !== 'rust notes' }));
          await w.worker.search('rust notes', 5);
        },
      ],
    ])('by %s, once, with the server origin', async (_, find) => {
      const w = world();
      const heard: string[] = [];
      w.worker.onHistoryRecorded((origin) => heard.push(origin));
      await find(w);
      expect(heard).toEqual([LOCAL]);
    });

    it('not for a server that confirmed, and not after unsubscribing', async () => {
      const w = world();
      const heard: string[] = [];
      const off = w.worker.onHistoryRecorded((origin) => heard.push(origin));
      await w.worker.forUrl(PAGE);
      expect(heard).toEqual([]);
      off();
      await w.worker.send('https://example.com/b', async () => ({ historyOff: false }));
      expect(heard).toEqual([]);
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

    /** A world whose URL lookups each wait for their own release, answering `total` objects. */
    function heldLookups(w: ReturnType<typeof world>) {
      const held: Array<(total: number) => void> = [];
      w.api.lookup.mockImplementation(async (q) => {
        const total = isProbe(q) ? 0 : await new Promise<number>((r) => held.push(r));
        const data = Array.from({ length: total }, (_, i) => ({ id: `o${i + 1}` })) as LookupResponse['data'];
        return { data, total, historyOff: true };
      });
      return held;
    }
    const tick = () => new Promise((r) => setTimeout(r, 0));

    it('a lookup started before the invalidation neither caches its answer nor is joined after it', async () => {
      const w = world();
      const held = heldLookups(w);
      const before = w.worker.forUrl(PAGE);
      await tick();
      await w.worker.invalidate(PAGE);
      const after = w.worker.forUrl(PAGE);
      await tick();
      // Not joined: a request of its own.
      expect(w.urlCalls()).toHaveLength(2);
      held[1](2);
      await expect(after).resolves.toEqual({ url: PAGE, total: 2 });
      held[0](1);
      await before;
      await expect(w.store.fresh(PAGE, { serverOrigin: LOCAL, profile: '' })).resolves.toMatchObject({ total: 2 });
    });

    it('an answer arriving after the invalidation is not kept', async () => {
      const w = world();
      const held = heldLookups(w);
      const before = w.worker.forUrl(PAGE);
      await tick();
      await w.worker.invalidate(PAGE);
      held[0](1);
      await before;
      await expect(w.store.fresh(PAGE, { serverOrigin: LOCAL, profile: '' })).resolves.toBeNull();
    });

    it('a server event dropping the page drops the lookup in flight too', async () => {
      const w = world();
      const held = heldLookups(w);
      const before = w.worker.forUrl(PAGE);
      await tick();
      await w.worker.onServerEvent({ id: 'e1', type: 'object.ingested', data: { object_id: 'o9', source: PAGE } });
      held[0](1);
      await before;
      await expect(w.store.fresh(PAGE, { serverOrigin: LOCAL, profile: '' })).resolves.toBeNull();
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

  describe('retention', () => {
    async function withAnswers() {
      const w = world();
      await w.worker.forUrl(PAGE);
      await w.worker.forUrl('https://example.com/b');
      await expect(w.onDisk()).resolves.toEqual([PAGE, 'https://example.com/b']);
      return w;
    }

    it('forget() empties the store and drops an answer still in flight', async () => {
      const w = await withAnswers();
      let release!: () => void;
      const gate = new Promise<void>((r) => (release = r));
      w.api.lookup.mockImplementation(async (q) => {
        if (!isProbe(q)) await gate;
        return { data: [{ id: 'o5' }] as LookupResponse['data'], total: 1, historyOff: true };
      });
      const p = w.worker.forUrl('https://example.com/c');
      await new Promise((r) => setTimeout(r, 0));
      await w.worker.forget();
      await expect(w.onDisk()).resolves.toEqual([]);
      release();
      await expect(p).resolves.toBeNull();
      await expect(w.onDisk()).resolves.toEqual([]);
    });

    it('empties the store on a server change', async () => {
      const w = await withAnswers();
      await w.worker.serverChanged();
      await expect(w.onDisk()).resolves.toEqual([]);
    });

    it('keeps no negative answer on disk', async () => {
      const w = world();
      w.api.lookup.mockImplementation(async () => ({ data: [], total: 0, historyOff: true }));
      await expect(w.worker.forUrl(PAGE)).resolves.toEqual({ url: PAGE, total: 0 });
      await expect(w.onDisk()).resolves.toEqual([]);
      // Still a cache hit for this worker: no second request.
      await expect(w.worker.forUrl(PAGE)).resolves.toEqual({ url: PAGE, total: 0 });
      expect(w.urlCalls()).toHaveLength(1);
    });

    it('on start, prunes expired entries while lookups are in effect', async () => {
      const w = await withAnswers();
      w.clock.t = 1000 + LOOKUP_TTL_MS;
      await w.worker.sweep();
      await expect(w.onDisk()).resolves.toEqual([]);
    });

    it('on start, keeps fresh entries while lookups are in effect', async () => {
      const w = await withAnswers();
      await w.worker.sweep();
      await expect(w.onDisk()).resolves.toEqual([PAGE, 'https://example.com/b']);
    });

    it.each<[string, (w: ReturnType<typeof world>) => void]>([
      ['lookups are off', (w) => (w.ctx.lookupsEnabled = false)],
      ['the server is not local', (w) => (w.ctx.serverUrl = 'https://ctxt.example.test')],
      ['the tabs grant is gone', (w) => (w.grant.tabs = false)],
    ])('on start, empties the store when %s', async (_, flip) => {
      const w = await withAnswers();
      flip(w);
      await w.worker.sweep();
      await expect(w.onDisk()).resolves.toEqual([]);
    });

    it('on start, empties the store when the settings cannot be read', async () => {
      const w = await withAnswers();
      const broken = new LookupWorker({
        store: w.store,
        context: () => Promise.reject(new Error('no settings')),
        tabsGranted: async () => true,
      });
      await broken.sweep();
      await expect(w.onDisk()).resolves.toEqual([]);
    });
  });
});
