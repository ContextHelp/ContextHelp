import type { Page } from '@playwright/test';
import type { Server } from './dpkms';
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
  await expect(panel.getByRole('region', { name: 'Picked element' })).toHaveCount(0);
  expect(server.proxy.count('POST', '/api/v1/capture/element')).toBe(0);
});

/** In `page`, once the picker is armed (its outline host follows the body), click `selector`. */
async function pickIn(page: Page, selector: string) {
  await page.bringToFront();
  await page.waitForFunction(() => document.documentElement.lastElementChild !== document.body);
  await page.click(selector);
  await page.waitForFunction(() => document.documentElement.lastElementChild === document.body);
}

// Picking stages the element in the Element tab; nothing is sent until
// Capture element, which sends it once with the note and tag typed after the pick.
test('pick element: staged without a send; Capture element sends it once with the note and tag', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);

  await panel.getByRole('tab', { name: 'Element' }).click();
  await expect(panel.getByRole('region', { name: 'Current page' })).toContainText(ARTICLE_TITLE);
  const clip = panel.getByRole('button', { name: 'Capture element' });
  await expect(clip).toBeDisabled();

  await panel.getByRole('button', { name: 'Pick element' }).click();
  await pickIn(page, 'article p >> nth=0');
  const picked = panel.getByRole('region', { name: 'Picked element' });
  await expect(picked).toContainText('Apples grow on trees');
  await expect(clip).toBeEnabled();
  // A pick alone sends nothing, however long the form waits.
  await panel.waitForTimeout(500);
  expect(server.proxy.count('POST', '/api/v1/capture/element')).toBe(0);

  await panel.getByRole('combobox', { name: 'Hints' }).fill('apples');
  await panel.getByRole('combobox', { name: 'Note (optional)' }).fill('why it matters');
  await clip.click();

  await expect.poll(() => server.proxy.count('POST', '/api/v1/capture/element')).toBe(1);
  const [post] = server.proxy.requests('POST', '/api/v1/capture/element');
  // Taken by the server: its strict decoder refuses any other element body.
  expect(post.status).toBe(202);
  const body = JSON.parse(post.body) as Record<string, unknown>;
  expect(body).toMatchObject({ url: site.article, note: 'why it matters', hints: ['apples'] });
  expect(body.elements).toEqual([{ selector: expect.any(String), content: expect.stringContaining('Apples grow on trees') }]);
  await expect(picked).toHaveCount(0);
  await expect(clip).toBeDisabled();
  await panel.waitForTimeout(500);
  expect(server.proxy.count('POST', '/api/v1/capture/element')).toBe(1);
});

// Pick again replaces the staged element; Clear removes it and turns
// Capture element off. Neither sends anything.
test('pick element: pick again replaces it, clear removes it, nothing sent', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);

  await panel.getByRole('tab', { name: 'Element' }).click();
  await panel.getByRole('button', { name: 'Pick element' }).click();
  await pickIn(page, 'article p >> nth=0');
  const picked = panel.getByRole('region', { name: 'Picked element' });
  await expect(picked).toContainText('Apples grow on trees');

  await panel.getByRole('button', { name: 'Pick again' }).click();
  await pickIn(page, 'article p >> nth=1');
  await expect(picked).toContainText('A second paragraph');
  await expect(picked).not.toContainText('Apples grow on trees');

  await panel.getByRole('button', { name: 'Clear' }).click();
  await expect(picked).toHaveCount(0);
  await expect(panel.getByRole('button', { name: 'Capture element' })).toBeDisabled();
  await expect(panel.getByRole('button', { name: 'Pick element' })).toBeEnabled();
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

/**
 * Capture the page in `page` from `panel` with an entity mention in Hints,
 * then check the panel still shows its views once the server has stored
 * the object: the confirmation, and Captured before with the mention in
 * Details. The server sends an object's mentions as URI records, not strings.
 */
async function clipWithMention(panel: Page, server: Server, article: string) {
  await panel.getByRole('tab', { name: 'Page' }).click();
  await panel.getByRole('combobox', { name: 'Hints' }).fill('@person.ada ');
  await clipPage(panel);
  await expect.poll(async () => (await searchBySource(server, article)).data?.length ?? 0).toBe(1);
  const banner = panel.getByRole('region', { name: 'Captured before' });
  await banner.getByRole('button', { name: 'Details' }).click();
  await expect(banner.getByRole('button', { name: '@person/ada' })).toBeVisible();
  await expect(panel.getByRole('status').filter({ hasText: 'Captured.' })).toBeVisible();
  await expect(panel.getByRole('tablist', { name: 'Views' }).getByRole('tab', { name: 'Recent' })).toBeVisible();
  await expect(panel.getByRole('alert')).toHaveCount(0);
}

// A page captured with a mention: the panel keeps its views once the
// stored object (with that mention) is read back, never a blank page.
test('clip page with a mention: the panel keeps the confirmation and shows the mention', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  await clipWithMention(panel, server, site.article);
});

// The same in ctxt's own popup window, following the normal window.
test('clip page with a mention, in a popup window: the panel keeps its views', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const opened = extension.context.waitForEvent('page', (p) => p.url().startsWith(extension.getURL('sidepanel.html')));
  await extension.evaluate(
    async (u: string) => void (await chrome.windows.create({ url: u, type: 'popup', focused: true })),
    extension.getURL('sidepanel.html'),
  );
  const panel = await opened;
  await expect(panel.getByRole('region', { name: 'Current page' }).first()).toContainText(ARTICLE_TITLE);
  await clipWithMention(panel, server, site.article);
});
