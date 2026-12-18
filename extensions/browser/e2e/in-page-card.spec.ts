import type { CDPSession, Page, TestInfo } from '@playwright/test';
import { GRANTED_TIMEOUT_MS, captureGrants, configure, expect, test } from './fixtures';

test.use({ exoGrants: captureGrants('tabs', 'scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

// The in-page card as the built extension draws it on a page: opened on a
// selection, in a closed shadow root, drawn in each scheme. A screenshot of
// each state goes to the test's output directory.

const URL_LINE = 'Page URL is sent with the text';
const KEYS_LINE = 'Esc closes · Tab moves between controls';
/** --stance-neutral (tokens.css, light and dark), as the browser computes it. */
const NEUTRAL = { light: 'rgb(60, 111, 216)', dark: 'rgb(127, 162, 240)' } as const;

interface AxNode {
  ignored?: boolean;
  role?: { value: string };
  name?: { value: string };
  properties?: Array<{ name: string; value: { value: unknown } }>;
  backendDOMNodeId?: number;
}

/** The page's accessibility tree: the card sits in a closed shadow root, out of reach of locators. */
async function axNodes(cdp: CDPSession): Promise<AxNode[]> {
  const { nodes } = (await cdp.send('Accessibility.getFullAXTree')) as { nodes: AxNode[] };
  return nodes.filter((n) => !n.ignored);
}

const axNamed = async (cdp: CDPSession, role: string, name: string | RegExp) =>
  (await axNodes(cdp)).find((n) => n.role?.value === role && (typeof name === 'string' ? n.name?.value === name : name.test(n.name?.value ?? '')));

/** Whether any text the tree shows reads `text`. */
const axText = async (cdp: CDPSession, text: string) =>
  (await axNodes(cdp)).some((n) => n.role?.value === 'StaticText' && n.name?.value === text);

const axFocused = (n: AxNode | undefined) => n?.properties?.some((p) => p.name === 'focused' && p.value.value === true) ?? false;

/** The content box of the element behind an accessibility node, in viewport pixels. */
async function axBox(cdp: CDPSession, node: AxNode) {
  const { model } = (await cdp.send('DOM.getBoxModel', { backendNodeId: node.backendDOMNodeId })) as {
    model: { border: number[] };
  };
  const [x1, y1, , , x3, y3] = model.border;
  return { x: x1, y: y1, width: x3 - x1, height: y3 - y1 };
}

/** Click the centre of the element behind an accessibility node, as a user would. */
async function clickAx(page: Page, cdp: CDPSession, role: string, name: string): Promise<void> {
  const node = await axNamed(cdp, role, name);
  if (!node?.backendDOMNodeId) throw new Error(`no ${role} named ${name}`);
  const b = await axBox(cdp, node);
  await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
}

/** A computed style property of the element behind an accessibility node. */
async function axComputed(cdp: CDPSession, node: AxNode, prop: string): Promise<string> {
  const { object } = (await cdp.send('DOM.resolveNode', { backendNodeId: node.backendDOMNodeId })) as {
    object: { objectId: string };
  };
  const { result } = (await cdp.send('Runtime.callFunctionOn', {
    objectId: object.objectId,
    functionDeclaration: 'function (prop) { return getComputedStyle(this).getPropertyValue(prop); }',
    arguments: [{ value: prop }],
    returnByValue: true,
  })) as { result: { value: string } };
  return result.value;
}

/** Whether an extension layer (a host appended after <body>) is on the page. */
const layerOn = (page: Page) => page.evaluate(() => document.documentElement.lastElementChild !== document.body);

/** Select the first paragraph with the mouse, as a reader does; the card opens under it. */
async function selectParagraph(page: Page, cdp: CDPSession): Promise<void> {
  const para = (await page.locator('p').first().boundingBox())!;
  await page.mouse.move(para.x + 1, para.y + 6);
  await page.mouse.down();
  await page.mouse.move(para.x + para.width - 40, para.y + 6, { steps: 10 });
  await page.mouse.up();
  await expect.poll(async () => Boolean(await axNamed(cdp, 'dialog', 'Capture selection'))).toBe(true);
  // A card opened by a selection ignores clicks for a moment (double-click guard).
  await page.waitForTimeout(600);
  // The pointer off the card, so no hover paints in the shots.
  await page.mouse.move(2, 2);
}

/** The card and a margin around it, into the test's output directory. */
async function shotCard(page: Page, cdp: CDPSession, testInfo: TestInfo, name: string): Promise<void> {
  const card = (await axNamed(cdp, 'dialog', 'Capture selection'))!;
  const b = await axBox(cdp, card);
  const m = 24;
  await page.screenshot({
    path: testInfo.outputPath(`${name}.png`),
    animations: 'disabled',
    caret: 'hide',
    clip: { x: Math.max(0, b.x - m), y: Math.max(0, b.y - m), width: b.width + 2 * m, height: b.height + 2 * m },
  });
}

async function articleIn(page: Page, scheme: 'light' | 'dark', url: string): Promise<CDPSession> {
  await page.setViewportSize({ width: 1000, height: 560 });
  await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
  await page.goto(url);
  return page.context().newCDPSession(page);
}

for (const scheme of ['light', 'dark'] as const) {
  test(`${scheme}: on a selection, the card shows Close, the stance with its keys and the URL line; the picked face is ringed, none fades`, async ({
    extension,
    server,
    site,
    page,
  }, testInfo) => {
    await configure(extension, server);
    const cdp = await articleIn(page, scheme, site.article);
    await selectParagraph(page, cdp);

    for (const name of ['Close', 'Cancel', 'Capture']) expect(await axNamed(cdp, 'button', name), name).toBeTruthy();
    expect(await axNamed(cdp, 'radiogroup', 'Stance')).toBeTruthy();
    expect(await axText(cdp, '· keys 1 to 5')).toBe(true);
    expect(await axText(cdp, URL_LINE)).toBe(true);
    expect(await axText(cdp, KEYS_LINE)).toBe(false);

    // The options default for highlights, Neutral, is picked: ringed in its
    // own colour; every face keeps full opacity.
    const radios = (await axNodes(cdp)).filter((n) => n.role?.value === 'radio' && / of 5, /.test(n.name?.value ?? ''));
    expect(radios).toHaveLength(5);
    for (const r of radios) expect(await axComputed(cdp, r, 'opacity'), r.name?.value).toBe('1');
    const neutral = radios.find((r) => /Neutral/.test(r.name?.value ?? ''))!;
    expect(await axComputed(cdp, neutral, 'box-shadow')).toContain(NEUTRAL[scheme]);
    expect(await axComputed(cdp, radios[0], 'box-shadow')).not.toContain(NEUTRAL[scheme]);

    await shotCard(page, cdp, testInfo, `In-page-card-on-text-selection-${scheme}`);
  });

  test(`${scheme}: keyboard focus on Capture, the footer says how keys move; Esc closes`, async ({
    extension,
    server,
    site,
    page,
  }, testInfo) => {
    await configure(extension, server);
    const cdp = await articleIn(page, scheme, site.article);
    await selectParagraph(page, cdp);

    // Into the note, then Tab to Cancel and Capture.
    await clickAx(page, cdp, 'textbox', 'Note (optional)');
    await page.mouse.move(2, 2);
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    await expect.poll(async () => axFocused(await axNamed(cdp, 'button', 'Capture'))).toBe(true);
    expect(await axText(cdp, KEYS_LINE)).toBe(true);
    expect(await axText(cdp, URL_LINE)).toBe(false);
    // The focus ring: a solid 2px outline in --ring.
    const capture = (await axNamed(cdp, 'button', 'Capture'))!;
    expect(await axComputed(cdp, capture, 'outline-style')).toBe('solid');
    expect(await axComputed(cdp, capture, 'outline-width')).toBe('2px');

    await shotCard(page, cdp, testInfo, `In-page-card-keyboard-focus-on-Capture-Esc-closes-${scheme}`);

    // Tab from Capture wraps to Close; Esc closes the card from there.
    await page.keyboard.press('Tab');
    await expect.poll(async () => axFocused(await axNamed(cdp, 'button', 'Close'))).toBe(true);
    await page.keyboard.press('Escape');
    await expect.poll(() => layerOn(page)).toBe(false);
  });
}

test("a script's release opens no card; the card sits in a closed shadow root the page cannot read or reach into", async ({ extension, server, site, page }) => {
  await configure(extension, server);
  const cdp = await articleIn(page, 'light', site.article);

  // A script selects text and dispatches a release: not the user, no card.
  await page.evaluate(() => {
    const p = document.querySelector('p')!;
    const range = document.createRange();
    range.selectNodeContents(p);
    getSelection()!.removeAllRanges();
    getSelection()!.addRange(range);
    p.dispatchEvent(new MouseEvent('mouseup', { bubbles: true }));
    document.dispatchEvent(new KeyboardEvent('keyup', { key: 'Shift', shiftKey: true, bubbles: true }));
  });
  await page.waitForTimeout(1_000);
  expect(await layerOn(page)).toBe(false);
  expect(await axNamed(cdp, 'dialog', 'Capture selection')).toBeUndefined();

  // The user's own selection opens it, in a closed shadow root: the page
  // sees a bare host and none of the card's text.
  await page.evaluate(() => getSelection()!.removeAllRanges());
  await selectParagraph(page, cdp);
  const seen = await page.evaluate(() => {
    const host = document.documentElement.lastElementChild as HTMLElement;
    return { shadow: host.shadowRoot, text: host.textContent, html: document.documentElement.outerHTML };
  });
  expect(seen.shadow).toBeNull();
  expect(seen.text).toBe('');
  expect(seen.html).not.toMatch(/Capture selection|Stance|Page URL/);

  // Keys and clicks a script dispatches at the host stay outside the closed
  // root: the card is still open. (A script's events inside the card are
  // stopped by the trust check, covered by the unit tests.)
  await page.evaluate(() => {
    const host = document.documentElement.lastElementChild as HTMLElement;
    host.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, composed: true }));
    host.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, composed: true }));
    host.click();
  });
  await page.waitForTimeout(300);
  expect(await layerOn(page)).toBe(true);
  expect(await axNamed(cdp, 'dialog', 'Capture selection')).toBeTruthy();
});
