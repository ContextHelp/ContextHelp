/**
 * Project layout the manifest is derived from: exo turns entrypoint files
 * into manifest keys, so a stray or missing file changes what ships.
 */

// Jest runs this on Node; the project types target the extension runtime
// (no Node typings), so the few fs/path calls used here are typed locally.
declare const require: (id: string) => unknown;
declare const __dirname: string;
interface Bytes {
  subarray(start: number, end: number): { toString(enc: 'latin1'): string };
  readUInt32BE(offset: number): number;
}
const { existsSync, readFileSync, readdirSync } = require('node:fs') as {
  existsSync(p: string): boolean;
  readdirSync(p: string): string[];
  readFileSync: { (p: string): Bytes; (p: string, enc: 'utf8'): string };
};
const { join } = require('node:path') as { join(...parts: string[]): string };

const root = join(__dirname, '..');
const entry = (p: string) => join(root, 'src', 'entrypoints', p);

describe('entrypoints', () => {
  it.each(['background.ts', 'content.ts', 'sidepanel/index.html', 'options/index.html'])(
    'has %s',
    (p) => {
      expect(existsSync(entry(p))).toBe(true);
    },
  );

  it('has no popup: the toolbar click opens the side panel', () => {
    expect(readdirSync(entry('.'))).not.toContain('popup');
  });
});

describe('toolbar icons', () => {
  it.each([16, 32, 48, 128])('public/icon/%i.png is a %ipx square PNG', (size) => {
    const png = readFileSync(join(root, 'public', 'icon', `${size}.png`));
    expect(png.subarray(1, 4).toString('latin1')).toBe('PNG');
    // IHDR: width and height are the first two big-endian words of the chunk.
    expect(png.readUInt32BE(16)).toBe(size);
    expect(png.readUInt32BE(20)).toBe(size);
  });
});

describe('package', () => {
  const pkg = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8'));

  it('is the private ctxt-browser 0.1.0 package', () => {
    expect(pkg).toMatchObject({ name: 'ctxt-browser', version: '0.1.0', private: true });
  });

  it('pins node to the repo toolchain', () => {
    const mise = readFileSync(join(root, '..', '..', 'mise.toml'), 'utf8');
    const node = /^node\s*=\s*"([^"]+)"/m.exec(mise)?.[1];
    expect(node).toBeDefined();
    expect(pkg.engines.node).toBe(node);
  });

  it('fails on an empty test suite', () => {
    expect(pkg.scripts.test).not.toMatch(/passWithNoTests/);
  });

  it('has no per-browser script: the browser matrix lives in exo.config.ts', () => {
    expect(JSON.stringify(pkg.scripts)).not.toMatch(/chrome|firefox/);
  });
});

describe('repo ignores', () => {
  it('has no rule for an output dir this project does not produce', () => {
    const gitignore = readFileSync(join(root, '..', '..', '.gitignore'), 'utf8');
    expect(gitignore).not.toMatch(/^extensions\/browser\/\.output\//m);
  });
});
