/** @jest-environment node */
/**
 * The card's own stylesheet: the shared theme, and utilities only from the
 * files the card renders, so the content script does not inline every
 * class of every extension page. Every file the card pulls in from src/ui
 * must be scanned, or its classes ship unstyled.
 */
import { reachedModules } from '../../ui/testing/modules';
import { buildCss, declsFor, scanSources } from '../../ui/testing/tailwind';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const fs = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join, resolve, relative } = require('node:path') as {
  join(...p: string[]): string;
  resolve(...p: string[]): string;
  relative(a: string, b: string): string;
};

const SRC = resolve(__dirname, '../..');
/** The in-page UI inlining this sheet: the card, the capture-mode toolbar, the item picker, the element picker's bar and the repaint layer. */
const MODE = resolve(__dirname, '../mode');
const ITEMS = resolve(__dirname, '../items');
const PICK = resolve(__dirname, '../pick');
const REPAINT = resolve(__dirname, '../repaint');
const OWN = [__dirname, MODE, ITEMS, PICK, REPAINT];
const SHEET = join(__dirname, 'card.css');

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

  it('scans every src/ui file the card and the toolbar render, and nothing outside them and those files', async () => {
    const sources = await scanSources(SHEET);
    const scanned = sources.filter((s) => !s.negated).map((s) => resolve(s.base, s.pattern));
    const covered = (f: string) => scanned.some((p) => p === f || f.startsWith(`${p.replace(/\/$/, '')}/`));
    /** Every module the card, the toolbar and the repaint layer reach through relative value imports. */
    const ui = [...new Set(OWN.flatMap(reachedModules))].filter((f) => f.startsWith(join(SRC, 'ui') + '/'));
    expect(ui.map((f) => relative(SRC, f))).toEqual(
      expect.arrayContaining(['ui/composites/StancePicker.tsx', 'ui/composites/StanceBadge.tsx', 'ui/stance.ts', 'ui/primitives/separator.tsx']),
    );
    for (const dir of OWN) expect(covered(join(dir, 'x.tsx'))).toBe(true);
    expect(ui.filter((f) => !covered(f)).map((f) => relative(SRC, f))).toEqual([]);
    const outside = scanned.filter((p) => !OWN.some((d) => p.startsWith(d)) && !ui.includes(p));
    expect(outside.map((p) => relative(SRC, p))).toEqual([]);
    for (const dir of OWN) {
      expect(sources.some((s) => s.negated && resolve(s.base, s.pattern).startsWith(`${dir}/`) && /\.test\./.test(s.pattern))).toBe(true);
    }
  });

  it('paints through the theme tokens: card ground and stance fills', async () => {
    const css = await buildCss(['bg-card', 'bg-stance-agree', 'text-stance-foreground'], '', SHEET);
    expect(declsFor(css, 'bg-card')).toEqual([['background-color', 'var(--card)']]);
    expect(declsFor(css, 'bg-stance-agree')).toEqual([['background-color', 'var(--stance-agree)']]);
    expect(css).toContain('--stance-agree:');
  });
});
