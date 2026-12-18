import { GRANTED_TIMEOUT_MS, captureGrants, configure, expect, openPanel, test } from './fixtures';

// The capture reads the shown tab, whose URL the panel reads with the
// tabs grant (the harness opens the panel by URL: no toolbar click, no
// activeTab), and its content with scripting. Lookups stay on: saving
// them off gives tabs back.
test.use({ exoGrants: captureGrants('tabs', 'scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

// Scenario 5: a wrong token puts the side panel in its unauthorized state,
// and the refused capture is not retried: exactly one POST, answered 401.
test(
  'wrong token: unauthorized state, one refused POST, no retry',
  async ({ extension, server, site, page }) => {
    await configure(extension, server, { token: 'wrong-token', lookups: true });
    await page.goto(site.article);
    const panel = await openPanel(extension, page);

    await expect(panel.getByText('The server rejected the API token.')).toBeVisible();

    await panel.getByRole('tab', { name: 'Page' }).click();
    await panel.getByRole('button', { name: 'Capture page' }).click();
    await expect.poll(() => server.proxy.requests('POST', '/api/v1/capture/page').map((r) => r.status)).toEqual([401]);

    // Parked until the token changes: still one after the retry window.
    await page.waitForTimeout(5_000);
    expect(server.proxy.requests('POST', '/api/v1/capture/page').map((r) => r.status)).toEqual([401]);
  },
);
