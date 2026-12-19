/**
 * Every stance mark stands out (>= 3:1, the non-text contrast minimum)
 * from what it sits on at rest, in the light and the dark theme: the
 * surfaces a picker is drawn on (page, card, popover), or the item's own
 * fill where the control paints one; as rendered by the shared rating
 * control, the unset and the picked state of every size included, and the
 * unpicked stances beside a pick, in the swatch style (the default) and the
 * icon and label style. A mark is a swatch's fill or the icon's stroke
 * beside its label. The picked state is also perceivable without colour. Each stance
 * carries a label and an icon. Values are read from tokens.css and the
 * control's stylesheet, never restated here; each token test title carries
 * the measured ratio. Hover grounds are transient: not measured.
 */
import { render } from '@testing-library/react';
import { ratingStyles } from '@exo/rating/styles';
import { StancePicker, StanceStyleProvider } from './composites/StancePicker';
import { STANCES, STANCE_ICON, STANCE_LABEL } from './stance';
import { contrast, cssColor, customProps, over, ratio, resolveCustom, resting, rgb, type RGB } from './testing/contrast';
import { classesIn, installDomShims } from './testing/dom';
import { buildCss, schemeRules, schemeVars, type Rule } from './testing/tailwind';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;
/** Every ground an extension surface paints under a picker. */
const GROUNDS = ['--background', '--card', '--popover'] as const;
const SIZES = ['full', 'compact', 'toolbar'] as const;
type Size = (typeof SIZES)[number];
/**
 * The styles measured here: swatch (the default) and icon and label, each
 * at every size. A mark is a swatch's fill, or the icon's stroke.
 */
const STYLES = ['swatch', 'icon-label'] as const;
type Style = (typeof STYLES)[number];
const PICKERS = SIZES.flatMap((size) => STYLES.map((style) => [size, style] as const));

/** A picker of `size` in `style`. */
const picker = (size: Size, style: Style, value: (typeof STANCES)[number] | null) => (
  <StanceStyleProvider value={style}>
    <StancePicker value={value} onChange={() => {}} size={size} />
  </StanceStyleProvider>
);
type Scheme = (typeof SCHEMES)[number];
const MIN = 3;

function opacityOf(value: string): number {
  return value.endsWith('%') ? parseFloat(value) / 100 : parseFloat(value);
}

/** The rules a rendered picker is drawn with: the utilities its classes build, then the control's own sheet. */
async function sheetFor(container: Element, scheme: Scheme): Promise<Rule[]> {
  return schemeRules((await buildCss(classesIn(container))) + ratingStyles, scheme);
}

/** A resolved colour property of `el` at rest; null when no rule sets it or it is transparent. */
function paintOn(el: Element, prop: string | string[], css: Rule[], seed: Map<string, string>): RGB | null {
  const v = resting(el, prop, css);
  if (v === null) return null;
  const resolved = resolveCustom(v, customProps(el, css, seed)).trim();
  return resolved === 'transparent' || resolved === 'inherit' ? null : cssColor(resolved);
}

/** Product of the resting opacity of `el` and each ancestor up to `root`. */
function renderedAlpha(el: Element, root: Element, css: Rule[], seed: Map<string, string>): number {
  let a = 1;
  for (let n: Element | null = el; n && n !== root.parentElement; n = n.parentElement) {
    const v = resting(n, 'opacity', css);
    if (v === null) continue;
    const r = resolveCustom(v, customProps(n, css, seed)).trim();
    a *= r.endsWith('%') ? parseFloat(r) / 100 : parseFloat(r);
  }
  return a;
}

interface Drawn {
  /** The stance mark: a swatch's fill, or the icon's stroke beside a label. */
  mark: RGB;
  /** What the mark sits on: its item's own fill, else the surface (null). */
  ground: RGB | null;
  alpha: number;
}

/** How `radio` draws its stance in a picker of `style`, at rest. */
function drawn(radio: Element, root: Element, style: Style, css: Rule[], seed: Map<string, string>): Drawn {
  const icon = style === 'icon-label';
  const markEl = icon ? radio.querySelector('svg')! : radio;
  const mark = paintOn(markEl, icon ? 'color' : ['background', 'background-color'], css, seed);
  if (!mark) throw new Error(`no stance paint on ${radio.getAttribute('aria-label')}`);
  let ground: RGB | null = null;
  for (let n = markEl.parentElement; n && n !== root.parentElement && !ground; n = n.parentElement) {
    ground = paintOn(n, ['background', 'background-color'], css, seed);
  }
  return { mark, ground, alpha: renderedAlpha(markEl, root, css, seed) };
}

/** Each stance picked in a `size` picker in `style`, as drawn in `scheme`. */
async function measurePicked(size: Size, style: Style, scheme: Scheme): Promise<Record<string, Drawn>> {
  const out: Record<string, Drawn> = {};
  for (const s of STANCES) {
    const { container, unmount } = render(picker(size, style, s));
    const css = await sheetFor(container, scheme);
    const root = container.firstElementChild!;
    const radio = container.querySelector('[role="radio"][aria-checked="true"]')!;
    out[s] = drawn(radio, root, style, css, schemeVars(TOKENS, scheme));
    unmount();
  }
  return out;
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

  it.each(PICKERS)('a %s picker in %s draws an icon in every stance', (size, style) => {
    const { container, unmount } = render(picker(size, style, null));
    const radios = Array.from(container.querySelectorAll('[role="radio"]'));
    expect(radios).toHaveLength(STANCES.length);
    for (const r of radios) expect(r.querySelector('svg')).toBeTruthy();
    unmount();
  });
});

describe.each(PICKERS)('stance marks as rendered: %s picker in %s, unset', (size, style) => {
  const table: string[] = [];

  afterAll(() => {
    // The measured ratios, printed with the run (stance x ground x theme).
    console.log(`${size} picker in ${style}, unset, as rendered:\n${table.join('\n')}`);
  });

  describe.each(SCHEMES)('%s theme', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    let marks: Record<string, Drawn>;

    beforeAll(async () => {
      const { container, unmount } = render(picker(size, style, null));
      const css = await sheetFor(container, scheme);
      const root = container.firstElementChild!;
      marks = {};
      for (const radio of Array.from(container.querySelectorAll('[role="radio"]'))) {
        marks[radio.getAttribute('aria-label')!] = drawn(radio, root, style, css, vars);
      }
      unmount();
    });

    it('draws every stance at full strength (no fade on the mark or its holders)', () => {
      expect(Object.keys(marks)).toHaveLength(STANCES.length);
      for (const d of Object.values(marks)) expect(d.alpha).toBe(1);
    });

    it('draws each stance in its own stance colour', () => {
      STANCES.forEach((s, i) => {
        expect(marks[`${i + 1} of 5, ${STANCE_LABEL[s]}`].mark).toEqual(rgb(vars.get(`--stance-${s}`)!));
      });
    });

    it.each(GROUNDS.flatMap((g) => STANCES.map((s) => [s, g] as const)))('%s on %s >= 3:1', (s, g) => {
      const d = marks[`${STANCES.indexOf(s) + 1} of 5, ${STANCE_LABEL[s]}`];
      table.push(compositeRow(vars, scheme, s, g, d));
    });
  });
});

/**
 * The mark at its alpha over what is behind it (its item's fill, else the
 * surface), against that; logs and asserts >= 3:1.
 */
function compositeRow(vars: Map<string, string>, scheme: string, s: string, surface: string, d: Drawn): string {
  const under = d.ground ?? rgb(vars.get(surface)!);
  const r = contrast(over(d.mark, under, d.alpha), under);
  const on = d.ground ? `its item on ${surface}` : surface;
  expect({ stance: s, on, scheme, ratio: ratio(r), ok: r >= MIN }).toMatchObject({ ok: true });
  return `  ${s.padEnd(13)} ${on.padEnd(26)} ${scheme.padEnd(5)} alpha ${d.alpha} -> ${ratio(r)}`;
}

describe.each(PICKERS)('stance marks as rendered: %s picker in %s, picked', (size, style) => {
  const table: string[] = [];

  afterAll(() => {
    console.log(`${size} picker in ${style}, picked stance as rendered:\n${table.join('\n')}`);
  });

  describe.each(SCHEMES)('%s theme', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    let marks: Record<string, Drawn>;

    beforeAll(async () => {
      marks = await measurePicked(size, style, scheme);
    });

    it('draws every picked stance at full strength', () => {
      expect(Object.keys(marks)).toHaveLength(STANCES.length);
      for (const d of Object.values(marks)) expect(d.alpha).toBe(1);
    });

    it.each(GROUNDS.flatMap((g) => STANCES.map((s) => [s, g] as const)))('%s picked, on %s, >= 3:1', (s, g) => {
      // Collect the row even when it fails, so the printed table is whole.
      try {
        table.push(compositeRow(vars, scheme, s, g, marks[s]));
      } catch (e) {
        table.push(`  ${s.padEnd(13)} ${g.padEnd(26)} ${scheme.padEnd(5)} FAIL`);
        throw e;
      }
    });
  });
});

describe.each(PICKERS)('stance marks as rendered: %s picker in %s, beside a pick', (size, style) => {
  const table: string[] = [];

  afterAll(() => {
    console.log(`${size} picker in ${style}, unpicked stances beside a pick, as rendered:\n${table.join('\n')}`);
  });

  describe.each(SCHEMES)('%s theme', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    let marks: Record<string, Drawn>;

    beforeAll(async () => {
      const { container, unmount } = render(picker(size, style, 'neutral'));
      const css = await sheetFor(container, scheme);
      const root = container.firstElementChild!;
      marks = {};
      for (const radio of Array.from(container.querySelectorAll('[role="radio"][aria-checked="false"]'))) {
        marks[radio.getAttribute('aria-label')!] = drawn(radio, root, style, css, vars);
      }
      unmount();
    });

    it('draws the unpicked stances at full strength (no fade beside the pick)', () => {
      expect(Object.keys(marks)).toHaveLength(STANCES.length - 1);
      for (const d of Object.values(marks)) expect(d.alpha).toBe(1);
    });

    it.each(GROUNDS.flatMap((g) => STANCES.filter((s) => s !== 'neutral').map((s) => [s, g] as const)))(
      '%s beside the pick, on %s, >= 3:1',
      (s, g) => {
        table.push(compositeRow(vars, scheme, s, g, marks[`${STANCES.indexOf(s) + 1} of 5, ${STANCE_LABEL[s]}`]));
      },
    );
  });
});

/** The rules for `::after`, keyed to the element that owns the pseudo-element. */
const afterRules = (css: Rule[]): Rule[] =>
  css.filter((r) => r.selector.endsWith('::after')).map((r) => ({ ...r, selector: r.selector.slice(0, -'::after'.length) }));

describe.each(PICKERS)('picked state without colour: %s picker in %s', (size, style) => {
  describe.each(SCHEMES)('%s theme', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    let checked: string[];
    let bar: RGB | null;
    let barOnRest: Array<RGB | null>;

    beforeAll(async () => {
      const { container, unmount } = render(picker(size, style, 'neutral'));
      const css = await sheetFor(container, scheme);
      const after = afterRules(css);
      const radios = Array.from(container.querySelectorAll('[role="radio"]'));
      checked = radios.filter((r) => r.getAttribute('aria-checked') === 'true').map((r) => r.getAttribute('aria-label')!);
      // The mark: a bar (::after) painted on the picked item only, at rest.
      const paint = (el: Element) => {
        const v = resting(el, ['background', 'background-color'], after);
        return v === null ? null : cssColor(resolveCustom(v, customProps(el, css, vars)));
      };
      const picked = radios.find((r) => r.getAttribute('aria-checked') === 'true')!;
      bar = paint(picked);
      barOnRest = radios.filter((r) => r !== picked).map(paint);
      unmount();
    });

    it('exposes the pick to assistive tech (one radio aria-checked)', () => {
      expect(checked).toEqual([`3 of 5, ${STANCE_LABEL.neutral}`]);
    });

    it('marks the picked item with a bar no unpicked item has, in the foreground colour', () => {
      expect(barOnRest).toEqual([null, null, null, null]);
      expect(bar).toEqual(rgb(vars.get('--foreground')!));
    });

    it.each([...GROUNDS])('the bar stands out >= 3:1 on %s', (g) => {
      const r = contrast(bar!, rgb(vars.get(g)!));
      expect({ bar: '--foreground', on: g, scheme, ratio: ratio(r), ok: r >= MIN }).toMatchObject({ ok: true });
    });
  });
});

/**
 * Thumbs and faces, as drawn: the picked tile is told by its ring (a 2px
 * edge in the stance colour, over its tint), with no bar under the glyph.
 */
describe.each(SIZES.flatMap((size) => (['thumbs', 'face'] as const).map((style) => [size, style] as const)))(
  'picked tile, ring only: %s picker in %s',
  (size, style) => {
    it('no bar under the glyph: the picked tile paints no ::after', async () => {
      const { container, unmount } = render(
        <StanceStyleProvider value={style}>
          <StancePicker value="neutral" onChange={() => {}} size={size} />
        </StanceStyleProvider>,
      );
      const css = await sheetFor(container, 'light');
      const picked = container.querySelector('[role="radio"][aria-checked="true"]')!;
      expect(resting(picked, 'content', afterRules(css))).toBe('none');
      expect(resting(picked, 'border-color', css)).toBe('var(--exo-rating-stroke)');
      unmount();
    });
  },
);
