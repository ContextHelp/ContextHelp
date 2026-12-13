import { activePage, watchActivePage } from './page';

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
