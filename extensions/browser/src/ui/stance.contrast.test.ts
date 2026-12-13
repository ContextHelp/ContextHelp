/**
 * FR-16: every stance swatch stands out from the page ground (>= 3:1, the
 * non-text contrast minimum) in the light and the dark theme, and carries a
 * label and an icon. Values are read from tokens.css, never restated here.
 */
import { STANCES, STANCE_ICON, STANCE_LABEL } from './stance';
import { schemeVars } from './testing/tailwind';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');

/** WCAG relative luminance of a #rrggbb color. */
function luminance(hex: string): number {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex);
  if (!m) throw new Error(`not a #rrggbb color: ${hex}`);
  const [r, g, b] = m.slice(1).map((h) => {
    const c = parseInt(h, 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

describe('stance swatches', () => {
  describe.each(['light', 'dark'] as const)('on the %s ground', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    const ground = vars.get('--background')!;

    it('reads a ground and a swatch for every stance from the tokens', () => {
      expect(ground).toMatch(/^#[0-9a-f]{6}$/i);
      for (const s of STANCES) expect(vars.get(`--stance-${s}`)).toMatch(/^#[0-9a-f]{6}$/i);
    });

    it.each([...STANCES])('%s contrasts at least 3:1', (s) => {
      expect(contrast(vars.get(`--stance-${s}`)!, ground)).toBeGreaterThanOrEqual(3);
    });
  });

  it('the dark ground differs from the light one', () => {
    expect(schemeVars(TOKENS, 'dark').get('--background')).not.toBe(schemeVars(TOKENS, 'light').get('--background'));
  });

  it.each([...STANCES])('%s has a label and an icon', (s) => {
    expect(STANCE_LABEL[s].trim()).not.toBe('');
    expect(STANCE_ICON[s]).toBeDefined();
  });

  it('labels are distinct', () => {
    expect(new Set(STANCES.map((s) => STANCE_LABEL[s])).size).toBe(STANCES.length);
  });
});
