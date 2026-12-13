/** @jest-environment node */
/**
 * The preview's own stylesheet: the shared theme, and utilities only from
 * the files the preview renders. Every file it pulls in from src/ui must be
 * scanned, or its classes ship unstyled.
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
const SHEET = join(__dirname, 'preview.css');

describe('the preview stylesheet', () => {
  it('builds on the shared theme and tokens, not a copy', () => {
    const css = fs.readFileSync(SHEET, 'utf8');
    expect(css).toMatch(/@import 'tailwindcss' source\(none\);/);
    expect(css).toContain("@import '../../ui/tokens.css';");
    expect(css).toContain("@import '../../ui/theme.css';");
    expect(css).not.toMatch(/@theme|--color-|#[0-9a-f]{3,8}\b/i);
  });

  it('scans every src/ui file the preview renders, and nothing outside the preview and those files', async () => {
    const sources = await scanSources(SHEET);
    const scanned = sources.filter((s) => !s.negated).map((s) => resolve(s.base, s.pattern));
    const covered = (f: string) => scanned.some((p) => p === f || f.startsWith(`${p.replace(/\/$/, '')}/`));
    const ui = reachedModules(__dirname).filter((f) => f.startsWith(join(SRC, 'ui') + '/'));
    expect(ui.map((f) => relative(SRC, f))).toEqual(
      expect.arrayContaining(['ui/primitives/badge.tsx', 'ui/primitives/button.tsx', 'ui/shadow.tsx']),
    );
    expect(ui.filter((f) => !covered(f)).map((f) => relative(SRC, f))).toEqual([]);
    const outside = scanned.filter((p) => !p.startsWith(__dirname) && !ui.includes(p));
    expect(outside.map((p) => relative(SRC, p))).toEqual([]);
    expect(sources.some((s) => s.negated && /\.test\./.test(s.pattern))).toBe(true);
  });

  it('outline, dimming and label paint through the theme tokens', async () => {
    const css = await buildCss(['border-ingest', 'bg-background/70', 'border-dashed'], '', SHEET);
    // The outline is the ingest role: amber, apart from every stance hue.
    expect(declsFor(css, 'border-ingest')).toEqual([['border-color', 'var(--ingest)']]);
    // The dimming is the page ground at 70%: a color-mix of the token, never a literal.
    expect(css).toContain('color-mix(in oklab, var(--background) 70%, transparent)');
    expect(css).toContain('--ingest:');
  });
});
