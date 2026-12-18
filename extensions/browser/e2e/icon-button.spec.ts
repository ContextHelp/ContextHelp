import type { CDPSession, Locator, Page } from '@playwright/test';
import { GRANTED_TIMEOUT_MS, captureGrants, configure, expect, openPanel, test } from './fixtures';

test.use({ exoGrants: captureGrants('tabs', 'scripting') });
test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

// The shared icon button as the built extension draws it, on the side
// panel's pending row (× removes a staged capture): a 28px face in a 32px
// hit area, its name shown as a tooltip on pointer hover and on keyboard
// focus, nothing animated under reduced motion, the focus ring 2px clear of
// the face, light and dark. A screenshot
// of each state goes to the test's output directory.

interface AxNode {
  ignored?: boolean;
  role?: { value: string };
  name?: { value: string };
  backendDOMNodeId?: number;
}

/** The in-page card sits in a closed shadow root: found through the accessibility tree. */
async function axButton(cdp: CDPSession, name: string): Promise<AxNode | undefined> {
  const { nodes } = (await cdp.send('Accessibility.getFullAXTree')) as { nodes: AxNode[] };
  return nodes.find((n) => !n.ignored && n.role?.value === 'button' && n.name?.value === name);
}

/** Select text on the page and stage it from the in-page card: one pending capture. */
async function stageSelection(page: Page): Promise<void> {
  const cdp = await page.context().newCDPSession(page);
  const para = (await page.locator('p').first().boundingBox())!;
  await page.mouse.move(para.x + 1, para.y + 6);
  await page.mouse.down();
  await page.mouse.move(para.x + para.width - 40, para.y + 6, { steps: 10 });
  await page.mouse.up();
  await expect.poll(async () => Boolean(await axButton(cdp, 'Capture'))).toBe(true);
  // A card opened by a selection ignores clicks for a moment (double-click guard).
  await page.waitForTimeout(600);
  const node = (await axButton(cdp, 'Capture'))!;
  const { model } = (await cdp.send('DOM.getBoxModel', { backendNodeId: node.backendDOMNodeId })) as {
    model: { content: number[] };
  };
  const [x1, y1, , , x3, y3] = model.content;
  await page.mouse.click((x1 + x3) / 2, (y1 + y3) / 2);
}

/** The colour `token` computes to on `page`, as the browser writes a paint. */
const tokenColor = (page: Page, token: string) =>
  page.evaluate((t) => {
    const probe = document.createElement('div');
    probe.style.color = `var(${t})`;
    document.body.append(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    return c;
  }, token);

const box = async (l: Locator) => (await l.boundingBox())!;

/** What moves when `l` changes, as the browser computes it: 'none' for each when nothing does. */
const motion = (l: Locator) =>
  l.evaluate((el) => {
    const cs = getComputedStyle(el);
    const still = (durations: string) => durations.split(',').every((d) => parseFloat(d) === 0);
    return {
      animation: cs.animationName === 'none' || still(cs.animationDuration) ? 'none' : cs.animationName,
      transition: cs.transitionProperty === 'none' || still(cs.transitionDuration) ? 'none' : cs.transitionProperty,
    };
  });

for (const scheme of ['light', 'dark'] as const) {
  test(`${scheme}: pending row ×, a 28px face in a 32px hit area, its tooltip by pointer and by keyboard`, async ({
    extension,
    server,
    site,
    page,
  }, testInfo) => {
    await configure(extension, server);
    await page.goto(site.article);
    await stageSelection(page);

    const panel = await openPanel(extension, page);
    await panel.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
    // About the width Chrome opens the side panel with.
    await panel.setViewportSize({ width: 360, height: 640 });
    const row = panel.getByRole('list', { name: 'Pending captures' }).getByRole('listitem').first();
    const remove = row.getByRole('button', { name: /^Remove "/ });
    await expect(remove).toBeVisible();
    const name = (await remove.getAttribute('aria-label'))!;
    const face = remove.locator('[data-slot="icon-button-face"]');

    // Sizes: the hit area, the face centred in it, the icon.
    const hit = await box(remove);
    const drawn = await box(face);
    expect([hit.width, hit.height]).toEqual([32, 32]);
    expect([drawn.width, drawn.height]).toEqual([28, 28]);
    expect([drawn.x - hit.x, drawn.y - hit.y]).toEqual([2, 2]);
    const icon = await box(face.locator('svg'));
    expect([icon.width, icon.height]).toEqual([15, 15]);
    // Neutral, not red: removing a staged capture destroys nothing.
    await expect.poll(() => face.evaluate((el) => getComputedStyle(el).color)).toBe(await tokenColor(panel, '--secondary-foreground'));
    await expect.poll(() => face.evaluate((el) => getComputedStyle(el).borderTopColor)).toBe(await tokenColor(panel, '--border'));

    const tooltip = panel.getByRole('tooltip');
    await expect(tooltip).toHaveCount(0);

    // Pointer: hover shows it above the face, in the same words as the name; moving away hides it.
    await remove.hover();
    await expect(tooltip).toHaveText(name);
    const tip = await box(tooltip);
    expect(tip.y + tip.height).toBeLessThanOrEqual(drawn.y - 7);
    // Reduced motion (emulated above): the tooltip appears without fading, zooming or sliding in, and the
    // face takes its hover colours at once.
    expect(await motion(panel.locator('[data-slot="tooltip-content"]'))).toEqual({ animation: 'none', transition: 'none' });
    expect(await motion(face)).toEqual({ animation: 'none', transition: 'none' });
    await panel.screenshot({ path: testInfo.outputPath(`pending-remove-hover-${scheme}.png`), animations: 'disabled' });
    // Away from the tooltip, in steps as a hand moves (the tooltip stays hoverable on the way to it).
    await panel.mouse.move(hit.x + hit.width / 2, hit.y + 160, { steps: 8 });
    await expect(tooltip).toHaveCount(0);

    // Keyboard: Tab onto it from the control before it shows the tooltip and the ring.
    await panel.getByRole('button', { name: 'Discard all' }).focus();
    await panel.keyboard.press('Tab');
    await expect(remove).toBeFocused();
    await expect(tooltip).toHaveText(name);
    // The open tooltip repeats the name; the browser announces it once: no description beside the name.
    const cdp = await panel.context().newCDPSession(panel);
    const { nodes } = (await cdp.send('Accessibility.getFullAXTree')) as {
      nodes: Array<AxNode & { description?: { value: string } }>;
    };
    const node = nodes.find((n) => !n.ignored && n.role?.value === 'button' && n.name?.value === name);
    expect(node).toBeDefined();
    expect(node!.description?.value ?? '').toBe('');
    const ring = await remove.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { style: cs.outlineStyle, width: cs.outlineWidth, offset: cs.outlineOffset, color: cs.outlineColor };
    });
    expect(ring).toEqual({ style: 'solid', width: '2px', offset: '0px', color: await tokenColor(panel, '--ring') });
    await panel.screenshot({ path: testInfo.outputPath(`pending-remove-focus-${scheme}.png`), animations: 'disabled' });
    // Esc hides the tooltip; focus stays.
    await panel.keyboard.press('Escape');
    await expect(tooltip).toHaveCount(0);
    await expect(remove).toBeFocused();

    // Enter removes it: the list empties.
    await panel.keyboard.press('Enter');
    await expect(panel.getByRole('list', { name: 'Pending captures' })).toHaveCount(0);
  });
}
