/**
 * Screenshots of the extension UI for the README, written as PNGs to
 * docs/screenshots/ (SHOTS_DIR overrides). Run with `make
 * screenshots-browser-ext`, which uses playwright.screenshots.config.ts.
 * The e2e config matches *.spec.ts only, so `pnpm e2e` and CI never run
 * this file, and nothing here compares images.
 *
 * Same harness as the e2e suite: the built extension in Chromium, a dpkms
 * with its own temp config, store and HOME behind the proxy. What keeps a
 * rerun's images the same: fixed ports (the page and server URLs shown),
 * fixed fixture pages and seed data, server timestamps rewritten by the
 * proxy to one fixed time, focus and pointer moved off the UI and
 * transitions run out before each shot, a fixed colour profile and raster.
 *
 * Not shown, because the browser draws them, not the extension: the
 * toolbar badge and the browser's own permission prompt.
 */
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import type { Locator, Page } from '@playwright/test';
import { E2E_TOKEN, apiGet, apiPost, startServer, type Server } from './dpkms';
import { configure, expect, openPanel, startSite, test as base, type Site } from './fixtures';
import { settingsPage, settingsRoot } from './settings';

const here = path.dirname(fileURLToPath(import.meta.url));
const OUT = process.env.SHOTS_DIR ?? path.join(here, '..', 'docs', 'screenshots');

/** Fixed so the URLs in the images stay the same; the run fails if either is taken. */
const SITE_PORT = 47610;
const PROXY_PORT = 47611;
/** Page and options pages. */
const VIEWPORT = { width: 1280, height: 800 };
/** The side panel, at about the width Chrome opens it with. */
const PANEL = { width: 360, height: 800 };
/** Every server timestamp the UI gets reads this. */
const FIXED_TIME = '2026-03-14T09:30:00Z';
const TIMESTAMP = /"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})"/g;

const PROFILES = [
  { slug: 'research', description: 'Papers and long reads' },
  { slug: 'reading', description: 'Books and essays' },
  { slug: 'design', description: 'Type, layout and colour' },
];
const PROFILE = 'research';
const MENTION = '@topic.slow-reading';

const TITLE = 'Field notes on slow reading';
const PAGES: Record<string, string> = {
  '/article': `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${TITLE}</title>
<style>body{font:17px/1.6 Georgia,serif;max-width:40rem;margin:3rem auto;padding:0 1rem;color:#222;background:#fff}
@media (prefers-color-scheme: dark){body{color:#ddd;background:#1b1b1b}}
figure{margin:2rem 0;padding:1rem;border:1px solid #bbb}</style></head>
<body><article><h1>${TITLE}</h1>
<p>Reading slowly is a habit, not a talent. These notes collect what changes when a long essay gets a second pass with a pencil in hand.</p>
<p>The first pass finds the argument; the second finds the joints, where one paragraph leans on the one before it.</p>
<figure><figcaption>Passes per essay</figcaption><p>One pass: the gist. Two passes: the structure. Three: the sentences.</p></figure>
<p>Margins fill with questions more often than answers. That is the point: a question is a note you can come back to.</p>
</article></body></html>`,
  '/other': `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Reading list</title></head>
<body><p>A short reading list.</p></body></html>`,
};

const THEMES = [
  { scheme: 'light', suffix: '' },
  { scheme: 'dark', suffix: '-dark' },
] as const;

const test = base.extend<{ server: Server; site: Site }>({
  // eslint-disable-next-line no-empty-pattern
  server: async ({}, use) => {
    const server = await startServer({
      profiles: PROFILES,
      proxy: { port: PROXY_PORT, rewriteJson: (body) => body.replace(TIMESTAMP, `"${FIXED_TIME}"`) },
    });
    try {
      await use(server);
    } finally {
      await server.stop();
    }
  },
  // eslint-disable-next-line no-empty-pattern
  site: async ({}, use) => {
    const { site, close } = await startSite({ pages: PAGES, port: SITE_PORT, host: 'localhost' });
    try {
      await use(site);
    } finally {
      await close();
    }
  },
});

test.use({
  // The grants a user gives on the way: the server on Save, tabs for
  // lookups, scripting and the site on the first clip.
  exoGrants: async ({ server, site }, use) => {
    await use(['tabs', 'scripting', `${new URL(server.url).origin}/*`, `${new URL(site.article).origin}/*`]);
  },
  // A fixed colour profile and whole-tile raster: without them a few
  // anti-aliased pixels differ from one run to the next.
  exoLaunchArgs: ['--force-color-profile=srgb', '--disable-partial-raster'],
});
test.describe.configure({ timeout: 180_000 });

/** Fonts loaded and transitions run out, twice over a few frames for what they repaint. */
async function still(page: Page): Promise<void> {
  const finished = () =>
    page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.all(document.getAnimations().map((a) => a.finished.catch(() => undefined)));
    });
  await finished();
  await page.waitForTimeout(300);
  await finished();
}

/** Focus and pointer off the UI, then still: what makes two runs draw the same pixels. */
async function settle(page: Page): Promise<void> {
  await page.mouse.move(0, 0);
  await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  await still(page);
}

async function shot(page: Page, name: string): Promise<void> {
  mkdirSync(OUT, { recursive: true });
  await page.screenshot({ path: path.join(OUT, `${name}.png`), animations: 'disabled', caret: 'hide' });
}

/**
 * Resolves once the extension has drawn its layer on `page`: the card and
 * the picker sit in a closed shadow root on a host appended after <body>,
 * so only the host can be seen from here. Then a pause for the first paint.
 */
async function layerShown(page: Page): Promise<void> {
  await page.waitForFunction(() => document.documentElement.lastElementChild !== document.body);
  await page.waitForTimeout(1_000);
}

/** `target` and a margin around it, clipped from the viewport. */
async function shotOf(page: Page, target: Locator, name: string, margin = 16): Promise<void> {
  const box = await target.boundingBox();
  if (!box) throw new Error(`${name}: not on screen`);
  mkdirSync(OUT, { recursive: true });
  await page.screenshot({
    path: path.join(OUT, `${name}.png`),
    animations: 'disabled',
    caret: 'hide',
    clip: { x: box.x - margin, y: box.y - margin, width: box.width + 2 * margin, height: box.height + 2 * margin },
  });
}

/** A page capture put into dpkms over its API; resolves once its job is done. */
async function seed(
  server: Server,
  body: { url: string; title: string; content: string; hints: string[]; mentions?: string[] },
): Promise<void> {
  const res = await fetch(`${server.dpkms.url}/api/v1/capture/page`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${E2E_TOKEN}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ profile: PROFILE, ...body }),
  });
  expect(res.status).toBe(202);
  const { job_id } = (await res.json()) as { job_id: string };
  await expect
    .poll(async () => (await apiGet<{ status: string }>(server, `/api/v1/jobs/${job_id}`)).status)
    .toBe('completed');
}

/** The side panel next to `page`, at panel size, showing `title`; `page` stays the active tab. */
async function panelFor(extension: Parameters<typeof openPanel>[0], page: Page, title = TITLE): Promise<Page> {
  await page.setViewportSize(VIEWPORT);
  const panel = await openPanel(extension, page);
  await panel.setViewportSize(PANEL);
  await expect(panel.getByRole('region', { name: 'Current page' }).first()).toContainText(title);
  return panel;
}

test('side panel: capture form per kind, captured before and related, profile switcher', async ({
  extension,
  server,
  site,
  page,
}) => {
  // The page itself was captured once; another page shares a mention with
  // what the hints will name. Mentions stay off the page's own object: the
  // panel cannot show that object's mentions yet.
  await seed(server, {
    url: site.article,
    title: TITLE,
    content: `# ${TITLE}\n\nReading slowly is a habit, not a talent.`,
    hints: ['reading', 'research'],
  });
  await seed(server, {
    url: 'https://example.com/essays/margins',
    title: 'Writing in the margins',
    content: '# Writing in the margins\n\nA question is a note you can come back to.',
    hints: ['reading'],
    mentions: [MENTION],
  });
  await configure(extension, server, { lookups: true, profile: PROFILE });
  await page.goto(site.article);
  const panel = await panelFor(extension, page);
  await expect(panel.getByRole('region', { name: 'Captured before' })).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Add #reading' })).toBeVisible();

  const hints = panel.getByRole('combobox', { name: 'Hints' });
  for (const { scheme, suffix } of THEMES) {
    await panel.emulateMedia({ colorScheme: scheme });
    await panel.evaluate(() => window.scrollTo(0, 0));
    for (const tab of ['Page', 'Selection', 'Element']) {
      await panel.getByRole('tab', { name: tab }).click();
      await settle(panel);
      await shot(panel, `capture-${tab.toLowerCase()}${suffix}`);
    }

    await panel.getByRole('tab', { name: 'Page' }).click();
    await hints.fill(`${MENTION} `);
    await hints.press('Escape');
    await expect(panel.getByText('shared mention')).toBeVisible();
    await expect(panel.getByText('same page')).toBeVisible();
    await panel.getByRole('region', { name: 'Captured before' }).evaluate((e) => e.scrollIntoView({ block: 'start' }));
    await settle(panel);
    await shot(panel, `seen-before-related${suffix}`);
    await hints.fill('');
    await settle(panel);

    await panel.evaluate(() => window.scrollTo(0, 0));
    await panel.getByRole('button', { name: new RegExp(PROFILE) }).first().click();
    const menu = panel.getByRole('menu');
    await expect(menu).toContainText('design');
    await panel.mouse.move(0, PANEL.height - 1);
    await still(panel);
    await shot(panel, `profile-switcher${suffix}`);
    await panel.keyboard.press('Escape');
    await expect(menu).toBeHidden();
  }

  const options = await extension.openOptions();
  await options.setViewportSize(VIEWPORT);
  await settingsPage(options, 'Servers');
  await expect(options.getByText('An API token is saved.', { exact: false })).toBeVisible();
  const serverField = options.getByLabel('Server URL').locator('xpath=..');
  for (const { scheme, suffix } of THEMES) {
    await options.emulateMedia({ colorScheme: scheme });
    await options.evaluate(() => window.scrollTo(0, 0));
    await settle(options);
    await shot(options, `options${suffix}`);
    await shotOf(options, serverField, `site-access-allowed${suffix}`);
  }
});

test('options page and site access on first run', async ({ extension }) => {
  const options = await extension.openOptions();
  await options.setViewportSize(VIEWPORT);
  await settingsPage(options, 'Servers');
  await expect(options.getByText('Access is requested when you save.', { exact: false })).toBeVisible();
  const serverField = options.getByLabel('Server URL').locator('xpath=..');
  for (const { scheme, suffix } of THEMES) {
    await options.emulateMedia({ colorScheme: scheme });
    await settle(options);
    await shot(options, `options-first-run${suffix}`);
    await shotOf(options, serverField, `site-access${suffix}`);
  }
});

test('settings: the root, Defaults with the pipeline list open, Open ctxt in, Privacy', async ({ extension, server }) => {
  // A fresh server has no pipelines of its own: two for the list.
  for (const name of ['notes', 'research-digest']) {
    await apiPost(server, '/api/v1/pipelines', { name, description: name, steps: JSON.stringify([{ name: 'textcleaner' }]) });
  }
  await configure(extension, server, { lookups: true, profile: PROFILE });
  const options = await extension.openOptions();
  await options.setViewportSize(PANEL);
  // fullPage resizes the viewport, which closes an open list: a shot with one open stays at the panel's size.
  const page = async (name: Parameters<typeof settingsPage>[1], shotName: string, before?: () => Promise<void>, fullPage = true) => {
    await settingsPage(options, name);
    await before?.();
    await settle(options);
    mkdirSync(OUT, { recursive: true });
    await options.screenshot({ path: path.join(OUT, `${shotName}.png`), animations: 'disabled', caret: 'hide', fullPage });
  };
  for (const { scheme, suffix } of THEMES) {
    await options.emulateMedia({ colorScheme: scheme });
    await settle(options);
    await shot(options, `settings-root${suffix}`);
  }
  await options.emulateMedia({ colorScheme: 'light' });
  await page('Defaults', 'settings-defaults', async () => {
    const pipeline = options.getByRole('combobox', { name: 'Pipeline', exact: true });
    await expect(pipeline).not.toHaveAttribute('aria-busy', 'true');
    await pipeline.click();
    await expect(options.getByRole('listbox')).toBeVisible();
  }, false);
  await options.keyboard.press('Escape');
  await expect(options.getByRole('listbox')).toHaveCount(0);
  await options.screenshot({ path: path.join(OUT, 'settings-defaults-full.png'), animations: 'disabled', caret: 'hide', fullPage: true });
  await settingsRoot(options);
  await page('Open ctxt in', 'settings-open-in');
  await settingsRoot(options);
  await page('Privacy', 'settings-privacy');
  await shotOf(options, options.getByRole('switch', { name: 'Review queued captures after a server change' }).locator('xpath=../..'), 'settings-review-on');
});

test('in-page card and element picker on a page', async ({ extension, server, site, page }) => {
  await configure(extension, server, { lookups: true, profile: PROFILE });
  await page.goto(site.other);
  const panel = await panelFor(extension, page, 'Reading list');

  /**
   * A new tab on the article in `scheme`, active, so the panel acts on it:
   * the Page tab names it (Selection and Element show no page summary),
   * then the panel goes back to `kind`.
   */
  async function articleTab(scheme: 'light' | 'dark', kind: 'Selection' | 'Element'): Promise<Page> {
    const tab = await extension.context.newPage();
    await tab.setViewportSize(VIEWPORT);
    await tab.emulateMedia({ colorScheme: scheme });
    await tab.goto(site.article);
    await tab.bringToFront();
    await panel.getByRole('tab', { name: 'Page' }).click();
    await expect(panel.getByRole('region', { name: 'Current page' }).first()).toContainText(TITLE);
    await panel.getByRole('tab', { name: kind }).click();
    return tab;
  }

  // Selection: the panel holds no page preview, so only the card is drawn.
  await panel.getByRole('tab', { name: 'Selection' }).click();
  for (const { scheme, suffix } of THEMES) {
    const tab = await articleTab(scheme, 'Selection');
    const para = (await tab.locator('p').first().boundingBox())!;
    await tab.mouse.move(para.x + 1, para.y + 6);
    await tab.mouse.down();
    await tab.mouse.move(para.x + para.width - 40, para.y + 20, { steps: 10 });
    await tab.mouse.up();
    await layerShown(tab);
    await tab.mouse.move(VIEWPORT.width - 1, VIEWPORT.height - 1);
    await still(tab);
    await shot(tab, `in-page-card${suffix}`);
    await tab.close();
  }

  await panel.getByRole('tab', { name: 'Element' }).click();
  for (const { scheme, suffix } of THEMES) {
    const tab = await articleTab(scheme, 'Element');
    await panel.getByRole('button', { name: 'Pick an element' }).click();
    await tab.bringToFront();
    const figure = (await tab.locator('figure').boundingBox())!;
    // Hover the figure's own padding, so the outline is the figure's.
    await tab.mouse.move(figure.x + 6, figure.y + figure.height / 2, { steps: 5 });
    await tab.mouse.move(figure.x + 5, figure.y + figure.height / 2);
    await layerShown(tab);
    await shot(tab, `element-picker${suffix}`);
    await tab.close();
  }
});

test('offline: queued capture and the connection state', async ({ extension, server, site, page }) => {
  await configure(extension, server, { lookups: true, profile: PROFILE });
  await page.goto(site.article);
  const panel = await panelFor(extension, page);

  await server.dpkms.stop();
  await panel.getByRole('tab', { name: 'Page' }).click();
  await panel.getByRole('button', { name: 'Capture page' }).click();
  // Queued for retry while unreachable: the form takes the next capture.
  await expect(panel.getByRole('button', { name: 'Capture page' })).toBeEnabled();
  await expect(panel.getByRole('button', { name: 'Capture page' })).not.toHaveAttribute('aria-busy', 'true');
  // Reopened, the panel tests the connection at once.
  await panel.reload();
  await expect(panel.getByText('Cannot reach the server.')).toBeVisible({ timeout: 45_000 });
  await panel.getByRole('tab', { name: 'Recent' }).click();
  await expect(panel.getByText('Queued', { exact: true })).toBeVisible();
  // Settled: the profile list and the recent list have given up on the server.
  await expect(panel.getByRole('status', { name: 'Loading' })).toHaveCount(0, { timeout: 60_000 });
  await expect(panel.getByText('Check the URL in the extension options', { exact: false })).toBeVisible({
    timeout: 60_000,
  });
  for (const { scheme, suffix } of THEMES) {
    await panel.emulateMedia({ colorScheme: scheme });
    await settle(panel);
    await shot(panel, `offline-outbox${suffix}`);
  }
});
