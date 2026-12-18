import { expect, type Locator, type Page } from '@playwright/test';

/** A settings page, as its row on the settings root names it. */
export type SettingsPageName = 'Servers' | 'Defaults' | 'Open ctxt in' | 'Privacy';

/** Open `name` from the settings root shown in `scope` (the options page, or the panel's Settings region). */
export async function settingsPage(scope: Page | Locator, name: SettingsPageName): Promise<void> {
  await scope.getByRole('navigation', { name: 'Settings pages' }).getByRole('button', { name, exact: true }).click();
  await expect(scope.getByRole('heading', { level: 1, name, exact: true })).toBeFocused();
}

/** Back from a settings page to the root. */
export async function settingsRoot(scope: Page | Locator): Promise<void> {
  await scope.getByRole('button', { name: 'Back', exact: true }).click();
  await expect(scope.getByRole('navigation', { name: 'Settings pages' })).toBeVisible();
}

/** The save bar's state text on the page shown. */
export const saveStatus = (scope: Page | Locator): Locator => scope.locator('#save-status');

/** Save the page shown and wait for "Saved." (or a longer note starting so). */
export async function savePage(scope: Page | Locator): Promise<void> {
  await scope.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(saveStatus(scope)).toHaveText(/^Saved\./);
}

/**
 * How long a server list may take to load or give up: past the API
 * client's 10 s request timeout, after which a server that never answers
 * turns the field into a text field.
 */
const SERVER_LIST_MS = 15_000;

/**
 * Pick `value` in the server list field `label` (Profile, Pipeline) once
 * the list has loaded; when the server would not list them, type it.
 */
export async function pickServerChoice(scope: Page | Locator, label: string, value: string): Promise<void> {
  const page = 'page' in scope ? scope.page() : scope;
  const listed = scope.getByRole('combobox', { name: label, exact: true });
  const typed = scope.getByRole('textbox', { name: label, exact: true });
  await expect(listed.and(scope.locator(':not([aria-busy="true"])')).or(typed)).toBeVisible({ timeout: SERVER_LIST_MS });
  if (await typed.count()) {
    await typed.fill(value);
    return;
  }
  await listed.click();
  await page.getByRole('option', { name: value, exact: true }).click();
  await expect(listed).toHaveText(value);
}
