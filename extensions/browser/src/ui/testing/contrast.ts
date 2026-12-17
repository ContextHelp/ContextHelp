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

/** Compare [important?, layer, ids, classes, types] tuples. */
const cmp = (a: number[], b: number[]) => {
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return a[i] > b[i] ? 1 : -1;
  }
  return 0;
};

const IMPORTANT = /\s*!important$/;

/**
 * Value of `prop` the cascade gives `el` in the state jsdom reports (no
 * hover; :focus when `el` holds focus): an !important declaration over any
 * other, then the later cascade layer (unlayered last; rules without a rank
 * count as unlayered), then highest specificity, later rule on a tie. Null
 * when no rule sets it.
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
        const layer = r.layer ?? Infinity;
        // !important reverses the layer order.
        const s: number[] = [important ? 1 : 0, important ? -layer : layer, ...specificity(b)];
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

/** Index of the first top-level comma in `s` (outside parentheses), or -1. */
function topComma(s: string): number {
  let depth = 0;
  for (let i = 0; i < s.length; i++) {
    if (s[i] === '(') depth++;
    else if (s[i] === ')') depth--;
    else if (s[i] === ',' && depth === 0) return i;
  }
  return -1;
}

/**
 * `value` with every `var(--name, fallback)` replaced by the property's
 * value in `vars`, else its fallback (nested references and fallbacks
 * included). Throws on a property that is set nowhere and has no fallback.
 */
export function resolveCustom(value: string, vars: Map<string, string>, depth = 0): string {
  if (depth > 30) throw new Error(`var() cycle in ${value}`);
  let out = '';
  let i = 0;
  for (let at = value.indexOf('var(', i); at >= 0; at = value.indexOf('var(', i)) {
    out += value.slice(i, at);
    let d = 0;
    let j = at + 3;
    for (; j < value.length; j++) {
      if (value[j] === '(') d++;
      else if (value[j] === ')' && --d === 0) break;
    }
    const inner = value.slice(at + 4, j);
    const c = topComma(inner);
    const name = (c < 0 ? inner : inner.slice(0, c)).trim();
    const set = vars.get(name);
    if (set !== undefined) out += resolveCustom(set, vars, depth + 1);
    else if (c >= 0) out += resolveCustom(inner.slice(c + 1).trim(), vars, depth + 1);
    else throw new Error(`custom property set nowhere: ${name}`);
    i = j + 1;
  }
  return out + value.slice(i);
}

/**
 * Custom properties in effect on `el`: `seed` (the theme's `:root` values),
 * then each matching rule's from the document root down to `el` (custom
 * properties inherit; later rules win), then `el`'s and its ancestors'
 * inline ones.
 */
export function customProps(el: Element, css: Rule[], seed: Map<string, string>): Map<string, string> {
  const chain: Element[] = [];
  for (let n: Element | null = el; n; n = n.parentElement) chain.unshift(n);
  const vars = new Map(seed);
  for (const n of chain) {
    for (const r of css) {
      const decls = r.decls.filter(([k]) => k.startsWith('--'));
      if (decls.length === 0) continue;
      let hit = false;
      for (const b of branches(r.selector)) {
        try {
          if (n.matches(b)) hit = true;
        } catch {
          // a selector jsdom cannot parse (:host-context): not this tree
        }
      }
      if (hit) for (const [k, v] of decls) vars.set(k, v);
    }
    const style = (n as HTMLElement).style;
    if (style) {
      for (let i = 0; i < style.length; i++) {
        const k = style[i];
        if (k.startsWith('--')) vars.set(k, style.getPropertyValue(k).trim());
      }
    }
  }
  return vars;
}

type Oklch = [l: number, c: number, h: number];

const toLinear = (v: number) => {
  const c = v / 255;
  return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
};
const fromLinear = (v: number) => {
  const c = v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055;
  return Math.min(255, Math.max(0, c * 255));
};

/** sRGB (0-255) to Oklch (Oklab by Björn Ottosson, as CSS Color 4 defines it). */
function toOklch([r8, g8, b8]: RGB): Oklch {
  const [r, g, b] = [r8, g8, b8].map(toLinear);
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  const L = 0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s;
  const A = 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s;
  const B = 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s;
  return [L, Math.hypot(A, B), (Math.atan2(B, A) * 180) / Math.PI];
}

function fromOklch([L, C, H]: Oklch): RGB {
  const A = C * Math.cos((H * Math.PI) / 180);
  const B = C * Math.sin((H * Math.PI) / 180);
  const l = (L + 0.3963377774 * A + 0.2158037573 * B) ** 3;
  const m = (L - 0.1055613458 * A - 0.0638541728 * B) ** 3;
  const s = (L - 0.0894841775 * A - 1.291485548 * B) ** 3;
  return [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ].map(fromLinear) as RGB;
}

/** `a` at `p` (0-1) mixed with `b` in Oklch, the shorter way round the hue. */
function mixOklch(a: RGB, p: number, b: RGB): RGB {
  const [x, y] = [toOklch(a), toOklch(b)];
  // A grey has no hue: it takes the other colour's.
  if (x[1] < 1e-4) x[2] = y[2];
  if (y[1] < 1e-4) y[2] = x[2];
  let dh = x[2] - y[2];
  if (dh > 180) dh -= 360;
  if (dh < -180) dh += 360;
  return fromOklch([x[0] * p + y[0] * (1 - p), x[1] * p + y[1] * (1 - p), y[2] + dh * p]);
}

/** A resolved CSS colour: `#rrggbb`, or `color-mix(in oklch, <colour> N%, <colour>)` of those. */
export function cssColor(value: string): RGB {
  const v = value.trim();
  if (v.startsWith('#')) return rgb(v);
  const mix = /^color-mix\(in oklch,\s*(.*)\)$/.exec(v);
  if (mix) {
    const c = topComma(mix[1]);
    const first = /^(.*\S)\s+([\d.]+)%$/.exec(mix[1].slice(0, c).trim());
    if (c >= 0 && first) return mixOklch(cssColor(first[1]), parseFloat(first[2]) / 100, cssColor(mix[1].slice(c + 1)));
  }
  throw new Error(`not a colour this test reads: ${value}`);
}
