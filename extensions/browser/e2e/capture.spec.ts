import {
  ARTICLE_TITLE,
  GRANTED_TIMEOUT_MS,
  captureGrants,
  clipPage,
  configure,
  expect,
  openPanel,
  registeredContentScripts,
  searchBySource,
  serverGrant,
  siteGrant,
  test,
} from './fixtures';

// The worker's extension APIs, as the window test calls them through extension.evaluate.
declare const chrome: {
  windows: { create(d: { url: string; type: 'normal' | 'popup'; focused: boolean }): Promise<{ id?: number }> };
  storage: { session: { set(items: Record<string, unknown>): Promise<void> } };
};

test.use({ exoGrants: captureGrants('tabs', 'scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

// Scenario 1: clipping a page from the side panel stores one object for its
// URL, in the default profile.
test('clip page: captured, one object for the URL in profile work', async ({ extension, server, site, page }) => {
    await configure(extension, server);
    await page.goto(site.article);
    const panel = await openPanel(extension, page);

    await clipPage(panel);

    await expect
      .poll(async () => {
        const res = await searchBySource(server, site.article);
        return { total: res.total, profiles: (res.data ?? []).map((o) => o.profile_id) };
      })
      .toEqual({ total: 1, profiles: ['work'] });
    expect(server.proxy.count('POST', '/api/v1/capture/page')).toBe(1);
  });

// The content script runs on the granted site, never on the server's own
// origin (ADR-092 rules 11, 12): the registration excludes it.
test('the content script is registered for the granted site, the server origin excluded', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  await expect
    .poll(async () => (await registeredContentScripts(extension)).map(({ id, matches, excludeMatches }) => ({ id, matches, excludeMatches })))
    .toEqual([{ id: 'ctxt-content', matches: expect.arrayContaining([siteGrant(site)]), excludeMatches: [serverGrant(server)] }]);
});

// Esc in the page ends Pick element: the form says nothing went wrong and
// nothing is sent.
test('pick element: Esc in the page ends the pick without an error', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);

  await panel.getByRole('tab', { name: 'Element' }).click();
  await expect(panel.getByRole('region', { name: 'Current page' })).toContainText(ARTICLE_TITLE);
  const pick = panel.getByRole('button', { name: 'Pick element' });
  await pick.click();
  await page.bringToFront();
  // The picker's outline host is appended after the body while it is armed.
  await page.waitForFunction(() => document.documentElement.lastElementChild !== document.body);
  await page.keyboard.press('Escape');
  await page.waitForFunction(() => document.documentElement.lastElementChild === document.body);

  await expect(pick).not.toHaveAttribute('aria-busy', 'true');
  await expect(pick).toBeEnabled();
  await expect(panel.getByRole('alert')).toHaveCount(0);
  expect(server.proxy.count('POST', '/api/v1/capture/element')).toBe(0);
});

// ctxt opened as a popup window acts on the last focused normal window:
// "this page" follows focus to another normal window, and a route handed
// for the focused window is taken there. (Headless Chromium reports focus
// only for a new window, not for windows.update, so focus moves by
// opening one.)
test('in a popup window: follows the last focused normal window, takes its routes', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.other);
  const newWindow = (url: string, type: 'normal' | 'popup') =>
    extension.evaluate(
      async ([u, t]: [string, 'normal' | 'popup']) => (await chrome.windows.create({ url: u, type: t, focused: true })).id!,
      [url, type] as [string, 'normal' | 'popup'],
    );

  const opened = extension.context.waitForEvent('page', (p) => p.url().startsWith(extension.getURL('sidepanel.html')));
  await newWindow(extension.getURL('sidepanel.html'), 'popup');
  const panel = await opened;
  const shown = panel.getByRole('region', { name: 'Current page' }).first();
  // Not its own window (which holds only itself): the normal window focused before it.
  await expect(shown).toContainText('Other page');

  const article = await newWindow(site.article, 'normal');
  await expect(shown).toContainText(ARTICLE_TITLE);

  // A route handed for that window, stored as the worker's navigate() leaves
  // it (an Exo persisted value, src/routes/pending.ts).
  await extension.evaluate(
    (w: number) => chrome.storage.session.set({ 'state:sidebarRoute': { v: { path: '/recent', windowId: w } } }),
    article,
  );
  await expect(panel.getByRole('heading', { name: 'Recent captures' })).toBeVisible();
});
