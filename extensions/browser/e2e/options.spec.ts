import { GRANTED_TIMEOUT_MS, configure, expect, grants, test } from './fixtures';
import { savePage, settingsPage, settingsRoot } from './settings';

// A failed "Test connection" says so beside the button, marks the field to
// fix (aria-invalid, the message under it as its description) and moves
// focus to it.

test('in the side panel, a server URL that is not valid is marked and focused; the result is beside the button', async ({
  extension,
}) => {
  const panel = await extension.context.newPage();
  await panel.goto(extension.getURL('sidepanel.html'));
  await panel.getByRole('button', { name: 'Settings' }).click();
  const options = panel.getByRole('region', { name: 'Settings' });
  await settingsPage(options, 'Servers');
  const url = options.getByLabel('Server URL');
  await expect(url).not.toHaveValue('');
  await url.fill('ftp://ctxt.example.test');
  await options.getByRole('button', { name: 'Test connection' }).click();

  await expect(options.locator('#connection-result').getByRole('alert')).toHaveText('Not tested: the server URL is not valid.');
  await expect(url).toHaveAttribute('aria-invalid', 'true');
  await expect(url).toHaveAccessibleDescription('Use https, not ftp.');
  await expect(url).toBeFocused();

  await url.fill('https://ctxt.example.test');
  await expect(url).not.toHaveAttribute('aria-invalid', 'true');
});

test.describe('against the server', () => {
  test.use({ exoGrants: grants() });
  test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

  test('a token the server rejects (401): the API token is marked and focused; the result is beside the button', async ({
    extension,
    server,
  }) => {
    await configure(extension, server, { token: 'wrong-token', lookups: false });
    const options = await extension.openOptions();
    await settingsPage(options, 'Servers');
    await expect(options.getByLabel('Server URL')).toHaveValue(server.url);
    await options.getByRole('button', { name: 'Test connection' }).click();

    await expect(options.locator('#connection-result').getByRole('alert')).toHaveText(/^Unauthorized: /);
    const token = options.getByLabel('API token');
    await expect(token).toHaveAttribute('aria-invalid', 'true');
    // The message first, then the field's help.
    await expect(token).toHaveAccessibleDescription(/^The server rejected this API token\. /);
    await expect(token).toBeFocused();
    await expect(options.getByLabel('Server URL')).not.toHaveAttribute('aria-invalid', 'true');
    expect(server.proxy.requests('GET', '/api/v1/profiles').map((r) => r.status)).toContain(401);
  });
});

// Settings in the panel top it: the app header (mark, server pill, gear)
// is not drawn while they show. Back bar 0-51, the cards 16px under it;
// the Defaults card with no default stance on one line.
test.describe('settings in the side panel, against the server', () => {
  test.use({ exoGrants: grants() });
  test.describe.configure({ timeout: GRANTED_TIMEOUT_MS });

  test('settings draw no app header: the Back bar tops the panel and the cards start 16px under it', async ({ extension, server }) => {
    await configure(extension, server, { lookups: false });
    const panel = await extension.context.newPage();
    await panel.setViewportSize({ width: 380, height: 800 });
    await panel.goto(extension.getURL('sidepanel.html'));
    await panel.getByRole('button', { name: 'Settings' }).click();
    const options = panel.getByRole('region', { name: 'Settings' });
    await expect(options.getByRole('heading', { level: 1, name: 'Settings' })).toBeFocused();
    await expect(panel.getByRole('img', { name: 'ctxt' })).toHaveCount(0);
    await expect(panel.getByRole('button', { name: 'Settings', exact: true })).toHaveCount(0);
    // No default stance for highlights (pick the picked one again for none).
    await settingsPage(options, 'Defaults');
    await options.getByRole('radiogroup', { name: 'Default stance for highlights' }).getByRole('radio', { checked: true }).click();
    await savePage(options);
    await settingsRoot(options);
    const nav = options.getByRole('navigation', { name: 'Settings pages' });
    await expect(nav.getByRole('button', { name: 'Defaults', exact: true })).toContainText('no default stance');
    const at = await options.evaluate((root) => {
      const bar = root.querySelector('header')!.getBoundingClientRect();
      const cards = Array.from(root.querySelectorAll('nav button'), (b) => b.getBoundingClientRect());
      return { barTop: bar.top, barBottom: bar.bottom, firstCard: cards[0].top, defaults: cards[1].height };
    });
    expect(at).toEqual({ barTop: 0, barBottom: 51, firstCard: 67, defaults: 66 });
  });

  // The open Pipeline list holds its place, as drawn: what follows moves
  // down under it (18px below the list), never covered by it.
  test('Defaults: the open Pipeline list pushes the stance defaults down; none is covered', async ({ extension, server }) => {
    await configure(extension, server, { lookups: false });
    const panel = await extension.context.newPage();
    await panel.setViewportSize({ width: 380, height: 1200 });
    await panel.goto(extension.getURL('sidepanel.html'));
    await panel.getByRole('button', { name: 'Settings' }).click();
    const options = panel.getByRole('region', { name: 'Settings' });
    await settingsPage(options, 'Defaults');
    // By id: while the list is open, Radix hides the rest from role queries.
    const label = panel.locator('#defaultHighlightStance');
    await expect(label).toBeVisible();
    const before = (await label.boundingBox())!;
    await options.getByRole('combobox', { name: 'Pipeline', exact: true }).click();
    const list = panel.getByRole('listbox');
    await expect(list).toBeVisible();
    const box = (await list.boundingBox())!;
    const after = (await label.boundingBox())!;
    expect(Math.round(after.y - (box.y + box.height))).toBe(18);
    // The list, the 6px over it, and the 1px the open trigger grows by (its 1.5px edge, as drawn).
    expect(Math.round(after.y - before.y)).toBe(Math.round(box.height + 6 + 1));
  });
});
