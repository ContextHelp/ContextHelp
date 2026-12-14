import { GRANTED_TIMEOUT_MS, badgeText, configure, expect, grants, seedCapture, test } from './fixtures';

test.use({ exoGrants: grants('tabs') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

// Scenario 2: revisiting a captured page shows the badge within
// 1.5 s. The object is put in over the API, so this needs lookups only, not
// page capture.
test(
  'badge reads 1 within 1.5 s of revisiting a captured page',
  async ({ extension, server, site, page }) => {
    await seedCapture(server, site.article);
    await configure(extension, server, { lookups: true });

    await page.goto(site.other);
    await page.goto(site.article);
    // Polls from the moment the revisit has loaded; the 1.5 s budget counts from the visit.
    await expect.poll(() => badgeText(extension, site.article), { timeout: 1_500, intervals: [50] }).toBe('1');
  },
);
