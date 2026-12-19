/**
 * tokens.css is the one place colours are set: the light theme declares
 * every token, the dark theme overrides the ones that change with the
 * scheme. Every token is used somewhere in src/, and every custom property
 * src/ reads is declared somewhere, so a renamed or retired token cannot
 * leave a dead reference behind. The values themselves are held by the
 * contrast tests (tokens.contrast.test.ts), which read this file.
 */
import { darkVars, schemeVars } from './testing/tailwind';

declare const require: { (id: string): unknown; resolve(id: string): string };
declare const __dirname: string;
const { readFileSync, readdirSync, statSync } = require('node:fs') as {
  readFileSync(p: string, e: 'utf8'): string;
  readdirSync(p: string): string[];
  statSync(p: string): { isDirectory(): boolean };
};
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');
const SRC = join(__dirname, '..');

/** Every file under `dir` with one of `exts`, tests left out. */
function sources(dir: string, exts: RegExp): string[] {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    if (statSync(p).isDirectory()) return sources(p, exts);
    return exts.test(f) && !/\.test\./.test(f) ? [p] : [];
  });
}

/** The shipped sources: test files and the test helpers (src/ui/testing/) left out. */
const SOURCE_FILES = sources(SRC, /\.(tsx?|css)$/)
  .filter((p) => !p.includes(join('ui', 'testing', '')))
  .map((p) => [p, readFileSync(p, 'utf8')] as const);

/**
 * Tokens one value serves in both schemes: the action colour and its
 * states, the radius, the ingest preview outline drawn over web pages,
 * and the shared rating control's names (they point at the stance tokens,
 * which do change).
 */
const SCHEME_INDEPENDENT = ['--primary', '--primary-foreground', '--primary-hover', '--primary-pressed', '--radius', '--ingest', '--card-preview'];

describe('tokens', () => {
  it('the stance tiles take the theme radius', () => {
    expect(schemeVars(TOKENS, 'light').get('--exo-rating-radius')).toBe('var(--radius)');
  });

  it('a stance tile under the pointer fills with the hover fill', () => {
    expect(schemeVars(TOKENS, 'light').get('--exo-rating-hover')).toBe('var(--accent)');
  });

  it("an empty place's dashed frame: the design's #b5b3a8 light, #5a6574 dark", () => {
    expect(schemeVars(TOKENS, 'light').get('--border-dashed')).toBe('#b5b3a8');
    expect(darkVars(TOKENS).get('--border-dashed')).toBe('#5a6574');
  });

  it("the picker bar's Clear edge: #8b8f93 light (the design's token), the same mix written out in dark", () => {
    expect(schemeVars(TOKENS, 'light').get('--picker-clear-edge')).toBe('#8b8f93');
    expect(darkVars(TOKENS).get('--picker-clear-edge')).toBe('#7e8288');
  });

  it("the picker bar's count text: the design's #b8c0cc light; in dark the bar's text at 75% written out", () => {
    expect(schemeVars(TOKENS, 'light').get('--picker-count')).toBe('#b8c0cc');
    expect(darkVars(TOKENS).get('--picker-count')).toBe('#494d54');
  });

  it('dark overrides only tokens the light theme declares', () => {
    const light = new Set(schemeVars(TOKENS, 'light').keys());
    const dark = [...darkVars(TOKENS).keys()];
    expect(dark.filter((k) => !light.has(k))).toEqual([]);
  });

  it('dark sets every token but the ones that serve both schemes', () => {
    const dark = new Set(darkVars(TOKENS).keys());
    const lightOnly = [...schemeVars(TOKENS, 'light').keys()].filter((k) => !k.startsWith('--exo-') && !dark.has(k));
    expect(lightOnly.sort()).toEqual([...SCHEME_INDEPENDENT].sort());
  });

  it('every token is used somewhere in src/', () => {
    // The two theme files only declare and map tokens: a use is elsewhere.
    const theme = [join('ui', 'tokens.css'), join('ui', 'theme.css')];
    const text = SOURCE_FILES.filter(([p]) => !theme.some((t) => p.endsWith(t)))
      .map(([, s]) => s)
      .join('\n');
    // The rounded-* scale (theme.css) is built on --radius; the shared
    // rating control's stylesheet reads --exo-rating-*.
    const indirect = (k: string) => k === '--radius' || k.startsWith('--exo-');
    const unused = [...schemeVars(TOKENS, 'light').keys()].filter((k) => {
      if (indirect(k)) return false;
      // A var() reference, or a utility naming it (bg-, text-, border-, ring-, outline-, fill- ...).
      return !text.includes(`var(${k})`) && !new RegExp(`\\b[a-z]+-${k.slice(2)}(?![\\w-])`).test(text);
    });
    expect(unused).toEqual([]);
  });

  it('every custom property src/ reads is declared', () => {
    // Declared: in a stylesheet (`--x:`), in an inline style object
    // (`'--x':`), or by Tailwind's own theme (--spacing and the rest).
    const declaration = /(?:^|[\s{;'"])(--[\w-]+)['"]?\s*:/g;
    const declared = new Set<string>();
    const tailwindTheme = readFileSync(require.resolve('tailwindcss/theme.css'), 'utf8');
    for (const text of [tailwindTheme, ...SOURCE_FILES.map(([, s]) => s)]) {
      for (const m of text.matchAll(declaration)) declared.add(m[1]);
    }
    // Set at runtime on the element by the library that draws it: Radix's
    // popper sizes and origins, the rating control's per-item colour.
    const runtime = (k: string) => k.startsWith('--radix-') || k === '--exo-rating-stroke';

    // Read: var(--x), or Tailwind's shorthand (--x) in a utility.
    const read = /var\((--[\w-]+)|(?<![\w-])\((--[\w-]+)\)/g;
    const dead = SOURCE_FILES.flatMap(([p, s]) =>
      [...s.matchAll(read)]
        .map((m) => m[1] ?? m[2])
        .filter((k) => !declared.has(k) && !runtime(k))
        .map((k) => `${p.slice(SRC.length + 1)}: ${k}`),
    );
    expect([...new Set(dead)]).toEqual([]);
  });
});
