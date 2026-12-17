/**
 * @jest-environment node
 */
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
export {};
const source = walk(__dirname).filter((p) => /\.tsx?$/.test(p) && !/\.test\.tsx?$/.test(p));

describe('where options open', () => {
  // runtime.openOptionsPage() lands on the extension details page in
  // Brave when the page is embedded, and still resolves. The sidebar needs
  // no options tab: it shows options in place of the capture form.
  it('no source calls runtime.openOptionsPage; the sidebar shows options in the panel, not in a tab', () => {
    expect(source.length).toBeGreaterThan(50);
    expect(source.filter((p) => /\bopenOptionsPage\s*\(/.test(readFileSync(p, 'utf8')))).toEqual([]);
    const sidebar = readFileSync(join(__dirname, 'entrypoints', 'sidepanel', 'main.tsx'), 'utf8');
    expect(sidebar).not.toContain('@exo/cli/options');
  });

  it('no source reads navigator.brave: ctxt opens the same way in every browser', () => {
    expect(source.filter((p) => /navigator\.brave|\bisBrave\b/.test(readFileSync(p, 'utf8')))).toEqual([]);
  });
});
