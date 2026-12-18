import { Rejected } from '../api/errors';
import type { EntityStanceSpread, KnowledgeObject } from '../api/types';
import type { PaintHighlight } from '../content/repaint/request';
import type { PageBlock } from '../services/page';
import { ACTIVE_TAB_CHANGED } from '../services/page';
import type { PageLookup, RelatedLookup, SpreadLookup } from './lookup';
import type { PagePaint } from './revisit';
import { ActiveTabBroadcaster, PageWorker, RELATED_MENTIONS, SidepanelWorker, probeUi, relatedQuery } from './page';

const SERVER = 'http://localhost:8080';

function obj(id: string, extra: Partial<KnowledgeObject> = {}): KnowledgeObject {
  return { id, type: 'article', created_at: '', updated_at: '', ...extra };
}

interface Tab {
  id?: number;
  windowId?: number;
  url?: string;
  title?: string;
  active?: boolean;
  incognito?: boolean;
}

function hl(id: string, extra: Partial<PaintHighlight> = {}): PaintHighlight {
  return { id, anchor: { exact: `quote ${id}`, prefix: '', suffix: '' }, stance: 'agree', note: '', capturedAt: '2026-11-03T09:01:00Z', ...extra };
}

const SPREAD: EntityStanceSpread = {
  total: 6,
  by_stance: { agree: 2, 'lean-agree': 1, neutral: 1, 'lean-disagree': 0, disagree: 1, none: 1 },
};

function world(
  opts: {
    tabs?: Tab[];
    lookup?: PageLookup;
    lookupsOn?: boolean;
    paint?: PagePaint | { blocked: PageBlock };
    missing?: string[];
    spread?: () => Promise<EntityStanceSpread>;
    spreadBlocked?: PageBlock;
  } = {},
) {
  const tabs = opts.tabs ?? [{ id: 7, windowId: 1, url: 'https://example.com/a', title: 'Page A', active: true, incognito: false }];
  const query = jest.fn(async (q: { active: true; windowId?: number; lastFocusedWindow?: boolean }) =>
    tabs.filter((t) => t.active && (q.windowId === undefined || t.windowId === q.windowId)),
  );
  const objects: Record<string, KnowledgeObject> = {
    o1: obj('o1', { mentions: ['ctxt://entity/a', 'ctxt://entity/b', 'ctxt://entity/a', 'ctxt://entity/c', 'ctxt://entity/d'] }),
    bare: obj('bare'),
  };
  const lookups = {
    page: jest.fn(async (_url: string): Promise<PageLookup> => opts.lookup ?? { url: 'u', total: 2, objectIds: ['o1', 'o2'] }),
    related: jest.fn(
      async (_url: string, _objectId: string, build: (o: KnowledgeObject) => string | null, _limit: number): Promise<RelatedLookup> => {
        if (opts.lookup?.blocked) return { blocked: opts.lookup.blocked };
        build(objects.o1);
        return { items: [obj('r1'), obj('r2')] };
      },
    ),
    // The spread: gate, probe, object check and send all in the lookup worker.
    spread: jest.fn(async (_url: string, _objectId: string, _slug: string): Promise<SpreadLookup> => {
      if (opts.lookup?.blocked) return { blocked: opts.lookup.blocked };
      if (opts.spreadBlocked) return { blocked: opts.spreadBlocked };
      return { spread: { ...(await (opts.spread ? opts.spread() : SPREAD)), historyOff: true } };
    }),
    active: jest.fn(async () => opts.lookupsOn ?? true),
  };
  const knowledge = {
    objects: { get: jest.fn(async (id: string) => objects[id] ?? Promise.reject(new Error('404'))) },
    search: jest.fn(async (_q: string, _p: { profile: null; limit: number }) => ({ items: [obj('o1'), obj('r1'), obj('r2')], total: 3 })),
  };
  const fetchImpl = jest.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => ({ status: 200 }) as Response);
  const revisit = {
    pageFor: jest.fn(
      async (_tab: { url: string; incognito?: boolean }): Promise<PagePaint | { blocked: PageBlock }> =>
        opts.paint ?? {
          request: { url: 'https://example.com/a', highlights: [hl('h1'), hl('h2', { stance: 'disagree', note: 'too strong' }), hl('h3', { stance: null })] },
          overLimit: ['h4', 'h5'],
          truncated: true,
          notOwn: ['h3'],
        },
    ),
    missingOn: jest.fn((_tabId: number, _url: string) => opts.missing ?? ['h2']),
  };
  const worker = new PageWorker({
    tabs: { query },
    lookups,
    knowledge,
    uiProbe: () => probeUi(SERVER, fetchImpl),
    revisit,
  });
  return { worker, query, lookups, knowledge, fetchImpl, revisit, spread: lookups.spread };
}

describe('page worker (sidebar this page)', () => {
  it('reads the active tab of the given window itself and looks it up', async () => {
    const w = world({
      tabs: [
        { id: 1, windowId: 1, url: 'https://example.com/a', title: 'A', active: true },
        { id: 2, windowId: 2, url: 'https://example.com/b', title: 'B', active: true },
      ],
    });
    await expect(w.worker.view({ windowId: 2 })).resolves.toMatchObject({ title: 'B', total: 2, object: { id: 'o1' } });
    expect(w.lookups.page).toHaveBeenCalledWith('https://example.com/b');
    expect(w.knowledge.objects.get).toHaveBeenCalledWith('o1');
    expect(w.knowledge.objects.get).toHaveBeenCalledTimes(1);
  });

  it('the page object a page capture would update comes first, marked keyed; only it is read', async () => {
    const w = world({ lookup: { url: 'https://example.com/a', total: 2, objectIds: ['bare', 'o1'], keyedId: 'o1' } });
    const view = await w.worker.view({ windowId: 1 });
    expect(view).toEqual({ url: 'https://example.com/a', title: 'Page A', total: 2, object: expect.objectContaining({ id: 'o1' }), keyed: true });
    expect(w.knowledge.objects.get).toHaveBeenCalledTimes(1);
    expect(w.knowledge.objects.get).toHaveBeenCalledWith('o1');
  });

  it('with no page object, the first found is shown, not marked keyed', async () => {
    const w = world({ lookup: { url: 'u', total: 2, objectIds: ['bare', 'o1'] } });
    const view = await w.worker.view({ windowId: 1 });
    expect(view).toMatchObject({ object: { id: 'bare' } });
    expect(view).not.toHaveProperty('keyed');
  });

  it('a blocked page passes the reason on and reads nothing more', async () => {
    const w = world({ lookup: { blocked: 'domain' } });
    await expect(w.worker.view({ windowId: 1 })).resolves.toEqual({ blocked: 'domain' });
    expect(w.knowledge.objects.get).not.toHaveBeenCalled();
  });

  it('a page not captured yet: its canonical URL and title, no object', async () => {
    const w = world({ lookup: { url: 'https://example.com/a', total: 0, objectIds: [] } });
    await expect(w.worker.view({})).resolves.toEqual({ url: 'https://example.com/a', title: 'Page A', total: 0 });
  });

  it('no tab in the window: no-tab, nothing looked up', async () => {
    const w = world({ tabs: [] });
    await expect(w.worker.view({ windowId: 1 })).resolves.toEqual({ blocked: 'no-tab' });
    expect(w.lookups.page).not.toHaveBeenCalled();
  });

  it('refuses a window id that is not a non-negative integer', async () => {
    const w = world();
    await expect(w.worker.view({ windowId: 'x' as never })).rejects.toThrow();
    expect(w.query).not.toHaveBeenCalled();
  });

  it('related: asks the lookup gate with the active tab\'s URL and the object, at most 10 rows', async () => {
    const w = world();
    await expect(w.worker.related({ objectId: 'o1', windowId: 1 })).resolves.toEqual({ items: [obj('r1'), obj('r2')] });
    const [url, objectId, build, limit] = w.lookups.related.mock.calls[0];
    expect([url, objectId, limit]).toEqual(['https://example.com/a', 'o1', 10]);
    expect(build(obj('o1', { mentions: ['ctxt://entity/a', 'ctxt://entity/b'] }))).toBe(
      'related=="ctxt://entity/a",related=="ctxt://entity/b"',
    );
    expect(build(obj('bare'))).toBeNull();
    expect(w.knowledge.search).not.toHaveBeenCalled();
    expect(w.knowledge.objects.get).not.toHaveBeenCalled();
  });

  it('related: the query is the object\'s top 3 distinct mentions, OR-chained', () => {
    expect(relatedQuery(['ctxt://entity/a', 'ctxt://entity/b', 'ctxt://entity/a', 'ctxt://entity/c', 'ctxt://entity/d'])).toBe(
      'related=="ctxt://entity/a",related=="ctxt://entity/b",related=="ctxt://entity/c"',
    );
    expect(relatedQuery([])).toBeNull();
  });

  it('related: a refusal from the gate passes the reason on', async () => {
    const w = world({ lookup: { blocked: 'remote-server' } });
    await expect(w.worker.related({ objectId: 'o1', windowId: 1 })).resolves.toEqual({ blocked: 'remote-server' });
    expect(w.knowledge.search).not.toHaveBeenCalled();
  });

  it('related: no tab in the window: no-tab, nothing asked', async () => {
    const w = world({ tabs: [] });
    await expect(w.worker.related({ objectId: 'o1', windowId: 1 })).resolves.toEqual({ blocked: 'no-tab' });
    expect(w.lookups.related).not.toHaveBeenCalled();
  });

  describe('private windows', () => {
    const PRIVATE: Tab = { id: 9, windowId: 5, url: 'https://example.com/secret', title: 'Secret', active: true, incognito: true };

    it('an incognito active tab: incognito, no lookup, no object read, no search', async () => {
      const w = world({ tabs: [PRIVATE] });
      await expect(w.worker.view({ windowId: 5 })).resolves.toEqual({ blocked: 'incognito' });
      await expect(w.worker.related({ objectId: 'o1', windowId: 5 })).resolves.toEqual({ blocked: 'incognito' });
      expect(w.lookups.page).not.toHaveBeenCalled();
      expect(w.lookups.related).not.toHaveBeenCalled();
      expect(w.knowledge.objects.get).not.toHaveBeenCalled();
      expect(w.knowledge.search).not.toHaveBeenCalled();
    });

    it('the last-focused-window fallback landing on a private window: incognito, nothing sent', async () => {
      const w = world({ tabs: [PRIVATE] });
      await expect(w.worker.view({})).resolves.toEqual({ blocked: 'incognito' });
      await expect(w.worker.related({ objectId: 'o1' })).resolves.toEqual({ blocked: 'incognito' });
      expect(w.query).toHaveBeenCalledWith({ active: true, lastFocusedWindow: true });
      expect(w.lookups.page).not.toHaveBeenCalled();
      expect(w.lookups.related).not.toHaveBeenCalled();
      expect(w.knowledge.objects.get).not.toHaveBeenCalled();
    });
  });

  describe('captures of the page (side panel)', () => {
    it("lists the page's highlights from the revisit read, with whose they are and what is not shown", async () => {
      const w = world();
      await expect(w.worker.captures({ windowId: 1 })).resolves.toEqual({
        items: [
          { id: 'h1', quote: 'quote h1', stance: 'agree', note: '', own: true, capturedAt: '2026-11-03T09:01:00Z' },
          { id: 'h2', quote: 'quote h2', stance: 'disagree', note: 'too strong', own: true, capturedAt: '2026-11-03T09:01:00Z' },
          { id: 'h3', quote: 'quote h3', stance: null, note: '', own: false, capturedAt: '2026-11-03T09:01:00Z' },
        ],
        missing: ['h2'],
        overLimit: 2,
        moreOnServer: true,
      });
      expect(w.revisit.pageFor).toHaveBeenCalledWith({ url: 'https://example.com/a', incognito: false });
      // Missing ids are asked for the tab and the canonical URL the read answered for.
      expect(w.revisit.missingOn).toHaveBeenCalledWith(7, 'https://example.com/a');
    });

    it.each([true, false])('more on the server (next_cursor not null) is %p as the revisit read says', async (more) => {
      const w = world({ paint: { request: { url: 'https://example.com/a', highlights: [hl('h1')] }, overLimit: [], truncated: more, notOwn: [] } });
      await expect(w.worker.captures({ windowId: 1 })).resolves.toMatchObject({ moreOnServer: more });
    });

    it('keeps only missing ids that are highlights of this page', async () => {
      const w = world({ missing: ['h1', 'elsewhere'] });
      await expect(w.worker.captures({})).resolves.toMatchObject({ missing: ['h1'] });
    });

    it('a closed gate passes the reason on', async () => {
      const w = world({ paint: { blocked: 'lookups-off' } });
      await expect(w.worker.captures({ windowId: 1 })).resolves.toEqual({ blocked: 'lookups-off' });
      expect(w.revisit.missingOn).not.toHaveBeenCalled();
    });

    it('no tab, or a private window: nothing read', async () => {
      const none = world({ tabs: [] });
      await expect(none.worker.captures({ windowId: 1 })).resolves.toEqual({ blocked: 'no-tab' });
      const priv = world({ tabs: [{ id: 9, windowId: 5, url: 'https://example.com/s', active: true, incognito: true }] });
      await expect(priv.worker.captures({ windowId: 5 })).resolves.toEqual({ blocked: 'incognito' });
      expect(none.revisit.pageFor).not.toHaveBeenCalled();
      expect(priv.revisit.pageFor).not.toHaveBeenCalled();
    });
  });

  describe('stance spread for a mention', () => {
    it("answers the spread through the lookup worker, for the window's active tab", async () => {
      const w = world();
      await expect(w.worker.stanceSpread({ windowId: 1, objectId: 'o1', slug: 'b' })).resolves.toEqual({
        total: 6,
        byStance: SPREAD.by_stance,
      });
      expect(w.lookups.spread).toHaveBeenCalledWith('https://example.com/a', 'o1', 'b');
      // Nothing about the page is read or sent outside the lookup worker.
      expect(w.lookups.page).not.toHaveBeenCalled();
      expect(w.knowledge.objects.get).not.toHaveBeenCalled();
    });

    it.each<PageBlock>(['history-recorded', 'changed', 'not-this-page', 'lookups-off'])(
      "the lookup worker's refusal (%s) is the answer",
      async (reason) => {
        const w = world({ spreadBlocked: reason });
        await expect(w.worker.stanceSpread({ objectId: 'o1', slug: 'a' })).resolves.toEqual({ blocked: reason });
      },
    );

    it('a blocked page, no tab or a private window: the reason, nothing asked', async () => {
      const blocked = world({ lookup: { blocked: 'domain' } });
      await expect(blocked.worker.stanceSpread({ objectId: 'o1', slug: 'a' })).resolves.toEqual({ blocked: 'domain' });
      const priv = world({ tabs: [{ id: 9, windowId: 5, url: 'https://example.com/s', active: true, incognito: true }] });
      await expect(priv.worker.stanceSpread({ windowId: 5, objectId: 'o1', slug: 'a' })).resolves.toEqual({ blocked: 'incognito' });
      expect(priv.lookups.page).not.toHaveBeenCalled();
      expect(priv.spread).not.toHaveBeenCalled();
    });

    it('a caller that is not the owner (403 OWNER_ONLY_FIELD): ownerOnly, so the panel hides the spread', async () => {
      const w = world({
        spread: () => Promise.reject(new Rejected(403, { error: { code: 'OWNER_ONLY_FIELD', message: 'owner only', details: { field: 'stance' } } })),
      });
      await expect(w.worker.stanceSpread({ objectId: 'o1', slug: 'a' })).resolves.toEqual({ ownerOnly: true });
      const other = world({ spread: () => Promise.reject(new Rejected(404, { error: { code: 'NOT_FOUND', message: 'no' } })) });
      await expect(other.worker.stanceSpread({ objectId: 'o1', slug: 'a' })).rejects.toBeInstanceOf(Rejected);
    });

    it('a malformed answer is refused, not shown', async () => {
      const w = world({ spread: async () => ({ total: 'x', by_stance: {} }) as unknown as EntityStanceSpread });
      await expect(w.worker.stanceSpread({ objectId: 'o1', slug: 'a' })).rejects.toThrow();
    });

    it('refuses a slug that is not a short string a search could quote', async () => {
      const w = world();
      for (const slug of ['', 'a"b', 'c\\d', 'x'.repeat(513), 7 as unknown as string]) {
        await expect(w.worker.stanceSpread({ objectId: 'o1', slug })).rejects.toThrow();
      }
      expect(w.query).not.toHaveBeenCalled();
    });
  });

  it('relatedQuery skips mentions a quote or backslash would break', () => {
    expect(relatedQuery(['a"b', 'c\\d', 'ok'])).toBe('related=="ok"');
    expect(RELATED_MENTIONS).toBe(3);
  });

  describe('dpkms UI link', () => {
    it('is the server\'s /ui/ when it answers 200, asked without cookies or token', async () => {
      const w = world();
      await expect(w.worker.uiLink()).resolves.toBe(`${SERVER}/ui/`);
      const [url, init] = w.fetchImpl.mock.calls[0];
      expect(url).toBe(`${SERVER}/ui/`);
      expect(init).toMatchObject({ credentials: 'omit', redirect: 'manual' });
      expect(JSON.stringify(init)).not.toContain('Authorization');
    });

    it('lookups off: no link, and no request to the server', async () => {
      const w = world({ lookupsOn: false });
      await expect(w.worker.uiLink()).resolves.toBeNull();
      expect(w.fetchImpl).not.toHaveBeenCalled();
    });

    it.each([302, 401, 404, 500])('is null on %s', async (status) => {
      await expect(probeUi(SERVER, async () => ({ status }) as Response)).resolves.toBeNull();
    });

    it('is null when the server cannot be reached', async () => {
      await expect(probeUi(SERVER, async () => Promise.reject(new Error('down')))).resolves.toBeNull();
    });
  });
});

describe('active tab broadcast', () => {
  function bc() {
    const broadcast = jest.fn(async () => undefined);
    const get = jest.fn(async (id: number): Promise<Tab> => ({ id, windowId: 3, url: 'https://example.com/x', title: 'X', active: true }));
    return { b: new ActiveTabBroadcaster({ bus: { broadcast }, tabs: { get } }), broadcast, get };
  }

  it('on activation broadcasts the window and tab ids only: no URL, no title', async () => {
    const { b, broadcast } = bc();
    await b.onActivated({ tabId: 5 });
    expect(broadcast).toHaveBeenCalledWith(ACTIVE_TAB_CHANGED, { tabId: 5, windowId: 3 });
  });

  it('an incognito tab: nothing broadcast, on activation or load', async () => {
    const { b, broadcast, get } = bc();
    get.mockResolvedValueOnce({ id: 5, windowId: 3, url: 'https://example.com/x', title: 'X', active: true, incognito: true });
    await b.onActivated({ tabId: 5 });
    await b.onUpdated(5, { status: 'complete' }, { id: 5, windowId: 3, url: 'https://e.test/', active: true, incognito: true });
    expect(broadcast).not.toHaveBeenCalled();
  });

  it('on load complete of an active tab only', async () => {
    const { b, broadcast } = bc();
    await b.onUpdated(5, { status: 'loading' }, { id: 5, windowId: 3, active: true });
    await b.onUpdated(5, { status: 'complete' }, { id: 5, windowId: 3, active: false });
    expect(broadcast).not.toHaveBeenCalled();
    await b.onUpdated(5, { status: 'complete' }, { id: 5, windowId: 3, url: 'https://e.test/', title: 'E', active: true });
    expect(broadcast).toHaveBeenCalledWith(ACTIVE_TAB_CHANGED, { tabId: 5, windowId: 3 });
  });
});

describe('sidepanel service (omnibox)', () => {
  it('showSearch opens the browse route through navigate()', async () => {
    const navigate = jest.fn(async () => undefined);
    await new SidepanelWorker({ navigate }).showSearch('  rust book ', { windowId: 2 });
    expect(navigate).toHaveBeenCalledWith({ kind: 'browse', q: 'rust book' }, { windowId: 2 });
  });

  it('refuses a query that is not a short string', async () => {
    const navigate = jest.fn(async () => undefined);
    const s = new SidepanelWorker({ navigate });
    await expect(s.showSearch(42 as never)).rejects.toThrow();
    await expect(s.showSearch('x'.repeat(600))).rejects.toThrow();
    expect(navigate).not.toHaveBeenCalled();
  });
});
