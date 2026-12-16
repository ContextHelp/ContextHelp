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
