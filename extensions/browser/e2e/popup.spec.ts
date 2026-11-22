import { test, expect } from '@exo/e2e';

test('the popup renders', async ({ extension }) => {
  const popup = await extension.openPopup();
  await expect(popup.locator('h1')).toBeVisible();
});
