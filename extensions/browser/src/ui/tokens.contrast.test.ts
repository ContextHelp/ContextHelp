/**
 * Every pairing of the theme's tokens that the UI paints meets its
 * floor in the light and the dark theme: 4.5:1 for text, 3:1 for a mark
 * (focus ring, stance icon or swatch, status dot, a border that is the
 * only edge of a control). Values are read from tokens.css, never restated
 * here; a ground written `--a @N% over --b` is the blend the browser paints
 * (a stance tint is the stance colour mixed in at --stance-tint, in Oklch,
 * as the picker paints it).
 * Each test title carries the measured ratio.
 *
 * Disabled text is not held to a floor (WCAG 1.4.3 exempts inactive
 * controls); it stays apart from its fill so the label is still there.
 * A field's, checkbox's or radio's edge is its only boundary and is held
 * to 3:1. Lines that only shape something already named (a chip's dashed
 * border, a card's outline) are not measured. The switch's off track is
 * --border-strong; its edge is --input, the field edge, held here.
 */
import { contrast, cssColor, over, ratio, rgb, type RGB } from './testing/contrast';
import { schemeVars } from './testing/tailwind';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;
type Scheme = (typeof SCHEMES)[number];

const TEXT = 4.5;
const MARK = 3;
/** Disabled label on its fill: told apart, not held to a floor. */
const INACTIVE = 2;
/** A fill and the next state's fill (hover to pressed): visibly a change. */
const STATE_STEP = 1.1;

const STANCE_TOKENS = [
  '--stance-agree',
  '--stance-lean-agree',
  '--stance-neutral',
  '--stance-lean-disagree',
  '--stance-disagree',
] as const;

/** A ground: a token, or a token at an alpha over another ground. */
type Ground = string | { token: string; alpha: number | 'tint' | 'tint-srgb'; over: Ground };

interface Pair {
  what: string;
  fg: string;
  bg: Ground;
  min: number;
}

const TEXT_GROUNDS = ['--background', '--card', '--popover'];
/** A web page's own ground at either end: a literal colour, not a token. */
const PAGES = ['#ffffff', '#000000'];

const PAIRS: Pair[] = [
  // Body and secondary text on every surface, and on the hover/pressed fills.
  ...TEXT_GROUNDS.flatMap((bg) => [
    { what: 'text', fg: '--foreground', bg, min: TEXT },
    { what: 'secondary text', fg: '--muted-foreground', bg, min: TEXT },
    { what: 'error text', fg: '--destructive', bg, min: TEXT },
    { what: 'link', fg: '--primary-strong', bg, min: TEXT },
    { what: 'focus ring', fg: '--ring', bg, min: MARK },
  ]),
  // A link or a focused control in a row being hovered or pressed, on a
  // raised segment, or in a status banner.
  ...['--raised', '--accent', '--accent-pressed', '--success-bg', '--warning-bg', '--info-bg', '--destructive-bg'].flatMap((bg) => [
    { what: 'link', fg: '--primary-strong', bg, min: TEXT },
    { what: 'focus ring', fg: '--ring', bg, min: MARK },
  ]),
  { what: 'text on a hovered row', fg: '--accent-foreground', bg: '--accent', min: TEXT },
  { what: 'secondary text on a hovered row', fg: '--muted-foreground', bg: '--accent', min: TEXT },
  { what: 'text on a pressed row', fg: '--accent-foreground', bg: '--accent-pressed', min: TEXT },
  // The design's secondary text is too light for the pressed fill: pressed
  // rows draw the stronger secondary token. The raised details panel draws
  // the raised token (the design's value light, the stronger value dark).
  { what: 'secondary text on a pressed row', fg: '--muted-foreground-strong', bg: '--accent-pressed', min: TEXT },
  { what: 'secondary text on a hovered row (strong)', fg: '--muted-foreground-strong', bg: '--accent', min: TEXT },
  { what: 'secondary text on the raised details panel', fg: '--muted-foreground-raised', bg: '--raised', min: TEXT },
  { what: 'selected segment', fg: '--foreground', bg: '--raised', min: TEXT },
  // The selected kind tab's underline, on its raised fill and on the list beside it.
  { what: 'selected segment underline', fg: '--primary-strong', bg: '--raised', min: MARK },
  { what: 'selected segment underline', fg: '--primary-strong', bg: '--muted', min: MARK },
  { what: 'unselected segment', fg: '--muted-foreground', bg: '--muted', min: TEXT },
  { what: "a profile's initial on its tile", fg: '--foreground', bg: '--muted', min: TEXT },
  // Buttons: rest, hover, pressed, destroy, disabled.
  { what: 'primary', fg: '--primary-foreground', bg: '--primary', min: TEXT },
  { what: 'primary hovered', fg: '--primary-foreground', bg: '--primary-hover', min: TEXT },
  { what: 'primary pressed', fg: '--primary-foreground', bg: '--primary-pressed', min: TEXT },
  { what: 'secondary', fg: '--secondary-foreground', bg: '--secondary', min: TEXT },
  { what: 'destroy', fg: '--destructive', bg: '--secondary', min: TEXT },
  { what: 'destroy hovered', fg: '--destructive', bg: '--destructive-bg', min: TEXT },
  { what: 'destructive fill', fg: '--destructive-foreground', bg: '--destructive', min: TEXT },
  { what: 'disabled', fg: '--disabled-foreground', bg: '--disabled', min: INACTIVE },
  // Status banners and the selected-text box.
  { what: 'success banner', fg: '--success', bg: '--success-bg', min: TEXT },
  { what: 'success text', fg: '--success', bg: '--background', min: TEXT },
  { what: 'warning banner', fg: '--warning', bg: '--warning-bg', min: TEXT },
  { what: 'error banner', fg: '--destructive', bg: '--destructive-bg', min: TEXT },
  { what: 'text in a banner', fg: '--foreground', bg: '--success-bg', min: TEXT },
  { what: 'text in a warning banner', fg: '--foreground', bg: '--warning-bg', min: TEXT },
  { what: 'text in an error banner', fg: '--foreground', bg: '--destructive-bg', min: TEXT },
  { what: 'info box', fg: '--foreground', bg: '--info-bg', min: TEXT },
  { what: 'status dot', fg: '--success', bg: '--background', min: MARK },
  { what: 'status dot', fg: '--warning', bg: '--background', min: MARK },
  // Field, checkbox and radio edges, and a checked box's edge and a radio's dot.
  ...TEXT_GROUNDS.flatMap((bg) => [
    { what: 'field edge', fg: '--input', bg, min: MARK },
    { what: 'checked edge', fg: '--primary-strong', bg, min: MARK },
  ]),
  // Stances: the face icon on its tile and on its picked tint; a swatch's icon on its fill.
  ...STANCE_TOKENS.flatMap((s) => [
    { what: 'stance face', fg: s, bg: '--background', min: MARK },
    { what: 'stance face', fg: s, bg: '--card', min: MARK },
    { what: 'picked stance face', fg: s, bg: { token: s, alpha: 'tint' as const, over: '--background' }, min: MARK },
    // The side panel's dark picked tile: the stance colour laid over the ground at --stance-tint.
    { what: 'picked stance face', fg: s, bg: { token: s, alpha: 'tint-srgb' as const, over: '--background' }, min: MARK },
    { what: 'swatch icon', fg: '--stance-foreground', bg: s, min: MARK },
  ]),
  { what: 'unset stance', fg: '--stance-none', bg: '--background', min: MARK },
  // The picker bar is drawn in --foreground; Clear's edge is its only boundary.
  { what: 'picker bar Clear edge', fg: '--picker-clear-edge', bg: '--foreground', min: MARK },
  { what: 'picker bar count', fg: '--picker-count', bg: '--foreground', min: TEXT },
  // The ingest outline, drawn over any web page, light or dark, whatever the scheme.
  ...PAGES.map((bg) => ({ what: 'ingest outline', fg: '--ingest', bg, min: MARK })),
];

function hex(vars: Map<string, string>, token: string): string {
  if (token.startsWith('#')) return token;
  const v = vars.get(token);
  if (!v) throw new Error(`token not set: ${token}`);
  return v;
}

function paint(g: Ground, vars: Map<string, string>): RGB {
  if (typeof g === 'string') return rgb(hex(vars, g));
  if (g.alpha === 'tint') {
    // As the picker mixes it: the stance colour at --stance-tint into the ground, in Oklch.
    if (typeof g.over !== 'string') throw new Error('a tint goes over a token');
    return cssColor(`color-mix(in oklch, ${hex(vars, g.token)} ${hex(vars, '--stance-tint')}, ${hex(vars, g.over)})`);
  }
  if (g.alpha === 'tint-srgb') return over(hex(vars, g.token), paint(g.over, vars), parseFloat(hex(vars, '--stance-tint')) / 100);
  return over(hex(vars, g.token), paint(g.over, vars), g.alpha);
}

const describeGround = (g: Ground): string =>
  typeof g === 'string' ? g : `${g.token} @${typeof g.alpha === 'string' ? g.alpha : `${g.alpha * 100}%`} over ${describeGround(g.over)}`;

describe.each(SCHEMES)('token pairs, %s theme', (scheme: Scheme) => {
  const vars = schemeVars(TOKENS, scheme);
  const cases = PAIRS.map((p) => {
    const r = contrast(rgb(hex(vars, p.fg)), paint(p.bg, vars));
    return [`${p.what}: ${p.fg} on ${describeGround(p.bg)} ${ratio(r)} (>= ${p.min})`, r, p.min] as const;
  });

  it.each(cases)('%s', (_title, r, min) => {
    expect(r).toBeGreaterThanOrEqual(min);
  });
});

// The design's secondary text: Paper's value in each theme, and the grounds
// where it falls under 4.5:1 (which is why the stronger token exists).
describe("the design's secondary text", () => {
  const PAPER = { light: '#5b6470', dark: '#9aa4b1' } as const;
  it.each(SCHEMES)('%s: --muted-foreground is the design value', (scheme) => {
    expect(schemeVars(TOKENS, scheme).get('--muted-foreground')?.toLowerCase()).toBe(PAPER[scheme]);
  });
  const UNDER: Array<[Scheme, string]> = [
    ['light', '--accent-pressed'],
    ['dark', '--accent-pressed'],
  ];
  it.each(UNDER.map(([scheme, bg]) => {
    const vars = schemeVars(TOKENS, scheme);
    const r = contrast(rgb(hex(vars, '--muted-foreground')), rgb(hex(vars, bg)));
    return [`${scheme}: --muted-foreground on ${bg} ${ratio(r)} is under 4.5, so it draws the stronger value`, r] as const;
  }))('%s', (_title, r) => {
    expect(r).toBeLessThan(TEXT);
  });
  // The design's value passes on the raised panel in both themes, so the panel keeps it.
  it.each(SCHEMES.map((scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    const r = contrast(rgb(hex(vars, '--muted-foreground')), rgb(hex(vars, '--raised')));
    return [`${scheme}: --muted-foreground on --raised ${ratio(r)} passes, so the raised panel keeps it`, r] as const;
  }))('%s', (_title, r) => {
    expect(r).toBeGreaterThanOrEqual(TEXT);
  });
  it.each(SCHEMES)('%s: --muted-foreground-raised equals --muted-foreground', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    expect(hex(vars, '--muted-foreground-raised').toLowerCase()).toBe(hex(vars, '--muted-foreground').toLowerCase());
  });
});

// The raised fill (the selected kind tab, the details panel, a switch's
// thumb) is the design's raised token in each theme.
describe("the design's raised fill", () => {
  const PAPER = { light: '#ffffff', dark: '#2a323e' } as const;
  it.each(SCHEMES)('%s: --raised is the design value', (scheme) => {
    expect(schemeVars(TOKENS, scheme).get('--raised')?.toLowerCase()).toBe(PAPER[scheme]);
  });
});

// The surface state fills are four different colours in each theme, and
// pressing a hovered control visibly changes its fill.
describe.each(SCHEMES)('state fills, %s theme', (scheme: Scheme) => {
  const vars = schemeVars(TOKENS, scheme);
  const FILLS = ['--accent', '--accent-pressed', '--raised', '--disabled'];

  it('hover, pressed, raised and disabled are four different values', () => {
    const values = FILLS.map((t) => hex(vars, t).toLowerCase());
    expect(new Set(values).size).toBe(FILLS.length);
  });

  // The selected kind tab rests on --raised in a --muted list, as drawn: under the 3:1 a
  // state shown by a fill alone needs (WCAG 1.4.11). So the fill is not what shows it: the
  // label does, in --foreground and semibold against the others' --muted-foreground at
  // regular weight (states.test), each label readable on its own fill.
  it.each([
    ['selected label: --foreground on --raised', '--foreground', '--raised'],
    ['other labels: --muted-foreground on --muted', '--muted-foreground', '--muted'],
    ['other labels hovered: --muted-foreground on --accent', '--muted-foreground', '--accent'],
  ])(`%s passes ${TEXT}:1`, (_, fg, bg) => {
    expect(contrast(rgb(hex(vars, fg)), rgb(hex(vars, bg)))).toBeGreaterThanOrEqual(TEXT);
  });

  const step = contrast(rgb(hex(vars, '--accent')), rgb(hex(vars, '--accent-pressed')));
  it(`pressed apart from hover: --accent-pressed on --accent ${ratio(step)} (>= ${STATE_STEP})`, () => {
    expect(step).toBeGreaterThanOrEqual(STATE_STEP);
  });
});

describe('in-page card preview band', () => {
  const value = schemeVars(TOKENS, 'light').get('--card-preview')!;
  const [, r, g, b, a] = /^rgb\((\d+) (\d+) (\d+) \/ ([\d.]+)\)$/.exec(value)!.map(Number);
  // The browser keeps the alpha in 8 bits.
  const alpha = Math.round(a * 255) / 255;
  const band = over([r, g, b], '#ffffff', alpha);
  it('lands on the drawn #a9bce6 over a white page', () => {
    expect(band.map(Math.round)).toEqual(rgb('#a9bce6'));
  });
  const text = over([r, g, b], '#222222', alpha);
  it(`keeps page text #222 under it at 7:1 or more: ${ratio(contrast(text, band))}`, () => {
    expect(contrast(text, band)).toBeGreaterThanOrEqual(7);
  });
});
