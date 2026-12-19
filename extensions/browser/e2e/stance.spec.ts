import type { CDPSession, Page } from '@playwright/test';
import { ARTICLE_TITLE, GRANTED_TIMEOUT_MS, captureGrants, configure, expect, openPanel, test } from './fixtures';
import { savePage, settingsPage } from './settings';

test.use({ exoGrants: captureGrants('tabs', 'scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

/** --stance-disagree (tokens.css, light), as the browser computes it. */
const DISAGREE = 'rgb(214, 64, 58)';

// The side panel's stance picker: picked by click, then by key and arrow;
// the picked stance goes with the capture. No style saved: thumbs and
// faces, each drawn in its stance colour; the picked one gets a ring in that colour
// and a tint of it, the others keep full contrast (no fade).
test('side panel form: a stance picked by click and by key goes with the capture', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  await panel.getByRole('tab', { name: 'Page' }).click();
  await expect(panel.getByRole('region', { name: 'Current page' })).toContainText(ARTICLE_TITLE);

  const stance = panel.getByRole('radiogroup', { name: 'Stance' });
  const checked = stance.getByRole('radio', { checked: true });
  await expect(checked).toHaveCount(0);
  await expect(stance).toHaveAttribute('data-appearance', 'thumbs');
  const disagree = stance.getByRole('radio', { name: '5 of 5, Disagree' });
  const drawn = (el: Element) => {
    const cs = getComputedStyle(el);
    return { background: cs.backgroundColor, ring: cs.boxShadow };
  };
  // At rest (no pointer over it), the face is drawn in its stance colour.
  await expect.poll(() => disagree.evaluate((el) => getComputedStyle(el).color)).toBe(DISAGREE);
  // Under the pointer, the tooltip names the stance and its key; the radio's name stays the stance.
  const tip = (el: Element) => getComputedStyle(el, '::before').content;
  for (const [n, name] of ['Agree', 'Lean agree', 'Neutral', 'Lean disagree', 'Disagree'].entries()) {
    const tile = stance.getByRole('radio', { name: `${n + 1} of 5, ${name}` });
    await tile.hover();
    await expect.poll(() => tile.evaluate(tip)).toBe(`"${name} · key ${n + 1}"`);
    // Drawn as a tooltip above the tile, in ink with the page colour as its text.
    const drawnTip = await tile.evaluate((el) => {
      const cs = getComputedStyle(el, '::before');
      return { position: cs.position, background: cs.backgroundColor, color: cs.color, fontSize: cs.fontSize };
    });
    expect(drawnTip).toEqual({ position: 'absolute', background: 'rgb(27, 36, 48)', color: 'rgb(251, 250, 246)', fontSize: '11px' });
  }
  await panel.mouse.move(0, 0);
  const rest = await disagree.evaluate(drawn);
  await disagree.click();
  await panel.mouse.move(0, 0);
  await expect(checked).toHaveAccessibleName('5 of 5, Disagree');
  // Picked: a ring in its own colour over a tint of it.
  await expect.poll(async () => (await disagree.evaluate(drawn)).ring).toContain(DISAGREE);
  expect((await disagree.evaluate(drawn)).background).not.toBe(rest.background);
  // No fade beside a pick.
  const others = await stance.getByRole('radio', { checked: false }).evaluateAll((els) => els.map((e) => getComputedStyle(e).opacity));
  expect(others).toEqual(['1', '1', '1', '1']);
  await panel.keyboard.press('1');
  await expect(checked).toHaveAccessibleName('1 of 5, Agree');
  await panel.keyboard.press('ArrowRight');
  await expect(checked).toHaveAccessibleName('2 of 5, Lean agree');

  await panel.getByRole('button', { name: 'Capture page' }).click();
  await expect.poll(() => server.proxy.count('POST', '/api/v1/capture/page')).toBe(1);
  const [post] = server.proxy.requests('POST', '/api/v1/capture/page');
  expect(JSON.parse(post.body)).toMatchObject({ url: site.article, stance: 'lean-agree' });
});

// The Defaults settings page draws two stance pickers (the defaults); the
// control's stylesheet is adopted into the page once, and both are painted from it.
test('options Defaults: two stance pickers, one copy of the control stylesheet', async ({ extension }) => {
  const options = await extension.context.newPage();
  await options.goto(extension.getURL('options.html'));
  await settingsPage(options, 'Defaults');
  const pickers = options.getByRole('radiogroup', { name: /^Default stance for / });
  await expect(pickers).toHaveCount(2);
  const copies = () =>
    options.evaluate(
      () => document.adoptedStyleSheets.filter((s) => Array.from(s.cssRules).some((r) => r.cssText.includes('exo-rating'))).length,
    );
  await expect.poll(copies).toBe(1);
  const agree = pickers.first().getByRole('radio', { name: '1 of 5, Agree' });
  // No style saved: thumbs and faces, drawn in the stance colour (--stance-agree).
  await expect(pickers.first()).toHaveAttribute('data-appearance', 'thumbs');
  await expect.poll(() => agree.evaluate((el) => getComputedStyle(el).color)).toBe('rgb(43, 150, 86)');
});

// Keyboard focus on the picked face: the shared focus ring (2px, 2px
// clear, in --ring) outside the tile, apart from the picked ring, which
// stays on the tile's own edge in the stance colour. Both show at once.
test('options: keyboard focus on the picked face is the focus ring, apart from the picked ring', async ({ extension }) => {
  const options = await extension.context.newPage();
  await options.emulateMedia({ reducedMotion: 'reduce' });
  await options.goto(extension.getURL('options.html'));
  await settingsPage(options, 'Defaults');
  const picker = options.getByRole('radiogroup', { name: /^Default stance for / }).first();
  const disagree = picker.getByRole('radio', { name: '5 of 5, Disagree' });
  await disagree.click();
  await expect(disagree).toBeChecked();
  const ring = await options.evaluate(() => {
    const probe = document.createElement('div');
    probe.style.color = 'var(--ring)';
    document.body.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  });
  const drawn = () =>
    disagree.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { outline: cs.outlineStyle, width: cs.outlineWidth, offset: cs.outlineOffset, color: cs.outlineColor, edge: cs.borderTopColor, shadow: cs.boxShadow };
    });

  // Picked, focus elsewhere: the picked ring alone.
  await options.mouse.move(0, 0);
  await disagree.evaluate((el) => (el as HTMLElement).blur());
  const picked = await drawn();
  expect(picked.outline).toBe('none');
  expect(picked.edge).toBe(DISAGREE);
  expect(picked.shadow).toContain(DISAGREE);
  expect(picked.shadow).toContain('inset');

  // Tab into the picker from the control before it: focus lands on the picked face.
  await disagree.focus();
  await options.keyboard.press('Shift+Tab');
  await expect(disagree).not.toBeFocused();
  await options.keyboard.press('Tab');
  await expect(disagree).toBeFocused();
  const focused = await drawn();
  expect(focused).toMatchObject({ outline: 'solid', width: '2px', offset: '2px', color: ring });
  // The picked ring is still there, on the tile's edge, in another colour.
  expect(focused.edge).toBe(DISAGREE);
  expect(focused.shadow).toContain(DISAGREE);
  expect(focused.shadow).toContain('inset');
  expect(focused.color).not.toBe(focused.edge);
});

interface AxNode {
  ignored?: boolean;
  role?: { value: string };
  name?: { value: string };
  properties?: Array<{ name: string; value: { value: unknown } }>;
  backendDOMNodeId?: number;
}

/**
 * The page's accessibility tree. The in-page UI sits in a closed shadow
 * root, out of reach of locators; the tree the browser builds includes it.
 */
async function axNodes(cdp: CDPSession): Promise<AxNode[]> {
  const { nodes } = (await cdp.send('Accessibility.getFullAXTree')) as { nodes: AxNode[] };
  return nodes.filter((n) => !n.ignored);
}

const axNamed = async (cdp: CDPSession, role: string, name: string) =>
  (await axNodes(cdp)).find((n) => n.role?.value === role && n.name?.value === name);

/** Names of the checked stance radios on the page. */
async function checkedStances(cdp: CDPSession): Promise<string[]> {
  return (await axNodes(cdp))
    .filter((n) => n.role?.value === 'radio' && / of 5, /.test(n.name?.value ?? ''))
    .filter((n) => n.properties?.some((p) => p.name === 'checked' && p.value.value === 'true'))
    .map((n) => n.name!.value);
}

/** Click the centre of the element behind an accessibility node, as a user would. */
async function clickAx(page: Page, cdp: CDPSession, role: string, name: string): Promise<void> {
  const node = await axNamed(cdp, role, name);
  if (!node?.backendDOMNodeId) throw new Error(`no ${role} named ${name}`);
  const { model } = (await cdp.send('DOM.getBoxModel', { backendNodeId: node.backendDOMNodeId })) as {
    model: { content: number[] };
  };
  const [x1, y1, , , x3, y3] = model.content;
  await page.mouse.click((x1 + x3) / 2, (y1 + y3) / 2);
}

/** A computed style property of the element behind an accessibility node. */
async function axComputed(cdp: CDPSession, role: string, name: string, prop: string): Promise<string | undefined> {
  const node = await axNamed(cdp, role, name);
  if (!node?.backendDOMNodeId) return undefined;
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

/**
 * Wait for the capture-mode bar alone: the card, which says the selection
 * was added with focus on its Done, is closed with Esc; then the bar's Done
 * is in the accessibility tree and the card no longer is. The tree can lag
 * the page, and the card's picker names its stances as the bar's does.
 */
async function barOnly(page: Page, cdp: CDPSession): Promise<void> {
  await expect.poll(async () => !(await axNamed(cdp, 'button', 'Capture'))).toBe(true);
  await page.keyboard.press('Escape');
  await expect
    .poll(async () => Boolean(await axNamed(cdp, 'button', 'Done')) && !(await axNamed(cdp, 'dialog', 'Capture selection')))
    .toBe(true);
}

// The picker bar of capture mode (in-page, closed shadow root): a stance
// picked by click, then by key and arrow, painted from the stance tokens.
test('picker bar: picks a stance by click and by key', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const cdp = await page.context().newCDPSession(page);

  // The first capture from the in-page card turns capture mode on.
  const para = (await page.locator('p').first().boundingBox())!;
  await page.mouse.move(para.x + 1, para.y + 6);
  await page.mouse.down();
  await page.mouse.move(para.x + para.width - 40, para.y + 20, { steps: 10 });
  await page.mouse.up();
  await expect.poll(async () => Boolean(await axNamed(cdp, 'button', 'Capture'))).toBe(true);
  // A card opened by a selection ignores clicks for a moment (double-click guard).
  await page.waitForTimeout(600);
  await clickAx(page, cdp, 'button', 'Capture');
  await barOnly(page, cdp);

  // The bar starts from the card's stance: the default for highlights, Neutral.
  await expect.poll(() => checkedStances(cdp)).toEqual(['3 of 5, Neutral']);
  // Faces (the default style): each drawn in its stance colour.
  await expect.poll(() => axComputed(cdp, 'radio', '5 of 5, Disagree', 'color')).toBe(DISAGREE);

  await clickAx(page, cdp, 'radio', '2 of 5, Lean agree');
  await expect.poll(() => checkedStances(cdp)).toEqual(['2 of 5, Lean agree']);
  await page.keyboard.press('5');
  await expect.poll(() => checkedStances(cdp)).toEqual(['5 of 5, Disagree']);
  await page.keyboard.press('ArrowLeft');
  await expect.poll(() => checkedStances(cdp)).toEqual(['4 of 5, Lean disagree']);
});

/** An attribute of the element behind an accessibility node (closed shadow roots included). */
async function axAttribute(cdp: CDPSession, role: string, name: string, attr: string): Promise<string | null | undefined> {
  const node = await axNamed(cdp, role, name);
  if (!node?.backendDOMNodeId) return undefined;
  const { object } = (await cdp.send('DOM.resolveNode', { backendNodeId: node.backendDOMNodeId })) as {
    object: { objectId: string };
  };
  const { result } = (await cdp.send('Runtime.callFunctionOn', {
    objectId: object.objectId,
    functionDeclaration: 'function (a) { return this.getAttribute(a); }',
    arguments: [{ value: attr }],
    returnByValue: true,
  })) as { result: { value: string | null } };
  return result.value;
}

/** Choose `style` under Stance style on the Defaults settings page and save. */
async function saveStanceStyle(options: Page, style: string): Promise<void> {
  await settingsPage(options, 'Defaults');
  const styles = options.getByRole('radiogroup', { name: 'Stance style' });
  await styles.getByRole('radio', { name: new RegExp(`, ${style}$`) }).click();
  await expect(styles.getByRole('radio', { checked: true })).toHaveAccessibleName(new RegExp(`, ${style}$`));
  await savePage(options);
}

/** Select most of the first paragraph with the mouse, as a user would. */
async function selectParagraph(page: Page, index = 0): Promise<void> {
  const para = (await page.locator('p').nth(index).boundingBox())!;
  await page.mouse.move(para.x + 1, para.y + 6);
  await page.mouse.down();
  await page.mouse.move(para.x + para.width - 40, para.y + 6, { steps: 10 });
  await page.mouse.up();
}

// The stance style chosen in options redraws the side panel's picker
// while the panel stays open: no reload.
test('options Stance style: the side panel picker changes live', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  await panel.getByRole('tab', { name: 'Page' }).click();
  const stance = panel.getByRole('radiogroup', { name: 'Stance' });
  await expect(stance).toHaveAttribute('data-appearance', 'thumbs');

  const options = await extension.context.newPage();
  await options.goto(extension.getURL('options.html'));
  await saveStanceStyle(options, 'Emoji');

  await expect(stance).toHaveAttribute('data-appearance', 'emoji');
  await expect(stance.getByRole('radio', { name: '1 of 5, Agree' })).toContainText('😀');
});

// The in-page card and the picker bar take the style each time they
// open: the bar opened again after Done draws the style saved meanwhile.
test('picker bar: opened again, it draws the stance style saved in options', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const cdp = await page.context().newCDPSession(page);
  const style = () => axAttribute(cdp, 'radiogroup', 'Stance', 'data-appearance');

  await selectParagraph(page);
  await expect.poll(async () => Boolean(await axNamed(cdp, 'button', 'Capture'))).toBe(true);
  await expect.poll(style).toBe('thumbs');
  // A card opened by a selection ignores clicks for a moment (double-click guard).
  await page.waitForTimeout(600);
  await clickAx(page, cdp, 'button', 'Capture');
  await barOnly(page, cdp);
  await expect.poll(style).toBe('thumbs');
  await clickAx(page, cdp, 'button', 'Done');
  await expect.poll(async () => Boolean(await axNamed(cdp, 'button', 'Done'))).toBe(false);

  const options = await extension.context.newPage();
  await options.goto(extension.getURL('options.html'));
  await saveStanceStyle(options, 'Swatch');
  await page.bringToFront();

  await selectParagraph(page, 1);
  await expect.poll(async () => Boolean(await axNamed(cdp, 'button', 'Capture'))).toBe(true);
  await expect.poll(style).toBe('swatch');
  await page.waitForTimeout(600);
  await clickAx(page, cdp, 'button', 'Capture');
  await barOnly(page, cdp);
  await expect.poll(style).toBe('swatch');
});

/** An element's background as sRGB 0–255 channels, whichever form the browser computes it in. */
const fillOf = (el: Element): number[] => {
  const ctx = document.createElement('canvas').getContext('2d')!;
  ctx.fillStyle = getComputedStyle(el).backgroundColor;
  ctx.fillRect(0, 0, 1, 1);
  return Array.from(ctx.getImageData(0, 0, 1, 1).data.slice(0, 3));
};

// Dark side panel: a picked face's tile is its stance colour at 20% laid
// over the ground (#14181f), as the design paints it, for every stance.
test('side panel form, dark: a picked tile is its stance colour at 20% over the ground', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  await panel.emulateMedia({ colorScheme: 'dark' });
  await panel.getByRole('tab', { name: 'Page' }).click();
  const stance = panel.getByRole('radiogroup', { name: 'Stance' });
  const GROUND = [0x14, 0x18, 0x1f];
  const DARK: Array<[string, number[]]> = [
    ['Agree', [0x5b, 0xd3, 0x8a]],
    ['Lean agree', [0x4f, 0xd1, 0xd6]],
    ['Neutral', [0x7f, 0xa2, 0xf0]],
    ['Lean disagree', [0xb3, 0x93, 0xe8]],
    ['Disagree', [0xf0, 0x7a, 0x74]],
  ];
  for (const [n, [name, colour]] of DARK.entries()) {
    const tile = stance.getByRole('radio', { name: `${n + 1} of 5, ${name}` });
    await tile.click();
    await panel.mouse.move(0, 0);
    await expect(tile).toHaveAttribute('aria-checked', 'true');
    const want = colour.map((c, i) => 0.2 * c + 0.8 * GROUND[i]);
    await expect
      .poll(async () => {
        const got = await tile.evaluate(fillOf);
        return Math.max(...got.map((g, i) => Math.abs(g - want[i])));
      })
      .toBeLessThanOrEqual(1);
  }
});
