import { GRANTED_TIMEOUT_MS, configure, expect, grants, openPanel, seedCapture, test } from './fixtures';

test.use({ exoGrants: grants('tabs') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

// Scenario 3: the side panel's This page shows the captured object and a
// Related section for it. The object is put in over the API.
test(
  'side panel shows the captured object and its related section',
  async ({ extension, server, site, page }) => {
    const id = await seedCapture(server, site.article);
    await configure(extension, server, { lookups: true });
    await page.goto(site.article);

    const panel = await openPanel(extension, page);

    // Stub providers write no summary, so the object is named by its source.
    const thisPage = panel.getByRole('region', { name: 'This page' });
    await expect(thisPage).toContainText(site.article);
    await expect(thisPage).toContainText('Profile: work');
    await expect(thisPage).not.toContainText('Not captured yet.');
    // Two regions are named Related: the capture form's (FR-19) and, after
    // This page, the page's own (FR-11).
    const related = panel.getByRole('region', { name: 'Related' });
    await expect(related).toHaveCount(2);
    // The page's Related reads the object and searches by its mentions;
    // stub providers extract none, so there is nothing to search for.
    await expect(related.nth(1)).toContainText('Nothing related yet.');
    expect(server.proxy.count('GET', `/api/v1/objects/${id}`)).toBeGreaterThanOrEqual(1);
  },
);
