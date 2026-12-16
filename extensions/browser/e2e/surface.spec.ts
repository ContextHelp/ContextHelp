import { test, expect } from '@exo/e2e';

// The fixture has no side panel opener yet; the panel document is an
// ordinary extension page, so open it by URL.
test('the side panel renders the capture form', async ({ extension }) => {
  const page = await extension.context.newPage();
  await page.goto(extension.getURL('sidepanel.html'));
  await expect(page.getByRole('heading', { name: 'Capture', level: 1 })).toBeAttached();
  await expect(page.getByRole('tab', { name: 'Page' })).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Hints' })).toBeVisible();
});

test('the options page renders', async ({ extension }) => {
  const options = await extension.openOptions();
  await expect(options.getByRole('heading', { name: /ctxt options/, level: 1 })).toBeVisible();
});

test('there is no popup', async ({ extension }) => {
  await expect(extension.openPopup()).rejects.toThrow();
});

test('the options page offers where ctxt opens, automatic by default', async ({ extension }) => {
  const options = await extension.openOptions();
  const group = options.getByRole('radiogroup', { name: 'Open ctxt in' });
  await expect(group.getByRole('radio')).toHaveText(['Automatic', 'Side panel', 'Window']);
  // The page may open before install seeding is done (every field unread):
  // read it again until the worker answers.
  await expect
    .poll(async () => {
      await options.reload();
      return group.getByRole('radio', { checked: true }).allTextContents();
    })
    .toEqual(['Automatic']);
});

// The sidebar's settings link opens the options page in a tab of its own
// (openOptions), never embedded in the extensions page.
test("the sidebar's options link opens the options page in a tab", async ({ extension }) => {
  const panel = await extension.context.newPage();
  await panel.goto(extension.getURL('sidepanel.html'));
  const opened = extension.context.waitForEvent('page');
  await panel.getByRole('button', { name: 'Open options' }).click();
  const options = await opened;
  await expect(options).toHaveURL(new RegExp(`^${extension.getURL('options.html').replace(/[.?]/g, '\\$&')}`));
  await expect(options.getByRole('heading', { name: /ctxt options/, level: 1 })).toBeVisible();
});
