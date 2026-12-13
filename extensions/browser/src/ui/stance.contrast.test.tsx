/**
 * FR-16: every stance swatch stands out (>= 3:1, the non-text contrast
 * minimum) from every extension ground a picker is drawn on (page, card,
 * popover) in the light and the dark theme, as rendered: the compact
 * picker's unset state included. Each swatch also carries a label and an
 * icon. Values are read from tokens.css, never restated here; each test
 * title carries the measured ratio.
 */
import { render } from '@testing-library/react';
import { StancePicker } from './composites/StancePicker';
import { STANCES, STANCE_ICON, STANCE_LABEL } from './stance';
import { classesIn, installDomShims } from './testing/dom';
import { buildCss, rules, schemeVars, type Rule } from './testing/tailwind';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;
/** Every ground an extension surface paints under a picker. */
const GROUNDS = ['--background', '--card', '--popover'] as const;
const MIN = 3;

function rgb(hex: string): [number, number, number] {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex);
  if (!m) throw new Error(`not a #rrggbb color: ${hex}`);
  return [parseInt(m[1], 16), parseInt(m[2], 16), parseInt(m[3], 16)];
}

/** WCAG relative luminance of an sRGB triple (0-255). */
function luminance([r, g, b]: [number, number, number]): number {
  const lin = (v: number) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

/** `fg` painted at `alpha` over `bg` (sRGB source-over), as the browser composites it. */
function over(fg: string, bg: string, alpha: number): [number, number, number] {
  const f = rgb(fg);
  const b = rgb(bg);
  return [0, 1, 2].map((i) => alpha * f[i] + (1 - alpha) * b[i]) as [number, number, number];
}

function contrast(a: [number, number, number], b: [number, number, number]): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

const ratio = (r: number) => `${r.toFixed(2)}:1`;

function opacityOf(value: string): number {
  return value.endsWith('%') ? parseFloat(value) / 100 : parseFloat(value);
}

/** Opacity in effect on `el` at rest (no hover, no focus): last matching rule wins. */
function restingOpacity(el: Element, css: Rule[]): number {
  let out = 1;
  for (const r of css) {
    const op = r.decls.filter(([k]) => k === 'opacity').pop();
    if (!op) continue;
    let hit = false;
    try {
      hit = el.matches(r.selector);
    } catch {
      continue; // selector jsdom cannot parse (vendor pseudo): not a resting state
    }
    if (hit) out = opacityOf(op[1]);
  }
  return out;
}

/** Product of the resting opacity of `el` and each ancestor up to `root`. */
function renderedAlpha(el: Element, root: Element, css: Rule[]): number {
  let a = 1;
  for (let n: Element | null = el; n && n !== root.parentElement; n = n.parentElement) a *= restingOpacity(n, css);
  return a;
}

describe('stance swatches', () => {
  describe.each(SCHEMES)('%s theme', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);

    it('reads every ground and every swatch from the tokens', () => {
      for (const g of GROUNDS) expect(vars.get(g)).toMatch(/^#[0-9a-f]{6}$/i);
      for (const s of STANCES) expect(vars.get(`--stance-${s}`)).toMatch(/^#[0-9a-f]{6}$/i);
    });

    describe.each([...GROUNDS])('on %s', (ground) => {
      const g = vars.get(ground)!;
      it.each(
        STANCES.map((s) => {
          const r = contrast(rgb(vars.get(`--stance-${s}`)!), rgb(g));
          return [`${s} ${g} on ${ground}: ${ratio(r)}`, r] as const;
        }),
      )('%s', (_title, r) => {
        expect(r).toBeGreaterThanOrEqual(MIN);
      });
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

describe.each([
  ['compact unset', () => <StancePicker value={null} onChange={() => {}} size="compact" />],
  ['compact set', () => <StancePicker value="agree" onChange={() => {}} size="compact" />],
  ['full unset', () => <StancePicker value={null} onChange={() => {}} />],
  ['toolbar unset', () => <StancePicker value={null} onChange={() => {}} size="toolbar" />],
] as const)('stance swatches as rendered: %s picker', (name, ui) => {
  let alpha: Record<string, number>;
  const table: string[] = [];

  afterAll(() => {
    // The measured ratios, printed with the run (swatch x ground x theme).
    console.log(`${name} picker, as rendered:\n${table.join('\n')}`);
  });

  beforeAll(async () => {
    const { container, unmount } = render(ui());
    const css = rules(await buildCss(classesIn(container)));
    const root = container.firstElementChild!;
    alpha = {};
    for (const radio of Array.from(container.querySelectorAll('[role="radio"]'))) {
      const swatch = radio.querySelector('[aria-hidden]')!;
      alpha[radio.getAttribute('aria-label')!] = renderedAlpha(swatch, root, css);
    }
    unmount();
  });

  it('draws every swatch at full strength (no fade on the swatch or its holders)', () => {
    expect(Object.keys(alpha)).toHaveLength(STANCES.length);
    for (const a of Object.values(alpha)) expect(a).toBe(1);
  });

  describe.each(SCHEMES)('%s theme', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    it.each(GROUNDS.flatMap((g) => STANCES.map((s) => [s, g] as const)))('%s composited on %s >= 3:1', (s, g) => {
      const ground = vars.get(g)!;
      const a = alpha[STANCE_LABEL[s]];
      const r = contrast(over(vars.get(`--stance-${s}`)!, ground, a), rgb(ground));
      table.push(`  ${s.padEnd(13)} ${g.padEnd(12)} ${scheme.padEnd(5)} alpha ${a} -> ${ratio(r)}`);
      expect({ swatch: s, ground: g, scheme, ratio: ratio(r), ok: r >= MIN }).toMatchObject({ ok: true });
    });
  });
});
