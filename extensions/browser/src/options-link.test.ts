/**
 * @jest-environment node
 */
import { settingsLink } from './options-link';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync, readdirSync, statSync } = require('node:fs') as {
  readFileSync(p: string, enc: 'utf8'): string;
  readdirSync(p: string): string[];
  statSync(p: string): { isDirectory(): boolean };
};
const { join } = require('node:path') as { join(...parts: string[]): string };

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}
const source = walk(__dirname).filter((p) => /\.tsx?$/.test(p) && !/\.test\.tsx?$/.test(p));

describe('settings link', () => {
  it('opens the options page through the opener it is given', () => {
    const open = jest.fn(async () => {});
    settingsLink(open)();
    expect(open).toHaveBeenCalledTimes(1);
  });

  it('a failure is logged, never thrown into the click', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    expect(() => settingsLink(() => Promise.reject(new Error('no options page')))()).not.toThrow();
    await new Promise((r) => setTimeout(r, 0));
    expect(error).toHaveBeenCalledWith('options: open:', 'no options page');
    error.mockRestore();
  });

  // runtime.openOptionsPage() lands on the extension details page in
  // Brave when the page is embedded, and still resolves: Exo's openOptions
  // opens the page in a tab where that happens.
  it('no source calls runtime.openOptionsPage; the sidebar links through openOptions', () => {
    expect(source.length).toBeGreaterThan(50);
    expect(source.filter((p) => /\bopenOptionsPage\s*\(/.test(readFileSync(p, 'utf8')))).toEqual([]);
    const sidebar = readFileSync(join(__dirname, 'entrypoints', 'sidepanel', 'main.tsx'), 'utf8');
    expect(sidebar).toContain("import { openOptions } from '@exo/cli/options';");
    expect(sidebar).toContain('settingsLink(openOptions)');
  });

  it("both extension pages report the browser's navigator.brave answer", () => {
    for (const page of ['sidepanel', 'options']) {
      const main = readFileSync(join(__dirname, 'entrypoints', page, 'main.tsx'), 'utf8');
      expect(main).toMatch(/reportBrave\(navigator, \(brave\) => settingsService\.get\(\)\.noteBrave\(brave\)\)/);
    }
  });
});
