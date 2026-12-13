import { activePage } from './page';

function stubTab(url: string) {
  (globalThis as unknown as { chrome: unknown }).chrome = {
    tabs: { query: async () => [{ url, title: 'T' }] },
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
