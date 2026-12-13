/**
 * FR-16: every stance swatch stands out (>= 3:1, the non-text contrast
 * minimum) from the ground it sits on at rest, in the light and the dark
 * theme: the surfaces a picker is drawn on (page, card, popover) and the
 * --accent a picked item would paint behind its swatch; as rendered, the
 * unset and the picked state of every size included. The picked state is
 * also perceivable without colour. Each swatch carries a label and an icon.
 * Values are read from tokens.css, never restated here; each token test
 * title carries the measured ratio. Hover grounds are transient: not measured.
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
/** What the shared toggle item paints behind a picked (on) swatch. */
const PICKED_GROUND = '--accent';
const SIZES = ['full', 'compact', 'toolbar'] as const;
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

/** background-color in effect on `el` at rest (no hover, no focus): last matching rule wins. */
function restingBackground(el: Element, css: Rule[]): string | null {
  let out: string | null = null;
  for (const r of css) {
    const bg = r.decls.filter(([k]) => k === 'background-color' || k === 'background').pop();
    if (!bg) continue;
    let hit = false;
    try {
      hit = el.matches(r.selector);
    } catch {
      continue;
    }
    if (hit) out = bg[1];
  }
  return out;
}

/**
 * Token painted behind `swatch` at rest: the first holder between it and
 * `root` with a background; null when every holder is transparent (the
 * swatch then sits on the surface).
 */
function groundBehind(swatch: Element, root: Element, css: Rule[]): string | null {
  for (let n = swatch.parentElement; n && n !== root.parentElement; n = n.parentElement) {
    const bg = restingBackground(n, css);
    if (!bg || bg === 'transparent') continue;
    const m = /^var\((--[\w-]+)\)$/.exec(bg);
    if (!m) throw new Error(`untraceable ground behind a swatch: ${bg}`);
    return m[1];
  }
  return null;
}

interface Drawn {
  alpha: number;
  ground: string | null;
}

/** Each stance picked in a `size` picker: its swatch's alpha and the token behind it. */
async function measurePicked(size: (typeof SIZES)[number]): Promise<Record<string, Drawn>> {
  const out: Record<string, Drawn> = {};
  for (const s of STANCES) {
    const { container, unmount } = render(<StancePicker value={s} onChange={() => {}} size={size} />);
    const css = rules(await buildCss(classesIn(container)));
    const root = container.firstElementChild!;
    const radio = container.querySelector('[role="radio"][aria-checked="true"]')!;
    const swatch = radio.querySelector('[aria-hidden]')!;
    out[s] = { alpha: renderedAlpha(swatch, root, css), ground: groundBehind(swatch, root, css) };
    unmount();
  }
  return out;
}

let pickedGrounds: Promise<Set<string | null>> | undefined;
/** Every token behind a picked swatch, over every size and stance. */
function groundsBehindPicked(): Promise<Set<string | null>> {
  pickedGrounds ??= (async () => {
    const set = new Set<string | null>();
    for (const size of SIZES) for (const d of Object.values(await measurePicked(size))) set.add(d.ground);
    return set;
  })();
  return pickedGrounds;
}

describe('stance swatches', () => {
  describe.each(SCHEMES)('%s theme', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);

    it('reads every ground and every swatch from the tokens', () => {
      for (const g of [...GROUNDS, PICKED_GROUND]) expect(vars.get(g)).toMatch(/^#[0-9a-f]{6}$/i);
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

    describe(`on ${PICKED_GROUND} (behind a picked swatch, where an item paints it)`, () => {
      const g = vars.get(PICKED_GROUND)!;
      it.each(
        STANCES.map((s) => {
          const r = contrast(rgb(vars.get(`--stance-${s}`)!), rgb(g));
          return [`${s} ${g} on ${PICKED_GROUND}: ${ratio(r)}`, r] as const;
        }),
      )('%s', async (_title, r) => {
        const painted = (await groundsBehindPicked()).has(PICKED_GROUND);
        expect({ ratio: ratio(r), paintedBehindPicked: painted, ok: r >= MIN || !painted }).toMatchObject({ ok: true });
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
  ['full unset', () => <StancePicker value={null} onChange={() => {}} />],
  ['toolbar unset', () => <StancePicker value={null} onChange={() => {}} size="toolbar" />],
] as const)('stance swatches as rendered: %s picker', (name, ui) => {
  let drawn: Record<string, Drawn>;
  const table: string[] = [];

  afterAll(() => {
    // The measured ratios, printed with the run (swatch x ground x theme).
    console.log(`${name} picker, as rendered:\n${table.join('\n')}`);
  });

  beforeAll(async () => {
    const { container, unmount } = render(ui());
    const css = rules(await buildCss(classesIn(container)));
    const root = container.firstElementChild!;
    drawn = {};
    for (const radio of Array.from(container.querySelectorAll('[role="radio"]'))) {
      const swatch = radio.querySelector('[aria-hidden]')!;
      drawn[radio.getAttribute('aria-label')!] = {
        alpha: renderedAlpha(swatch, root, css),
        ground: groundBehind(swatch, root, css),
      };
    }
    unmount();
  });

  it('draws every swatch at full strength (no fade on the swatch or its holders)', () => {
    expect(Object.keys(drawn)).toHaveLength(STANCES.length);
    for (const d of Object.values(drawn)) expect(d.alpha).toBe(1);
  });

  describe.each(SCHEMES)('%s theme', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    it.each(GROUNDS.flatMap((g) => STANCES.map((s) => [s, g] as const)))('%s composited on %s >= 3:1', (s, g) => {
      const d = drawn[STANCE_LABEL[s]];
      table.push(compositeRow(vars, scheme, s, g, d));
    });
  });
});

/**
 * Swatch over the token behind it (or the surface when none) over the
 * surface, against what surrounds it there; logs and asserts >= 3:1.
 */
function compositeRow(vars: Map<string, string>, scheme: string, s: string, surface: string, d: Drawn): string {
  const under = d.ground ? vars.get(d.ground)! : vars.get(surface)!;
  const r = contrast(over(vars.get(`--stance-${s}`)!, under, d.alpha), rgb(under));
  const on = d.ground ? `${d.ground} on ${surface}` : surface;
  expect({ swatch: s, on, scheme, ratio: ratio(r), ok: r >= MIN }).toMatchObject({ ok: true });
  return `  ${s.padEnd(13)} ${on.padEnd(24)} ${scheme.padEnd(5)} alpha ${d.alpha} -> ${ratio(r)}`;
}

describe.each([...SIZES])('stance swatches as rendered: %s picker, picked', (size) => {
  let drawn: Record<string, Drawn>;
  const table: string[] = [];

  beforeAll(async () => {
    drawn = await measurePicked(size);
  });

  afterAll(() => {
    console.log(`${size} picker, picked swatch as rendered:\n${table.join('\n')}`);
  });

  it('draws every picked swatch at full strength', () => {
    expect(Object.keys(drawn)).toHaveLength(STANCES.length);
    for (const d of Object.values(drawn)) expect(d.alpha).toBe(1);
  });

  describe.each(SCHEMES)('%s theme', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    it.each(GROUNDS.flatMap((g) => STANCES.map((s) => [s, g] as const)))(
      '%s picked, on what its item paints over %s, >= 3:1',
      (s, g) => {
        // Collect the row even when it fails, so the printed table is whole.
        try {
          table.push(compositeRow(vars, scheme, s, g, drawn[s]));
        } catch (e) {
          table.push(`  ${s.padEnd(13)} ${(drawn[s].ground ? `${drawn[s].ground} on ${g}` : g).padEnd(24)} ${scheme.padEnd(5)} FAIL`);
          throw e;
        }
      },
    );
  });
});

/** Selector part before a ::after, so jsdom can match the element that owns it. */
const owner = (selector: string) => (selector.endsWith('::after') ? selector.slice(0, -'::after'.length) : null);

describe.each([...SIZES])('picked state without colour: %s picker', (size) => {
  let checked: string[];
  let mark: string | null;

  beforeAll(async () => {
    const { container, unmount } = render(<StancePicker value="neutral" onChange={() => {}} size={size} />);
    const css = rules(await buildCss(classesIn(container)));
    const radios = Array.from(container.querySelectorAll('[role="radio"]'));
    checked = radios.filter((r) => r.getAttribute('aria-checked') === 'true').map((r) => r.getAttribute('aria-label')!);
    const picked = radios.find((r) => r.getAttribute('aria-checked') === 'true')!;
    const rest = radios.filter((r) => r !== picked);
    // The mark: a bar (::after) painted on the picked item only, at rest.
    const paints = (el: Element) => {
      let out: string | null = null;
      for (const r of css) {
        const sel = owner(r.selector);
        const bg = r.decls.find(([k]) => k === 'background-color');
        if (!sel || !bg) continue;
        try {
          if (el.matches(sel)) out = bg[1];
        } catch {
          continue;
        }
      }
      return out;
    };
    mark = paints(picked);
    for (const r of rest) expect(paints(r)).toBeNull();
    unmount();
  });

  it('exposes the pick to assistive tech (one radio aria-checked)', () => {
    expect(checked).toEqual([STANCE_LABEL.neutral]);
  });

  it('marks the picked item with a bar no unpicked item has', () => {
    expect(mark).toMatch(/^var\(--[\w-]+\)$/);
  });

  it.each(SCHEMES.flatMap((sc) => GROUNDS.map((g) => [sc, g] as const)))(
    'the bar stands out >= 3:1 (%s, on %s)',
    (scheme, g) => {
      const vars = schemeVars(TOKENS, scheme);
      const token = /^var\((--[\w-]+)\)$/.exec(mark ?? '')?.[1];
      expect(token).toBeDefined();
      const r = contrast(rgb(vars.get(token!)!), rgb(vars.get(g)!));
      expect({ bar: token, on: g, scheme, ratio: ratio(r), ok: r >= MIN }).toMatchObject({ ok: true });
    },
  );
});
