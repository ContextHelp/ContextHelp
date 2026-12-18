import { BADGE_COUNT, BADGE_ERROR, BADGE_OFF, BADGE_QUEUED } from '../src/ui/badge-colors';
import { BADGE_TITLE, LOOKUPS_OFF_TEXT } from '../src/badge/state';
import {
  GRANTED_TIMEOUT_MS,
  badgeState,
  badgeText,
  captureGrants,
  clipPage,
  configure,
  expect,
  openPanel,
  seedCapture,
  test,
} from './fixtures';

test.use({ exoGrants: captureGrants('tabs', 'scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

// Revisiting a captured page shows the badge within 1.5 s. The object is
// put in over the API, so this needs lookups only, not page capture.
test('badge reads 1 within 1.5 s of revisiting a captured page, green, "Captured 1 time"', async ({
  extension,
  server,
  site,
  page,
}) => {
  await seedCapture(server, site.article);
  await configure(extension, server, { lookups: true });

  await page.goto(site.other);
  await page.goto(site.article);
  // Polls from the moment the revisit has loaded; the 1.5 s budget counts from the visit.
  await expect.poll(() => badgeText(extension, site.article), { timeout: 1_500, intervals: [50] }).toBe('1');
  expect(await badgeState(extension, site.article)).toEqual({
    text: '1',
    background: BADGE_COUNT.background,
    title: 'Captured 1 time',
  });
});

test('lookups off: the grey dash, never a count', async ({ extension, server, site, page }) => {
  await seedCapture(server, site.article);
  await configure(extension, server, { lookups: false });
  await page.goto(site.article);
  await expect
    .poll(() => badgeState(extension, site.article))
    .toEqual({ text: LOOKUPS_OFF_TEXT, background: BADGE_OFF.background, title: BADGE_TITLE });
});

test('a page captured here is counted once its job settles, without a reload', async ({
  extension,
  server,
  site,
  page,
}) => {
  await configure(extension, server, { lookups: true });
  await page.goto(site.article);
  await expect.poll(() => badgeText(extension, site.article)).toBe('');
  const panel = await openPanel(extension, page);
  await clipPage(panel);
  await expect.poll(() => badgeState(extension, site.article), { timeout: 30_000 }).toEqual({
    text: '1',
    background: BADGE_COUNT.background,
    title: 'Captured 1 time',
  });
});

test('queued while the server is down: amber count over the page count', async ({ extension, server, site, page }) => {
  await seedCapture(server, site.article);
  await configure(extension, server, { lookups: true });
  await page.goto(site.article);
  await expect.poll(() => badgeText(extension, site.article)).toBe('1');
  const panel = await openPanel(extension, page);

  await server.dpkms.stop();
  await panel.getByRole('tab', { name: 'Page' }).click();
  await panel.getByRole('button', { name: 'Capture page' }).click();
  await expect
    .poll(() => badgeState(extension, site.article))
    .toEqual({ text: '1', background: BADGE_QUEUED.background, title: '1 capture queued' });
});

test('a rejected token: red "!"', async ({ extension, server, site, page }) => {
  await configure(extension, server, { token: 'wrong-token', lookups: true });
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  await panel.getByRole('tab', { name: 'Page' }).click();
  await panel.getByRole('button', { name: 'Capture page' }).click();
  await expect
    .poll(() => badgeState(extension, site.article))
    .toEqual({ text: '!', background: BADGE_ERROR.background, title: BADGE_TITLE });
});
