import { NO_HEADLESS_GRANT, badgeText, configure, expect, seedCapture, test } from './fixtures';

// Scenario 2 (NFR-5): revisiting a captured page shows the badge within
// 1.5 s. The object is put in over the API, so this needs lookups only, not
// page capture.
test.fixme(
  'badge reads 1 within 1.5 s of revisiting a captured page',
  { annotation: { type: 'fixme', description: NO_HEADLESS_GRANT } },
  async ({ extension, server, site, page }) => {
    await seedCapture(server, site.article);
    await configure(extension, server, { lookups: true });

    await page.goto(site.other);
    await page.goto(site.article);
    // Polls from the moment the revisit has loaded; NFR-5 counts from the visit.
    await expect.poll(() => badgeText(extension, site.article), { timeout: 1_500, intervals: [50] }).toBe('1');
  },
);
