import { GRANTED_TIMEOUT_MS, configure, expect, grants, test } from './fixtures';
import { settingsPage } from './settings';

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
