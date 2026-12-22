import type { Page, TestInfo } from '@playwright/test';
import { GRANTED_TIMEOUT_MS, captureGrants, clipPage, configure, expect, openPanel, searchBySource, seedCapture, test } from './fixtures';
import { E2E_PROFILE, E2E_TOKEN, apiGet, type Server } from './dpkms';

test.use({ exoGrants: captureGrants('tabs', 'scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

/** The side panel, at about the width Chrome opens it with. */
const PANEL = { width: 360, height: 800 };

/** A picture of the panel in `scheme`, kept with the test's output; focus and pointer moved off the UI first. */
async function picture(panel: Page, info: TestInfo, name: string, scheme: 'light' | 'dark' = 'light') {
  await panel.emulateMedia({ colorScheme: scheme });
  await panel.mouse.move(PANEL.width - 1, PANEL.height - 1);
  await panel.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  await panel.waitForTimeout(250);
  await panel.screenshot({ path: info.outputPath(`${name}.png`), animations: 'disabled' });
  await panel.emulateMedia({ colorScheme: 'light' });
}

/** Wait until the server has stored one object for `url`, readable by id. */
async function stored(server: Server, url: string) {
  let id = '';
  await expect
    .poll(async () => {
      const res = await searchBySource(server, url);
      id = res.data?.[0]?.id ?? '';
      return res.total;
    })
    .toBe(1);
  await expect.poll(async () => (await apiGet<{ id: string }>(server, `/api/v1/objects/${id}`)).id).toBe(id);
}

/** Select the text of the elements `selector` matches in `page`, as a drag would. */
async function select(page: Page, selector: string) {
  await page.evaluate((s) => {
    const nodes = document.querySelectorAll(s);
    const range = document.createRange();
    range.setStartBefore(nodes[0]);
    range.setEndAfter(nodes[nodes.length - 1]);
    const sel = window.getSelection()!;
    sel.removeAllRanges();
    sel.addRange(range);
  }, selector);
}

test('a page captured from the panel shows as captured before when the panel opens again; the button reads Update', async ({
  extension,
  server,
  site,
  page,
}, info) => {
  await configure(extension, server);
  await page.goto(site.article);
  const first = await openPanel(extension, page);
  const hints = first.getByRole('combobox', { name: 'Hints' });
  await hints.fill('@person.ada ');
  await hints.press('Escape');
  await clipPage(first);
  await stored(server, site.article);
  await first.close();

  const panel = await openPanel(extension, page);
  await panel.setViewportSize(PANEL);
  const banner = panel.getByRole('region', { name: 'Captured before' });
  await expect(banner).toContainText('Captured just now. 1 capture, 1 mention linked.');
  // The server updates the page object kept under this URL: Update, not a second capture.
  await expect(panel.getByRole('button', { name: 'Update' })).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Capture page' })).toHaveCount(0);
  await picture(panel, info, 'Page-tab-seen-before-button-reads-Update');
  await picture(panel, info, 'Dark-Page-tab-seen-before-Update', 'dark');

  // Closed, Details is drawn 30 tall (7 + its 16px line + 7).
  expect((await banner.getByRole('button', { name: 'Details' }).boundingBox())!.height).toBe(30);
  // Details: the capture and its mention; the toggle keeps focus.
  await banner.getByRole('button', { name: 'Details' }).click();
  await expect(banner.getByRole('button', { name: 'Hide details' })).toBeFocused();
  await expect(banner).toContainText('just now · 1 capture · 1 mention');
  const captures = banner.getByRole('list', { name: 'Captures from this page' });
  await expect(captures).toContainText('page');
  await expect(captures).toContainText(site.article);
  await expect(banner.getByRole('button', { name: '@person.ada' })).toBeVisible();
  // As drawn: 1px line and 12px padding, so the title's 18px line starts 13px in; the summary 10px under it;
  // "Hide details" ends at the padding's edge (its text, not a padded box).
  const at = await banner.evaluate((b) => {
    const box = b.getBoundingClientRect();
    const title = b.querySelector('[aria-level="2"]')!.getBoundingClientRect();
    const summary = b.querySelector('p')!.getBoundingClientRect();
    const hide = Array.from(b.querySelectorAll('button')).find((x) => x.textContent?.startsWith('Hide details'))!;
    const range = document.createRange();
    range.selectNodeContents(hide);
    const text = range.getBoundingClientRect();
    return { title: title.top - box.top, summary: summary.top - box.top, hideRight: box.right - text.right };
  });
  expect(at).toEqual({ title: 13, summary: 41, hideRight: 13 });
  // The white details panel as drawn: padding 10, 8 between every part; label lines 16, the
  // capture row 22 (its chip: a 16px line in 2px padding and a 1px edge), the mention chips 22.
  const inner = await banner.evaluate((b) => {
    const list = b.querySelector('[aria-label="Captures from this page"]')!;
    const panel = list.parentElement!.getBoundingClientRect();
    const rel = (el: Element) => {
      const r = el.getBoundingClientRect();
      return [Math.round(r.top - panel.top), Math.round(r.height)];
    };
    const heads = Array.from(list.parentElement!.querySelectorAll('[aria-level="3"]'));
    const chips = b.querySelector('[aria-label="Mentions"]')!;
    return { captures: rel(heads[0]), row: rel(list.firstElementChild!), mentions: rel(heads[1]), chips: rel(chips) };
  });
  expect(inner).toEqual({ captures: [10, 16], row: [34, 22], mentions: [64, 16], chips: [88, 22] });
  // Drawn as above; each answers a 24px tall target centred on it, the title as wide as it shows.
  const missed = await banner.evaluate((b) => {
    const title = b.querySelector('[aria-label="Captures from this page"] button')!;
    const pill = b.querySelector('[aria-label="Mentions"] button')!;
    return [title, pill].flatMap((el) => {
      const r = el.getBoundingClientRect();
      const [cx, cy] = [r.left + Math.min(r.width / 2, 11.5), r.top + r.height / 2];
      return [-11.5, -6, 0, 6, 11.5]
        .map((dy) => [cx, cy + dy])
        .filter(([x, y]) => !el.contains(document.elementFromPoint(x, y)))
        .map(([x, y]) => `${el.textContent} ${Math.round(x)},${Math.round(y)}`);
    });
  });
  expect(missed).toEqual([]);
  await picture(panel, info, 'Page-tab-seen-before-detail-expanded-captures-mentions-related');

  // Update sends the page again under the same key: still one object.
  await panel.getByRole('button', { name: 'Update' }).click();
  await expect(panel.getByRole('status').filter({ hasText: 'Captured.' })).toBeVisible();
  await expect.poll(() => server.proxy.count('POST', '/api/v1/capture/page')).toBe(2);
  await expect.poll(async () => (await searchBySource(server, site.article)).total).toBe(1);

  // A selection is a capture of its own: Capture, not Update.
  await panel.getByRole('tab', { name: 'Selection' }).click();
  await expect(panel.getByRole('button', { name: 'Capture selection' })).toBeVisible();
});

test('lookups off: the banner says why, with the capture Recent here remembers; Turn on lookups on offer', async ({
  extension,
  server,
  site,
  page,
}, info) => {
  await configure(extension, server, { lookups: false });
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  await panel.setViewportSize(PANEL);
  const banner = panel.getByRole('region', { name: 'Page lookups are off' });
  await expect(banner).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Capture page' })).toBeVisible();

  // Captured here with lookups off: Why? names it from Recent on this device.
  await clipPage(panel);
  await stored(server, site.article);
  await expect(banner).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Capture page' })).toBeVisible();
  await picture(panel, info, 'Page-tab-lookups-off-Why-closed');
  await banner.getByRole('button', { name: 'Why?' }).click();
  await expect(banner.getByRole('button', { name: 'Why?' })).toHaveAttribute('aria-expanded', 'true');
  await expect(banner).toContainText('You captured this page just now (found in Recent on this device).');
  await picture(panel, info, 'Page-tab-lookups-off-Why-open');

  // Turn on lookups asks the browser for the tabs grant first; saving lookups
  // off in options gave it back, and the harness answers no new prompt.
  await expect(banner.getByRole('button', { name: 'Turn on lookups' })).toBeEnabled();
});

test('lookups off: Open in settings opens Privacy in the panel, focus on its title, the option off', async ({ extension, server, site, page }) => {
  await configure(extension, server, { lookups: false });
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  const banner = panel.getByRole('region', { name: 'Page lookups are off' });
  await banner.getByRole('button', { name: /Open in settings/ }).click();
  await expect(panel.getByRole('heading', { level: 1, name: 'Privacy', exact: true })).toBeFocused();
  await expect(panel.getByRole('switch', { name: 'Look up the page you are on' })).not.toBeChecked();
});

test('Selection tab: nothing selected, a one-off quote, a long one trimmed with its length', async ({ extension, server, site, page }, info) => {
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  await panel.setViewportSize(PANEL);
  await panel.getByRole('tab', { name: 'Selection' }).click();
  await page.bringToFront();

  // Nothing selected: the empty state, and nothing to capture.
  await expect(panel.getByRole('region', { name: 'Select text on the page' })).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Capture selection' })).toBeDisabled();
  // The prompt only: no hints, note, stance or related until text is selected.
  for (const [role, name] of [['combobox', 'Hints'], ['combobox', /^Note/], ['radiogroup', /^Stance/], ['region', 'Related']] as const) {
    await expect(panel.getByRole(role, { name })).toHaveCount(0);
  }
  await picture(panel, info, 'Selection-tab-nothing-selected');

  // A one-off quote.
  await select(page, 'article p:first-of-type');
  const quote = panel.getByRole('region', { name: 'Selected text' });
  await expect(quote).toContainText('Apples grow on trees.');
  await expect(panel.getByText('One-off quote. Nothing stays marked on the page.', { exact: false })).toBeVisible();
  // As drawn: the Stance label's 16px line, then the tiles 6px under it.
  const stance = await panel.getByRole('radiogroup', { name: /^Stance/ }).evaluate((g) => {
    const label = document.getElementById(g.getAttribute('aria-labelledby')!)!.getBoundingClientRect();
    return { label: label.height, gap: g.getBoundingClientRect().top - label.bottom };
  });
  expect(stance).toEqual({ label: 16, gap: 6 });
  await expect(panel.getByRole('button', { name: 'Capture selection' })).toBeEnabled();
  await expect(panel.getByRole('combobox', { name: 'Hints' })).toBeVisible();
  await picture(panel, info, 'Selection-tab-text-selected-one-off-quote');
  await picture(panel, info, 'Dark-Selection-tab-text-selected', 'dark');

  // A long selection: six lines shown, its length said, the whole text captured.
  await page.evaluate(() => {
    const p = document.createElement('p');
    p.id = 'long';
    p.textContent = Array.from({ length: 30 }, (_, i) => `Sentence ${i + 1} about how apples ripen in the late summer sun.`).join(' ');
    document.querySelector('article')!.append(p);
  });
  await select(page, '#long');
  await expect(panel.getByText('The preview is trimmed; the whole text is captured.', { exact: false })).toBeVisible();
  await expect(panel.getByText(/^\d,\d{3} characters\./)).toBeVisible();
  await picture(panel, info, 'Selection-tab-long-selection-preview-trimmed-to-6-lines-full-text-captured');

  await panel.getByRole('button', { name: 'Capture selection' }).click();
  await expect(panel.getByRole('status').filter({ hasText: 'Captured.' })).toBeVisible();
  await expect.poll(() => server.proxy.count('POST', '/api/v1/capture/selection')).toBe(1);
  const [post] = server.proxy.requests('POST', '/api/v1/capture/selection');
  expect((JSON.parse(post.body) as { selection: string }).selection).toContain('Sentence 30 about');
});

test("Details: a long page title is cut, and the capture's date keeps the panel's 10px padding", async ({ extension, server, site, page }) => {
  const title = 'Field notes on slow reading, with a second pass, a pencil in hand and the margins filling with questions';
  const id = await seedCapture(server, site.article);
  const res = await fetch(`${server.dpkms.url}/api/v1/objects/${id}`, {
    method: 'PATCH',
    headers: { Authorization: `Bearer ${E2E_TOKEN}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ title }),
  });
  expect(res.status).toBe(200);
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  await panel.setViewportSize({ width: 380, height: 800 });
  const banner = panel.getByRole('region', { name: 'Captured before' });
  await banner.getByRole('button', { name: 'Details' }).click();
  const row = banner.getByRole('list', { name: 'Captures from this page' }).getByRole('listitem').first();
  const name = row.getByRole('button', { name: title });
  await expect(name).toBeVisible();
  const box = await row.evaluate((li) => {
    const inner = li.closest('.bg-raised')!.getBoundingClientRect();
    const date = li.lastElementChild!.getBoundingClientRect();
    // The title's text is cut inside the button (the button itself does not clip: its target reaches past it).
    const text = li.querySelector('button')!.firstElementChild!;
    return { innerRight: inner.right, dateRight: date.right, cut: text.scrollWidth > text.clientWidth };
  });
  expect(box.cut).toBe(true);
  expect(box.innerRight - box.dateRight).toBeGreaterThanOrEqual(10);
});

test("a suggested chip: Dismiss answers a 24 by 24 square; no point at the end of Accept does", async ({
  extension,
  server,
  site,
  page,
}) => {
  // A page the server already holds: the form offers a suggested chip for it.
  const res = await fetch(`${server.dpkms.url}/api/v1/capture/page`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${E2E_TOKEN}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ url: site.article, title: 'Apples', content: '# Apples\n\nApples grow on trees.', hints: ['reading'], profile: E2E_PROFILE }),
  });
  expect(res.status).toBe(202);
  const { job_id } = (await res.json()) as { job_id: string };
  await expect.poll(async () => (await apiGet<{ status: string }>(server, `/api/v1/jobs/${job_id}`)).status).toBe('completed');
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  await panel.setViewportSize(PANEL);
  const chip = panel.getByRole('list', { name: 'Suggested' }).getByRole('listitem').first();
  await expect(chip.getByRole('button', { name: /^Add / })).toBeVisible();

  const hits = await chip.evaluate((li) => {
    const add = li.querySelector('button[aria-label^="Add "]')!;
    const dismiss = li.querySelector('button[aria-label^="Dismiss "]')!;
    const a = add.getBoundingClientRect();
    const d = dismiss.getBoundingClientRect();
    const at = (x: number, y: number) => {
      const el = document.elementFromPoint(x, y);
      return add.contains(el) ? 'accept' : dismiss.contains(el) ? 'dismiss' : 'other';
    };
    const cy = d.top + d.height / 2;
    // Accept's last 8px, from 1px in (the browser snaps the shared edge to a whole pixel), across its height.
    const ends = [1, 2, 4, 6, 7.5];
    const acceptEnd = ends.flatMap((dx) => [a.top + 1, a.top + a.height / 2, a.bottom - 1].map((y) => at(a.right - dx, y)));
    const acceptMid = ends.map((dx) => at(a.right - dx, a.top + a.height / 2));
    // A 24 by 24 square from the end of Accept, centred on the × line.
    const square = [0.5, 6, 12, 18, 23.5].flatMap((dx) => [-11.5, -6, 0, 6, 11.5].map((dy) => at(d.left + dx, cy + dy)));
    return { acceptEnd, acceptMid, square, gap: d.left - a.right };
  });
  expect(hits.gap).toBeGreaterThanOrEqual(0);
  expect(hits.acceptEnd).not.toContain('dismiss');
  expect(hits.acceptMid).toEqual(hits.acceptMid.map(() => 'accept'));
  expect(hits.square).toEqual(hits.square.map(() => 'dismiss'));
});
