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
    await pipeline.click();
    const list = options.getByRole('listbox');
    await expect(list).toBeVisible();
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
