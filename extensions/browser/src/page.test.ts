import { activePage, pageIn, watchActivePage } from './page';

function stubTab(url: string) {
  (globalThis as unknown as { chrome: unknown }).chrome = {
    tabs: { query: async () => [{ id: 7, url, title: 'T' }] },
  };
}

afterEach(() => {
  delete (globalThis as unknown as { chrome?: unknown }).chrome;
});

describe('activePage', () => {
  it('capture URL drops userinfo, keeps the raw URL for display', async () => {
    stubTab('https://u:p@a.test/doc?id=1&utm_source=x#f');
    const page = await activePage();
    expect(page.captureUrl).toBe('https://a.test/doc?id=1');
    expect(page.url).toBe('https://u:p@a.test/doc?id=1&utm_source=x#f');
  });

  it('capture URL keeps credential-shaped query pairs as posted', async () => {
    stubTab('https://a.test/dl?token=abc&sig=s');
    await expect(activePage()).resolves.toMatchObject({ captureUrl: 'https://a.test/dl?token=abc&sig=s' });
  });

  it('no capture URL for a non-http page', async () => {
    stubTab('chrome://extensions');
    await expect(activePage()).resolves.toMatchObject({ captureUrl: undefined });
  });
});

describe('activePage: the tab', () => {
  it('names the tab for a capture request', async () => {
    stubTab('https://a.test/');
    await expect(activePage()).resolves.toMatchObject({ tabId: 7 });
  });

  it('no tab id for TAB_ID_NONE (-1)', async () => {
    (globalThis as unknown as { chrome: unknown }).chrome = { tabs: { query: async () => [{ id: -1, url: 'https://a.test/' }] } };
    expect(await activePage()).not.toHaveProperty('tabId');
  });
});

describe('activePage: the window', () => {
  it("a known window: that window's active tab", async () => {
    const asked: unknown[] = [];
    (globalThis as unknown as { chrome: unknown }).chrome = {
      tabs: { query: async (q: unknown) => (asked.push(q), [{ id: 7, url: 'https://a.test/' }]) },
    };
    await activePage(4);
    await activePage();
    expect(asked).toEqual([
      { active: true, windowId: 4 },
      { active: true, currentWindow: true },
    ]);
  });
});

describe('pageIn', () => {
  function followed(first: number | undefined) {
    let id = first;
    const subs = new Set<() => void>();
    return {
      get: () => id,
      subscribe: (fn: () => void) => (subs.add(fn), () => void subs.delete(fn)),
      moveTo: (next: number) => {
        id = next;
        subs.forEach((fn) => fn());
      },
      subscribers: () => subs.size,
    };
  }

  it("reads the followed window's active tab, and calls back when the window or its tab changes", async () => {
    const asked: unknown[] = [];
    const on = { activated: new Set<() => void>(), updated: new Set<(id: number, info: object) => void>() };
    const ev = <F>(set: Set<F>) => ({ addListener: (f: F) => set.add(f), removeListener: (f: F) => set.delete(f) });
    (globalThis as unknown as { chrome: unknown }).chrome = {
      tabs: {
        query: async (q: unknown) => (asked.push(q), [{ id: 7, url: 'https://a.test/' }]),
        onActivated: ev(on.activated),
        onUpdated: ev(on.updated),
      },
    };
    const w = followed(2);
    const p = pageIn(w);
    await p.activePage();
    const seen: string[] = [];
    const off = p.watchActivePage(() => seen.push('change'));
    w.moveTo(5);
    on.activated.forEach((f) => f());
    await p.activePage();
    expect(asked).toEqual([
      { active: true, windowId: 2 },
      { active: true, windowId: 5 },
    ]);
    expect(seen).toEqual(['change', 'change']);
    off();
    expect(w.subscribers() + on.activated.size + on.updated.size).toBe(0);
  });
});

describe('watchActivePage', () => {
  it('fires on tab activation and on a URL or title change, until unsubscribed', () => {
    const on = { activated: new Set<() => void>(), updated: new Set<(id: number, info: object) => void>() };
    const ev = <F>(set: Set<F>) => ({ addListener: (f: F) => set.add(f), removeListener: (f: F) => set.delete(f) });
    (globalThis as unknown as { chrome: unknown }).chrome = { tabs: { onActivated: ev(on.activated), onUpdated: ev(on.updated) } };
    const seen: string[] = [];
    const off = watchActivePage(() => seen.push('change'));
    on.activated.forEach((f) => f());
    on.updated.forEach((f) => f(1, { status: 'loading' }));
    on.updated.forEach((f) => f(1, { title: 'New' }));
    expect(seen).toEqual(['change', 'change']);
    off();
    expect(on.activated.size + on.updated.size).toBe(0);
  });
});
