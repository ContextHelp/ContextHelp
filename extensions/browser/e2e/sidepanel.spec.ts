import { ARTICLE_TITLE, NO_HEADLESS_GRANT, configure, expect, openPanel, seedCapture, test } from './fixtures';

// Scenario 3: the side panel's This page shows the captured object and a
// Related section for it. The object is put in over the API.
test.fixme(
  'side panel shows the captured object and its related section',
  { annotation: { type: 'fixme', description: NO_HEADLESS_GRANT } },
  async ({ extension, server, site, page }) => {
    await seedCapture(server, site.article);
    await configure(extension, server, { lookups: true });
    await page.goto(site.article);

    const panel = await openPanel(extension, page);

    const thisPage = panel.getByRole('region', { name: 'This page' });
    await expect(thisPage).toContainText(ARTICLE_TITLE);
    await expect(thisPage).not.toContainText('Not captured yet.');
    await expect(panel.getByRole('region', { name: 'Related' })).toBeVisible();
    expect(server.proxy.count('GET', '/api/v1/related')).toBeGreaterThanOrEqual(1);
  },
);
