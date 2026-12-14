import { CAPTURE_INJECTION, NO_HEADLESS_GRANT, configure, expect, openPanel, searchBySource, test } from './fixtures';

// Scenario 4: a page clipped while dpkms is down is delivered once dpkms is
// back, exactly once (the proxy counts only requests dpkms answered).
test.fixme(
  'offline clip is delivered once when the server returns',
  { annotation: [{ type: 'fixme', description: NO_HEADLESS_GRANT }, { type: 'fixme', description: CAPTURE_INJECTION }] },
  async ({ extension, server, site, page }) => {
    test.setTimeout(120_000);
    await configure(extension, server);
    await page.goto(site.article);
    const panel = await openPanel(extension, page);

    await server.dpkms.stop();
    await panel.getByRole('tab', { name: 'Page' }).click();
    await panel.getByRole('button', { name: 'Clip page' }).click();
    // Queued for retry while unreachable, never answered.
    await expect(panel.getByRole('button', { name: 'Clip page' })).toBeEnabled();
    expect(server.proxy.count('POST', '/api/v1/capture/page')).toBe(0);

    await server.dpkms.start();
    // The retry runs on an alarm; allow its period.
    await expect
      .poll(() => server.proxy.count('POST', '/api/v1/capture/page'), { timeout: 90_000 })
      .toBe(1);
    await expect.poll(async () => (await searchBySource(server, site.article)).total).toBe(1);
    expect(server.proxy.count('POST', '/api/v1/capture/page')).toBe(1);
  },
);
