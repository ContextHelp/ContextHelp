/**
 * The toolbar badge cannot read CSS: its colours are constants beside the
 * tokens. Error, count and lookups off stay the light-scheme token values
 * they name; queued is its own amber with dark text. Every pair is the
 * design's badge sheet.
 */
import { BADGE_COUNT, BADGE_ERROR, BADGE_OFF, BADGE_QUEUED, BADGE_QUEUED_INK, ON_DARK_FILL } from './badge-colors';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');

/** The value of `name` in the first (light) block of tokens.css. */
function token(name: string): string {
  const light = TOKENS.slice(0, TOKENS.indexOf('@media'));
  const m = new RegExp(`${name}:\\s*([^;]+);`).exec(light);
  if (!m) throw new Error(`no token ${name}`);
  return m[1].trim();
}

/** WCAG relative luminance of a #rrggbb colour. */
function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

describe('badge colours', () => {
  it('error, count and lookups off are the status tokens, white text', () => {
    expect(ON_DARK_FILL).toBe(token('--destructive-foreground'));
    expect(BADGE_ERROR).toEqual({ background: token('--destructive'), color: ON_DARK_FILL });
    expect(BADGE_COUNT).toEqual({ background: token('--success'), color: ON_DARK_FILL });
    expect(BADGE_OFF).toEqual({ background: token('--muted-foreground-strong'), color: ON_DARK_FILL });
  });

  it("the design's badge sheet: count #1b7c4a, queued #e6a100 with #2b1b00, error #b42318, off #566070", () => {
    expect(BADGE_COUNT).toEqual({ background: '#1b7c4a', color: '#ffffff' });
    expect(BADGE_QUEUED_INK).toBe('#2b1b00');
    expect(BADGE_QUEUED).toEqual({ background: '#e6a100', color: BADGE_QUEUED_INK });
    expect(BADGE_ERROR).toEqual({ background: '#b42318', color: '#ffffff' });
    expect(BADGE_OFF).toEqual({ background: '#566070', color: '#ffffff' });
  });

  it.each([
    ['error', BADGE_ERROR],
    ['queued', BADGE_QUEUED],
    ['count', BADGE_COUNT],
    ['lookups off', BADGE_OFF],
  ])('%s text reads at 4.5:1 on its fill', (_, c) => {
    expect(contrast(c.background, c.color)).toBeGreaterThanOrEqual(4.5);
  });
});
