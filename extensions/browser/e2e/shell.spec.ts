import { createServer, type Server as NetServer, type Socket } from 'node:net';
import type { Locator, Page } from '@playwright/test';
import { startServer, type Server } from './dpkms';
import type { ExtensionFixture } from '@exo/e2e';
import { GRANTED_TIMEOUT_MS, configure, expect, openPanel, serverGrant, siteGrant, test as base } from './fixtures';
import { savePage, settingsPage } from './settings';

// The panel shell as the built extension draws it: the header (mark, the
// server pill, the settings gear), the Capture / Recent nav and, on
// Capture, the footer with "Saving to server › profile" and the primary
// action. One test per state the pill can show today, light and dark; a
// screenshot of each goes to the test's output directory, named after the
// designed state it shows.

/** The width the panel is designed at; tall enough for the footer to sit apart from the form. */
const PANEL = { width: 380, height: 800 };
const THEMES = ['light', 'dark'] as const;

const box = async (l: Locator) => (await l.boundingBox())!;

/** A TCP server that takes connections and never answers: a server that is slow to reply. */
async function startSilent(): Promise<{ url: string; close(): Promise<void> }> {
  const sockets = new Set<Socket>();
  const srv: NetServer = createServer((s) => {
    sockets.add(s);
    s.on('close', () => sockets.delete(s));
  });
  await new Promise<void>((r) => srv.listen(0, '127.0.0.1', r));
  const { port } = srv.address() as { port: number };
  return {
    url: `http://127.0.0.1:${port}`,
    close: () =>
      new Promise((r) => {
        sockets.forEach((s) => s.destroy());
        srv.close(() => r());
      }),
  };
}

/** Panel at the designed width, in `scheme`, transitions run out; pointer and focus off the UI. */
async function frame(panel: Page, scheme: (typeof THEMES)[number]) {
  await panel.setViewportSize(PANEL);
  await panel.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
  await panel.mouse.move(PANEL.width - 1, PANEL.height - 1);
  await panel.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
}

const pill = (panel: Page) => panel.getByRole('banner').getByRole('status');
const footer = (panel: Page) => panel.getByRole('contentinfo');
const savingTo = (panel: Page) => footer(panel).getByRole('button', { name: /^Saving to / });

/** Set the instance name on the options page's Servers page; blank clears it. */
async function nameServer(extension: ExtensionFixture, name: string) {
  const options = await extension.openOptions();
  await settingsPage(options, 'Servers');
  await options.getByLabel('Instance name').fill(name);
  await savePage(options);
  await options.close();
}

const test = base.extend<{ silent: { url: string; close(): Promise<void> } }>({
  // eslint-disable-next-line no-empty-pattern
  silent: async ({}, use) => {
    const s = await startSilent();
    try {
      await use(s);
    } finally {
      await s.close();
    }
  },
});
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

test.describe('online', () => {
  test.use({ exoGrants: async ({ server, site }, use) => use(['tabs', serverGrant(server), siteGrant(site)]) });

  for (const scheme of THEMES) {
    test(`${scheme}: mark, pill, gear, nav and footer; hit targets at least 32px; the footer at the bottom`, async ({
      extension,
      server,
      site,
      page,
    }, testInfo) => {
      await configure(extension, server);
      await page.goto(site.article);
      const panel = await openPanel(extension, page);
      await frame(panel, scheme);
      const host = new URL(server.url).host;

      const header = panel.getByRole('banner');
      await expect(header.getByRole('img', { name: 'ctxt' })).toHaveText('c');
      // Seen: the host and "online"; read out whole: "Server host, online".
      await expect(pill(panel)).toHaveText(`Server ${host}, online`);
      await expect(pill(panel)).toHaveAttribute('aria-atomic', 'true');
      const gear = header.getByRole('button', { name: 'Settings' });
      expect([(await box(gear)).width, (await box(gear)).height]).toEqual([32, 32]);

      const nav = panel.getByRole('tablist', { name: 'Views' });
      await expect(nav.getByRole('tab', { name: 'Capture' })).toHaveAttribute('aria-selected', 'true');
      for (const t of await nav.getByRole('tab').all()) expect((await box(t)).height).toBeGreaterThanOrEqual(32);

      await expect(savingTo(panel)).toHaveAccessibleName(`Saving to ${host} › work`);
      expect((await box(savingTo(panel))).height).toBe(40);
      const submit = footer(panel).getByRole('button', { name: 'Capture page' });
      await expect(submit).toBeEnabled();
      expect((await box(submit)).height).toBeGreaterThanOrEqual(32);
      // Kept at the bottom of the panel, the action at the end of the row.
      const foot = await box(footer(panel));
      expect(foot.y + foot.height).toBe(PANEL.height);
      const end = await box(submit);
      expect(PANEL.width - (end.x + end.width)).toBe(16);
      // Nothing wider than the panel.
      expect(await panel.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(PANEL.width);

      await panel.screenshot({
        path: testInfo.outputPath(scheme === 'light' ? 'Page-tab-seen-before-button-reads-Update.png' : 'Dark-Page-tab-seen-before-Update.png'),
        animations: 'disabled',
      });

      // The footer's button submits the form it belongs to.
      await submit.click();
      await expect(panel.getByRole('status').filter({ hasText: 'Captured.' })).toBeVisible();
    });

    test(`${scheme}: arrow keys walk the nav; Recent has no footer; the gear opens settings`, async ({ extension, server, site, page }, testInfo) => {
      await configure(extension, server);
      await page.goto(site.article);
      const panel = await openPanel(extension, page);
      await frame(panel, scheme);
      const nav = panel.getByRole('tablist', { name: 'Views' });
      const capture = nav.getByRole('tab', { name: 'Capture' });
      const recent = nav.getByRole('tab', { name: 'Recent' });

      // Tab from the gear lands on the selected nav tab: one stop for the nav.
      await panel.getByRole('button', { name: 'Settings' }).focus();
      await panel.keyboard.press('Tab');
      await expect(capture).toBeFocused();
      await panel.keyboard.press('ArrowRight');
      await expect(recent).toBeFocused();
      await expect(recent).toHaveAttribute('aria-selected', 'true');
      await expect(panel.getByRole('heading', { name: 'Recent captures' })).toBeVisible();
      await expect(footer(panel)).toHaveCount(0);
      // The selected tab semibold, its 2px underline right on the bar's 1px line; the other regular.
      const geometry = (t: Locator) =>
        t.evaluate((el) => {
          const line = getComputedStyle(el, '::after');
          const bar = el.parentElement!.getBoundingClientRect();
          return { weight: getComputedStyle(el).fontWeight, underline: [line.bottom, line.height, line.opacity], gap: bar.bottom - el.getBoundingClientRect().bottom };
        });
      // Polled: the underline fades in.
      await expect.poll(() => geometry(recent)).toEqual({ weight: '600', underline: ['0px', '2px', '1'], gap: 1 });
      expect((await geometry(capture)).weight).toBe('400');
      // The selected tab's underline and focus ring, as drawn on the nav.
      await panel.screenshot({ path: testInfo.outputPath(`nav-recent-focused-${scheme}.png`), animations: 'disabled' });
      await panel.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
      await panel.screenshot({
        path: testInfo.outputPath(
          `Recent-captures-fixed-status-slot-open-action-on-sent-rows${scheme === 'dark' ? '-dark' : ''}.png`,
        ),
        animations: 'disabled',
      });

      await recent.focus();
      await panel.keyboard.press('ArrowLeft');
      await expect(capture).toBeFocused();
      await expect(footer(panel)).toBeVisible();

      const gear = panel.getByRole('button', { name: 'Settings' });
      await gear.hover();
      await expect(panel.getByRole('tooltip')).toHaveText('Settings');
      await gear.click();
      await expect(panel.getByRole('region', { name: 'Settings' })).toBeVisible();
      await expect(nav).toHaveCount(0);
      await expect(footer(panel)).toHaveCount(0);
    });
  }

  test('light: Tab from the nav goes into the view; it scrolls above the footer, its last control clear of it', async ({ extension, server, site, page }) => {
    await configure(extension, server);
    await page.goto(site.article);
    const panel = await openPanel(extension, page);
    await frame(panel, 'light');
    // Short enough that the form runs under the footer.
    await panel.setViewportSize({ width: PANEL.width, height: 420 });
    const main = panel.getByRole('main');
    await expect(main).toBeVisible();
    await expect(main).toHaveCount(1);

    // One Tab from the selected nav tab reaches a control inside the view, never the panel round it.
    await panel.getByRole('tablist', { name: 'Views' }).getByRole('tab', { name: 'Capture' }).focus();
    await panel.keyboard.press('Tab');
    const view = panel.getByRole('tabpanel', { name: 'Capture' });
    await expect(view).toHaveAttribute('tabindex', '-1');
    await expect(view).not.toBeFocused();
    await expect(main.locator(':focus')).toHaveCount(1);

    // The view scrolls in its own region, which ends where the footer starts: the footer covers nothing.
    expect(await main.evaluate((el) => getComputedStyle(el).overflowY)).toBe('auto');
    const region = await box(main);
    expect(region.y + region.height).toBeLessThanOrEqual((await box(footer(panel))).y + 0.5);
    const controls = main.locator('button:visible, input:visible, textarea:visible, select:visible, a[href]:visible');
    const last = controls.last();
    await last.focus();
    await expect(last).toBeFocused();
    const top = (await box(footer(panel))).y;
    const end = await box(last);
    expect(end.y + end.height).toBeLessThanOrEqual(top);
  });

  test('light: "Saving to" opens the profile list over the footer; Esc returns focus to it', async ({ extension, server, site, page }, testInfo) => {
    await configure(extension, server);
    await page.goto(site.article);
    const panel = await openPanel(extension, page);
    await frame(panel, 'light');
    await savingTo(panel).click();
    const menu = panel.getByRole('menu');
    await expect(menu.getByRole('menuitem', { name: /work/ })).toBeVisible();
    await panel.screenshot({ path: testInfo.outputPath('Capture-target-Saving-to-switcher-+-Create-profile.png'), animations: 'disabled' });
    await panel.keyboard.press('Escape');
    await expect(menu).toHaveCount(0);
    await expect(savingTo(panel)).toBeFocused();
  });
});

test.describe('token rejected', () => {
  test.use({ exoGrants: async ({ server, site }, use) => use([serverGrant(server), siteGrant(site)]) });
  for (const scheme of THEMES) {
    test(`${scheme}: the pill says "token rejected" in the error colours`, async ({ extension, server, site, page }, testInfo) => {
      await configure(extension, server, { token: 'wrong-token', lookups: false });
      await page.goto(site.article);
      const panel = await openPanel(extension, page);
      await frame(panel, scheme);
      const host = new URL(server.url).host;
      await expect(pill(panel)).toHaveText(`Server ${host}, token rejected`);
      await expect(pill(panel)).toHaveAttribute('data-tone', 'error');
      await expect(panel.getByText('The server rejected the API token.')).toBeVisible();
      // Open settings is the red notice button: red edge and text over the alert's own fill, no white or neutral fill.
      const open = panel.getByRole('button', { name: 'Open settings' });
      const painted = await open.evaluate((el) => {
        const tone = (v: string) => {
          const probe = document.createElement('div');
          probe.style.color = `var(${v})`;
          document.body.append(probe);
          const c = getComputedStyle(probe).color;
          probe.remove();
          return c;
        };
        const s = getComputedStyle(el);
        return { fill: s.backgroundColor, edge: s.borderTopColor, width: s.borderTopWidth, text: s.color, red: tone('--destructive') };
      });
      expect(painted).toEqual({ fill: 'rgba(0, 0, 0, 0)', edge: painted.red, width: '1px', text: painted.red, red: painted.red });
      await panel.screenshot({
        path: testInfo.outputPath(`Unauthorized-token-rejected-capture-enabled-Queued-+-reason${scheme === 'dark' ? '-dark' : ''}.png`),
        animations: 'disabled',
      });
    });
  }
});

test.describe('named server', () => {
  test.use({ exoGrants: async ({ server, site }, use) => use([serverGrant(server), siteGrant(site)]) });
  test('the pill and Saving to name the server by its instance name; with the name cleared, by its host', async ({ extension, server, site, page }) => {
    await configure(extension, server, { lookups: false });
    await nameServer(extension, 'Home');
    await page.goto(site.article);
    const panel = await openPanel(extension, page);
    await frame(panel, 'light');
    await expect(pill(panel)).toHaveText('Server Home, online');
    await expect(pill(panel).getByText('Home', { exact: true })).toHaveAttribute('title', 'Home');
    await expect(savingTo(panel)).toHaveAccessibleName('Saving to Home › work');

    await nameServer(extension, '');
    const host = new URL(server.url).host;
    await expect(pill(panel)).toHaveText(`Server ${host}, online`);
    await expect(savingTo(panel)).toHaveAccessibleName(`Saving to ${host} › work`);
    // The settings root's Servers row names it as the pill does: the host, never the unnamed default.
    await panel.getByRole('banner').getByRole('button', { name: 'Settings', exact: true }).click();
    const settings = panel.getByRole('region', { name: 'Settings' });
    await expect(settings.getByRole('button', { name: 'Servers', exact: true })).toHaveAccessibleDescription(`${host} (active) · 1 server`);
  });
});

test.describe('unreachable', () => {
  test.use({ exoGrants: async ({ server, site }, use) => use([serverGrant(server), siteGrant(site)]) });
  for (const scheme of THEMES) {
    test(`${scheme}: the pill says "unreachable" in the error colours`, async ({ extension, server, site, page }, testInfo) => {
      await configure(extension, server, { lookups: false });
      await server.dpkms.stop();
      await page.goto(site.article);
      const panel = await openPanel(extension, page);
      await frame(panel, scheme);
      const host = new URL(server.url).host;
      await expect(pill(panel)).toHaveText(`Server ${host}, unreachable`, { timeout: 45_000 });
      await expect(pill(panel)).toHaveAttribute('data-tone', 'error');
      // Capture stays open: it queues.
      await expect(footer(panel).getByRole('button', { name: /^Saving to / })).toBeVisible({ timeout: 60_000 });
      await panel.screenshot({
        path: testInfo.outputPath(`Server-unreachable-capture-enabled-Queued-+-reason${scheme === 'dark' ? '-dark' : ''}.png`),
        animations: 'disabled',
      });
      // Settings draw no connection alert (their server pages show its state); Back brings it back.
      await expect(panel.getByText('Cannot reach the server.')).toBeVisible();
      await panel.getByRole('banner').getByRole('button', { name: 'Settings', exact: true }).click();
      const settings = panel.getByRole('region', { name: 'Settings' });
      await expect(settings.getByRole('button', { name: 'Back' })).toBeVisible();
      await expect(panel.getByText('Cannot reach the server.')).toHaveCount(0);
      await expect(panel.getByRole('alert')).toHaveCount(0);
      await settings.getByRole('button', { name: 'Back' }).click();
      await expect(panel.getByText('Cannot reach the server.')).toBeVisible();
    });
  }
});

test.describe('connecting', () => {
  test.use({ exoGrants: async ({ silent, site }, use) => use([`${silent.url}/*`, siteGrant(site)]) });
  for (const scheme of THEMES) {
    test(`${scheme}: while the server has not answered, the pill says "connecting…"`, async ({ extension, server, silent, site, page }, testInfo) => {
      // Saved as a user would; the server at that address takes the connection and never answers.
      await configure(extension, { ...server, url: silent.url } as Server, { lookups: false });
      await page.goto(site.article);
      const panel = await openPanel(extension, page);
      await frame(panel, scheme);
      const host = new URL(silent.url).host;
      await expect(pill(panel)).toHaveText(`Server ${host}, connecting…`);
      await expect(pill(panel).locator('[data-health="pending"]')).toBeVisible();
      await panel.screenshot({ path: testInfo.outputPath(`Connecting${scheme === 'dark' ? '-dark' : ''}.png`), animations: 'disabled' });
    });
  }
});

test.describe('long names', () => {
  const PROFILE = 'reading-research-field-notes-and-marginalia';
  const LONG_HOST = 'institute-for-reading-research-and-practice.localhost';
  const longUrl = (server: Server) => `http://${LONG_HOST}:${new URL(server.url).port}`;
  const longTest = test.extend<{ server: Server }>({
    // eslint-disable-next-line no-empty-pattern
    server: async ({}, use) => {
      const server = await startServer({ profiles: [{ slug: PROFILE, description: 'Long' }] });
      try {
        await use(server);
      } finally {
        await server.stop();
      }
    },
  });
  longTest.use({ exoGrants: async ({ server, site }, use) => use([`${longUrl(server)}/*`, siteGrant(site)]) });

  for (const scheme of THEMES) {
    longTest(`${scheme}: server and profile names cut to one line with an ellipsis, the whole name on hover`, async ({
      extension,
      server,
      site,
      page,
    }, testInfo) => {
      await configure(extension, { ...server, url: longUrl(server) } as Server, { lookups: false, profile: PROFILE });
      await page.goto(site.article);
      const panel = await openPanel(extension, page);
      await frame(panel, scheme);
      const host = `${LONG_HOST}:${new URL(server.url).port}`;
      await expect(pill(panel)).toHaveText(`Server ${host}, online`);
      const name = pill(panel).getByText(host, { exact: true });
      await expect(name).toHaveAttribute('title', host);
      expect(await name.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
      // The gear keeps its place at the end of the header.
      const gear = await box(panel.getByRole('button', { name: 'Settings', exact: true }));
      expect(PANEL.width - (gear.x + gear.width)).toBeLessThanOrEqual(16);

      const target = savingTo(panel).locator('[data-slot="saving-to-line"]').nth(1);
      await expect(target).toHaveText(`${host} › ${PROFILE}`);
      expect(await target.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
      await expect(footer(panel).getByRole('button', { name: 'Capture page' })).toBeInViewport({ ratio: 1 });
      expect(await panel.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(PANEL.width);
      await panel.screenshot({
        path: testInfo.outputPath(`Long-server-and-profile-names-truncation${scheme === 'dark' ? '-dark' : ''}.png`),
        animations: 'disabled',
      });

      await savingTo(panel).hover();
      await expect(panel.getByRole('tooltip')).toHaveText(`${host} › ${PROFILE}`);
    });
  }
});
