import { test, expect, type ExtensionFixture } from '@exo/e2e';
import type { Page } from '@playwright/test';
import { settingsPage, settingsRoot } from './settings';

// The fixture has no side panel opener yet; the panel document is an
// ordinary extension page, so open it by URL.
test('the side panel renders the capture form', async ({ extension }) => {
  const page = await extension.context.newPage();
  await page.goto(extension.getURL('sidepanel.html'));
  await expect(page.getByRole('heading', { name: 'Capture', level: 1 })).toBeAttached();
  await expect(page.getByRole('tab', { name: 'Page' })).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Hints' })).toBeVisible();
});

test('the options page renders the settings root', async ({ extension }) => {
  const options = await extension.openOptions();
  await expect(options.getByRole('heading', { name: 'Settings', level: 1 })).toBeVisible();
  await expect(options.getByRole('navigation', { name: 'Settings pages' }).getByRole('button')).toHaveCount(4);
});

test('there is no popup', async ({ extension }) => {
  await expect(extension.openPopup()).rejects.toThrow();
});

/** The worker's settings record for "Open ctxt in", read and written in its own database. */
function openInRecord(extension: ExtensionFixture, write?: unknown): Promise<unknown> {
  return extension.evaluate(
    (w: { value?: unknown; set: boolean }) =>
      new Promise<unknown>((resolve, reject) => {
        const req = indexedDB.open('ctxt-settings');
        req.onerror = () => reject(req.error);
        req.onsuccess = () => {
          const db = req.result;
          const store = db.transaction('kv', 'readwrite').objectStore('kv');
          const op = w.set ? store.put(w.value, 'state:openIn') : store.get('state:openIn');
          op.onerror = () => reject(op.error);
          op.onsuccess = () => {
            db.close();
            resolve(w.set ? undefined : op.result);
          };
        };
      }),
    { value: write, set: write !== undefined },
  );
}

/** The checked "Open ctxt in" choice, read again until the worker answers (install seeding may still run). */
async function openInChoice(options: Page): Promise<string[]> {
  const group = options.getByRole('radiogroup', { name: 'Open ctxt in' });
  let checked: string[] = [];
  await expect
    .poll(async () => {
      await options.reload();
      await settingsPage(options, 'Open ctxt in');
      checked = await group.getByRole('radio', { checked: true }).allTextContents();
      return checked.length;
    })
    .toBe(1);
  return checked;
}

test('the options page offers where ctxt opens, side panel by default', async ({ extension }) => {
  const options = await extension.openOptions();
  expect(await openInChoice(options)).toEqual(['Side panel']);
  const group = options.getByRole('radiogroup', { name: 'Open ctxt in' });
  await expect(group.getByRole('radio')).toHaveText(['Side panel', 'Window']);
  await expect(options.getByText(/Brave/)).toHaveCount(0);
});

// The toolbar cannot be clicked from Playwright: what a click does is the
// browser's side panel behaviour, which the worker sets. With it on, Chrome
// opens the side panel itself and never hands the click to the worker, so
// no window opens.
test('with default settings the toolbar button opens the side panel, not a window', async ({ extension }) => {
  // Once options shows the choice, the worker has read it and set the behaviour from it.
  const options = await extension.openOptions();
  expect(await openInChoice(options)).toEqual(['Side panel']);
  const behaviour = () =>
    extension.evaluate(async () => {
      const c = (globalThis as unknown as { chrome: { sidePanel: { getPanelBehavior(): Promise<{ openPanelOnActionClick?: boolean }> } } }).chrome;
      return (await c.sidePanel.getPanelBehavior()).openPanelOnActionClick === true;
    });
  // Read twice, apart: the behaviour stays on, not just the start value.
  expect(await behaviour()).toBe(true);
  await options.waitForTimeout(500);
  expect(await behaviour()).toBe(true);
  expect(extension.context.pages().filter((p) => p.url().includes('sidepanel.html'))).toEqual([]);
});

test('a stored automatic choice from an older build reads as side panel', async ({ extension }) => {
  const options = await extension.openOptions();
  await openInChoice(options);
  // Written as the worker writes a value, with the old choice in its place.
  const record = await openInRecord(extension);
  const old = JSON.parse(JSON.stringify(record).replace(/"panel"/, '"auto"'));
  expect(old).not.toEqual(record);
  await openInRecord(extension, old);
  await options.close();
  // A fresh worker reads the record from the database, not from memory.
  await extension.evictServiceWorker();
  const fresh = await extension.openOptions();
  expect(await openInChoice(fresh)).toEqual(['Side panel']);
  await expect(fresh.getByRole('button', { name: 'Enter a new value: Open ctxt in' })).toHaveCount(0);
});

// The sidebar's "Open settings" (shown while the server is unreachable)
// shows settings in the panel, in place of the capture form: no tab opens.
test('"Open settings" in the side panel replaces the capture form with settings; their Back returns to it', async ({ extension }) => {
  const panel = await extension.context.newPage();
  await panel.goto(extension.getURL('sidepanel.html'));
  await expect(panel.getByRole('heading', { name: 'Capture', level: 1 })).toBeAttached();
  const pages = extension.context.pages().length;
  await panel.getByRole('button', { name: 'Open settings' }).click();
  const settings = panel.getByRole('region', { name: 'Settings' });
  await expect(settings.getByRole('heading', { name: 'Settings', level: 1 })).toBeFocused();
  await settingsPage(settings, 'Servers');
  await expect(settings.getByLabel('Server URL')).toBeVisible();
  await expect(panel.getByRole('heading', { name: 'Capture', level: 1 })).toHaveCount(0);
  expect(extension.context.pages()).toHaveLength(pages);
  await settingsRoot(settings);
  await expect(settings.getByRole('button', { name: 'Servers', exact: true })).toBeFocused();
  await settings.getByRole('button', { name: 'Back' }).click();
  await expect(panel.getByRole('heading', { name: 'Capture', level: 1 })).toBeAttached();
  await expect(panel.getByRole('region', { name: 'Settings' })).toHaveCount(0);
});
