import { GRANTED_TIMEOUT_MS, configure, expect, grants, openPanel, test } from './fixtures';

// The note's source is the shown tab, whose URL the panel reads with the
// tabs grant (the harness opens the panel by URL: no toolbar click, no
// activeTab). Lookups stay on: saving them off gives tabs back.
test.use({ exoGrants: grants('tabs') });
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
