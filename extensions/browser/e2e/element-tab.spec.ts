import type { CDPSession, Page } from '@playwright/test';
import { GRANTED_TIMEOUT_MS, captureGrants, configure, expect, openPanel, startSite, test as base, type Site } from './fixtures';

// The Element tab as the built extension draws it: empty, picking (the
// panel's card and the bar in the page, staged elements numbered), one
// staged element, several; and what goes to the server: one capture, the
// elements in the order staged, each selector made of tag names and
// positions only. A screenshot of each state goes to the test's output
// directory.

const TITLE = 'Quarterly field report';
const PAGES: Record<string, string> = {
  '/article': `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${TITLE}</title>
<style>body{font:16px/1.5 Georgia,serif;max-width:40rem;margin:2rem auto;padding:0 1rem;color:#222;background:#fff}
figure,blockquote,table{margin:1.25rem 0}figure{padding:1rem;border:1px solid #bbb}
table{border-collapse:separate;border-spacing:6px;border:1px solid #bbb}td,th{border:1px solid #bbb;padding:.25rem .5rem}</style></head>
<body><article><h1>${TITLE}</h1>
<p>Field visits rose this quarter; the notes below collect what changed.</p>
<figure id="fig-jsmith-48" class="chart" data-owner="jsmith@example.com"><figcaption>Visits per month</figcaption><p>Up from 12 in July to 31 in September.</p></figure>
<blockquote class="pull-quote" data-token="tok-kq7zvxbwpl">The second pass finds the joints between paragraphs.</blockquote><!-- gitleaks:allow attribute value, not a key -->
<table class="data" id="a3f9c2e1-77b0-4d2a-9e51-0c8d6b4f2a17"><tr><th>Month</th><th>Visits</th></tr><tr><td>July</td><td>12</td></tr><tr><td>September</td><td>31</td></tr></table>
<p>Margins fill with questions more often than answers.</p>
</article></body></html>`,
  '/custom': `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Widgets</title>
<style>body{font:16px/1.5 Georgia,serif;max-width:40rem;margin:2rem auto;padding:0 1rem}jane123,my-widget{display:block;padding:1rem;margin:1rem 0;border:1px solid #bbb}svg{display:block}</style></head>
<body><main><h1>Widgets</h1>
<jane123 data-owner="jsmith@example.com">Owner notes for the widget team.</jane123>
<my-widget class="w-kq7zvxbwpl">Rotation schedule, week 12.</my-widget>
<svg width="400" height="120" viewBox="0 0 400 120"><rect x="0" y="0" width="400" height="120" fill="#eee"></rect><text x="20" y="70" font-size="48">Q3 visits</text></svg>
</main></body></html>`,
  '/other': `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Other</title></head><body><p>Elsewhere.</p></body></html>`,
};

/** What the pages hold that a selector must never carry: ids, classes, attribute values, custom and unknown tag names. */
const PAGE_VALUES = ['fig-jsmith-48', 'jsmith', 'pull-quote', 'tok-kq7zvxbwpl', 'a3f9c2e1', 'example.com', 'jane123', 'my-widget', 'w-kq7zvxbwpl'];

/** One step of a selector the picker makes: a tag name, with its place among same-tag siblings, or `*` with its place among all. */
const STEP = /^(?:[a-z][a-z0-9]*(?::nth-of-type\([1-9][0-9]*\))?|\*(?::nth-child\([1-9][0-9]*\))?)$/;

/** Each step of `selector`, after checking it holds tags and positions only, and none of the pages' values. */
function steps(selector: string): string[] {
  const parts = selector.split(' > ');
  for (const p of parts) expect(p).toMatch(STEP);
  for (const v of PAGE_VALUES) expect(selector).not.toContain(v);
  return parts;
}

const test = base.extend<{ site: Site }>({
  // eslint-disable-next-line no-empty-pattern
  site: async ({}, use) => {
    const { site, close } = await startSite({ pages: PAGES });
    try {
      await use(site);
    } finally {
      await close();
    }
  },
});

test.use({ exoGrants: captureGrants('tabs', 'scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

interface AxNode {
  ignored?: boolean;
  role?: { value: string };
  name?: { value: string };
  backendDOMNodeId?: number;
}

const axNodes = async (cdp: CDPSession) => ((await cdp.send('Accessibility.getFullAXTree')) as { nodes: AxNode[] }).nodes.filter((n) => !n.ignored);

/** The picker bar's text, read through the accessibility tree (it sits in a closed shadow root); '' while it is not up. */
async function barText(cdp: CDPSession): Promise<string> {
  const nodes = await axNodes(cdp);
  if (!nodes.some((n) => n.role?.value === 'region' && n.name?.value === 'Picking elements')) return '';
  return nodes
    .filter((n) => n.role?.value === 'StaticText')
    .map((n) => n.name?.value ?? '')
    .filter((t) => / staged · /.test(t))
    .join(' ');
}

/** The border box of the node with `role` and `name`, in viewport pixels. */
async function axBox(cdp: CDPSession, role: string, name: string): Promise<{ x: number; y: number; width: number; height: number }> {
  const node = (await axNodes(cdp)).find((n) => n.role?.value === role && n.name?.value === name);
  if (!node) throw new Error(`no ${role} ${name} on the bar`);
  const { model } = (await cdp.send('DOM.getBoxModel', { backendNodeId: node.backendDOMNodeId })) as { model: { border: number[] } };
  const [x1, y1, , , x3, y3] = model.border;
  return { x: x1, y: y1, width: x3 - x1, height: y3 - y1 };
}

/** Click the bar's `name` button as a user does: at its box. */
async function clickBar(page: Page, cdp: CDPSession, name: string): Promise<void> {
  const b = await axBox(cdp, 'button', name);
  await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
}

/**
 * Once the bar says `count` are staged (the round is armed), click
 * `selector` in the page: just inside its edge, on the element itself
 * rather than on a child (the picker takes the element under the pointer).
 */
async function pick(page: Page, cdp: CDPSession, count: number, selector: string): Promise<void> {
  await page.bringToFront();
  await expect.poll(() => barText(cdp)).toContain(`${count} staged`);
  await page.click(selector, { position: { x: 3, y: 3 } });
}

/** Fonts loaded and transitions run out, so the shot is of the settled state. */
async function still(page: Page): Promise<void> {
  await page.evaluate(async () => {
    await document.fonts.ready;
    await Promise.all(document.getAnimations().map((a) => a.finished.catch(() => undefined)));
  });
  await page.waitForTimeout(200);
}

async function setUp({ extension, server, site, page }: { extension: Parameters<typeof configure>[0]; server: Parameters<typeof configure>[1]; site: Site; page: Page }) {
  await configure(extension, server);
  await page.setViewportSize({ width: 1100, height: 800 });
  await page.goto(site.article);
  const cdp = await page.context().newCDPSession(page);
  const panel = await openPanel(extension, page);
  await panel.emulateMedia({ colorScheme: 'light', reducedMotion: 'reduce' });
  // About the width Chrome opens the side panel with.
  await panel.setViewportSize({ width: 360, height: 800 });
  await panel.getByRole('tab', { name: 'Element' }).click();
  return { panel, cdp };
}

test('empty: the pick prompt, the submit off', async ({ extension, server, site, page }, testInfo) => {
  const { panel } = await setUp({ extension, server, site, page });

  const empty = panel.getByRole('region', { name: 'Pick parts of this page' });
  await expect(empty).toContainText('Pick as many as you like, then send them in one capture.');
  await expect(empty).toContainText('Esc cancels while picking.');
  await expect(empty.getByRole('button', { name: 'Pick an element' })).toBeEnabled();
  await expect(panel.getByRole('button', { name: 'Capture 0 elements' })).toBeDisabled();

  // Focus off the tab just clicked, so the shot is of the state, not the focus ring.
  await panel.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  await still(panel);
  await panel.screenshot({ path: testInfo.outputPath('Element-tab-empty-pick-to-start.png'), animations: 'disabled' });
});

test('picking: the card in the panel, the bar and numbered outlines in the page; Done picking ends it', async ({ extension, server, site, page }, testInfo) => {
  const { panel, cdp } = await setUp({ extension, server, site, page });

  await panel.getByRole('button', { name: 'Pick an element' }).click();
  const card = panel.getByRole('region', { name: 'Picking on the page' });
  await expect(card).toContainText('Nothing is sent yet.');
  await expect(card.getByRole('button', { name: 'Done picking' })).toBeFocused();
  await expect(panel.getByRole('button', { name: 'Finish picking first' })).toBeDisabled();

  await pick(page, cdp, 0, 'figure');
  await pick(page, cdp, 1, 'blockquote');
  await pick(page, cdp, 2, 'table');
  await expect.poll(() => barText(cdp)).toBe('3 staged · click to add, click again to remove');
  // The bar as drawn: 500px wide, centred, near the bottom of the viewport.
  const bar = await axBox(cdp, 'region', 'Picking elements');
  expect(Math.round(bar.width)).toBe(500);
  expect(Math.round(bar.x + bar.width / 2)).toBe(550);
  expect(800 - (bar.y + bar.height)).toBeGreaterThanOrEqual(16);
  expect(800 - (bar.y + bar.height)).toBeLessThanOrEqual(24);
  const staged = panel.getByRole('list', { name: 'Staged elements' }).getByRole('listitem');
  await expect(staged).toHaveCount(3);
  // No remove while picking: a click on a staged element in the page takes it out.
  await expect(staged.getByRole('button')).toHaveCount(0);

  // Hover the last paragraph, so the shot shows the hover outline beside the staged ones.
  const last = (await page.locator('article > p').last().boundingBox())!;
  await page.mouse.move(last.x + 20, last.y + last.height / 2, { steps: 4 });
  await still(page);
  await page.screenshot({ path: testInfo.outputPath('Element-picker-overlay-multi-pick.png'), animations: 'disabled', caret: 'hide' });
  await still(panel);
  await panel.screenshot({ path: testInfo.outputPath('Element-tab-picking-on-page.png'), animations: 'disabled' });

  // A click on a staged element takes it out of the list.
  await pick(page, cdp, 3, 'blockquote');
  await expect(staged).toHaveCount(2);
  await expect.poll(() => barText(cdp)).toContain('2 staged');

  await card.getByRole('button', { name: 'Done picking' }).click();
  await expect.poll(() => barText(cdp)).toBe('');
  await expect(card).toHaveCount(0);
  await expect(panel.getByRole('button', { name: 'Capture 2 elements' })).toBeEnabled();
  expect(server.proxy.count('POST', '/api/v1/capture/element')).toBe(0);
});

test('the bar: Clear empties the list and picking goes on; Done (Esc) ends it', async ({ extension, server, site, page }) => {
  const { panel, cdp } = await setUp({ extension, server, site, page });

  await panel.getByRole('button', { name: 'Pick an element' }).click();
  await pick(page, cdp, 0, 'figure');
  await pick(page, cdp, 1, 'table');
  const staged = panel.getByRole('list', { name: 'Staged elements' }).getByRole('listitem');
  await expect(staged).toHaveCount(2);

  await expect.poll(() => barText(cdp)).toContain('2 staged');
  await clickBar(page, cdp, 'Clear');
  await expect(staged).toHaveCount(0);
  await expect.poll(() => barText(cdp)).toContain('0 staged');
  await expect(panel.getByRole('region', { name: 'Picking on the page' })).toBeVisible();

  await pick(page, cdp, 0, 'blockquote');
  await expect(staged).toHaveCount(1);
  await expect.poll(() => barText(cdp)).toContain('1 staged');
  await clickBar(page, cdp, 'Done (Esc)');
  await expect.poll(() => barText(cdp)).toBe('');
  await expect(panel.getByRole('region', { name: 'Picking on the page' })).toHaveCount(0);
  await expect(panel.getByRole('button', { name: 'Capture element' })).toBeEnabled();
  await expect(panel.getByRole('button', { name: '+ Pick another element' })).toBeFocused();

  // Esc in the page ends picking too, the list kept.
  await panel.getByRole('button', { name: '+ Pick another element' }).click();
  await page.bringToFront();
  await expect.poll(() => barText(cdp)).toContain('1 staged');
  await page.keyboard.press('Escape');
  await expect.poll(() => barText(cdp)).toBe('');
  await expect(panel.getByRole('button', { name: 'Capture element' })).toBeEnabled();
  await expect(panel.getByRole('button', { name: '+ Pick another element' })).toBeFocused();
  await expect(panel.getByRole('alert')).toHaveCount(0);
  expect(server.proxy.count('POST', '/api/v1/capture/element')).toBe(0);
});

test('one staged: its row with remove, Capture element sends it once with the hint and note', async ({ extension, server, site, page }, testInfo) => {
  const { panel, cdp } = await setUp({ extension, server, site, page });

  await panel.getByRole('button', { name: 'Pick an element' }).click();
  await pick(page, cdp, 0, 'figure');
  await panel.getByRole('button', { name: 'Done picking' }).click();

  await expect(panel.getByText('Staged · 1 element')).toBeVisible();
  const row = panel.getByRole('list', { name: 'Staged elements' }).getByRole('listitem');
  await expect(row).toHaveCount(1);
  await expect(row).toContainText('figure.chart');
  await expect(row).toContainText('Visits per month');
  await expect(row.getByRole('button', { name: 'Remove figure.chart' })).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Clear all' })).toHaveCount(0);
  // As drawn: the remove face 10px inside the row's right border.
  const face = (await row.locator('[data-slot=icon-button-face]').boundingBox())!;
  const edge = (await row.boundingBox())!;
  expect(edge.x + edge.width - 1 - (face.x + face.width)).toBe(10);

  await still(panel);
  await panel.screenshot({ path: testInfo.outputPath('Element-tab-one-staged.png'), animations: 'disabled' });

  await panel.getByRole('combobox', { name: 'Hints' }).fill('visits');
  await panel.getByRole('combobox', { name: /^Note \(optional/ }).fill('visits doubled');
  await panel.getByRole('button', { name: 'Capture element' }).click();
  await expect.poll(() => server.proxy.count('POST', '/api/v1/capture/element')).toBe(1);
  const [post] = server.proxy.requests('POST', '/api/v1/capture/element');
  expect(post.status).toBe(202);
  const body = JSON.parse(post.body) as { url: string; note: string; elements: Array<{ selector: string; content: string }> };
  expect(body).toMatchObject({ url: site.article, note: 'visits doubled', hints: ['visits'] });
  expect(body.elements).toEqual([{ selector: expect.any(String), content: expect.stringContaining('Visits per month') }]);
  await expect(row).toHaveCount(0);
  await panel.waitForTimeout(500);
  expect(server.proxy.count('POST', '/api/v1/capture/element')).toBe(1);
});

test('several staged: numbered rows, remove and Clear all; one capture, in order, selectors of tags and positions only', async ({ extension, server, site, page }, testInfo) => {
  const { panel, cdp } = await setUp({ extension, server, site, page });

  await panel.getByRole('button', { name: 'Pick an element' }).click();
  await pick(page, cdp, 0, 'figure');
  await pick(page, cdp, 1, 'blockquote');
  await pick(page, cdp, 2, 'table');
  await panel.getByRole('button', { name: 'Done picking' }).click();

  await expect(panel.getByText('Staged · 3 elements, one capture')).toBeVisible();
  const rows = panel.getByRole('list', { name: 'Staged elements' }).getByRole('listitem');
  await expect(rows).toHaveCount(3);
  await expect(rows.getByTestId('staged-index')).toHaveText(['1', '2', '3']);
  await expect(rows.getByTestId('staged-title')).toHaveText(['figure.chart', 'blockquote.pull-quote', 'table.data']);
  await expect(panel.getByRole('button', { name: 'Clear all' })).toBeVisible();
  await expect(panel.getByText('Hints · applied to all 3')).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Capture 3 elements' })).toBeEnabled();

  await still(panel);
  await panel.screenshot({ path: testInfo.outputPath('Element-tab-multi-element-list-3.png'), animations: 'disabled' });

  await panel.getByRole('button', { name: 'Capture 3 elements' }).click();
  await expect.poll(() => server.proxy.count('POST', '/api/v1/capture/element')).toBe(1);
  const [post] = server.proxy.requests('POST', '/api/v1/capture/element');
  // Taken by the server: its strict decoder refuses any other element body.
  expect(post.status).toBe(202);
  const body = JSON.parse(post.body) as { elements: Array<{ selector: string; content: string }> };
  expect(body.elements.map((e) => e.content)).toEqual([
    expect.stringContaining('Visits per month'),
    expect.stringContaining('The second pass finds the joints'),
    expect.stringContaining('September'),
  ]);
  for (const { selector } of body.elements) steps(selector);
  // Each selector names the element it was picked as, on the page.
  const counts = await page.evaluate((sels) => sels.map((s) => document.querySelectorAll(s).length), body.elements.map((e) => e.selector));
  expect(counts).toEqual([1, 1, 1]);
  await expect(rows).toHaveCount(0);
  await expect(panel.getByRole('region', { name: 'Pick parts of this page' })).toBeVisible();
});

test('remove one and Clear all: focus stays in the list, then on the pick button; nothing sent', async ({ extension, server, site, page }) => {
  const { panel, cdp } = await setUp({ extension, server, site, page });

  await panel.getByRole('button', { name: 'Pick an element' }).click();
  await pick(page, cdp, 0, 'figure');
  await pick(page, cdp, 1, 'blockquote');
  await pick(page, cdp, 2, 'table');
  await panel.getByRole('button', { name: 'Done picking' }).click();
  const rows = panel.getByRole('list', { name: 'Staged elements' }).getByRole('listitem');
  await expect(rows).toHaveCount(3);

  await panel.getByRole('button', { name: 'Remove 2 · blockquote.pull-quote' }).click();
  await expect(rows.getByTestId('staged-title')).toHaveText(['figure.chart', 'table.data']);
  await expect(panel.getByRole('button', { name: 'Remove 2 · table.data' })).toBeFocused();

  await panel.getByRole('button', { name: 'Clear all' }).click();
  await expect(rows).toHaveCount(0);
  await expect(panel.getByRole('button', { name: 'Pick an element' })).toBeFocused();
  expect(server.proxy.count('POST', '/api/v1/capture/element')).toBe(0);
});

test('custom, unknown and SVG elements: named by position where the tag is the page\'s own, never by that name', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.setViewportSize({ width: 1100, height: 800 });
  await page.goto(new URL('/custom', site.article).href);
  const cdp = await page.context().newCDPSession(page);
  const panel = await openPanel(extension, page);
  await panel.getByRole('tab', { name: 'Element' }).click();

  await panel.getByRole('button', { name: 'Pick an element' }).click();
  await pick(page, cdp, 0, 'jane123');
  await pick(page, cdp, 1, 'my-widget');
  await pick(page, cdp, 2, 'svg text');
  await panel.getByRole('button', { name: 'Done picking' }).click();
  await expect(panel.getByRole('list', { name: 'Staged elements' }).getByRole('listitem')).toHaveCount(3);

  await panel.getByRole('button', { name: 'Capture 3 elements' }).click();
  await expect.poll(() => server.proxy.count('POST', '/api/v1/capture/element')).toBe(1);
  const [post] = server.proxy.requests('POST', '/api/v1/capture/element');
  expect(post.status).toBe(202);
  for (const v of PAGE_VALUES) expect(post.body).not.toContain(`"selector":"${v}`);
  const body = JSON.parse(post.body) as { elements: Array<{ selector: string; content: string }> };
  expect(body.elements.map((e) => e.content)).toEqual([
    expect.stringContaining('Owner notes'),
    expect.stringContaining('Rotation schedule'),
    expect.stringContaining('Q3 visits'),
  ]);
  const [custom, unknown, svg] = body.elements.map((e) => steps(e.selector));
  // The page's own tags: their place among all siblings.
  expect(custom.at(-1)).toMatch(/^\*:nth-child\(\d+\)$/);
  expect(unknown.at(-1)).toMatch(/^\*:nth-child\(\d+\)$/);
  // An SVG tag is standard: named.
  expect(svg.at(-1)).toBe('text');
  const found = await page.evaluate(
    (sels) => sels.map((s) => Array.from(document.querySelectorAll(s), (e) => e.localName)),
    body.elements.map((e) => e.selector),
  );
  expect(found).toEqual([['jane123'], ['my-widget'], ['text']]);
});
