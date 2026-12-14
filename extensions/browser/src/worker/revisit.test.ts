/** @jest-environment node */
/**
 * Revisit (FR-21), the worker's half: when a tab finishes loading, the
 * page's highlight captures (S-14) are fetched under the URL lookup rules
 * (FR-10, NFR-1) and handed to the tab's content script to paint. Every
 * closed gate means zero requests and nothing painted.
 */
import { createMemoryStorageAdapter } from '@exo/testing';
import type { EntityStanceLookup, LookupResponse } from '../api/client';
import type { KnowledgeObject, PageCaptureRow, PageCapturesResponse } from '../api/types';
import { PAINT_MAX_HIGHLIGHTS, type PaintRequest, type PaintResult } from '../content/repaint/request';
import { createLookupStore } from '../models/lookups';
import { PAGE_CAPTURES_TTL_MS, PageCapturesCache } from '../models/page-captures';
import { LookupWorker, type LookupContext } from './lookup';
import { RevisitWorker } from './revisit';

const LOCAL = 'http://localhost:8080';
const flush = () => new Promise((r) => setTimeout(r, 0));
const PAGE = 'https://example.com/a';
const TAB = 4;

function row(id: string, exact: string, over: Partial<PageCaptureRow> = {}): PageCaptureRow {
  return {
    object_id: id,
    anchor: { exact, prefix: '', suffix: '' },
    note: '',
    created_at: '2026-11-03T09:01:00Z',
    stance: 'agree',
    stance_history: [],
    ...over,
  };
}

interface Server {
  probeHeader: boolean;
  capturesHeader: boolean;
  rows: PageCaptureRow[];
  /** The next-page cursor the server answers, when more remain. */
  cursor?: string;
  fail?: Error;
}

function world(over: Partial<LookupContext> = {}) {
  const server: Server = { probeHeader: true, capturesHeader: true, rows: [row('o1', 'quote one'), row('o2', 'quote two')] };
  const api = {
    lookup: jest.fn(async (_q: string, _o?: { limit?: number; profile?: string }): Promise<LookupResponse> => ({
      data: [],
      total: 0,
      historyOff: server.probeHeader,
    })),
    pageCaptures: jest.fn(async (_source: string): Promise<PageCapturesResponse & { historyOff: boolean }> => {
      if (server.fail) throw server.fail;
      return {
        data: server.rows,
        total: server.rows.length,
        next_cursor: server.cursor ?? null,
        historyOff: server.capturesHeader,
      };
    }),
    // Repaint never reads an object.
    object: jest.fn(async (): Promise<KnowledgeObject> => Promise.reject(new Error('not read by repaint'))),
    // Nor asks for a stance spread.
    entityStance: jest.fn(async (): Promise<EntityStanceLookup> => Promise.reject(new Error('not sent by repaint'))),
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
  const grant = { tabs: true };
  const lookups = new LookupWorker({
    store: createLookupStore({ adapter: createMemoryStorageAdapter() }),
    context: async () => ({ ...ctx }),
    tabsGranted: async () => grant.tabs,
    nonce: () => 'n0nce',
  });
  const clock = { t: 0 };
  const cache = new PageCapturesCache({ now: () => clock.t });
  const tabUrls = new Map<number, string>([[TAB, PAGE]]);
  const painterIn = { yes: true };
  const answer: { fn: (req: PaintRequest) => PaintResult } = {
    fn: (req) => ({ painted: req.highlights.map((h) => h.id), missing: [] }),
  };
  const content = {
    paint: jest.fn(async (_tabId: number, req: PaintRequest) => answer.fn(req)),
    unpaint: jest.fn(async (_tabId: number) => undefined),
  };
  const revisit = new RevisitWorker({
    lookups,
    cache,
    content,
    tabs: {
      get: async (id) => ({ url: tabUrls.get(id), incognito: false }),
      query: async () => [...tabUrls].map(([id, url]) => ({ id, url, incognito: false })),
    },
    painterIn: async () => painterIn.yes,
  });
  const complete = (url = PAGE, tabId = TAB, extra: { incognito?: boolean } = {}) => {
    tabUrls.set(tabId, url);
    return revisit.onUpdated(tabId, { status: 'complete' }, { id: tabId, url, incognito: false, ...extra });
  };
  /** Every request the server saw, as [route, argument]. */
  const requests = () => [
    ...api.lookup.mock.calls.map(([q]) => ['search', q] as const),
    ...api.pageCaptures.mock.calls.map(([s]) => ['captures', s] as const),
  ];
  return { server, api, ctx, grant, lookups, clock, cache, tabUrls, painterIn, answer, content, revisit, complete, requests };
}

describe('revisit: fetch and paint', () => {
  it('on load complete probes once, asks for the canonical URL, and paints in the top frame of that tab', async () => {
    const w = world();
    await w.complete('https://Example.com/a/?utm_source=x#frag');
    expect(w.requests()).toEqual([
      ['search', 'source=="ctxt-history-probe:n0nce"'],
      ['captures', PAGE],
    ]);
    expect(w.content.paint).toHaveBeenCalledTimes(1);
    const [tabId, req] = w.content.paint.mock.calls[0];
    expect(tabId).toBe(TAB);
    expect(req.url).toBe(PAGE);
    expect(req.highlights.map((h) => [h.id, h.anchor.exact, h.stance])).toEqual([
      ['o1', 'quote one', 'agree'],
      ['o2', 'quote two', 'agree'],
    ]);
  });

  it('keeps what did not resolve, per tab, as ids only', async () => {
    const w = world();
    w.answer.fn = () => ({ painted: ['o1'], missing: ['o2', 'not-sent', 7 as unknown as string] });
    await w.complete();
    expect(w.revisit.notShown(TAB)).toEqual({ missing: ['o2'], overLimit: [], truncated: false });
    w.revisit.onRemoved(TAB);
    expect(w.revisit.notShown(TAB)).toEqual({ missing: [], overLimit: [], truncated: false });
  });

  it('what did not resolve is given for the page it was painted on only', async () => {
    const w = world();
    w.answer.fn = () => ({ painted: ['o1'], missing: ['o2'] });
    await w.complete('https://example.com/a#x');
    expect(w.revisit.missingOn(TAB, PAGE)).toEqual(['o2']);
    expect(w.revisit.missingOn(TAB, 'https://example.com/b')).toEqual([]);
    expect(w.revisit.missingOn(TAB + 1, PAGE)).toEqual([]);
    w.revisit.onRemoved(TAB);
    expect(w.revisit.missingOn(TAB, PAGE)).toEqual([]);
  });

  it('highlights past the 500 limit are reported not shown (limit), by id, from the cache too; the server next_cursor (more exist) is kept', async () => {
    const w = world();
    w.server.rows = Array.from({ length: PAINT_MAX_HIGHLIGHTS + 3 }, (_, i) => row(`o${i}`, `quote ${i}`));
    w.server.cursor = 'next-page';
    const limited = { missing: [], overLimit: ['o500', 'o501', 'o502'], truncated: true };
    await w.complete();
    expect(w.content.paint.mock.calls[0][1].highlights).toHaveLength(PAINT_MAX_HIGHLIGHTS);
    expect(w.revisit.notShown(TAB)).toEqual(limited);
    await w.complete();
    expect(w.api.pageCaptures).toHaveBeenCalledTimes(1);
    expect(w.revisit.notShown(TAB)).toEqual(limited);
  });

  it('a page with no highlights paints nothing', async () => {
    const w = world();
    w.server.rows = [];
    await w.complete();
    expect(w.content.paint).not.toHaveBeenCalled();
  });

  it('sends no page text: the server gets the canonical URL alone, the tab is never read', async () => {
    const w = world();
    const content = w.content as unknown as Record<string, unknown>;
    await w.complete('https://example.com/a?q=1#section-with-words');
    expect(Object.keys(content).sort()).toEqual(['paint', 'unpaint']);
    expect(w.api.pageCaptures.mock.calls).toEqual([['https://example.com/a?q=1']]);
    for (const [, arg] of w.requests()) expect(arg).not.toContain('section-with-words');
    // The tab's answer carries ids only; nothing from it reaches a request.
    expect(w.requests()).toHaveLength(2);
  });

  it('within 10 minutes answers from the cache; after, asks again', async () => {
    const w = world();
    await w.complete();
    await w.complete();
    expect(w.api.pageCaptures).toHaveBeenCalledTimes(1);
    expect(w.content.paint).toHaveBeenCalledTimes(2);
    w.clock.t = PAGE_CAPTURES_TTL_MS;
    await w.complete();
    expect(w.api.pageCaptures).toHaveBeenCalledTimes(2);
  });

  it('an object event drops the cached page, so the next load asks again', async () => {
    const w = world();
    await w.complete();
    await w.revisit.onServerEvent({ id: '1', type: 'object.updated', data: { object_id: 'o2' } });
    await w.complete();
    expect(w.api.pageCaptures).toHaveBeenCalledTimes(2);
    await w.revisit.onServerEvent({ id: '2', type: 'object.ingested', data: { object_id: 'new', source: 'https://example.com/a#x' } });
    await w.complete();
    expect(w.api.pageCaptures).toHaveBeenCalledTimes(3);
  });

  it('the tab moved to another page meanwhile: nothing painted there', async () => {
    const w = world();
    w.api.pageCaptures.mockImplementationOnce(async () => {
      w.tabUrls.set(TAB, 'https://example.com/other');
      return { data: w.server.rows, total: 2, next_cursor: null, historyOff: true };
    });
    await w.complete();
    expect(w.content.paint).not.toHaveBeenCalled();
  });

  it('a failed request or a tab that cannot be reached paints nothing and throws nothing', async () => {
    const w = world();
    w.server.fail = new Error('down');
    await expect(w.complete()).resolves.toBeUndefined();
    expect(w.content.paint).not.toHaveBeenCalled();
    w.server.fail = undefined;
    w.content.paint.mockRejectedValueOnce(new Error('no receiver'));
    await expect(w.complete('https://example.com/b')).resolves.toBeUndefined();
  });

  it('lookups turned off, the domain lists or the grant changed: painted tabs are cleared, the cache too', async () => {
    const w = world();
    await w.complete();
    await w.revisit.forget();
    expect(w.content.unpaint.mock.calls).toEqual([[TAB]]);
    expect(w.cache.size()).toBe(0);
    expect(w.revisit.notShown(TAB)).toEqual({ missing: [], overLimit: [], truncated: false });
  });

  it('an answer still in flight when lookups are turned off is not painted or kept', async () => {
    const w = world();
    let release!: () => void;
    w.api.pageCaptures.mockImplementationOnce(
      () =>
        new Promise((r) => {
          release = () => r({ data: w.server.rows, total: 2, next_cursor: null, historyOff: true });
        }),
    );
    const done = w.complete();
    await new Promise((r) => setTimeout(r, 0));
    await w.revisit.forget();
    release();
    await done;
    expect(w.content.paint).not.toHaveBeenCalled();
    expect(w.cache.size()).toBe(0);
  });
});

describe('revisit: forUrl and pageFor refuse a private or unknown window themselves', () => {
  it.each<[string, { incognito?: boolean }]>([
    ['incognito', { incognito: true }],
    ['not known to be a normal window', {}],
  ])('%s: null, nothing sent, nothing kept', async (_, tab) => {
    const w = world();
    const gate = jest.spyOn(w.lookups, 'target');
    await expect(w.revisit.forUrl({ url: PAGE, ...tab })).resolves.toBeNull();
    // Refused before the lookup gate is even asked.
    expect(gate).not.toHaveBeenCalled();
    expect(w.requests()).toEqual([]);
    expect(w.cache.size()).toBe(0);
  });

  it.each<[string, { incognito?: boolean }]>([
    ['incognito', { incognito: true }],
    ['not known to be a normal window', {}],
  ])('pageFor, %s: blocked incognito, nothing sent', async (_, tab) => {
    const w = world();
    const gate = jest.spyOn(w.lookups, 'target');
    await expect(w.revisit.pageFor({ url: PAGE, ...tab })).resolves.toEqual({ blocked: 'incognito' });
    expect(gate).not.toHaveBeenCalled();
    expect(w.requests()).toEqual([]);
  });

  it('a normal window: the page paint request', async () => {
    const w = world();
    const page = await w.revisit.forUrl({ url: PAGE, incognito: false });
    expect(page?.request.highlights.map((h) => h.id)).toEqual(['o1', 'o2']);
  });
});

describe('revisit: closed gates send nothing and paint nothing', () => {
  const nothing = (w: ReturnType<typeof world>) => {
    expect(w.requests()).toEqual([]);
    expect(w.content.paint).not.toHaveBeenCalled();
  };

  it('lookups off', async () => {
    const w = world({ lookupsEnabled: false });
    await w.complete();
    nothing(w);
  });

  it('a remote server, even with lookups saved on', async () => {
    const w = world({ serverUrl: 'https://ctxt.example.test' });
    await w.complete();
    nothing(w);
  });

  it('a denied domain, or one outside the allow list', async () => {
    const denied = world({ domainDeny: ['example.com'] });
    await denied.complete();
    nothing(denied);
    const notAllowed = world({ domainAllow: ['other.test'] });
    await notAllowed.complete();
    nothing(notAllowed);
  });

  it('no tabs grant', async () => {
    const w = world();
    w.grant.tabs = false;
    await w.complete();
    nothing(w);
  });

  it('no painter in the tab (no content script there)', async () => {
    const w = world();
    w.painterIn.yes = false;
    await w.complete();
    nothing(w);
  });

  it('incognito, a load not yet complete, a credential-shaped or non-http URL', async () => {
    const w = world();
    await w.complete(PAGE, TAB, { incognito: true });
    await w.revisit.onUpdated(TAB, { status: 'loading' }, { id: TAB, url: PAGE });
    await w.complete('https://example.com/a?token=abc');
    await w.complete('chrome://settings');
    nothing(w);
  });

  it('a server that does not confirm the history opt-out on the probe gets no URL', async () => {
    const w = world();
    w.server.probeHeader = false;
    await w.complete();
    expect(w.requests()).toEqual([['search', 'source=="ctxt-history-probe:n0nce"']]);
    expect(w.content.paint).not.toHaveBeenCalled();
  });

  it('a captures answer without X-Search-History: off turns lookups off for that server, nothing painted', async () => {
    const w = world();
    w.server.capturesHeader = false;
    await w.complete();
    expect(w.content.paint).not.toHaveBeenCalled();
    expect(w.cache.size()).toBe(0);
    await expect(w.lookups.status()).resolves.toBe('history-recorded');
    // Nothing more goes to that server.
    await w.complete('https://example.com/b');
    expect(w.api.pageCaptures).toHaveBeenCalledTimes(1);
    expect(w.api.lookup).toHaveBeenCalledTimes(1);
  });

  it('a server found recording history paints nothing more, not even a page still cached', async () => {
    const w = world();
    await w.complete();
    expect(w.content.paint).toHaveBeenCalledTimes(1);
    w.server.capturesHeader = false;
    await w.complete('https://example.com/b');
    await expect(w.lookups.status()).resolves.toBe('history-recorded');
    await w.complete();
    expect(w.content.paint).toHaveBeenCalledTimes(1);
    expect(w.api.pageCaptures).toHaveBeenCalledTimes(2);
  });

  it('a server found recording history by any lookup clears the painted tabs and the cache at once', async () => {
    const w = world();
    await w.complete();
    expect(w.content.paint).toHaveBeenCalledTimes(1);
    expect(w.cache.size()).toBe(1);
    // The badge's URL lookup, not repaint, hears the server record history.
    w.api.lookup.mockImplementation(async (q) => ({ data: [], total: 0, historyOff: q.startsWith('source=="ctxt-history-probe') }));
    await w.lookups.forUrl('https://example.com/b');
    await expect(w.lookups.status()).resolves.toBe('history-recorded');
    await flush();
    expect(w.content.unpaint).toHaveBeenCalledWith(TAB);
    expect(w.cache.size()).toBe(0);
  });

  it('a repaint answer without the header clears what was painted from that server too', async () => {
    const w = world();
    await w.complete('https://example.com/b', 7);
    expect(w.content.paint).toHaveBeenCalledTimes(1);
    w.server.capturesHeader = false;
    await w.complete();
    await flush();
    expect(w.content.unpaint).toHaveBeenCalledWith(7);
    expect(w.cache.size()).toBe(0);
  });

  it.each<[string, (ctx: LookupContext) => void]>([
    ['lookups turned off', (ctx) => (ctx.lookupsEnabled = false)],
    ['another server', (ctx) => (ctx.serverUrl = 'http://localhost:9090')],
    ['another profile', (ctx) => (ctx.profile = 'work')],
  ])('the gate runs again after the probe: %s meanwhile, no URL goes', async (_, change) => {
    const w = world();
    w.api.lookup.mockImplementationOnce(async () => {
      change(w.ctx);
      return { data: [], total: 0, historyOff: true };
    });
    await w.complete();
    expect(w.requests()).toEqual([['search', 'source=="ctxt-history-probe:n0nce"']]);
    expect(w.content.paint).not.toHaveBeenCalled();
  });
});

describe('revisit: the page for the side panel', () => {
  it('gives the page highlights through the same gate and cache, with whose they are', async () => {
    const w = world();
    w.server.rows = [row('o1', 'quote one'), { object_id: 'o2', anchor: { exact: 'quote two', prefix: '', suffix: '' }, created_at: '2026-11-03T09:01:00Z' }];
    const page = await w.revisit.pageFor({ url: 'https://Example.com/a/?utm_source=x', incognito: false });
    expect(page).toMatchObject({ request: { url: PAGE }, overLimit: [], truncated: false, notOwn: ['o2'] });
    await w.revisit.pageFor({ url: PAGE, incognito: false });
    expect(w.api.pageCaptures).toHaveBeenCalledTimes(1);
    // Nothing reaches the tab: the panel's read paints nothing.
    expect(w.content.paint).not.toHaveBeenCalled();
  });

  it.each([
    ['next-page', true],
    [undefined, false],
  ])('the server answer next_cursor %p: the page says more on the server %p', async (cursor, more) => {
    const w = world();
    w.server.cursor = cursor;
    await expect(w.revisit.pageFor({ url: PAGE, incognito: false })).resolves.toMatchObject({ truncated: more });
  });

  it('a closed gate answers why and sends nothing', async () => {
    const w = world({ lookupsEnabled: false });
    await expect(w.revisit.pageFor({ url: PAGE, incognito: false })).resolves.toEqual({ blocked: 'lookups-off' });
    const ungranted = world();
    ungranted.grant.tabs = false;
    await expect(ungranted.revisit.pageFor({ url: PAGE, incognito: false })).resolves.toEqual({ blocked: 'no-grant' });
    const unconfirmed = world();
    unconfirmed.server.capturesHeader = false;
    await expect(unconfirmed.revisit.pageFor({ url: PAGE, incognito: false })).resolves.toEqual({ blocked: 'history-recorded' });
    expect(w.requests()).toEqual([]);
    expect(ungranted.requests()).toEqual([]);
  });

  it('an answer that lands after the gate changed is dropped: changed', async () => {
    const w = world();
    let release!: () => void;
    w.api.pageCaptures.mockImplementationOnce(
      () =>
        new Promise((r) => {
          release = () => r({ data: w.server.rows, total: 2, next_cursor: null, historyOff: true });
        }),
    );
    const p = w.revisit.pageFor({ url: PAGE, incognito: false });
    await new Promise((r) => setTimeout(r, 0));
    await w.revisit.forget();
    release();
    await expect(p).resolves.toEqual({ blocked: 'changed' });
    expect(w.cache.size()).toBe(0);
  });
});

// Known limit, kept in v1 by owner ruling (spec FR-21): repaint is not
// scoped to the active profile. GET /captures takes no profile and the
// cache is keyed by server origin and URL, so after a profile switch the
// page repaints from what was read under the previous profile.
describe('revisit: not scoped to the active profile (known limit)', () => {
  it('a profile switch reuses the cached page and asks the server with no profile', async () => {
    const w = world();
    await w.complete();
    w.ctx.profile = 'work';
    await w.complete();
    expect(w.api.pageCaptures.mock.calls).toEqual([[PAGE]]);
    expect(w.content.paint).toHaveBeenCalledTimes(2);
    expect(w.content.paint.mock.calls[1][1].highlights.map((h) => h.id)).toEqual(['o1', 'o2']);
  });
});
