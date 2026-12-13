/**
 * App code stays bundler-portable: only entrypoints (defineBackground,
 * defineContentScript) and the build env adapter may import the exo CLI.
 * Tests are not bundled and may use its config types.
 */
declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync, readdirSync, statSync } = require('node:fs') as {
  readFileSync(p: string, enc: 'utf8'): string;
  readdirSync(p: string): string[];
  statSync(p: string): { isDirectory(): boolean };
};
const { join, relative, sep } = require('node:path') as {
  join(...parts: string[]): string;
  relative(from: string, to: string): string;
  sep: string;
};

const src = __dirname;
const CLI = ['@exo', 'cli'].join('/');

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}

const appFiles = walk(src)
  .map((p) => relative(src, p).split(sep).join('/'))
  .filter((p) => /\.(ts|tsx)$/.test(p))
  .filter((p) => !/\.test\.tsx?$/.test(p))
  .filter((p) => !p.startsWith('entrypoints/') && p !== 'env/build.ts');

describe('bundler portability', () => {
  it('scans app code', () => {
    expect(appFiles).toEqual(expect.arrayContaining(['access.tsx', 'settings.ts', 'env/definitions.ts']));
  });

  it(`no app module outside entrypoints and env/build.ts imports ${CLI}`, () => {
    const offenders = appFiles.filter((p) => readFileSync(join(src, p), 'utf8').includes(CLI));
    expect(offenders).toEqual([]);
  });
});

export {};
