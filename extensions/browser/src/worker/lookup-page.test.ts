import { createMemoryStorageAdapter } from '@exo/testing';
import { createApiClient, type EntityStanceLookup, type LookupResponse } from '../api/client';
import type { KnowledgeObject } from '../api/types';
import { createLookupStore } from '../models/lookups';
import { capturedBefore, LookupWorker, type LookupContext, type PageLookup } from './lookup';
import { PageWorker, relatedQuery } from './page';

const LOCAL = 'http://localhost:8080';
const PAGE = 'https://example.com/a';
const SPREAD = {
  total: 3,
  by_stance: { agree: 2, 'lean-agree': 0, neutral: 0, 'lean-disagree': 0, disagree: 1, none: 0 },
};

/**
 * The sidebar's page reads: the same gate as the badge,
 * with the reason when nothing was sent.
 */
function world(over: Partial<LookupContext> = {}, answer: (q: string) => Partial<LookupResponse> = () => ({})) {
  const store = createLookupStore({ adapter: createMemoryStorageAdapter(), now: () => 1000 });
  const grant = { tabs: true };
  const objects: Record<string, KnowledgeObject> = {
    o1: { id: 'o1', type: 'article', created_at: '', updated_at: '', mentions: ['ctxt://entity/a', 'ctxt://entity/b'] },
  };
  const api = {
    object: jest.fn(async (id: string): Promise<KnowledgeObject> => objects[id] ?? Promise.reject(new Error('404'))),
    lookup: jest.fn(
      async (q: string, _o?: { limit?: number; profile?: string }): Promise<LookupResponse> => ({
        data: q.startsWith('source=="ctxt-history-probe:') ? [] : ([{ id: 'o1' }, { id: 'o2' }] as LookupResponse['data']),
        total: 2,
        historyOff: true,
        ...answer(q),
      }),
    ),
    // Repaint's lookup; never sent by the page reads.
    pageCaptures: jest.fn(async () => ({ data: [], total: 0, next_cursor: null, historyOff: true })),
    entityStance: jest.fn(async (_slug: string): Promise<EntityStanceLookup> => ({ ...SPREAD, historyOff: true })),
  };
  const ctx: LookupContext = {
    serverUrl: LOCAL,
    profile: '',
    lookupsEnabled: true,
    domainAllow: [],
    domainDeny: [],
    api,
    ...over,
  };
  const worker = new LookupWorker({ store, context: async () => ctx, tabsGranted: async () => grant.tabs, nonce: () => 'n' });
  const pageCalls = () => api.lookup.mock.calls.filter(([q]) => !q.startsWith('source=="ctxt-history-probe:'));
  /** A worker started afresh over the same cache and settings: no probe answer in memory. */
  const restart = () => new LookupWorker({ store, context: async () => ctx, tabsGranted: async () => grant.tabs, nonce: () => 'n' });
  return { worker, api, grant, ctx, pageCalls, restart };
}

describe('page lookups for the sidebar', () => {
  it('answers the object ids found for the page', async () => {
    const w = world();
    await expect(w.worker.page(PAGE)).resolves.toEqual({ url: PAGE, total: 2, objectIds: ['o1', 'o2'] });
  });

  it.each<[string, Partial<LookupContext>, string]>([
    ['lookups off', { lookupsEnabled: false }, 'lookups-off'],
    ['a server not on this computer', { serverUrl: 'https://ctxt.example.test' }, 'remote-server'],
    // Turning lookups on would not help: they stay off for such a server.
    ['a server not on this computer, lookups off', { serverUrl: 'https://ctxt.example.test', lookupsEnabled: false }, 'remote-server'],
    ['the domain denied', { domainDeny: ['example.com'] }, 'domain'],
    ['the domain not on the allow list', { domainAllow: ['other.test'] }, 'domain'],
  ])('%s: sends nothing at all, not even the probe, and says why', async (_, over, reason) => {
    const w = world(over);
    await expect(w.worker.page(PAGE)).resolves.toEqual({ blocked: reason });
    expect(w.api.lookup).not.toHaveBeenCalled();
  });

  it('no tabs grant: nothing sent, the reason given', async () => {
    const w = world();
    w.grant.tabs = false;
    await expect(w.worker.page(PAGE)).resolves.toEqual({ blocked: 'no-grant' });
    expect(w.api.lookup).not.toHaveBeenCalled();
  });

  it('a credential-shaped or non-web URL is not looked up', async () => {
    const w = world();
    await expect(w.worker.page('https://example.com/a?token=s3cret')).resolves.toEqual({ blocked: 'not-lookable' });
    await expect(w.worker.page('chrome://settings')).resolves.toEqual({ blocked: 'not-lookable' });
    expect(w.api.lookup).not.toHaveBeenCalled();
  });

  it('a server whose probe answer lacks the opt-out header: no URL sent, history-recorded given', async () => {
    const w = world({}, () => ({ historyOff: false }));
    await expect(w.worker.page(PAGE)).resolves.toEqual({ blocked: 'history-recorded' });
    expect(w.pageCalls()).toHaveLength(0);
    await expect(w.worker.status()).resolves.toBe('history-recorded');
  });

  it('a lookup answer without the header turns lookups off for the server, with the reason', async () => {
    let calls = 0;
    const w = world({}, (q) => (q.startsWith('source=="ctxt-history-probe:') ? {} : { historyOff: calls++ > 0 }));
    await expect(w.worker.page(PAGE)).resolves.toEqual({ blocked: 'history-recorded' });
    await expect(w.worker.page('https://example.com/b')).resolves.toEqual({ blocked: 'history-recorded' });
    expect(w.pageCalls()).toHaveLength(1);
  });

  it('a server that cannot be reached rejects, for the section to show the error', async () => {
    const w = world();
    w.api.lookup.mockRejectedValue(Object.assign(new Error('down'), { kind: 'unreachable' }));
    await expect(w.worker.page(PAGE)).rejects.toMatchObject({ kind: 'unreachable' });
  });
});

describe('captured before: the earliest date among the objects a page lookup found', () => {
  /** Objects in the order a search answers them: not by date. */
  const FOUND = [
    { id: 'o1', created_at: '2026-05-01T10:00:00Z' },
    { id: 'o2', created_at: '2026-02-01T10:00:00Z' },
    { id: 'o3', created_at: '2026-03-01T10:00:00Z' },
  ] as LookupResponse['data'];

  it('the earliest of the dates, not the first object\'s; no object read', async () => {
    const w = world({}, (q) => (isProbe(q) ? {} : { data: FOUND, total: 3 }));
    await expect(w.worker.page(PAGE)).resolves.toMatchObject({ capturedAt: '2026-02-01T10:00:00Z' });
    await expect(capturedBefore(w.worker, PAGE)).resolves.toBe('2026-02-01T10:00:00Z');
    expect(w.api.object).not.toHaveBeenCalled();
  });

  it('kept with the cached answer: a later ask, or a restarted worker, sends nothing and has the date', async () => {
    const w = world({}, (q) => (isProbe(q) ? {} : { data: FOUND, total: 3 }));
    await w.worker.page(PAGE);
    const sent = w.pageCalls().length;
    await expect(capturedBefore(w.worker, PAGE)).resolves.toBe('2026-02-01T10:00:00Z');
    await expect(w.restart().page(PAGE)).resolves.toMatchObject({ capturedAt: '2026-02-01T10:00:00Z' });
    expect(w.pageCalls()).toHaveLength(sent);
  });

  it('dates no `Date` reads are skipped; none readable: no date', async () => {
    const odd = [{ id: 'o1', created_at: 'soon' }, { id: 'o2', created_at: '2026-04-01T10:00:00Z' }] as LookupResponse['data'];
    const w = world({}, (q) => (isProbe(q) ? {} : { data: odd, total: 2 }));
    await expect(capturedBefore(w.worker, PAGE)).resolves.toBe('2026-04-01T10:00:00Z');
    const none = world({}, (q) => (isProbe(q) ? {} : { data: [{ id: 'o1', created_at: '' }] as LookupResponse['data'], total: 1 }));
    await expect(capturedBefore(none.worker, PAGE)).resolves.toBeNull();
  });

  it('a page never captured: no date', async () => {
    const w = world({}, (q) => (isProbe(q) ? {} : { data: [], total: 0 }));
    await expect(capturedBefore(w.worker, PAGE)).resolves.toBeNull();
  });

  it.each<[string, PageLookup]>([
    ['lookups off', { blocked: 'lookups-off' }],
    ['a remote server', { blocked: 'remote-server' }],
  ])('%s: no date, whatever a cache once held', async (_, answer) => {
    // A blocked answer carrying a date (an older cache, a careless change) still shows none.
    const stale = { ...answer, capturedAt: '2026-02-01T10:00:00Z' } as PageLookup;
    const lookups = { page: jest.fn(async (): Promise<PageLookup> => stale) };
    await expect(capturedBefore(lookups, PAGE)).resolves.toBeNull();
    expect(lookups.page).toHaveBeenCalledWith(PAGE);
  });

  it('lookups off on a real worker: nothing sent, no date', async () => {
    const w = world({ lookupsEnabled: false }, () => ({ data: FOUND, total: 3 }));
    await expect(capturedBefore(w.worker, PAGE)).resolves.toBeNull();
    expect(w.api.lookup).not.toHaveBeenCalled();
    expect(w.api.object).not.toHaveBeenCalled();
  });
});

/** A promise the test settles. */
function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => (resolve = r));
  return { promise, resolve };
}

const isProbe = (q: string) => q.startsWith('source=="ctxt-history-probe:');
const REL = (o: KnowledgeObject) => ((o.mentions ?? []).length ? (o.mentions ?? []).map((m) => `related=="${m}"`).join(',') : null);

describe('related search for the sidebar (history off, behind the lookup gate)', () => {
  it('goes as a history=false search of the object\'s mentions, the object left out', async () => {
    const w = world();
    await w.worker.page(PAGE);
    const rel = (q: string) => !isProbe(q) && q.startsWith('related==');
    w.api.lookup.mockImplementation(async (q: string) => ({
      data: (rel(q) ? [{ id: 'o1' }, { id: 'r1' }] : [{ id: 'o1' }]) as LookupResponse['data'],
      total: 2,
      historyOff: true,
    }));
    await expect(w.worker.related(PAGE, 'o1', REL, 10)).resolves.toEqual({ items: [{ id: 'r1' }] });
    const [q, opts] = w.api.lookup.mock.calls.at(-1)!;
    expect(q).toBe('related=="ctxt://entity/a",related=="ctxt://entity/b"');
    expect(opts).toEqual({ limit: 10 });
  });

  // Related shows only in the open Captured before banner. It is built from the page's stored
  // object, never from the draft: whatever the server's embedder, the tab's title and the
  // form's note never go out, and nothing is posted.
  it("the banner's related, end to end: GETs about the stored object only; no title, no draft, nothing posted", async () => {
    const TITLE = 'SENTINEL-title-4c2e';
    const sent: { method: string; url: string; body: unknown }[] = [];
    const json = (body: unknown) =>
      ({
        status: 200,
        ok: true,
        text: async () => JSON.stringify(body),
        headers: { get: (n: string) => (n.toLowerCase() === 'x-search-history' ? 'off' : null) },
      }) as unknown as Response;
    const api = createApiClient({
      baseUrl: LOCAL,
      fetchImpl: async (input, init) => {
        const url = decodeURIComponent(String(input));
        sent.push({ method: String(init?.method ?? 'GET'), url, body: init?.body ?? null });
        if (url.includes('/api/v1/objects/o1')) return json({ id: 'o1', mentions: ['ctxt://entity/a'], embedding: 'hosted' });
        return json({ data: [{ id: 'o1' }, { id: 'r1' }], total: 2, embedding: 'hosted' });
      },
    });
    const lookups = world({ api }).worker;
    const page = new PageWorker({
      tabs: { query: async () => [{ id: 7, windowId: 1, url: PAGE, title: TITLE, active: true, incognito: false }] },
      lookups,
      knowledge: { objects: { get: async () => Promise.reject(new Error('not asked')) } },
      uiProbe: async () => null,
      revisit: { pageFor: async () => ({ blocked: 'lookups-off' }), missingOn: () => [] },
    });
    await expect(page.related({ objectId: 'o1', windowId: 1 })).resolves.toEqual({ items: [{ id: 'r1' }] });
    expect(sent.length).toBeGreaterThan(0);
    expect(sent.every((r) => r.method === 'GET' && r.body === null)).toBe(true);
    expect(sent.filter((r) => r.url.includes(TITLE))).toEqual([]);
    expect(sent.filter((r) => new URL(r.url).pathname === '/api/v1/related')).toEqual([]);
    expect(sent.some((r) => r.url.includes(relatedQuery(['ctxt://entity/a'])!))).toBe(true);
  });

  it('pins history=false on the related request on the wire', async () => {
    const urls: string[] = [];
    const json = (body: unknown) =>
      ({
        status: 200,
        ok: true,
        text: async () => JSON.stringify(body),
        headers: { get: (n: string) => (n.toLowerCase() === 'x-search-history' ? 'off' : null) },
      }) as unknown as Response;
    const api = createApiClient({
      baseUrl: LOCAL,
      fetchImpl: async (input) => {
        const url = String(input);
        urls.push(url);
        if (url.includes('/api/v1/objects/o1')) return json({ id: 'o1', mentions: ['ctxt://entity/a'] });
        return json({ data: [{ id: 'o1' }], total: 1 });
      },
    });
    const w = world({ api });
    await w.worker.related(PAGE, 'o1', REL, 10);
    const related = urls.filter((u) => decodeURIComponent(u).includes('related=='));
    expect(related).toHaveLength(1);
    expect(new URL(related[0]).searchParams.get('history')).toBe('false');
  });

  it('an answer without X-Search-History: off: no rows, history-recorded, and lookups stop for the server', async () => {
    const w = world({}, (q) => (q.startsWith('related==') ? { historyOff: false } : {}));
    await expect(w.worker.related(PAGE, 'o1', REL, 10)).resolves.toEqual({ blocked: 'history-recorded' });
    await expect(w.worker.status()).resolves.toBe('history-recorded');
    const before = w.api.lookup.mock.calls.length;
    await expect(w.worker.related(PAGE, 'o1', REL, 10)).resolves.toEqual({ blocked: 'history-recorded' });
    expect(w.api.lookup.mock.calls.length).toBe(before);
  });

  it('a probe answer without the header: no related request at all, history-recorded', async () => {
    const w = world({}, () => ({ historyOff: false }));
    await expect(w.worker.related(PAGE, 'o1', REL, 10)).resolves.toEqual({ blocked: 'history-recorded' });
    expect(w.api.lookup.mock.calls.filter(([q]) => q.startsWith('related=='))).toHaveLength(0);
    expect(w.api.object).not.toHaveBeenCalled();
  });

  it('a worker restarted with the answer still cached probes the server before the related search', async () => {
    const w = world();
    await w.worker.page(PAGE);
    const fresh = w.restart();
    const before = w.api.lookup.mock.calls.length;
    await expect(fresh.related(PAGE, 'o1', REL, 10)).resolves.toMatchObject({ items: expect.any(Array) });
    const sent = w.api.lookup.mock.calls.slice(before).map(([q]) => q);
    expect(sent).toHaveLength(2);
    expect(isProbe(sent[0])).toBe(true);
    expect(sent[1].startsWith('related==')).toBe(true);
  });

  it('server switched to a remote one between view and related: nothing sent, remote-server', async () => {
    const w = world();
    await w.worker.page(PAGE);
    const sent = w.api.lookup.mock.calls.length;
    w.ctx.serverUrl = 'https://ctxt.example.test';
    await expect(w.worker.related(PAGE, 'o1', REL, 10)).resolves.toEqual({ blocked: 'remote-server' });
    expect(w.api.lookup.mock.calls.length).toBe(sent);
    expect(w.api.object).not.toHaveBeenCalled();
  });

  it('an object id not among this tab\'s lookup ids: refused, nothing read or searched', async () => {
    const w = world();
    await w.worker.page(PAGE);
    const sent = w.api.lookup.mock.calls.length;
    await expect(w.worker.related(PAGE, 'elsewhere', REL, 10)).resolves.toEqual({ blocked: 'not-this-page' });
    expect(w.api.lookup.mock.calls.length).toBe(sent);
    expect(w.api.object).not.toHaveBeenCalled();
  });

  it('lookups turned off between view and related: nothing sent, lookups-off', async () => {
    const w = world();
    await w.worker.page(PAGE);
    const sent = w.api.lookup.mock.calls.length;
    w.ctx.lookupsEnabled = false;
    await w.worker.forget();
    await expect(w.worker.related(PAGE, 'o1', REL, 10)).resolves.toEqual({ blocked: 'lookups-off' });
    expect(w.api.lookup.mock.calls.length).toBe(sent);
    expect(w.api.object).not.toHaveBeenCalled();
  });

  it('a domain denied while the object is read: no related search, the domain reason', async () => {
    const w = world();
    await w.worker.page(PAGE);
    const read = deferred<KnowledgeObject>();
    w.api.object.mockImplementationOnce(() => read.promise);
    const p = w.worker.related(PAGE, 'o1', REL, 10);
    await new Promise((r) => setTimeout(r, 0));
    w.ctx.domainDeny = ['example.com'];
    read.resolve({ id: 'o1', type: 'article', created_at: '', updated_at: '', mentions: ['a'] });
    await expect(p).resolves.toEqual({ blocked: 'domain' });
    expect(w.api.lookup.mock.calls.filter(([q]) => q.startsWith('related=='))).toHaveLength(0);
  });
});

describe('page lookups: the reason after the probe round trip is the real one', () => {
  /** A world whose probe waits for the test; `during` runs while it is in flight. */
  async function midProbe(during: (w: ReturnType<typeof world>) => Promise<void> | void) {
    const w = world();
    const gate = deferred<void>();
    const answer = w.api.lookup.getMockImplementation()!;
    w.api.lookup.mockImplementation(async (q, o) => {
      if (isProbe(q)) await gate.promise;
      return answer(q, o);
    });
    const p = w.worker.page(PAGE);
    await new Promise((r) => setTimeout(r, 0));
    await during(w);
    gate.resolve();
    const result = await p;
    return { w, result };
  }

  it.each<[string, string, (w: ReturnType<typeof world>) => Promise<void> | void]>([
    ['the domain lists change', 'domain', async (w) => {
      w.ctx.domainDeny = ['example.com'];
      await w.worker.forget();
    }],
    ['the tabs grant is lost', 'no-grant', async (w) => {
      w.grant.tabs = false;
      await w.worker.forget();
    }],
    ['lookups are turned off', 'lookups-off', async (w) => {
      w.ctx.lookupsEnabled = false;
      await w.worker.forget();
    }],
    ['the server moves to a remote one', 'remote-server', async (w) => {
      w.ctx.serverUrl = 'https://ctxt.example.test';
      await w.worker.serverChanged();
    }],
    ['the server changes to another one on this computer', 'changed', async (w) => {
      w.ctx.serverUrl = 'http://localhost:9090';
      await w.worker.serverChanged();
    }],
    ['the profile changes', 'changed', (w) => {
      w.ctx.profile = 'work';
    }],
    ['the cache is wiped with every setting the same', 'changed', async (w) => {
      await w.worker.forget();
    }],
  ])('%s during the probe: the reason shown is %s, the URL not sent', async (_, reason, during) => {
    const { w, result } = await midProbe(during);
    expect(result).toEqual({ blocked: reason });
    expect(w.pageCalls()).toHaveLength(0);
  });

  it('the domain denied while the lookup answer is in flight: the domain reason, nothing kept', async () => {
    const w = world();
    const reply = deferred<void>();
    const answer = w.api.lookup.getMockImplementation()!;
    w.api.lookup.mockImplementation(async (q, o) => {
      if (!isProbe(q)) await reply.promise;
      return answer(q, o);
    });
    const p = w.worker.page(PAGE);
    await new Promise((r) => setTimeout(r, 0));
    w.ctx.domainDeny = ['example.com'];
    await w.worker.forget();
    reply.resolve();
    await expect(p).resolves.toEqual({ blocked: 'domain' });
  });
});

describe('stance spread for the sidebar (history off, behind the lookup gate)', () => {
  const spreads = (w: ReturnType<typeof world>) => w.api.entityStance.mock.calls.length;

  it("asks for the spread of a mention the page's object carries, after the probe, on the lookup's server", async () => {
    const w = world();
    await expect(w.worker.spread(PAGE, 'o1', 'b')).resolves.toEqual({ spread: { ...SPREAD, historyOff: true } });
    expect(w.api.entityStance).toHaveBeenCalledWith('b');
    expect(w.api.object).toHaveBeenCalledWith('o1');
  });

  it('an object the lookup did not find for the page, or a mention it does not carry: not-this-page, spread never asked', async () => {
    const w = world();
    await expect(w.worker.spread(PAGE, 'elsewhere', 'a')).resolves.toEqual({ blocked: 'not-this-page' });
    expect(w.api.object).not.toHaveBeenCalled();
    await expect(w.worker.spread(PAGE, 'o1', 'zz')).resolves.toEqual({ blocked: 'not-this-page' });
    expect(spreads(w)).toBe(0);
  });

  it('a worker restarted with the page lookup still cached, the server recording history: no spread request', async () => {
    const w = world();
    await w.worker.page(PAGE);
    // The server now records history; the fresh worker has no probe answer in memory.
    w.api.lookup.mockImplementation(async () => ({ data: [], total: 0, historyOff: false }));
    const fresh = w.restart();
    await expect(fresh.spread(PAGE, 'o1', 'a')).resolves.toEqual({ blocked: 'history-recorded' });
    // The cached lookup answered the page, the probe went, and it refused.
    expect(w.api.lookup.mock.calls.filter(([q]) => isProbe(q))).toHaveLength(2);
    expect(spreads(w)).toBe(0);
    await expect(fresh.status()).resolves.toBe('history-recorded');
  });

  it('a worker restarted with the page lookup still cached probes the server before the spread', async () => {
    const w = world();
    await w.worker.page(PAGE);
    const fresh = w.restart();
    const order: string[] = [];
    w.api.lookup.mockImplementation(async (q: string) => {
      order.push(isProbe(q) ? 'probe' : 'lookup');
      return { data: [], total: 0, historyOff: true };
    });
    w.api.entityStance.mockImplementation(async () => {
      order.push('spread');
      return { ...SPREAD, historyOff: true };
    });
    await expect(fresh.spread(PAGE, 'o1', 'a')).resolves.toMatchObject({ spread: { total: 3 } });
    expect(order).toEqual(['probe', 'spread']);
  });

  it('an answer without X-Search-History: off is dropped and turns lookups off for the server', async () => {
    const w = world();
    w.api.entityStance.mockResolvedValue({ ...SPREAD, historyOff: false });
    await expect(w.worker.spread(PAGE, 'o1', 'a')).resolves.toEqual({ blocked: 'history-recorded' });
    await expect(w.worker.status()).resolves.toBe('history-recorded');
    const sent = w.api.lookup.mock.calls.length;
    await expect(w.worker.page('https://example.com/b')).resolves.toEqual({ blocked: 'history-recorded' });
    await expect(w.worker.spread(PAGE, 'o1', 'a')).resolves.toEqual({ blocked: 'history-recorded' });
    expect(w.api.lookup.mock.calls.length).toBe(sent);
    expect(spreads(w)).toBe(1);
  });

  it('a probe answer without the header: no spread request at all, history-recorded', async () => {
    const w = world({}, () => ({ historyOff: false }));
    await expect(w.worker.spread(PAGE, 'o1', 'a')).resolves.toEqual({ blocked: 'history-recorded' });
    expect(w.api.object).not.toHaveBeenCalled();
    expect(spreads(w)).toBe(0);
  });

  it.each<[string, (w: ReturnType<typeof world>) => unknown, string]>([
    ['lookups turned off', (w) => (w.ctx.lookupsEnabled = false), 'lookups-off'],
    ['the domain denied', (w) => (w.ctx.domainDeny = ['example.com']), 'domain'],
    ['the server made remote', (w) => (w.ctx.serverUrl = 'https://ctxt.example.test'), 'remote-server'],
    ['the tabs grant lost', (w) => (w.grant.tabs = false), 'no-grant'],
    ['another local server', (w) => (w.ctx.serverUrl = 'http://127.0.0.1:9000'), 'changed'],
    ['another profile', (w) => (w.ctx.profile = 'work'), 'changed'],
    ['the kept answers wiped (epoch)', (w) => w.worker.forget(), 'changed'],
  ])('the gate changes between the check and the send (%s): no spread request', async (_, flip, reason) => {
    const w = world();
    await w.worker.page(PAGE);
    const read = deferred<KnowledgeObject>();
    w.api.object.mockImplementationOnce(() => read.promise);
    const p = w.worker.spread(PAGE, 'o1', 'a');
    await new Promise((r) => setTimeout(r, 0));
    expect(w.api.object).toHaveBeenCalledTimes(1);
    await flip(w);
    read.resolve({ id: 'o1', type: 'article', created_at: '', updated_at: '', mentions: ['ctxt://entity/a'] });
    await expect(p).resolves.toEqual({ blocked: reason });
    expect(spreads(w)).toBe(0);
  });

  it('the kept answers wiped while the spread is in flight: the answer is dropped', async () => {
    const w = world();
    await w.worker.page(PAGE);
    const answer = deferred<EntityStanceLookup>();
    w.api.entityStance.mockImplementationOnce(() => answer.promise);
    const p = w.worker.spread(PAGE, 'o1', 'a');
    await new Promise((r) => setTimeout(r, 0));
    expect(spreads(w)).toBe(1);
    w.ctx.lookupsEnabled = false;
    await w.worker.forget();
    answer.resolve({ ...SPREAD, historyOff: true });
    await expect(p).resolves.toEqual({ blocked: 'lookups-off' });
  });

  it('sends history=false for the spread on the wire', async () => {
    const urls: string[] = [];
    const json = (body: unknown) =>
      ({
        status: 200,
        ok: true,
        text: async () => JSON.stringify(body),
        headers: { get: (n: string) => (n.toLowerCase() === 'x-search-history' ? 'off' : null) },
      }) as unknown as Response;
    const api = createApiClient({
      baseUrl: LOCAL,
      fetchImpl: async (input) => {
        const url = String(input);
        urls.push(url);
        if (url.includes('/api/v1/objects/o1')) return json({ id: 'o1', mentions: ['ctxt://entity/a'] });
        if (url.includes('/stance')) return json(SPREAD);
        return json({ data: [{ id: 'o1' }], total: 1 });
      },
    });
    const w = world({ api });
    await expect(w.worker.spread(PAGE, 'o1', 'a')).resolves.toMatchObject({ spread: { total: 3, historyOff: true } });
    const sent = urls.filter((u) => new URL(u).pathname.endsWith('/stance'));
    expect(sent).toHaveLength(1);
    expect(new URL(sent[0]).pathname).toBe('/api/v1/entities/a/stance');
    expect(new URL(sent[0]).searchParams.get('history')).toBe('false');
  });
});

describe('more objects found than the first answer holds', () => {
  /** Eight objects under the page, newest first; the page object and the earliest past the first five. */
  const ALL = [
    ...[1, 2, 3, 4, 5].map((n) => ({ id: `h${n}`, source: PAGE, source_key: `${PAGE}#sel:${n}`, profile_id: 'work', created_at: `2026-06-0${n}T10:00:00Z` })),
    { id: 'p1', source: PAGE, source_key: PAGE, profile_id: 'work', created_at: '2026-03-01T10:00:00Z' },
    { id: 'x1', source: PAGE, source_key: PAGE, profile_id: 'home', created_at: '2026-02-01T10:00:00Z' },
    { id: 'h0', source: PAGE, source_key: `${PAGE}#sel:0`, profile_id: 'work', created_at: '2025-01-01T10:00:00Z' },
  ] as LookupResponse['data'];

  /** A search over ALL: the query's terms filter it (the profile option is a lens, it never narrows), offset and limit page it. */
  function answer(q: string, o: { limit?: number; offset?: number } = {}): LookupResponse {
    if (isProbe(q)) return { data: [], total: 0, historyOff: true };
    const keyOnly = !q.includes('source==');
    const profile = /profile=="([^"]*)"/.exec(q)?.[1];
    const rows = ALL.filter((r) => (!keyOnly || r.source_key === PAGE) && (!profile || r.profile_id === profile));
    const from = o.offset ?? 0;
    return { data: rows.slice(from, from + (o.limit ?? 20)), total: rows.length, historyOff: true };
  }

  function paged(profile: string) {
    const w = world({ profile });
    w.api.lookup.mockImplementation(async (q: string, o?: { limit?: number; offset?: number }) => answer(q, o));
    return w;
  }

  it('Update vs Capture: the page object past the first five is found, and may be read', async () => {
    const w = paged('work');
    const found = await w.worker.page(PAGE);
    expect(found).toMatchObject({ keyedId: 'p1' });
    expect(!found.blocked && found.objectIds).toContain('p1');
  });

  it('a server answering fewer pages than its count: the page object is asked for by its key in the profile', async () => {
    const w = paged('work');
    w.api.lookup.mockImplementation(async (q: string, o?: { limit?: number; offset?: number }) => (o?.offset ? { data: [], total: 8, historyOff: true } : answer(q, o)));
    await expect(w.worker.page(PAGE)).resolves.toMatchObject({ keyedId: 'p1' });
    expect(w.pageCalls()).toContainEqual([`source_key=="${PAGE}";profile=="work"`, { limit: 1, profile: 'work' }]);
  });

  it('the captured-before date is the earliest of every object found, not of the first five', async () => {
    const w = paged('');
    await expect(w.worker.page(PAGE)).resolves.toMatchObject({ capturedAt: '2025-01-01T10:00:00Z' });
  });

  it('lookups turned off between later pages: no further page is asked for, and nothing is kept', async () => {
    const w = world();
    const row = (n: number) => ({ id: `m${n}`, source: PAGE, source_key: `${PAGE}#sel:${n}`, profile_id: 'work', created_at: '2026-06-01T10:00:00Z' });
    w.api.lookup.mockImplementation(async (q: string, o?: { limit?: number; offset?: number }) => {
      if (isProbe(q)) return { data: [], total: 0, historyOff: true };
      const from = o?.offset ?? 0;
      const data = Array.from({ length: Math.min(o?.limit ?? 5, 300 - from) }, (_, i) => row(from + i)) as LookupResponse['data'];
      // The first later page arrives as lookups are turned off.
      if (from === 5) void w.worker.forget();
      return { data, total: 300, historyOff: true };
    });
    const found = await w.worker.page(PAGE);
    expect(found.blocked).toBeTruthy();
    const offsets = w.pageCalls().map(([, o]) => (o as { offset?: number } | undefined)?.offset);
    expect(offsets).toEqual([undefined, 5]);
  });

  it('a later page failing keeps the first answer', async () => {
    const w = paged('');
    w.api.lookup.mockImplementation(async (q: string, o?: { limit?: number; offset?: number }) => {
      if (o?.offset) throw new Error('network');
      return answer(q, o);
    });
    await expect(w.worker.page(PAGE)).resolves.toEqual({
      url: PAGE,
      total: 8,
      objectIds: ['h1', 'h2', 'h3', 'h4', 'h5'],
      capturedAt: '2026-06-01T10:00:00Z',
    });
  });

  it('a later page failing, with a profile set: the answer is returned but not kept, so the next look asks again', async () => {
    const w = paged('work');
    w.api.lookup.mockImplementation(async (q: string, o?: { limit?: number; offset?: number }) => {
      if (o?.offset) throw new Error('network');
      return answer(q, o);
    });
    await expect(w.worker.page(PAGE)).resolves.toMatchObject({ total: 8, keyedId: 'p1' });
    const asked = w.pageCalls().length;
    await w.worker.page(PAGE);
    expect(w.pageCalls().length).toBeGreaterThan(asked);
  });

  it('the by-key lookup failing, with a profile set: the first answer comes back without a page object, and is not kept', async () => {
    const w = paged('work');
    w.api.lookup.mockImplementation(async (q: string, o?: { limit?: number; offset?: number }) => {
      if (o?.offset) return { data: [], total: 8, historyOff: true };
      if (q.startsWith('source_key==')) throw new Error('network');
      return answer(q, o);
    });
    const found = await w.worker.page(PAGE);
    expect(found).toMatchObject({ url: PAGE, total: 8, objectIds: ['h1', 'h2', 'h3', 'h4', 'h5'] });
    expect(found).not.toHaveProperty('keyedId');
    const asked = w.pageCalls().length;
    await w.worker.page(PAGE);
    expect(w.pageCalls().length).toBeGreaterThan(asked);
  });

  it('every page read, with a profile set: the answer is kept, and the next look asks nothing', async () => {
    const w = paged('work');
    await w.worker.page(PAGE);
    const asked = w.pageCalls().length;
    await w.worker.page(PAGE);
    expect(w.pageCalls()).toHaveLength(asked);
  });

  it('the first answer holds every object: one lookup, no more', async () => {
    const w = world({ profile: 'work' }, (q) => (isProbe(q) ? {} : { data: ALL.slice(5, 7), total: 2 }));
    await expect(w.worker.page(PAGE)).resolves.toMatchObject({ keyedId: 'p1', capturedAt: '2026-02-01T10:00:00Z' });
    expect(w.pageCalls()).toHaveLength(1);
  });
});
