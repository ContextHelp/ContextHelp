import { CAPTURE_INJECTION, NO_HEADLESS_GRANT, clipPage, configure, expect, openPanel, searchBySource, test } from './fixtures';

// Scenario 1: clipping a page from the side panel stores one object for its
// URL, in the default profile.
test.fixme(
  'clip page: captured, one object for the URL in profile work',
  { annotation: [{ type: 'fixme', description: NO_HEADLESS_GRANT }, { type: 'fixme', description: CAPTURE_INJECTION }] },
  async ({ extension, server, site, page }) => {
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
  },
);
