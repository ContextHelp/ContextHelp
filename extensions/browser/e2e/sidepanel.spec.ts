import { GRANTED_TIMEOUT_MS, configure, expect, grants, openPanel, seedCapture, test } from './fixtures';

test.use({ exoGrants: grants('tabs') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

// Scenario 3: the side panel's Page tab shows the page as captured before,
// with Details listing the captured object. The object is put in over the
// API, without the page's source key, so the next capture adds one: the
// button stays Capture page.
test(
  'side panel shows the page as captured before, with its captures in Details',
  async ({ extension, server, site, page }) => {
    await seedCapture(server, site.article);
    await configure(extension, server, { lookups: true });
    await page.goto(site.article);

    const panel = await openPanel(extension, page);

    const banner = panel.getByRole('region', { name: 'Captured before' });
    await expect(banner).toContainText('Captured just now. 1 capture.');
    await expect(panel.getByRole('button', { name: 'Capture page' })).toBeVisible();
    await banner.getByRole('button', { name: 'Details' }).click();
    // Stub providers write no summary, so the object is named by its source.
    await expect(banner.getByRole('list', { name: 'Captures from this page' })).toContainText(site.article);
    await expect(banner.getByRole('button', { name: 'Hide details' })).toBeFocused();
    // No Related section under the form: Related shows only inside the open banner.
    await expect(panel.getByRole('region', { name: 'Related' })).toHaveCount(0);
  },
);
