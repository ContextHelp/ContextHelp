/**
 * Compile src/ui/styles.css with the real Tailwind compiler (no build) and
 * resolve token chains, so tests can check what a class paints. jsdom does
 * not resolve var() itself. Test-only.
 */
declare const require: { (id: string): unknown; resolve(id: string): string };
declare const __dirname: string;

const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { dirname, join, resolve } = require('node:path') as {
  dirname(p: string): string;
  join(...p: string[]): string;
  resolve(...p: string[]): string;
};
const { compile } = require('tailwindcss') as {
  compile(
    css: string,
    opts: {
      base: string;
      loadStylesheet(id: string, base: string): Promise<{ path: string; base: string; content: string }>;
    },
  ): Promise<{
    build(candidates: string[]): string;
    sources: Array<{ base: string; pattern: string; negated: boolean }>;
  }>;
};

const UI_DIR = join(__dirname, '..');

function compileStyles(extra = '') {
  const entry = join(UI_DIR, 'styles.css');
  return compile(readFileSync(entry, 'utf8') + extra, {
    base: UI_DIR,
    async loadStylesheet(id, base) {
      const path =
        id === 'tailwindcss' ? require.resolve('tailwindcss/index.css') : resolve(base, id);
      return { path, base: dirname(path), content: readFileSync(path, 'utf8') };
    },
  });
}

/** The shipped stylesheet built for `candidates`; `extra` is appended (theme overrides). */
export async function buildCss(candidates: string[], extra = ''): Promise<string> {
  return (await compileStyles(extra)).build(candidates);
}

/** The `@source` globs styles.css hands the class scanner, base relative to src/ui. */
export async function scanSources(): Promise<Array<{ base: string; pattern: string; negated: boolean }>> {
  return (await compileStyles()).sources;
}

/** Drop `@media (prefers-color-scheme: dark) { … }` blocks: tests read the light theme. */
function stripDark(css: string): string {
  let out = '';
  let i = 0;
  for (;;) {
    const at = css.indexOf('@media (prefers-color-scheme: dark)', i);
    if (at < 0) return out + css.slice(i);
    out += css.slice(i, at);
    let depth = 0;
    let j = css.indexOf('{', at);
    for (; j < css.length; j++) {
      if (css[j] === '{') depth++;
      else if (css[j] === '}' && --depth === 0) break;
    }
    i = j + 1;
  }
}

export interface Rule {
  selector: string;
  decls: Array<[prop: string, value: string]>;
}

/** Innermost rules (selector + declarations), later rules last. */
export function rules(css: string): Rule[] {
  const out: Rule[] = [];
  for (const m of stripDark(css).matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const decls = m[2]
      .split(';')
      .map((d) => d.trim())
      .filter(Boolean)
      .map((d) => {
        const k = d.indexOf(':');
        return [d.slice(0, k).trim(), d.slice(k + 1).trim()] as [string, string];
      });
    out.push({ selector: m[1].trim(), decls });
  }
  return out;
}

/** Custom properties declared on `:root`/`:host`, last declaration wins. */
export function rootVars(css: string): Map<string, string> {
  const vars = new Map<string, string>();
  for (const r of rules(css)) {
    if (!/(^|,)\s*(:root|:host)\s*(,|$)/.test(r.selector)) continue;
    for (const [k, v] of r.decls) if (k.startsWith('--')) vars.set(k, v);
  }
  return vars;
}

/** Inner text of every `@media (prefers-color-scheme: dark) { … }` block. */
function darkBlocks(css: string): string {
  let out = '';
  for (let at = css.indexOf('@media (prefers-color-scheme: dark)'); at >= 0; ) {
    const open = css.indexOf('{', at);
    let depth = 0;
    let j = open;
    for (; j < css.length; j++) {
      if (css[j] === '{') depth++;
      else if (css[j] === '}' && --depth === 0) break;
    }
    out += css.slice(open + 1, j);
    at = css.indexOf('@media (prefers-color-scheme: dark)', j);
  }
  return out;
}

/** `:root`/`:host` custom properties in effect for a color scheme (dark = light overridden by dark blocks). */
export function schemeVars(source: string, scheme: 'light' | 'dark'): Map<string, string> {
  const css = source.replace(/\/\*[\s\S]*?\*\//g, '');
  const vars = rootVars(css);
  if (scheme === 'dark') for (const [k, v] of rootVars(darkBlocks(css))) vars.set(k, v);
  return vars;
}

/** Resolve var() references against `vars` until none are left. */
export function resolveVars(value: string, vars: Map<string, string>, depth = 0): string {
  if (depth > 20) throw new Error(`var() cycle in ${value}`);
  const next = value.replace(/var\((--[\w-]+)(?:,\s*([^()]*))?\)/g, (_, name: string, fb?: string) =>
    vars.get(name) ?? fb ?? `unset(${name})`,
  );
  return next === value ? value : resolveVars(next, vars, depth + 1);
}

/** Selector Tailwind emits for a class token (escaped as CSS requires). */
export function classSelector(cls: string): string {
  return `.${cls.replace(/[^\w-]/g, (c) => `\\${c}`)}`;
}

/** Declarations of the rule(s) generated for exactly `cls`. */
export function declsFor(css: string, cls: string): Array<[string, string]> {
  const sel = classSelector(cls);
  return rules(css)
    .filter((r) => r.selector === sel)
    .flatMap((r) => r.decls);
}
