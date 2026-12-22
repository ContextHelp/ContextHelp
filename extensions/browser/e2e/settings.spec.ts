import type { Page } from '@playwright/test';
import { GRANTED_TIMEOUT_MS, captureGrants, configure, expect, grants, openPanel, test } from './fixtures';
import { apiPost } from './dpkms';
import { saveStatus, savePage, settingsPage, settingsRoot } from './settings';

// Settings: a root listing four pages, each page with its own save bar.
// Every state below is one the settings are drawn in.

async function optionsPage(extension: { context: { newPage(): Promise<Page> }; getURL(p: string): string }, scheme: 'light' | 'dark' = 'light') {
  const options = await extension.context.newPage();
  await options.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
  await options.goto(extension.getURL('options.html'));
  await expect(options.getByRole('navigation', { name: 'Settings pages' })).toBeVisible();
  return options;
}

const rows = (options: Page) => options.getByRole('navigation', { name: 'Settings pages' }).getByRole('button');

for (const scheme of ['light', 'dark'] as const) {
  test(`${scheme}: the root lists Servers, Defaults, Open ctxt in and Privacy, each with a summary`, async ({ extension }) => {
    const options = await optionsPage(extension, scheme);
    // The options tab opens on the page, not the heading: only the panel moves focus in.
    await expect(options.getByRole('heading', { level: 1, name: 'Settings' })).toBeVisible();
    await expect(rows(options)).toHaveCount(4);
    const names = await rows(options).evaluateAll((bs) =>
      bs.map((b) => document.getElementById(b.getAttribute('aria-labelledby')!)!.textContent),
    );
    expect(names).toEqual(['Servers', 'Defaults', 'Open ctxt in', 'Privacy']);
    await expect(rows(options).nth(1)).toHaveAccessibleDescription(/no default stance|highlights|captures/);
    await expect(rows(options).nth(2)).toHaveAccessibleDescription('Side panel');
    await expect(rows(options).nth(3)).toHaveAccessibleDescription('Page lookups off · redaction default');
    // Each row is a card on the raised fill, in this scheme's tokens.
    const [fill, token] = await rows(options)
      .first()
      .evaluate((el) => {
        const probe = document.createElement('div');
        probe.style.background = 'var(--secondary)';
        document.body.append(probe);
        const want = getComputedStyle(probe).backgroundColor;
        probe.remove();
        return [getComputedStyle(el).backgroundColor, want];
      });
    expect(fill).toBe(token);
  });
}

test('keyboard: Tab reaches each row; Enter opens its page; Back returns focus to the row', async ({ extension }) => {
  const options = await optionsPage(extension);
  await options.keyboard.press('Tab');
  await options.keyboard.press('Tab');
  await expect(options.getByRole('button', { name: 'Defaults', exact: true })).toBeFocused();
  await options.keyboard.press('Enter');
  await expect(options.getByRole('heading', { level: 1, name: 'Defaults' })).toBeFocused();
  await options.getByRole('button', { name: 'Back' }).press('Enter');
  await expect(options.getByRole('button', { name: 'Defaults', exact: true })).toBeFocused();
});

test('save bar: no unsaved changes, then unsaved changes with Cancel; Cancel puts the value back', async ({ extension }) => {
  const options = await optionsPage(extension);
  await settingsPage(options, 'Servers');
  const save = options.getByRole('button', { name: 'Save', exact: true });
  await expect(saveStatus(options)).toHaveText('No unsaved changes');
  await expect(save).toBeDisabled();
  await expect(options.getByRole('button', { name: 'Cancel' })).toHaveCount(0);
  const name = options.getByLabel('Instance name');
  const before = await name.inputValue();
  await name.fill('changed');
  await expect(saveStatus(options)).toHaveText('Unsaved changes');
  await expect(save).toBeEnabled();
  await options.getByRole('button', { name: 'Cancel' }).click();
  await expect(name).toHaveValue(before);
  await expect(saveStatus(options)).toHaveText('No unsaved changes');
});

test('Open ctxt in: Side panel and Window tiles; arrows move the choice; saved', async ({ extension }) => {
  const options = await optionsPage(extension);
  await settingsPage(options, 'Open ctxt in');
  const group = options.getByRole('radiogroup', { name: 'Open ctxt in' });
  await expect(group.getByRole('radio')).toHaveText(['Side panel', 'Window']);
  const panel = group.getByRole('radio', { name: 'Side panel' });
  await expect(panel).toBeChecked();
  await panel.focus();
  // Held as a key is: the group moves focus a tick after the keydown and checks only while the key is down.
  await options.keyboard.press('ArrowRight', { delay: 50 });
  await expect(group.getByRole('radio', { name: 'Window' })).toBeChecked();
  await savePage(options);
  await settingsRoot(options);
  await expect(rows(options).nth(2)).toHaveAccessibleDescription('Window');
});

// As drawn: Back as wide as its content (6 + 18 + 4 + "Back" + 10, inside
// its edge), the title centred in what is left before the right end's 64px.
test("a page's header: Back sized by its content, the title centred between it and the right end's 64px", async ({ extension }) => {
  const options = await optionsPage(extension);
  await settingsPage(options, 'Defaults');
  const backEl = options.getByRole('button', { name: 'Back' });
  const back = (await backEl.boundingBox())!;
  const content = await backEl.evaluate((el) => {
    const r = document.createRange();
    r.selectNodeContents(el.lastChild!);
    const s = getComputedStyle(el);
    return 6 + 18 + 4 + r.getBoundingClientRect().width + 10 + parseFloat(s.borderLeftWidth) + parseFloat(s.borderRightWidth);
  });
  const titleEl = options.getByRole('heading', { level: 1, name: 'Defaults' });
  const title = (await titleEl.boundingBox())!;
  const header = (await titleEl.locator('xpath=..').boundingBox())!;
  expect(back.width).toBeCloseTo(content, 0);
  expect(back.x - header.x).toBe(12);
  expect(title.x).toBeCloseTo(back.x + back.width + 8, 0);
  expect(title.x + title.width).toBeCloseTo(header.x + header.width - 12 - 64 - 8, 0);
});

test("Defaults: Stance style tiles and their previews take the design's sizes, fills and lines", async ({ extension }) => {
  const options = await optionsPage(extension);
  await settingsPage(options, 'Defaults');
  const group = options.getByRole('radiogroup', { name: 'Stance style' });
  await expect(group.getByRole('radio')).toHaveCount(5);
  const got = await group.evaluate((root) => {
    // A token's (or colour expression's) computed value, for comparison.
    const probe = (bg: string) => {
      const p = document.createElement('div');
      p.style.background = bg;
      document.body.append(p);
      const v = getComputedStyle(p).backgroundColor;
      p.remove();
      return v;
    };
    const px = (v: string) => Math.round(parseFloat(v) * 100) / 100;
    const box = (el: Element) => {
      const s = getComputedStyle(el);
      const r = el.getBoundingClientRect();
      return {
        w: px(String(r.width)),
        h: px(String(r.height)),
        bg: s.backgroundColor,
        border: `${px(s.borderTopWidth)} ${s.borderTopStyle} ${s.borderTopColor}`,
        radius: px(s.borderTopLeftRadius),
        pad: [s.paddingTop, s.paddingRight, s.paddingBottom, s.paddingLeft].map(px).join(' '),
        gap: px(s.rowGap),
        // Tailwind's no-shadow is transparent layers: none drawn.
        shadow: s.boxShadow.split(/,(?![^(]*\))/).every((l) => l.includes('rgba(0, 0, 0, 0)')) ? 'none' : s.boxShadow,
      };
    };
    const tiles = Array.from(root.querySelectorAll(':scope > [role=radio]'));
    const label = (t: Element) => {
      const s = getComputedStyle(t.querySelector('[data-part=label]')!);
      return `${s.fontSize}/${s.lineHeight} ${s.fontWeight}`;
    };
    const cells = (t: Element) => Array.from(t.querySelectorAll('[data-slot=rating-preview] > [data-slot=rating-item]'));
    const preview = (t: Element) => getComputedStyle(t.querySelector('[data-slot=rating-preview]')!).columnGap;
    const svg = (c: Element) => {
      const r = c.querySelector('svg')!.getBoundingClientRect();
      return `${r.width}x${r.height}`;
    };
    return {
      tokens: { info: probe('var(--info-bg)'), ring: probe('var(--ring)'), border: probe('var(--border)'), raised: probe('var(--raised)'), card: probe('var(--card)'), secondary: probe('var(--secondary)') },
      group: { dir: getComputedStyle(root).flexDirection, gap: px(getComputedStyle(root).rowGap) },
      tiles: tiles.map((t) => ({ ...box(t), label: label(t), bar: getComputedStyle(t, '::after').content, preview: preview(t) })),
      thumbs: cells(tiles[0]).map((c) => ({ ...box(c), svg: svg(c) })),
      face: cells(tiles[1]).map((c) => ({ ...box(c), svg: svg(c) })),
      swatch: cells(tiles[2]).map((c) => ({ ...box(c), svg: svg(c) })),
      emoji: cells(tiles[3]).map((c) => ({ ...box(c), font: `${getComputedStyle(c).fontSize}/${getComputedStyle(c).lineHeight}` })),
      iconLabel: cells(tiles[4]).map((c) => ({
        ...box(c),
        dir: getComputedStyle(c).flexDirection,
        svg: svg(c),
        label: label(c),
        tint: probe(`color-mix(in srgb, ${getComputedStyle(c).getPropertyValue('--exo-rating-stroke')} 15%, transparent)`),
      })),
    };
  });
  const t = got.tokens;
  // The radio group: tiles in a column, 8 apart.
  expect(got.group).toEqual({ dir: 'column', gap: 8 });
  // Picked (thumbs and faces, the default): info fill, 2px ring line, r12, label 12/16 600, no bar.
  const [picked, ...others] = got.tiles;
  expect(picked).toMatchObject({ w: 202, bg: t.info, border: `2 solid ${t.ring}`, radius: 12, pad: '12 6 10 6', gap: 8, shadow: 'none', label: '12px/16px 600', bar: 'none', preview: '4px' });
  // The others: white, 1px line, label 12/16 500; Icon and label spans the field.
  for (const o of others.slice(0, 3)) {
    expect(o).toMatchObject({ w: 202, bg: t.secondary, border: `1 solid ${t.border}`, radius: 12, pad: '12 6 10 6', gap: 8, shadow: 'none', label: '12px/16px 500', preview: '4px' });
  }
  expect(others[3]).toMatchObject({ bg: t.secondary, border: `1 solid ${t.border}`, radius: 12, pad: '12 6 10 6', label: '12px/16px 500' });
  expect(others[3].w).toBeGreaterThan(300);
  // Preview cells: 32x32 r8 with the line, 16px icons; thumbs on white, faces and emoji on the surface.
  for (const c of got.thumbs) expect(c).toMatchObject({ w: 32, h: 32, radius: 8, border: `1 solid ${t.border}`, bg: t.raised, svg: '16x16' });
  for (const c of got.face) expect(c).toMatchObject({ w: 32, h: 32, radius: 8, border: `1 solid ${t.border}`, bg: t.card, svg: '16x16' });
  for (const c of got.emoji) expect(c).toMatchObject({ w: 32, h: 32, radius: 8, border: `1 solid ${t.border}`, bg: t.card, font: '16px/20px' });
  // Swatch: 32x24 r6, no line, 14px icons.
  for (const c of got.swatch) expect(c).toMatchObject({ w: 32, h: 24, radius: 6, svg: '14x14' });
  for (const c of got.swatch) expect(c.border.startsWith('0 ')).toBe(true);
  // Icon and label: py 6 / px 12, r8, the line, the stance at 15%, icon over label, 4 apart.
  for (const c of got.iconLabel) {
    expect(c).toMatchObject({ pad: '6 12 6 12', radius: 8, border: `1 solid ${t.border}`, gap: 4, dir: 'column', svg: '16x16', label: '12px/16px 500' });
    expect(c.bg).toBe(c.tint);
  }
});

test('Privacy: lookups, domains as chips, the four presets, review of queued captures on; all kept after a reload', async ({ extension }) => {
  const options = await optionsPage(extension);
  await settingsPage(options, 'Privacy');
  const lookups = options.getByRole('switch', { name: 'Look up the page you are on' });
  await expect(lookups).not.toBeChecked();
  const review = options.getByRole('switch', { name: 'Review queued captures after a server change' });
  await expect(review).toBeChecked();
  await expect(options.getByText('On: queued captures wait in Recent until you confirm them.')).toBeVisible();

  const presets = options.getByRole('radiogroup', { name: 'Redact before sending' });
  await expect(presets.getByRole('radio')).toHaveText(['Default', 'Strict', 'Minimal', 'Off']);
  await expect(presets.getByRole('radio', { name: 'Default' })).toBeChecked();
  await expect(options.getByText('Default removes secrets only (best effort).', { exact: false })).toBeVisible();
  await presets.getByRole('radio', { name: 'Strict' }).click();

  const deny = options.getByRole('textbox', { name: 'Never capture on these domains' });
  await deny.fill('ads.example.com');
  await deny.press('Enter');
  await expect(options.getByRole('list', { name: 'Never capture on these domains' }).getByRole('listitem')).toHaveText(['ads.example.com']);
  // The chip is the design's "name ×" text in 12/16, 3px by 8px inside a 1px line: as wide as that text drawn so.
  const [chipWidth, designWidth] = await options
    .getByRole('list', { name: 'Never capture on these domains' })
    .getByRole('listitem')
    .evaluate((li) => {
      const probe = document.createElement('span');
      probe.textContent = 'ads.example.com ×';
      Object.assign(probe.style, { font: getComputedStyle(li).font, padding: '3px 8px', border: '1px solid', display: 'inline-block', whiteSpace: 'pre' });
      li.parentElement!.append(probe);
      const w = probe.getBoundingClientRect().width;
      probe.remove();
      return [li.getBoundingClientRect().width, w];
    });
  expect(Math.abs(chipWidth - designWidth)).toBeLessThanOrEqual(0.5);
  // Its remove button answers anywhere in a 24 by 24 square centred on the mark.
  const missed = await options.getByRole('button', { name: 'Remove ads.example.com' }).evaluate((b) => {
    const r = b.getBoundingClientRect();
    const [cx, cy] = [r.left + r.width / 2, r.top + r.height / 2];
    const points = [-11.5, 0, 11.5].flatMap((dx) => [-11.5, 0, 11.5].map((dy) => [cx + dx, cy + dy]));
    return points.filter(([x, y]) => document.elementFromPoint(x, y) !== b);
  });
  expect(missed).toEqual([]);
  await savePage(options);

  await options.reload();
  await settingsPage(options, 'Privacy');
  await expect(presets.getByRole('radio', { name: 'Strict' })).toBeChecked();
  await expect(options.getByRole('list', { name: 'Never capture on these domains' }).getByRole('listitem')).toHaveText(['ads.example.com']);
  await settingsRoot(options);
  await expect(rows(options).nth(3)).toHaveAccessibleDescription('Page lookups off · redaction strict · domains');
});

test('Privacy: "What it covers" opens and closes from the keyboard; hidden while Off is chosen', async ({ extension }) => {
  const options = await optionsPage(extension);
  await settingsPage(options, 'Privacy');
  const presets = options.getByRole('radiogroup', { name: 'Redact before sending' });
  const covers = options.getByRole('button', { name: 'What it covers' });
  const scope = options.getByText(/^Secrets are text shaped like API keys/);
  await expect(covers).toHaveAttribute('aria-expanded', 'false');
  await expect(scope).toHaveCount(0);

  // From the checked preset, Tab lands on the disclosure next.
  await presets.getByRole('radio', { name: 'Default' }).focus();
  await options.keyboard.press('Tab');
  await expect(covers).toBeFocused();
  await options.keyboard.press('Enter');
  await expect(covers).toHaveAttribute('aria-expanded', 'true');
  await expect(scope).toBeVisible();
  await options.keyboard.press('Space');
  await expect(covers).toHaveAttribute('aria-expanded', 'false');
  await expect(scope).toHaveCount(0);

  await presets.getByRole('radio', { name: 'Off' }).click();
  await expect(covers).toHaveCount(0);
  await presets.getByRole('radio', { name: 'Default' }).click();
  await expect(covers).toBeVisible();
});

test.describe('against the server', () => {
  test.use({ exoGrants: grants() });
  test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

  test('Defaults: profile and pipeline from the server, the picker open, stance defaults', async ({ extension, server }) => {
    // A fresh server has no pipelines of its own: one to pick.
    await apiPost(server, '/api/v1/pipelines', { name: 'notes', description: 'Notes', steps: JSON.stringify([{ name: 'textcleaner' }]) });
    await configure(extension, server, { lookups: false });
    const options = await optionsPage(extension);
    await settingsPage(options, 'Defaults');
    const profile = options.getByRole('combobox', { name: 'Profile', exact: true });
    await expect(profile).toHaveText('work');
    const pipeline = options.getByRole('combobox', { name: 'Pipeline', exact: true });
    await expect(pipeline).not.toHaveAttribute('aria-busy', 'true');
    await expect(pipeline).toHaveText('Server default');
    // Closed 40px; open the design's 1.5px edge makes it 41px, at any pixel ratio.
    // Held as a handle: open, the list hides the rest of the page from role queries.
    const trigger = (await pipeline.elementHandle())!;
    expect((await trigger.boundingBox())!.height).toBe(40);
    await pipeline.click();
    const list = options.getByRole('listbox');
    await expect(list).toBeVisible();
    expect((await trigger.boundingBox())!.height).toBe(41);
    await expect(list.getByRole('option')).toHaveText(['Server default', 'notes']);
    await list.getByRole('option', { name: 'notes', exact: true }).click();
    await expect(pipeline).toHaveText('notes');
    await expect(options.getByRole('radiogroup', { name: 'Default stance for highlights' })).toBeVisible();
    await expect(options.getByRole('radiogroup', { name: 'Default stance for page and element captures' })).toBeVisible();
    await savePage(options);
    await options.reload();
    await settingsPage(options, 'Defaults');
    await expect(pipeline).toHaveText('notes');
  });
  test('a select low in a short window opens usable: the page scrolls so every choice shows under it', async ({ extension, server }) => {
    for (const name of ['notes', 'papers', 'links', 'quotes']) {
      await apiPost(server, '/api/v1/pipelines', { name, description: name, steps: JSON.stringify([{ name: 'textcleaner' }]) });
    }
    await configure(extension, server, { lookups: false });
    const options = await optionsPage(extension);
    await options.setViewportSize({ width: 380, height: 360 });
    await settingsPage(options, 'Defaults');
    const pipeline = options.getByRole('combobox', { name: 'Pipeline', exact: true });
    await expect(pipeline).not.toHaveAttribute('aria-busy', 'true');
    // The trigger's bottom at the window's bottom edge: no room under it for the list.
    await pipeline.evaluate((el) => el.scrollIntoView({ block: 'end' }));
    const trigger = (await pipeline.elementHandle())!;
    await pipeline.click();
    const list = options.getByRole('listbox');
    await expect(list.getByRole('option')).toHaveCount(5);
    // Under the trigger, as drawn, and every choice whole inside the window.
    await expect
      .poll(async () => {
        const t = (await trigger.boundingBox())!;
        const l = (await list.boundingBox())!;
        const items = await list.getByRole('option').evaluateAll((els) => els.map((e) => e.getBoundingClientRect().toJSON() as DOMRect));
        return l.y >= t.y + t.height && t.y >= 0 && items.every((r) => r.top >= 0 && r.bottom <= 360 && r.height >= 36);
      })
      .toBe(true);
    await list.getByRole('option', { name: 'quotes', exact: true }).click();
    await expect(pipeline).toHaveText('quotes');
  });
});

test.describe('redaction on the way out', () => {
  test.use({ exoGrants: captureGrants('tabs', 'scripting') });
  test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

  test('Strict: an email in a note reaches the server as <EMAIL>', async ({ extension, server, site, page }) => {
    await configure(extension, server, { lookups: false });
    const options = await optionsPage(extension);
    await settingsPage(options, 'Privacy');
    await options
      .getByRole('radiogroup', { name: 'Redact before sending' })
      .getByRole('radio', { name: 'Strict' })
      .click();
    await savePage(options);
    await options.close();

    await page.goto(site.article);
    const panel = await openPanel(extension, page);
    await panel.getByRole('tab', { name: 'Page' }).click();
    await panel.getByRole('combobox', { name: /^Note \(optional/ }).fill('ask ada@example.com');
    await panel.getByRole('button', { name: 'Capture page' }).click();
    await expect.poll(() => server.proxy.count('POST', '/api/v1/capture/page')).toBe(1);
    const [post] = server.proxy.requests('POST', '/api/v1/capture/page');
    const body = JSON.parse(post.body) as { note?: string };
    expect(body.note).toBe('ask <EMAIL>');
    expect(post.body).not.toContain('ada@example.com');
  });
});
