/**
 * WCAG 2.x contrast (relative luminance, sRGB source-over compositing) and
 * the resting cascade of a rendered element, read from the stylesheet the
 * real Tailwind compiler builds. Test-only.
 */
import type { Rule } from './tailwind';

export type RGB = [number, number, number];

export function rgb(hex: string): RGB {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex);
  if (!m) throw new Error(`not a #rrggbb color: ${hex}`);
  return [parseInt(m[1], 16), parseInt(m[2], 16), parseInt(m[3], 16)];
}

/** WCAG relative luminance of an sRGB triple (0-255). */
export function luminance([r, g, b]: RGB): number {
  const lin = (v: number) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

/** `fg` painted at `alpha` over `bg` (sRGB source-over), as the browser composites it. */
export function over(fg: string | RGB, bg: string | RGB, alpha: number): RGB {
  const f = typeof fg === 'string' ? rgb(fg) : fg;
  const b = typeof bg === 'string' ? rgb(bg) : bg;
  return [0, 1, 2].map((i) => alpha * f[i] + (1 - alpha) * b[i]) as RGB;
}

export function contrast(a: RGB, b: RGB): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

export const ratio = (r: number) => `${r.toFixed(2)}:1`;

/** A token painted at an opacity. */
export interface Paint {
  token: string;
  alpha: number;
}

/** Top-level commas of a selector list (commas inside :is()/:where() kept). */
function branches(selector: string): string[] {
  const out: string[] = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i < selector.length; i++) {
    const c = selector[i];
    if (c === '\\') i++;
    else if (c === '(') depth++;
    else if (c === ')') depth--;
    else if (c === ',' && depth === 0) {
      out.push(selector.slice(start, i).trim());
      start = i + 1;
    }
  }
  out.push(selector.slice(start).trim());
  return out;
}

/** Specificity of one selector as [ids, classes/attributes/pseudo-classes, types]. */
function specificity(branch: string): [number, number, number] {
  let s = branch.replace(/\\./g, '_').replace(/::[\w-]+(\([^)]*\))?/g, '');
  // :where() counts nothing; :is()/:not() count their contents.
  for (let at = s.indexOf(':where('); at >= 0; at = s.indexOf(':where(')) {
    let depth = 0;
    let j = at + ':where'.length;
    for (; j < s.length; j++) {
      if (s[j] === '(') depth++;
      else if (s[j] === ')' && --depth === 0) break;
    }
    s = s.slice(0, at) + s.slice(j + 1);
  }
  s = s.replace(/:(is|not)\(/g, '(').replace(/"[^"]*"/g, '');
  const ids = (s.match(/#/g) ?? []).length;
  const classes = (s.match(/\.|\[|:(?!:)/g) ?? []).length;
  const types = (s.match(/(^|[\s>+~(])[a-z][\w-]*/gi) ?? []).length;
  return [ids, classes, types];
}

/** Compare [important?, ids, classes, types] tuples. */
const cmp = (a: number[], b: number[]) => a[0] - b[0] || a[1] - b[1] || a[2] - b[2] || a[3] - b[3];

const IMPORTANT = /\s*!important$/;

/**
 * Value of `prop` the cascade gives `el` in the state jsdom reports (no
 * hover; :focus when `el` holds focus): an !important declaration over any
 * other, then highest specificity, later rule on a tie. Null when no rule
 * sets it.
 */
export function resting(el: Element, prop: string | string[], css: Rule[]): string | null {
  const props = Array.isArray(prop) ? prop : [prop];
  let best: { spec: number[]; value: string } | null = null;
  for (const r of css) {
    const found = r.decls.filter(([k]) => props.includes(k)).pop();
    if (!found) continue;
    const important = IMPORTANT.test(found[1]);
    const decl = [found[0], found[1].replace(IMPORTANT, '')] as const;
    let spec: number[] | null = null;
    for (const b of branches(r.selector)) {
      let hit = false;
      try {
        hit = el.matches(b);
      } catch {
        continue; // selector jsdom cannot parse (vendor pseudo): not a resting state
      }
      if (hit) {
        const s: number[] = [important ? 1 : 0, ...specificity(b)];
        if (!spec || cmp(s, spec) > 0) spec = s;
      }
    }
    if (spec && (!best || cmp(spec, best.spec) >= 0)) best = { spec, value: decl[1] };
  }
  return best?.value ?? null;
}

/**
 * A color value as a token at an opacity; 'inherit' for currentcolor and
 * inherit, null for transparent. Throws on anything not traceable to a token.
 */
export function paintOf(value: string): Paint | 'inherit' | null {
  const v = value.trim();
  if (/^(inherit|currentcolor)$/i.test(v)) return 'inherit';
  if (v === 'transparent') return null;
  const plain = /^var\((--[\w-]+)\)$/.exec(v);
  if (plain) return { token: plain[1], alpha: 1 };
  const mix = /^color-mix\(in \w+, var\((--[\w-]+)\) ([\d.]+)%, transparent\)$/.exec(v);
  if (mix) return { token: mix[1], alpha: parseFloat(mix[2]) / 100 };
  throw new Error(`color not traceable to a token: ${value}`);
}

/** Text color of `el` at rest, inherited up to `root`; `fallback` when nothing up to it sets one. */
export function textPaint(el: Element, root: Element, css: Rule[], fallback: string): Paint {
  for (let n: Element | null = el; n && n !== root.parentElement; n = n.parentElement) {
    const v = resting(n, 'color', css);
    if (v === null) continue;
    const p = paintOf(v);
    if (p === 'inherit') continue;
    if (p === null) throw new Error('transparent text');
    return p;
  }
  return { token: fallback, alpha: 1 };
}

/**
 * Backgrounds painted behind the text of `el` at rest, from `el` up to
 * `root`, bottom layer first, down to the first opaque one; the surface
 * token goes under when none up to `root` is opaque.
 */
export function groundLayers(el: Element, root: Element, css: Rule[], surface: string): Paint[] {
  const layers: Paint[] = [];
  for (let n: Element | null = el; n && n !== root.parentElement; n = n.parentElement) {
    const v = resting(n, ['background-color', 'background'], css);
    if (v === null) continue;
    const p = paintOf(v);
    if (p === null || p === 'inherit') continue;
    layers.unshift(p);
    if (p.alpha === 1) return layers;
  }
  return [{ token: surface, alpha: 1 }, ...layers];
}

/** Composite paint layers (bottom first, bottom opaque) with token values from `vars`. */
export function composite(layers: Paint[], vars: Map<string, string>): RGB {
  const hex = (t: string) => {
    const v = vars.get(t);
    if (!v) throw new Error(`token not set: ${t}`);
    return v;
  };
  const [base, ...rest] = layers;
  if (base.alpha !== 1) throw new Error(`bottom layer not opaque: ${base.token}`);
  return rest.reduce<RGB>((acc, l) => over(hex(l.token), acc, l.alpha), rgb(hex(base.token)));
}

/** Paint layers, top first, as `--a @30% over --b`. */
export const describeLayers = (layers: Paint[]) =>
  [...layers]
    .reverse()
    .map((l) => (l.alpha === 1 ? l.token : `${l.token} @${Math.round(l.alpha * 100)}%`))
    .join(' over ');
