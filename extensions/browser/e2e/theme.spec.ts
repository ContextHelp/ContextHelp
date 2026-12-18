import type { BrowserContext, Locator } from '@playwright/test';
import { expect, test } from './fixtures';

// The theme as the built extension draws it, light and dark (the OS
// scheme): the page and ink colours, the bundled faces, and the states
// the design's states artboard draws on the primary and the secondary
// button: rest, hover, pressed, keyboard focus. Colours are the
// tokens.css values as the browser computes them.

const THEMES = {
  light: {
    page: 'rgb(251, 250, 246)',
    ink: 'rgb(27, 36, 48)',
    primary: 'rgb(0, 200, 232)',
    primaryHover: 'rgb(0, 184, 214)',
    primaryPressed: 'rgb(0, 163, 190)',
    secondary: 'rgb(255, 255, 255)',
    secondaryHover: 'rgb(233, 231, 223)',
    secondaryPressed: 'rgb(230, 228, 219)',
    ring: 'rgb(0, 131, 154)',
  },
  dark: {
    page: 'rgb(20, 24, 31)',
    ink: 'rgb(232, 236, 241)',
    primary: 'rgb(0, 200, 232)',
    primaryHover: 'rgb(0, 184, 214)',
    primaryPressed: 'rgb(0, 163, 190)',
    secondary: 'rgb(30, 36, 45)',
    secondaryHover: 'rgb(42, 50, 62)',
    secondaryPressed: 'rgb(59, 69, 82)',
    ring: 'rgb(0, 200, 232)',
  },
} as const;

const fill = (l: Locator) => l.evaluate((el) => getComputedStyle(el).backgroundColor);

async function optionsIn(extension: { context: BrowserContext; getURL(p: string): string }, scheme: 'light' | 'dark') {
  const options = await extension.context.newPage();
  await options.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
  await options.goto(extension.getURL('options.html'));
  await expect(options.getByRole('button', { name: 'Save' })).toBeVisible();
  return options;
}

for (const scheme of ['light', 'dark'] as const) {
  const want = THEMES[scheme];

  test(`${scheme}: page and ink from the tokens, the bundled faces loaded`, async ({ extension }) => {
    const remoteFonts: string[] = [];
    extension.context.on('request', (r) => {
      if (r.resourceType() === 'font' && !r.url().startsWith('chrome-extension:')) remoteFonts.push(r.url());
    });
    const options = await optionsIn(extension, scheme);
    const body = await options.evaluate(() => {
      const cs = getComputedStyle(document.body);
      return { bg: cs.backgroundColor, color: cs.color, font: cs.fontFamily };
    });
    expect(body).toEqual({ bg: want.page, color: want.ink, font: '"Inter Variable", system-ui, sans-serif' });
    // The faces ship with the extension: declared by its own stylesheet,
    // loaded from its own files; no font is fetched from anywhere else.
    const faces = await options.evaluate(async () => {
      await document.fonts.load('14px "Inter Variable"');
      await document.fonts.load('14px "JetBrains Mono Variable"');
      await document.fonts.ready;
      const loaded = (family: string) => {
        let n = 0;
        document.fonts.forEach((f) => {
          if (f.family.replace(/"/g, '') === family && f.status === 'loaded') n += 1;
        });
        return n;
      };
      return { inter: loaded('Inter Variable'), mono: loaded('JetBrains Mono Variable') };
    });
    expect(faces.inter).toBeGreaterThan(0);
    expect(faces.mono).toBeGreaterThan(0);
    expect(remoteFonts).toEqual([]);
  });

  test(`${scheme}: primary button rest, hover, pressed, keyboard focus`, async ({ extension }) => {
    const options = await optionsIn(extension, scheme);
    const save = options.getByRole('button', { name: 'Save' });
    await options.mouse.move(0, 0);
    await expect.poll(() => fill(save)).toBe(want.primary);
    await save.hover();
    await expect.poll(() => fill(save)).toBe(want.primaryHover);
    await options.mouse.down();
    await expect.poll(() => fill(save)).toBe(want.primaryPressed);
    await options.mouse.move(0, 0);
    await options.mouse.up();

    // Keyboard focus: one solid 2px ring with a 2px gap, in --ring.
    await save.evaluate((el) => (el as HTMLElement).blur());
    await save.focus();
    await options.keyboard.press('Shift+Tab');
    await options.keyboard.press('Tab');
    await expect(save).toBeFocused();
    const ring = await save.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { style: cs.outlineStyle, width: cs.outlineWidth, offset: cs.outlineOffset, color: cs.outlineColor, shadow: cs.boxShadow };
    });
    expect(ring).toEqual({ style: 'solid', width: '2px', offset: '2px', color: want.ring, shadow: 'none' });
  });

  test(`${scheme}: secondary button rest, hover, pressed`, async ({ extension }) => {
    const options = await optionsIn(extension, scheme);
    const test_ = options.getByRole('button', { name: 'Test connection' });
    await options.mouse.move(0, 0);
    await expect.poll(() => fill(test_)).toBe(want.secondary);
    await test_.hover();
    await expect.poll(() => fill(test_)).toBe(want.secondaryHover);
    await options.mouse.down();
    await expect.poll(() => fill(test_)).toBe(want.secondaryPressed);
    await options.mouse.move(0, 0);
    await options.mouse.up();
  });
}
