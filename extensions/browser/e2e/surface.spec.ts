import { test, expect } from '@exo/e2e';

// The fixture has no side panel opener yet; the panel document is an
// ordinary extension page, so open it by URL.
test('the side panel renders the capture form', async ({ extension }) => {
  const page = await extension.context.newPage();
  await page.goto(extension.getURL('sidepanel.html'));
  await expect(page.locator('h1')).toBeVisible();
  await expect(page.getByRole('combobox')).toBeVisible();
});

test('the options page renders', async ({ extension }) => {
  const options = await extension.openOptions();
  await expect(options.locator('h1')).toBeVisible();
});

test('there is no popup', async ({ extension }) => {
  await expect(extension.openPopup()).rejects.toThrow();
});
