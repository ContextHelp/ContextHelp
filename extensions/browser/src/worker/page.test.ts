import type { KnowledgeObject } from '../api/types';
import { ACTIVE_TAB_CHANGED } from '../services/page';
import type { PageLookup } from './lookup';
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
}

function world(opts: { tabs?: Tab[]; lookup?: PageLookup } = {}) {
  const tabs = opts.tabs ?? [{ id: 7, windowId: 1, url: 'https://example.com/a', title: 'Page A', active: true }];
  const query = jest.fn(async (q: { active: true; windowId?: number; lastFocusedWindow?: boolean }) =>
    tabs.filter((t) => t.active && (q.windowId === undefined || t.windowId === q.windowId)),
  );
  const lookups = {
    page: jest.fn(async (_url: string): Promise<PageLookup> => opts.lookup ?? { url: 'u', total: 2, objectIds: ['o1', 'o2'] }),
  };
  const objects: Record<string, KnowledgeObject> = {
    o1: obj('o1', { mentions: ['ctxt://entity/a', 'ctxt://entity/b', 'ctxt://entity/a', 'ctxt://entity/c', 'ctxt://entity/d'] }),
    bare: obj('bare'),
  };
  const knowledge = {
    objects: { get: jest.fn(async (id: string) => objects[id] ?? Promise.reject(new Error('404'))) },
    search: jest.fn(async (_q: string, _p: { profile: null; limit: number }) => ({ items: [obj('o1'), obj('r1'), obj('r2')], total: 3 })),
  };
  const fetchImpl = jest.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => ({ status: 200 }) as Response);
  const worker = new PageWorker({
    tabs: { query },
    lookups,
    knowledge,
    uiProbe: () => probeUi(SERVER, fetchImpl),
  });
  return { worker, query, lookups, knowledge, fetchImpl };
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

  it('a blocked page passes the reason on and reads nothing more', async () => {
    const w = world({ lookup: { blocked: 'domain' } });
    await expect(w.worker.view({ windowId: 1 })).resolves.toEqual({ blocked: 'domain' });
    expect(w.knowledge.objects.get).not.toHaveBeenCalled();
  });

  it('a page not captured yet: title and no object', async () => {
    const w = world({ lookup: { url: 'u', total: 0, objectIds: [] } });
    await expect(w.worker.view({})).resolves.toEqual({ title: 'Page A', total: 0 });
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

  it('related: the object\'s top 3 distinct mentions, OR-chained, the object itself left out', async () => {
    const w = world();
    await expect(w.worker.related({ objectId: 'o1' })).resolves.toEqual({ items: [obj('r1'), obj('r2')] });
    expect(w.knowledge.search.mock.calls[0][0]).toBe(
      'related=="ctxt://entity/a",related=="ctxt://entity/b",related=="ctxt://entity/c"',
    );
  });

  it('related: an object with no mentions searches nothing', async () => {
    const w = world();
    await expect(w.worker.related({ objectId: 'bare' })).resolves.toEqual({ items: [] });
    expect(w.knowledge.search).not.toHaveBeenCalled();
  });

  it('related reads nothing about the tab: no tab query, no lookup', async () => {
    const w = world();
    await w.worker.related({ objectId: 'o1' });
    expect(w.query).not.toHaveBeenCalled();
    expect(w.lookups.page).not.toHaveBeenCalled();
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
    const get = jest.fn(async (id: number) => ({ id, windowId: 3, url: 'https://example.com/x', title: 'X', active: true }));
    return { b: new ActiveTabBroadcaster({ bus: { broadcast }, tabs: { get } }), broadcast };
  }

  it('on activation broadcasts the tab', async () => {
    const { b, broadcast } = bc();
    await b.onActivated({ tabId: 5 });
    expect(broadcast).toHaveBeenCalledWith(ACTIVE_TAB_CHANGED, { tabId: 5, windowId: 3, url: 'https://example.com/x', title: 'X' });
  });

  it('on load complete of an active tab only', async () => {
    const { b, broadcast } = bc();
    await b.onUpdated(5, { status: 'loading' }, { id: 5, windowId: 3, active: true });
    await b.onUpdated(5, { status: 'complete' }, { id: 5, windowId: 3, active: false });
    expect(broadcast).not.toHaveBeenCalled();
    await b.onUpdated(5, { status: 'complete' }, { id: 5, windowId: 3, url: 'https://e.test/', title: 'E', active: true });
    expect(broadcast).toHaveBeenCalledWith(ACTIVE_TAB_CHANGED, { tabId: 5, windowId: 3, url: 'https://e.test/', title: 'E' });
  });

  it('a withheld URL goes as empty', async () => {
    const { b, broadcast } = bc();
    await b.onUpdated(5, { status: 'complete' }, { id: 5, windowId: 3, active: true });
    expect(broadcast).toHaveBeenCalledWith(ACTIVE_TAB_CHANGED, { tabId: 5, windowId: 3, url: '', title: '' });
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
