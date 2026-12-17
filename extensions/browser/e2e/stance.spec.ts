import type { CDPSession, Page } from '@playwright/test';
import { ARTICLE_TITLE, GRANTED_TIMEOUT_MS, captureGrants, configure, expect, openPanel, test } from './fixtures';

test.use({ exoGrants: captureGrants('tabs', 'scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

/** --stance-disagree (tokens.css), as the browser computes it. */
const DISAGREE_FILL = 'rgb(214, 69, 69)';

// The side panel's stance picker: picked by click, then by key and arrow;
// the picked stance goes with the capture, and the swatch is painted from
// the extension's stance tokens.
test('side panel form: a stance picked by click and by key goes with the capture', async ({ extension, server, site, page }) => {
  await configure(extension, server);
  await page.goto(site.article);
  const panel = await openPanel(extension, page);
  await panel.getByRole('tab', { name: 'Page' }).click();
  await expect(panel.getByRole('region', { name: 'Current page' })).toContainText(ARTICLE_TITLE);

  const stance = panel.getByRole('radiogroup', { name: 'Stance' });
  const checked = stance.getByRole('radio', { checked: true });
  await expect(checked).toHaveCount(0);
  const disagree = stance.getByRole('radio', { name: '5 of 5, Disagree' });
  // At rest (no pointer over it), the swatch has its stance fill.
  await expect.poll(() => disagree.evaluate((el) => getComputedStyle(el).backgroundColor)).toBe(DISAGREE_FILL);
  await disagree.click();
  await expect(checked).toHaveAccessibleName('5 of 5, Disagree');
  await panel.keyboard.press('1');
  await expect(checked).toHaveAccessibleName('1 of 5, Agree');
  await panel.keyboard.press('ArrowRight');
  await expect(checked).toHaveAccessibleName('2 of 5, Lean agree');

  await panel.getByRole('button', { name: 'Clip page' }).click();
  await expect.poll(() => server.proxy.count('POST', '/api/v1/capture/page')).toBe(1);
  const [post] = server.proxy.requests('POST', '/api/v1/capture/page');
  expect(JSON.parse(post.body)).toMatchObject({ url: site.article, stance: 'lean-agree' });
});

// The options page draws two stance pickers (the defaults); the control's
// stylesheet is adopted into the page once, and both are painted from it.
test('options: two stance pickers, one copy of the control stylesheet', async ({ extension }) => {
  const options = await extension.context.newPage();
  await options.goto(extension.getURL('options.html'));
  const pickers = options.getByRole('radiogroup', { name: /^Default stance for / });
  await expect(pickers).toHaveCount(2);
  const copies = () =>
    options.evaluate(
      () => document.adoptedStyleSheets.filter((s) => Array.from(s.cssRules).some((r) => r.cssText.includes('exo-rating'))).length,
    );
  await expect.poll(copies).toBe(1);
  const agree = pickers.first().getByRole('radio', { name: '1 of 5, Agree' });
  // icon-label: the icon is drawn in the stance colour (--stance-agree).
  await expect.poll(() => agree.locator('svg').evaluate((el) => getComputedStyle(el).color)).toBe('rgb(46, 158, 91)');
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

/** The computed background colour of the element behind an accessibility node. */
async function axBackground(cdp: CDPSession, role: string, name: string): Promise<string | undefined> {
  const node = await axNamed(cdp, role, name);
  if (!node?.backendDOMNodeId) return undefined;
  const { object } = (await cdp.send('DOM.resolveNode', { backendNodeId: node.backendDOMNodeId })) as {
    object: { objectId: string };
  };
  const { result } = (await cdp.send('Runtime.callFunctionOn', {
    objectId: object.objectId,
    functionDeclaration: 'function () { return getComputedStyle(this).backgroundColor; }',
    returnByValue: true,
  })) as { result: { value: string } };
  return result.value;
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

  // The bar starts from the card's stance: the default for highlights, Neutral.
  await expect.poll(() => checkedStances(cdp)).toEqual(['3 of 5, Neutral']);
  await expect.poll(() => axBackground(cdp, 'radio', '5 of 5, Disagree')).toBe(DISAGREE_FILL);

  await clickAx(page, cdp, 'radio', '2 of 5, Lean agree');
  await expect.poll(() => checkedStances(cdp)).toEqual(['2 of 5, Lean agree']);
  await page.keyboard.press('5');
  await expect.poll(() => checkedStances(cdp)).toEqual(['5 of 5, Disagree']);
  await page.keyboard.press('ArrowLeft');
  await expect.poll(() => checkedStances(cdp)).toEqual(['4 of 5, Lean disagree']);
});
