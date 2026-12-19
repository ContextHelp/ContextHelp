import { render } from '@testing-library/react';
import { StanceBadge } from './composites/StanceBadge';
import { StanceBar } from './composites/StanceBar';
import { ObjectRow } from './composites/ObjectRow';
import { SearchBox } from './composites/SearchBox';
import { StancePicker } from './composites/StancePicker';
import { classesIn, installDomShims } from './testing/dom';
import { ratingStyles } from '@exo/rating/styles';
import { resting } from './testing/contrast';
import { buildCss, declsFor, resolveVars, rootVars, rules, scanSources, schemeRules } from './testing/tailwind';

installDomShims();

declare const __dirname: string;
declare const require: { (id: string): unknown; resolve(id: string): string };
const { join } = require('node:path') as { join(...p: string[]): string };
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };

function markup() {
  return render(
    <div>
      <StancePicker value="agree" onChange={() => {}} />
      <StanceBadge stance="disagree" />
      <StanceBar counts={{ agree: 1, neutral: 2 }} />
      <ObjectRow object={{ id: 'o', title: 'T', type: 'article', stance: null }} />
      <SearchBox value="" onChange={() => {}} onSubmit={() => {}} />
    </div>,
  );
}

const COLOR_PROPS = /(^|-)(color|background|fill|stroke|shadow)$|^--tw-(ring|shadow)-color$/;
const LITERAL_COLOR = /#[0-9a-f]{3,8}\b|\b(rgb|hsl|oklch|oklab)a?\(/i;

describe('theme', () => {
  let classes: string[];
  let css: string;

  beforeAll(async () => {
    const { container, unmount } = markup();
    classes = classesIn(container);
    unmount();
    css = await buildCss(classes);
  });

  it('the page paints no ground of its own: the browser panel shows through, in its scheme; in-page roots keep theirs', async () => {
    const base = rules(await buildCss([]));
    const on = (sel: string) => base.filter((r) => r.selector.split(',').map((x) => x.trim()).includes(sel)).flatMap((r) => r.decls);
    expect(on('body').filter(([p]) => p.startsWith('background'))).toEqual([]);
    expect(on(':host').filter(([p]) => p.startsWith('background'))).toEqual([['background-color', 'var(--background)']]);
    expect(on(':root')).toContainEqual(['color-scheme', 'light dark']);
  });

  it('every page and in-page root draws text with greyscale antialiasing, as the design does, in both schemes', async () => {
    const base = rules(await buildCss([]));
    for (const sel of [':root', ':host']) {
      const decls = base.filter((r) => r.selector.split(',').map((x) => x.trim()).includes(sel)).flatMap((r) => r.decls);
      expect(decls).toContainEqual(['-webkit-font-smoothing', 'antialiased']);
      expect(decls).toContainEqual(['-moz-osx-font-smoothing', 'grayscale']);
    }
  });

  it("a stance tile's tooltip names the stance and its key: Agree · key 1 … Disagree · key 5", async () => {
    const base = rules(await buildCss([]));
    for (const [i, appearance] of [0, 1, 2, 3, 4].flatMap((n) => ['thumbs', 'face', 'swatch', 'emoji'].map((a) => [n, a] as const))) {
      const tip = base.find(
        (r) => r.selector.includes(`[data-index="${i}"]`) && r.selector.includes(`[data-appearance="${appearance}"]`) && r.selector.includes(':hover::before'),
      );
      expect(tip?.decls.find(([p]) => p === 'content')?.[1]).toMatch(new RegExp(`^attr\\(data-label\\) ["']\\s·\\skey ${i + 1}["']$`));
    }
  });

  it("a stance tile's tooltip is drawn by our sheet, 8px above the tile: ink fill, radius 6, 5/8 padding, 11/14", async () => {
    // The control's own tooltip rule puts ::before inside :where(), which
    // browsers drop; this one keeps the pseudo-element outside the selector list.
    const base = rules(await buildCss([]));
    const tip = base.find((r) => /\[data-slot="rating-item"\]:hover::before$/.test(r.selector) && r.selector.includes('[data-appearance="thumbs"]'));
    expect(tip?.selector).not.toMatch(/:where\([^)]*::before/);
    expect(new Map(tip?.decls)).toEqual(
      new Map([
        ['position', 'absolute'],
        ['bottom', 'calc(100% + 8px)'],
        ['inset-inline-start', '50%'],
        ['transform', 'translateX(-50%)'],
        ['z-index', '1'],
        ['padding', '5px 8px'],
        ['border-radius', '6px'],
        ['background', 'var(--foreground)'],
        ['color', 'var(--background)'],
        ['font-size', 'var(--text-caption)'],
        ['line-height', 'var(--text-caption--line-height)'],
        ['font-weight', '400'],
        ['white-space', 'nowrap'],
        ['pointer-events', 'none'],
      ]),
    );
  });

  it("the first stance tile's tooltip starts at the tile's left edge, so a picker at the panel's edge never clips it", async () => {
    const base = rules(await buildCss([]));
    for (const appearance of ['thumbs', 'face', 'swatch', 'emoji']) {
      const first = base.find(
        (r) => r.selector.includes('[data-index="0"]') && r.selector.includes(`[data-appearance="${appearance}"]`) && r.selector.includes(':hover::before'),
      );
      expect(new Map(first?.decls).get('inset-inline-start')).toBe('0');
      expect(new Map(first?.decls).get('transform')).toBe('none');
    }
  });

  it('every color a composite paints comes from a token', () => {
    const literal: string[] = [];
    for (const c of classes) {
      for (const [prop, value] of declsFor(css, c)) {
        if (COLOR_PROPS.test(prop) && LITERAL_COLOR.test(value.replace(/var\([^)]*\)/g, ''))) {
          literal.push(`${c} { ${prop}: ${value} }`);
        }
      }
    }
    expect(literal).toEqual([]);
  });

  it.each([
    ['bg-primary', 'background-color', '#00c8e8'],
    ['bg-primary-hover', 'background-color', '#00b8d6'],
    ['bg-primary-pressed', 'background-color', '#00a3be'],
    ['text-primary-strong', 'color', '#00657a'],
    ['bg-background', 'background-color', '#fbfaf6'],
    ['bg-raised', 'background-color', '#ffffff'],
    ['text-muted-foreground', 'color', '#5b6470'],
    ['text-muted-foreground-strong', 'color', '#566070'],
    ['text-muted-foreground-raised', 'color', '#5b6470'],
    ['bg-accent-pressed', 'background-color', '#dedbd2'],
    ['bg-disabled', 'background-color', '#e6e4db'],
    ['text-disabled-foreground', 'color', '#9a978b'],
    ['bg-success-bg', 'background-color', '#e3f3ea'],
    ['bg-warning-bg', 'background-color', '#fbefd5'],
    ['bg-info-bg', 'background-color', '#e0f6fb'],
    ['bg-destructive-bg', 'background-color', '#fbe7e4'],
    ['border-destructive-border', 'border-color', '#f0c4be'],
    ['border-border', 'border-color', '#dedcd3'],
    ['border-border-strong', 'border-color', '#c9c6b9'],
    ['border-border-stronger', 'border-color', '#a8a69b'],
    ['bg-stance-agree', 'background-color', '#2b9656'],
    ['bg-stance-lean-agree', 'background-color', '#1d9298'],
    ['bg-stance-neutral', 'background-color', '#3c6fd8'],
    ['bg-stance-lean-disagree', 'background-color', '#7b4fc4'],
    ['bg-stance-disagree', 'background-color', '#d6403a'],
    ['outline-ingest', 'outline-color', '#b07a00'],
    ['rounded-sm', 'border-radius', 'calc(0.5rem - 2px)'],
    ['rounded-md', 'border-radius', '0.5rem'],
    ['rounded-lg', 'border-radius', 'calc(0.5rem + 2px)'],
    ['rounded-xl', 'border-radius', 'calc(0.5rem + 4px)'],
  ])('%s paints %s from the tokens', async (cls, prop, value) => {
    const out = await buildCss([cls]);
    const decl = declsFor(out, cls).find(([p]) => p === prop);
    expect(decl?.[1]).toMatch(/var\(--/);
    expect(resolveVars(decl![1], rootVars(out))).toBe(value);
  });

  it('changing token values restyles composites with no code change', async () => {
    const swapped = await buildCss(
      classes,
      ':root,:host{--stance-disagree:#000001;--primary:#000002;--radius:1rem}',
    );
    const before = rootVars(css);
    const after = rootVars(swapped);
    const paint = (c: string, prop: string, vars: Map<string, string>) =>
      resolveVars(declsFor(css, c).find(([p]) => p === prop)![1], vars);

    expect(classes).toContain('bg-stance-disagree');
    expect(paint('bg-stance-disagree', 'background-color', before)).toBe('#d6403a');
    expect(paint('bg-stance-disagree', 'background-color', after)).toBe('#000001');
    expect(paint('rounded-md', 'border-radius', after)).toBe('1rem');

    // Same markup, same generated utilities: only the token values moved.
    const { container } = markup();
    expect(classesIn(container)).toEqual(classes);
    const strip = (s: string) => s.replace(/:root,:host\{--stance-disagree[^}]*\}/, '');
    expect(declsFor(swapped, 'bg-stance-disagree')).toEqual(declsFor(strip(css), 'bg-stance-disagree'));
  });
});

describe('type', () => {
  // Inter and JetBrains Mono are bundled (fonts.css declares their faces);
  // Georgia is a system face, for captured content only.
  it.each([
    ['font-sans', /^'Inter Variable', system-ui, sans-serif$/],
    ['font-mono', /^'JetBrains Mono Variable', ui-monospace, monospace$/],
    ['font-serif', /^Georgia, 'Times New Roman', serif$/],
  ])('%s names its face first', async (cls, family) => {
    const out = await buildCss([cls]);
    const decl = declsFor(out, cls).find(([p]) => p === 'font-family');
    expect(resolveVars(decl![1], rootVars(out))).toMatch(family);
  });

  it.each([
    ['text-caption', '11px', '14px'],
    ['text-label', '12px', '16px'],
    ['text-small', '13px', '19px'],
    ['text-body', '14px', '21px'],
    ['text-heading', '15px', '18px'],
    ['text-title', '16px', '20px'],
    ['text-h1', '20px', '24px'],
  ])('%s is its size and leading', async (cls, size, leading) => {
    const out = await buildCss([cls]);
    const decls = Object.fromEntries(declsFor(out, cls));
    const vars = rootVars(out);
    expect(resolveVars(decls['font-size'], vars)).toBe(size);
    expect(resolveVars(decls['line-height'], vars)).toBe(leading);
  });

  // Chrome's own unlayered `body { font-family: system-ui }` on extension
  // pages outranks the base layer; one unlayered rule answers it there and
  // nowhere else (the in-page UI has no body of its own to style).
  it.each([
    ['the extension pages', true, join(__dirname, 'styles.css')],
    ['the in-page UI', false, join(__dirname, '../content/card/card.css')],
    ['the ingest preview', false, join(__dirname, '../content/preview/preview.css')],
  ])('in %s, an unlayered body face rule: %s', async (_name, want, entry) => {
    const out = await buildCss([], '', entry);
    // Top level of the built sheet: drop every @layer block, keep what is outside them.
    let top = '';
    for (let i = 0; i < out.length; ) {
      const at = out.indexOf('@layer', i);
      if (at < 0) {
        top += out.slice(i);
        break;
      }
      top += out.slice(i, at);
      const semi = out.indexOf(';', at);
      const open = out.indexOf('{', at);
      if (semi >= 0 && (open < 0 || semi < open)) {
        i = semi + 1;
        continue;
      }
      let depth = 0;
      let j = open;
      for (; j < out.length; j++) {
        if (out[j] === '{') depth++;
        else if (out[j] === '}' && --depth === 0) break;
      }
      i = j + 1;
    }
    const body = rules(top).find((r) => r.selector === ':root body');
    if (want) expect(body?.decls).toEqual([['font-family', 'var(--font-sans)']]);
    else expect(body).toBeUndefined();
  });

  it('the extension pages bundle the two faces, no remote font', () => {
    const sheet = readFileSync(join(__dirname, 'styles.css'), 'utf8');
    expect(sheet).toMatch(/@import '\.\/fonts\.css';/);
    // Not a package's whole stylesheet: that names every script it covers.
    expect(sheet).not.toMatch(/@import '@fontsource/);
    expect(readFileSync(join(__dirname, 'fonts.css'), 'utf8')).not.toMatch(/https?:\/\//);
  });

  it('only the latin and latin-ext faces ship, as each package declares them', () => {
    const faces = (css: string) =>
      new Map([...css.matchAll(/\/\* ([\w-]+) \*\/\s*(@font-face\s*\{[^}]*\})/g)].map((m) => [m[1], m[2].replace(/\s+/g, ' ')]));
    const ours = faces(readFileSync(join(__dirname, 'fonts.css'), 'utf8'));
    const want = new Map<string, string>();
    for (const pkg of ['inter', 'jetbrains-mono']) {
      const dir = `@fontsource-variable/${pkg}`;
      const theirs = faces(readFileSync(require.resolve(`${dir}/index.css`), 'utf8'));
      for (const subset of ['latin', 'latin-ext']) {
        const name = `${pkg}-${subset}-wght-normal`;
        // The same face, its file named through the package.
        want.set(name, theirs.get(name)!.replace('url(./files/', `url('${dir}/files/`).replace('.woff2)', ".woff2')"));
        expect(require.resolve(`${dir}/files/${name}.woff2`)).toBeTruthy();
      }
    }
    expect(ours).toEqual(want);
  });
});

describe('focus ring', () => {
  it('focus-ring draws a 2px solid ring with a 2px gap in --ring', async () => {
    const out = await buildCss(['focus-visible:focus-ring']);
    const decls = rules(out)
      .filter((r) => r.selector.includes('focus-ring'))
      .flatMap((r) => r.decls);
    expect(Object.fromEntries(decls)).toMatchObject({
      'outline-style': 'solid',
      'outline-width': '2px',
      'outline-offset': '2px',
      'outline-color': 'var(--ring)',
    });
  });
});

describe('reduced motion', () => {
  /** The body of the first `@media (prefers-reduced-motion: reduce)` block in `css`. */
  const reduceBlock = (css: string): string => {
    const at = css.indexOf('@media (prefers-reduced-motion: reduce)');
    if (at < 0) return '';
    let depth = 0;
    let j = css.indexOf('{', at);
    const start = j + 1;
    for (; j < css.length; j++) {
      if (css[j] === '{') depth++;
      else if (css[j] === '}' && --depth === 0) break;
    }
    return css.slice(start, j);
  };

  // Every sheet on the theme: the extension pages, the in-page UI, the ingest preview.
  it.each([
    ['the extension pages', join(__dirname, 'styles.css')],
    ['the in-page UI', join(__dirname, '../content/card/card.css')],
    ['the ingest preview', join(__dirname, '../content/preview/preview.css')],
  ])('in %s, a reduce preference stops transitions and animations', async (_name, entry) => {
    const block = reduceBlock(await buildCss(['transition-colors', 'animate-spin'], '', entry));
    const decls = Object.fromEntries(rules(block).flatMap((r) => r.decls));
    expect(decls).toMatchObject({
      'transition-duration': '0s !important',
      'animation-duration': '0.01ms !important',
      'animation-iteration-count': '1 !important',
      'scroll-behavior': 'auto !important',
    });
    // On everything, pseudo-elements included.
    expect(rules(block).map((r) => r.selector).join(',')).toMatch(/\*.*::before.*::after/);
  });
});

describe('class scan', () => {
  it('scans all of src/ but not test files', async () => {
    const sources = await scanSources();
    expect(sources.filter((s) => !s.negated).map((s) => s.pattern)).toEqual(['../']);
    expect(sources.filter((s) => s.negated).map((s) => s.pattern)).toEqual(['../**/*.test.*']);
  });
});

describe('cascade layers', () => {
  // The rating control's sheet comes after the page's own (adopted, or a
  // later <style>); the order the page's sheet declares first decides.
  it.each([
    ['the extension pages', join(__dirname, 'styles.css')],
    ['the in-page UI', join(__dirname, '../content/card/card.css')],
  ])('in %s, the rating control sits above the preflight and below utilities', async (_name, entry) => {
    const css = schemeRules((await buildCss(['bg-transparent'], '', entry)) + ratingStyles, 'light');
    document.body.innerHTML =
      '<div data-slot="rating" data-appearance="swatch"><button data-slot="rating-item"></button><button data-slot="rating-item" class="bg-transparent"></button></div>';
    const [plain, styled] = Array.from(document.querySelectorAll('button'));
    // The preflight's transparent button background loses to the control's fill...
    expect(resting(plain, ['background', 'background-color'], css)).toMatch(/^var\(--exo-rating-color/);
    // ...and a utility on an item wins over it.
    expect(resting(styled, ['background', 'background-color'], css)).toBe('transparent');
    document.body.innerHTML = '';
  });
});
