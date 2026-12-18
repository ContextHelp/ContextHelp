import { test, expect } from '@exo/e2e';

// The worker APIs read below; there is no @types/chrome in this project.
declare const chrome: {
  contextMenus: { update(id: string, props: object): Promise<void> };
  commands: { getAll(): Promise<Array<{ name?: string; description?: string }>> };
};

// A browser exposes no menu titles to read back: each item is shown to
// exist by updating it with nothing, which fails for an unknown id. The
// titles are pinned in src/menus.test.ts.
test('the context menu items are there, and the quick note is gone', async ({ extension }) => {
  const exists = (ids: string[]) =>
    extension.evaluate(
      (all: string[]) =>
        Promise.all(
          all.map((id) =>
            chrome.contextMenus.update(id, {}).then(
              () => true,
              () => false,
            ),
          ),
        ),
      ids,
    );
  await expect
    .poll(() => exists(['clip-selection', 'clip-page', 'clip-element', 'open-panel', 'open-panel-toolbar']))
    .toEqual([true, true, true, true, true]);
  expect(await exists(['note'])).toEqual([false]);
});

test('the keyboard commands say "capture"', async ({ extension }) => {
  const commands = await extension.evaluate(() => chrome.commands.getAll());
  const described = Object.fromEntries(commands.map((c) => [c.name, c.description]));
  expect(described).toMatchObject({
    'clip-page': 'Capture the current page',
    'clip-selection': 'Capture the selected text',
    'switch-profile': 'Switch profile',
  });
});
