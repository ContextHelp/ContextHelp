/** @jest-environment node */
/**
 * The card's own stylesheet: the shared theme, and utilities only from the
 * files the card renders, so the content script does not inline every
 * class of every extension page. Every file the card pulls in from src/ui
 * must be scanned, or its classes ship unstyled.
 */
import { buildCss, declsFor, scanSources } from '../../ui/testing/tailwind';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const fs = require('node:fs') as {
  readFileSync(p: string, e: 'utf8'): string;
  readdirSync(p: string): string[];
  existsSync(p: string): boolean;
};
const { dirname, join, resolve, relative } = require('node:path') as {
  dirname(p: string): string;
  join(...p: string[]): string;
  resolve(...p: string[]): string;
  relative(a: string, b: string): string;
};

const SRC = resolve(__dirname, '../..');
const SHEET = join(__dirname, 'card.css');

/** A relative import resolved to its file. */
function fileOf(from: string, spec: string): string | null {
  const base = resolve(dirname(from), spec);
  for (const f of [base, `${base}.ts`, `${base}.tsx`, join(base, 'index.ts')]) {
    if (fs.existsSync(f) && /\.tsx?$/.test(f)) return f;
  }
  return null;
}

/** Every module the card reaches through relative value imports, from its own non-test files. */
function cardModules(): string[] {
  const start = fs
    .readdirSync(__dirname)
    .filter((f) => /\.tsx?$/.test(f) && !/\.test\./.test(f))
    .map((f) => join(__dirname, f));
  const seen = new Set<string>();
  const todo = [...start];
  while (todo.length) {
    const f = todo.pop()!;
    if (seen.has(f)) continue;
    seen.add(f);
    const src = fs.readFileSync(f, 'utf8');
    for (const m of src.matchAll(/^import (?!type )[^;]*?from '(\.[^']+)'/gm)) {
      const next = fileOf(f, m[1]);
      if (next) todo.push(next);
    }
  }
  return [...seen];
}

describe('the card stylesheet', () => {
  it('builds on the shared theme and tokens, not a copy', () => {
    const css = fs.readFileSync(SHEET, 'utf8');
    expect(css).toMatch(/@import 'tailwindcss' source\(none\);/);
    expect(css).toContain("@import '../../ui/tokens.css';");
    expect(css).toContain("@import '../../ui/theme.css';");
    expect(css).not.toMatch(/@theme|--color-|#[0-9a-f]{3,8}\b/i);
  });

  it('the content script inlines it, not the page stylesheet', () => {
    const entry = fs.readFileSync(join(SRC, 'entrypoints/content.ts'), 'utf8');
    expect(entry).toContain("from '../content/card/card.css?inline'");
    expect(entry).not.toContain('styles.css');
  });

  it('scans every src/ui file the card renders, and nothing outside the card and those files', async () => {
    const sources = await scanSources(SHEET);
    const scanned = sources.filter((s) => !s.negated).map((s) => resolve(s.base, s.pattern));
    const covered = (f: string) => scanned.some((p) => p === f || f.startsWith(`${p.replace(/\/$/, '')}/`));
    const ui = cardModules().filter((f) => f.startsWith(join(SRC, 'ui') + '/'));
    expect(ui.map((f) => relative(SRC, f))).toEqual(expect.arrayContaining(['ui/composites/StancePicker.tsx', 'ui/stance.ts']));
    expect(ui.filter((f) => !covered(f)).map((f) => relative(SRC, f))).toEqual([]);
    const outside = scanned.filter((p) => !p.startsWith(__dirname) && !ui.includes(p));
    expect(outside.map((p) => relative(SRC, p))).toEqual([]);
    expect(sources.some((s) => s.negated && /\.test\./.test(s.pattern))).toBe(true);
  });

  it('paints through the theme tokens: card ground and stance fills', async () => {
    const css = await buildCss(['bg-card', 'bg-stance-agree', 'text-stance-foreground'], '', SHEET);
    expect(declsFor(css, 'bg-card')).toEqual([['background-color', 'var(--card)']]);
    expect(declsFor(css, 'bg-stance-agree')).toEqual([['background-color', 'var(--stance-agree)']]);
    expect(css).toContain('--stance-agree:');
  });
});
