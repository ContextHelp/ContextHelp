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

/** The design's toolbar mark: the action colour tile, its ink "c". */
const TILE = '00c8e8';
const INK = '00323b';

/** WCAG contrast of two rrggbb[aa] colours. */
function contrast(a: string, b: string): number {
  const lum = (h: string) => {
    const [r, g, bl] = [0, 2, 4].map((i) => {
      const c = parseInt(h.slice(i, i + 2), 16) / 255;
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * bl;
  };
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

/** A PNG's chunk types and its pixels as rrggbbaa (8-bit RGBA, any row filter). */
function decode(png: Bytes & { length: number }): { chunks: string[]; px: (x: number, y: number) => string; all: string[] } {
  const { inflateSync } = require('node:zlib') as { inflateSync(b: unknown): Uint8Array };
  const raw = png as unknown as Uint8Array;
  const chunks: string[] = [];
  const idat: Uint8Array[] = [];
  let size = 0;
  for (let i = 8; i < png.length; ) {
    const len = png.readUInt32BE(i);
    const type = png.subarray(i + 4, i + 8).toString('latin1');
    chunks.push(type);
    if (type === 'IHDR') size = png.readUInt32BE(i + 8);
    if (type === 'IDAT') idat.push(raw.subarray(i + 8, i + 8 + len));
    i += 12 + len;
  }
  const joined = new Uint8Array(idat.reduce((n, c) => n + c.length, 0));
  idat.reduce((o, c) => (joined.set(c, o), o + c.length), 0);
  const data = inflateSync(joined);
  const stride = size * 4;
  const rows: Uint8Array[] = [];
  let prev = new Uint8Array(stride);
  for (let y = 0; y < size; y++) {
    const f = data[y * (stride + 1)];
    const line = data.slice(y * (stride + 1) + 1, (y + 1) * (stride + 1));
    for (let x = 0; x < stride; x++) {
      const a = x >= 4 ? line[x - 4] : 0;
      const b = prev[x];
      const c = x >= 4 ? prev[x - 4] : 0;
      const pa = Math.abs(b - c);
      const pb = Math.abs(a - c);
      const pc = Math.abs(a + b - 2 * c);
      const paeth = pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
      line[x] = (line[x] + [0, a, b, (a + b) >> 1, paeth][f]) & 255;
    }
    rows.push(line);
    prev = line;
  }
  const hex = (r: Uint8Array, x: number) => Array.from(r.subarray(x * 4, x * 4 + 4), (v) => v.toString(16).padStart(2, '0')).join('');
  const all = rows.flatMap((r) => Array.from({ length: size }, (_, x) => hex(r, x)));
  return { chunks, px: (x, y) => hex(rows[y], x), all };
}

describe("toolbar icons: the design's mark", () => {
  it.each([16, 32, 48, 128])('%ipx: the action-colour tile with rounded corners and the ink "c", plain sRGB', (size) => {
    const png = readFileSync(join(root, 'public', 'icon', `${size}.png`)) as Bytes & { length: number };
    const { chunks, px, all } = decode(png);
    // No colour profile or metadata: the pixel values are the sRGB colours.
    expect(chunks.filter((c) => !['IHDR', 'IDAT', 'IEND'].includes(c))).toEqual([]);
    expect(px(size / 2, 1)).toBe(`${TILE}ff`);
    expect(px(1, size / 2)).toBe(`${TILE}ff`);
    // Rounded: the corner pixel is clear.
    expect(px(0, 0).slice(6)).toBe('00');
    // The "c" is rendered at this size, not shrunk from a larger one: its
    // stroke keeps pixels at or near the ink, at least 4.5:1 on the tile.
    const glyph = all.filter((p) => p.endsWith('ff') && contrast(p, TILE) >= 4.5);
    expect(glyph.length).toBeGreaterThanOrEqual(size / 4);
    if (size >= 32) expect(glyph).toContain(`${INK}ff`);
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
