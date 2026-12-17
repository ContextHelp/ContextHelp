import { render } from '@testing-library/react';
import { StanceBadge } from './composites/StanceBadge';
import { StanceBar } from './composites/StanceBar';
import { ObjectRow } from './composites/ObjectRow';
import { SearchBox } from './composites/SearchBox';
import { StancePicker } from './composites/StancePicker';
import { classesIn, installDomShims } from './testing/dom';
import { ratingStyles } from '@exo/rating/styles';
import { resting } from './testing/contrast';
import { buildCss, declsFor, resolveVars, rootVars, scanSources, schemeRules } from './testing/tailwind';

installDomShims();

declare const __dirname: string;
declare const require: (id: string) => unknown;
const { join } = require('node:path') as { join(...p: string[]): string };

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
    ['bg-primary', 'background-color', '#00d9ff'],
    ['bg-background', 'background-color', '#fdfcf9'],
    ['text-muted-foreground', 'color', '#6b7280'],
    ['border-border', 'border-color', '#dedad3'],
    ['bg-stance-agree', 'background-color', '#2e9e5b'],
    ['bg-stance-lean-agree', 'background-color', '#1e9aa0'],
    ['bg-stance-neutral', 'background-color', '#3b6fd8'],
    ['bg-stance-lean-disagree', 'background-color', '#7e52c8'],
    ['bg-stance-disagree', 'background-color', '#d64545'],
    ['outline-ingest', 'outline-color', '#ffc247'],
    ['rounded-md', 'border-radius', '0.375rem'],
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
    expect(paint('bg-stance-disagree', 'background-color', before)).toBe('#d64545');
    expect(paint('bg-stance-disagree', 'background-color', after)).toBe('#000001');
    expect(paint('rounded-md', 'border-radius', after)).toBe('1rem');

    // Same markup, same generated utilities: only the token values moved.
    const { container } = markup();
    expect(classesIn(container)).toEqual(classes);
    const strip = (s: string) => s.replace(/:root,:host\{--stance-disagree[^}]*\}/, '');
    expect(declsFor(swapped, 'bg-stance-disagree')).toEqual(declsFor(strip(css), 'bg-stance-disagree'));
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
