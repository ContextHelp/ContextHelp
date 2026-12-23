/**
 * Recent captures in the real panel, against dpkms behind the counting
 * proxy: every status with its row actions, Today and Earlier, the empty
 * list and a search with no results, and captures held for a server that
 * is no longer the saved one.
 *
 * Failed and queued rows come from real sends: the proxy answers one
 * capture with a 4xx (refused: Failed) or drops it (unreachable: Queued).
 * With SHOTS_DIR set, each state is also written there as a PNG, light and
 * dark; nothing compares images.
 */
import path from 'node:path';
import type { Locator, Page } from '@playwright/test';
import { E2E_PROFILE, E2E_TOKEN, apiGet, startProxy, startServer, type CountingProxy, type Server } from './dpkms';
import { configure, expect, openPanel, startSite, test as base } from './fixtures';

/** Pages to capture, by path, each with its own title. */
const TITLES: Record<string, string> = {
  '/notes': 'Field notes on slow reading',
  '/chart': 'Pacing chart',
  '/week3': 'Pacing, week 3',
  '/guide': 'Slow reading, a field guide',
};
const PAGES = Object.fromEntries(
  Object.entries(TITLES).map(([p, title]) => [
    p,
    `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${title}</title></head>
<body><article><h1>${title}</h1><p>Reading slowly is a habit, not a talent. This page exists so there is something to capture.</p>
<p>A second paragraph, so readability finds an article body worth keeping.</p></article></body></html>`,
  ]),
);

/** Ten months back: a server job dated this lands in Earlier. */
const LONG_AGO = (() => {
  const d = new Date();
  d.setMonth(d.getMonth() - 10, 15);
  d.setHours(12, 0, 0, 0);
  return d.toISOString();
})();
const TIMESTAMP = /"created_at":"[^"]+"/g;

const test = base.extend<{ server: Server; origin: string; other: CountingProxy }>({
  // Server jobs listed as Recent reads them are dated ten months back.
  // eslint-disable-next-line no-empty-pattern
  server: async ({}, use) => {
    const server = await startServer({
      proxy: {
        rewriteJson: (body, p) => (p === '/api/v1/capture/recent' ? body.replace(TIMESTAMP, `"created_at":"${LONG_AGO}"`) : body),
      },
    });
    try {
      await use(server);
    } finally {
      await server.stop();
    }
  },
  // eslint-disable-next-line no-empty-pattern
  origin: async ({}, use) => {
    const { site, close } = await startSite({ pages: PAGES });
    try {
      await use(new URL(site.article).origin);
    } finally {
      await close();
    }
  },
  // A second address for the same dpkms: another server origin to switch to.
  other: async ({ server }, use) => {
    const proxy = await startProxy(server.dpkms.url);
    try {
      await use(proxy);
    } finally {
      await proxy.close();
    }
  },
  exoGrants: async ({ server, origin, other }, use) => {
    await use(['tabs', 'scripting', `${new URL(server.url).origin}/*`, `${origin}/*`, `${new URL(other.url).origin}/*`]);
  },
});

const CAPTURE_PAGE = '/api/v1/capture/page';

/** Capture the page now in `page` from the panel's Page tab; resolves once the form takes the next one. */
async function capture(panel: Page, title: string) {
  await panel.getByRole('tab', { name: 'Page' }).click();
  await expect(panel.getByRole('region', { name: 'Current page' })).toContainText(title);
  await panel.getByRole('button', { name: 'Capture page' }).click();
  // Once captured, the lookup may find the page and the same button reads Update.
  const submit = panel.getByRole('button', { name: /^(Capture page|Update)$/ });
  await expect(submit).toBeEnabled();
  await expect(submit).not.toHaveAttribute('aria-busy', 'true');
}

/** Put a page into dpkms over its API, not through the extension; resolves when its job completes. */
async function seedJob(server: Server, url: string, title: string) {
  const res = await fetch(`${server.dpkms.url}${CAPTURE_PAGE}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${E2E_TOKEN}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ url, title, content: `# ${title}\n\nReading slowly.`, profile: E2E_PROFILE }),
  });
  expect(res.status).toBe(202);
  const { job_id } = (await res.json()) as { job_id: string };
  await expect.poll(async () => (await apiGet<{ status: string }>(server, `/api/v1/jobs/${job_id}`)).status).toBe('completed');
}

async function openRecent(panel: Page) {
  await panel.getByRole('tablist', { name: 'Views' }).getByRole('tab', { name: 'Recent' }).click();
  await expect(panel.getByRole('heading', { name: 'Recent captures' })).toBeAttached();
}

/** The row titled `title` in the list named `list`. */
const rowIn = (panel: Page, list: string, title: string): Locator =>
  panel.getByRole('list', { name: list }).getByRole('listitem').filter({ hasText: title });

const statusOf = (row: Locator) => row.locator('[data-slot="badge"]');
const openAction = (row: Locator) =>
  row.getByRole('link', { name: 'Open in ctxt' }).or(row.getByRole('button', { name: 'Open in ctxt' }));

/** With SHOTS_DIR set: the panel as `name`.png in light and `name`-dark.png in dark. */
async function shots(panel: Page, name: string) {
  const dir = process.env.SHOTS_DIR;
  if (!dir) return;
  await panel.mouse.move(0, 0);
  await panel.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  // Colour transitions run out after a scheme switch before the shot.
  const still = async () => {
    const finished = () =>
      panel.evaluate(async () => {
        await document.fonts.ready;
        await Promise.all(document.getAnimations().map((a) => a.finished.catch(() => undefined)));
      });
    await finished();
    await panel.waitForTimeout(300);
    await finished();
  };
  for (const [scheme, suffix] of [['light', ''], ['dark', '-dark']] as const) {
    await panel.emulateMedia({ colorScheme: scheme });
    await still();
    await panel.screenshot({ path: path.join(dir, `${name}${suffix}.png`) });
  }
  await panel.emulateMedia({ colorScheme: 'light' });
}

test.use({ viewport: { width: 380, height: 800 } });

test('rows: Sent with Open in ctxt, Queued and Failed with their actions, in Today and Earlier', async ({
  extension,
  server,
  origin,
  page,
}) => {
  test.setTimeout(180_000);
  await configure(extension, server);
  await seedJob(server, `${origin}/guide`, TITLES['/guide']);
  await page.goto(`${origin}/notes`);
  const panel = await openPanel(extension, page);
  await panel.setViewportSize({ width: 380, height: 800 });

  await capture(panel, TITLES['/notes']);
  await expect(panel.getByRole('status').filter({ hasText: 'Captured.' })).toBeVisible();

  // Refused by the server (4xx): Failed, with its reason.
  server.proxy.intercept((m, p) =>
    m === 'POST' && p === CAPTURE_PAGE ? { status: 422, body: { error: { code: 'INVALID_REQUEST', message: 'page content is empty' } } } : undefined,
  );
  await page.goto(`${origin}/week3`);
  await capture(panel, TITLES['/week3']);

  // Unreachable: Queued, retried later.
  server.proxy.intercept((m, p) => (m === 'POST' && p === CAPTURE_PAGE ? 'drop' : undefined));
  await page.goto(`${origin}/chart`);
  await capture(panel, TITLES['/chart']);

  await openRecent(panel);
  const sent = rowIn(panel, 'Today', TITLES['/notes']);
  const failed = rowIn(panel, 'Today', TITLES['/week3']);
  const queued = rowIn(panel, 'Today', TITLES['/chart']);
  await expect(statusOf(sent)).toHaveText('Sent', { timeout: 30_000 });
  await expect(openAction(sent)).toBeVisible({ timeout: 30_000 });
  await expect(sent).toContainText('Page · just now');

  await expect(statusOf(failed)).toHaveText('Failed');
  await expect(failed).toContainText('Page · page content is empty');
  await expect(failed.getByRole('button', { name: 'Retry' })).toBeVisible();
  await expect(failed.getByRole('button', { name: 'Discard' })).toBeVisible();
  await expect(openAction(failed)).toHaveCount(0);

  await expect(statusOf(queued)).toHaveText('Queued');
  await expect(openAction(queued)).toHaveCount(0);
  await expect(queued.getByRole('button', { name: 'Retry' })).toBeVisible();
  await expect(queued.getByRole('button', { name: 'Discard' })).toBeVisible();

  // A capture this device did not send: the server's job, ten months back.
  const earlier = panel.getByRole('list', { name: 'Earlier' }).getByRole('listitem');
  await expect(earlier).toHaveCount(1);
  await expect(statusOf(earlier)).toHaveText('Sent');
  await expect(earlier).toContainText('10 months ago');

  // The status slot is one width on every row.
  const widths = await panel.locator('[data-slot="badge"]').evaluateAll((els) => els.map((e) => e.getBoundingClientRect().width));
  expect(new Set(widths).size).toBe(1);
  // And 18px tall, as the design draws it: 2px above and below an 11/14 label, no border.
  const heights = await panel.locator('[data-slot="badge"]').evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
  expect(heights).toEqual(heights.map(() => 18));

  // Every action is a named button reachable by keyboard, with its tooltip on focus.
  await failed.getByRole('button', { name: 'Retry' }).focus();
  await expect(panel.getByRole('tooltip', { name: 'Retry' })).toBeVisible();

  await shots(panel, 'Recent-captures-fixed-status-slot-open-action-on-sent-rows');

  // Discard drops the failed row.
  server.proxy.intercept(undefined);
  await failed.getByRole('button', { name: 'Discard' }).click();
  await expect(failed).toHaveCount(0);

  // Retry of the queued capture, with the server reachable again: its next try waits at least the
  // alarm floor after the last, so Retry says it was not sent yet (or, that try already due, sends
  // it); never a request ahead of its turn. The waiting try then sends it on its own.
  await queued.getByRole('button', { name: 'Retry' }).click();
  await expect(panel.getByRole('alert').filter({ hasText: 'Not sent yet' }).or(statusOf(queued).filter({ hasText: 'Sent' }))).toBeVisible();
  await expect(statusOf(queued)).toHaveText('Sent', { timeout: 75_000 });
});

test('empty, then a search with no results and Clear search', async ({ extension, server, origin, page }) => {
  await configure(extension, server);
  await page.goto(`${origin}/notes`);
  const panel = await openPanel(extension, page);
  await panel.setViewportSize({ width: 380, height: 800 });
  await openRecent(panel);
  await expect(panel.getByRole('heading', { name: 'No captures yet' })).toBeVisible();
  await expect(panel.getByText('Captures you make show up here, with their status.')).toBeVisible();
  await expect(panel.getByRole('searchbox')).toHaveCount(0);
  await shots(panel, 'Recent-empty-and-search-with-no-results--empty');

  await panel.getByRole('tablist', { name: 'Views' }).getByRole('tab', { name: 'Capture' }).click();
  await capture(panel, TITLES['/notes']);
  await openRecent(panel);
  const search = panel.getByRole('searchbox', { name: 'Search' });
  await expect(search).toHaveAttribute('placeholder', 'Search or RSQL');
  await search.fill('slow');
  await expect(panel.getByRole('listitem').filter({ hasText: TITLES['/notes'] })).toBeVisible();
  await search.fill('zzz-nothing');
  await expect(panel.getByRole('heading', { name: 'No recent captures match "zzz-nothing"' })).toBeVisible();
  await expect(panel.getByText('Only your latest captures are listed here.')).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Search the server for "zzz-nothing"' })).toBeVisible();
  await expect(panel.getByRole('list')).toHaveCount(0);
  await search.focus();
  await shots(panel, 'Recent-empty-and-search-with-no-results--no-results');

  // Keyboard: Tab from the field reaches the server search, then Clear search; it empties the field and returns focus there.
  await search.focus();
  await panel.keyboard.press('Tab');
  await expect(panel.getByRole('button', { name: 'Search the server for "zzz-nothing"' })).toBeFocused();
  await panel.keyboard.press('Tab');
  await expect(panel.getByRole('button', { name: 'Clear search' })).toBeFocused();
  await panel.keyboard.press('Enter');
  await expect(search).toHaveValue('');
  await expect(search).toBeFocused();
  await expect(panel.getByRole('listitem').filter({ hasText: TITLES['/notes'] })).toBeVisible();
});

test('captures held for the server they were made for sit in its own group after a server change', async ({
  extension,
  server,
  origin,
  other,
  page,
}) => {
  test.setTimeout(180_000);
  await configure(extension, server);
  await page.goto(`${origin}/notes`);
  const panel = await openPanel(extension, page);
  await panel.setViewportSize({ width: 380, height: 800 });

  // Two captures stay queued for the first server: it cannot be reached.
  server.proxy.intercept((m, p) => (m === 'POST' && p === CAPTURE_PAGE ? 'drop' : undefined));
  await capture(panel, TITLES['/notes']);
  await page.goto(`${origin}/chart`);
  await capture(panel, TITLES['/chart']);

  // The same dpkms under another address becomes the saved server, with one capture of its own.
  // Lookups are on already: saving again leaves them as they are.
  // Both were tried on the first server (and dropped) before the change.
  await expect.poll(() => server.proxy.attempts('POST', CAPTURE_PAGE).length).toBeGreaterThanOrEqual(2);
  await configure(extension, { ...server, url: other.url }, { lookups: false });
  const triedBefore = server.proxy.attempts('POST', CAPTURE_PAGE).length;
  await seedJob(server, `${origin}/guide`, TITLES['/guide']);

  const first = new URL(server.url).host;
  const active = new URL(other.url).host;
  const group = `Queued for ${first}`;
  // The next send attempt (on the retry alarm) finds the server changed and
  // holds them. No server event says so, so Recent is opened again until it shows.
  await expect(async () => {
    await panel.reload();
    await openRecent(panel);
    await expect(panel.getByRole('list', { name: group }).getByRole('listitem')).toHaveCount(2, { timeout: 5_000 });
  }).toPass({ timeout: 150_000, intervals: [5_000] });
  await expect(
    panel.getByText(`These captures belong to ${first}. They stay queued and send when you switch to ${first}. Nothing is sent to ${active}.`),
  ).toBeVisible();
  const held = rowIn(panel, group, TITLES['/notes']);
  await expect(statusOf(held)).toHaveText('Queued');
  await expect(held).toContainText(`sends when ${first} is active`);
  await expect(held.getByRole('button', { name: 'Discard' })).toBeVisible();
  await expect(held.getByRole('button', { name: `Send to ${active}` })).toBeVisible();
  const mine = panel.getByRole('list', { name: `Active server: ${active}` }).getByRole('listitem');
  await expect(mine).toHaveCount(1);
  await expect(statusOf(mine)).toHaveText('Sent');
  // Nothing held was sent to either server: the new one got nothing, the
  // first was not tried again after the change (attempts, dropped ones included).
  expect(other.attempts('POST', CAPTURE_PAGE)).toEqual([]);
  expect(server.proxy.attempts('POST', CAPTURE_PAGE)).toHaveLength(triedBefore);

  await shots(panel, 'Recent-captures-queued-for-a-non-active-server-Work');
});
