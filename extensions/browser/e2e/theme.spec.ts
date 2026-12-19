import type { BrowserContext, Locator, Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { settingsPage, settingsRoot } from './settings';

// The theme as the built extension draws it, light and dark (the OS
// scheme): no page colour of its own (the browser's ground shows), the
// ink colour, the bundled faces, and the primary and secondary buttons at
// rest, hovered, pressed and focused by keyboard. The ink is pinned, a
// smoke check that the dark scheme applies;
// every state is checked against the token it should paint, read from the
// page, so tokens.css stays the one place values are written.

const PAGE = {
  light: { ink: 'rgb(27, 36, 48)' },
  dark: { ink: 'rgb(232, 236, 241)' },
} as const;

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

const fill = (l: Locator) => l.evaluate((el) => getComputedStyle(el).backgroundColor);

async function optionsIn(
  extension: { context: BrowserContext; getURL(p: string): string },
  scheme: 'light' | 'dark',
  reducedMotion: 'reduce' | 'no-preference' = 'reduce',
) {
  const options = await extension.context.newPage();
  await options.emulateMedia({ colorScheme: scheme, reducedMotion });
  await options.goto(extension.getURL('options.html'));
  await settingsPage(options, 'Servers');
  await expect(options.getByLabel('Server URL')).toBeVisible();
  return options;
}

for (const scheme of ['light', 'dark'] as const) {
  const want = PAGE[scheme];

  test(`${scheme}: no page colour of its own, ink from the tokens, the bundled faces loaded`, async ({ extension }) => {
    const remoteFonts: string[] = [];
    extension.context.on('request', (r) => {
      if (r.resourceType() === 'font' && !r.url().startsWith('chrome-extension:')) remoteFonts.push(r.url());
    });
    const options = await optionsIn(extension, scheme);
    const body = await options.evaluate(() => {
      const cs = getComputedStyle(document.body);
      const root = getComputedStyle(document.documentElement);
      return { bg: cs.backgroundColor, rootBg: root.backgroundColor, scheme: root.colorScheme, color: cs.color, font: cs.fontFamily };
    });
    expect(body).toEqual({
      bg: 'rgba(0, 0, 0, 0)',
      rootBg: 'rgba(0, 0, 0, 0)',
      scheme: 'light dark',
      color: want.ink,
      font: '"Inter Variable", system-ui, sans-serif',
    });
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
    // Save is on once something changed.
    await options.getByLabel('Instance name').fill('themed');
    const save = options.getByRole('button', { name: 'Save' });
    await expect(save).toBeEnabled();
    const [rest, hover, pressed, ring] = await Promise.all(
      ['--primary', '--primary-hover', '--primary-pressed', '--ring'].map((t) => tokenColor(options, t)),
    );
    expect(new Set([rest, hover, pressed]).size).toBe(3);
    await options.mouse.move(0, 0);
    await expect.poll(() => fill(save)).toBe(rest);
    await save.hover();
    await expect.poll(() => fill(save)).toBe(hover);
    await options.mouse.down();
    await expect.poll(() => fill(save)).toBe(pressed);
    await options.mouse.move(0, 0);
    await options.mouse.up();

    // Keyboard focus: one solid 2px ring with a 2px gap, in --ring.
    await save.evaluate((el) => (el as HTMLElement).blur());
    await save.focus();
    await options.keyboard.press('Shift+Tab');
    await options.keyboard.press('Tab');
    await expect(save).toBeFocused();
    const got = await save.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { style: cs.outlineStyle, width: cs.outlineWidth, offset: cs.outlineOffset, color: cs.outlineColor, shadow: cs.boxShadow };
    });
    expect(got).toEqual({ style: 'solid', width: '2px', offset: '2px', color: ring, shadow: 'none' });
  });

  test(`${scheme}: secondary button rest, hover, pressed`, async ({ extension }) => {
    const options = await optionsIn(extension, scheme);
    const test_ = options.getByRole('button', { name: 'Test connection' });
    const [rest, hover, pressed] = await Promise.all(
      ['--secondary', '--accent', '--accent-pressed'].map((t) => tokenColor(options, t)),
    );
    expect(new Set([rest, hover, pressed]).size).toBe(3);
    await options.mouse.move(0, 0);
    await expect.poll(() => fill(test_)).toBe(rest);
    await test_.hover();
    await expect.poll(() => fill(test_)).toBe(hover);
    await options.mouse.down();
    await expect.poll(() => fill(test_)).toBe(pressed);
    await options.mouse.move(0, 0);
    await options.mouse.up();
  });
}

// A reduce preference turns motion off: the same button that eases its
// fill change without the preference changes it at once with it, and the
// stance faces (the shared rating control) stop easing too.
test('reduced motion: transitions off under a reduce preference, on without it', async ({ extension }) => {
  const durations = async (reducedMotion: 'reduce' | 'no-preference') => {
    const options = await optionsIn(extension, 'light', reducedMotion);
    // The stance faces are on Defaults.
    await settingsRoot(options);
    await settingsPage(options, 'Defaults');
    const seconds = (l: Locator) => l.evaluate((el) => Math.max(...getComputedStyle(el).transitionDuration.split(',').map(parseFloat)));
    const face = options.getByRole('radiogroup', { name: /^Default stance for / }).first().getByRole('radio').first();
    const got = { button: await seconds(options.getByRole('button', { name: 'Save' })), face: await seconds(face) };
    await options.close();
    return got;
  };
  const moving = await durations('no-preference');
  expect(moving.button).toBeGreaterThan(0.05);
  expect(moving.face).toBeGreaterThan(0.05);
  const still = await durations('reduce');
  expect(still.button).toBe(0);
  expect(still.face).toBe(0);
});
