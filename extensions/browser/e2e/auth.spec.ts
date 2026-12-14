import { NO_HEADLESS_GRANT, configure, expect, openPanel, test } from './fixtures';

// Scenario 5: a wrong token puts the side panel in its unauthorized state,
// and the refused capture is not retried: exactly one POST, answered 401.
test.fixme(
  'wrong token: unauthorized state, one refused POST, no retry',
  { annotation: { type: 'fixme', description: NO_HEADLESS_GRANT } },
  async ({ extension, server, site, page }) => {
    await configure(extension, server, { token: 'wrong-token', lookups: false });
    await page.goto(site.article);
    const panel = await openPanel(extension, page);

    await expect(panel.getByText('The server rejected the API token.')).toBeVisible();

    // A note needs no page capture, so the refusal is the server's alone.
    await panel.getByRole('tab', { name: 'Note' }).click();
    await panel.getByRole('textbox', { name: 'Text', exact: true }).fill('refused');
    await panel.getByRole('button', { name: 'Send to inbox' }).click();
    await expect.poll(() => server.proxy.requests('POST', '/api/v1/inbox').map((r) => r.status)).toEqual([401]);

    // Parked until the token changes: still one after the retry window.
    await page.waitForTimeout(5_000);
    expect(server.proxy.requests('POST', '/api/v1/inbox').map((r) => r.status)).toEqual([401]);
  },
);
