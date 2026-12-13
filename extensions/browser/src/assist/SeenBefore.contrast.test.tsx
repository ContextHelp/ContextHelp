/**
 * The seen-before choice where the capture form draws it (on its card), in
 * the light and the dark theme: each item's text meets 4.5:1 against what
 * is painted behind it, and the chosen item is told apart from the other
 * by a mark only it has that stands out >= 3:1 from its ground (the
 * non-text minimum, as the stance picker's picked state). Built with the
 * real Tailwind compiler, cascade at rest; values read from tokens.css,
 * each token test title carrying the measured ratio. Hover and focus are
 * transient: not measured.
 */
import { render } from '@testing-library/react';
import { Card, CardContent } from '../ui/primitives/card';
import { classesIn, installDomShims } from '../ui/testing/dom';
import { composite, contrast, describeLayers, groundLayers, ratio, rgb, textPaint, type Paint } from '../ui/testing/contrast';
import { buildCss, schemeRules, schemeVars, type Rule } from '../ui/testing/tailwind';
import { SeenBefore } from './SeenBefore';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, '../ui/tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;
type Scheme = (typeof SCHEMES)[number];
const TEXT_MIN = 4.5;
const MARK_MIN = 3;
const ITEMS = ['Add to it', 'New capture'] as const;
type Item = (typeof ITEMS)[number];

interface Drawn {
  text: Paint;
  ground: Paint[];
  /** Background of the item's ::after at rest, null when none. */
  mark: string | null;
  checked: string | null;
}

/** Background an ::after rule paints on `el` at rest; later rule wins. */
function afterPaint(el: Element, css: Rule[]): string | null {
  let out: string | null = null;
  for (const r of css) {
    if (!r.selector.endsWith('::after')) continue;
    const bg = r.decls.find(([k]) => k === 'background-color');
    if (!bg) continue;
    try {
      if (el.matches(r.selector.slice(0, -'::after'.length))) out = bg[1];
    } catch {
      continue;
    }
  }
  return out;
}

async function measure(scheme: Scheme): Promise<Record<Item, Drawn>> {
  const { container, getByRole, unmount } = render(
    <Card>
      <CardContent>
        <SeenBefore seen={{ objectId: 'o9', capturedAt: '2026-11-02T09:00:00Z', count: 2 }} attached onChange={() => {}} />
      </CardContent>
    </Card>,
  );
  const css = schemeRules(await buildCss(classesIn(container)), scheme);
  const root = container.firstElementChild!;
  const out = {} as Record<Item, Drawn>;
  for (const name of ITEMS) {
    const el = getByRole('radio', { name });
    out[name] = { text: textPaint(el, root, css, '--foreground'), ground: groundLayers(el, root, css, '--background'), mark: afterPaint(el, css), checked: el.getAttribute('aria-checked') };
  }
  unmount();
  return out;
}

const token = (v: string | null) => /^var\((--[\w-]+)\)$/.exec(v ?? '')?.[1];

describe.each(SCHEMES)('seen-before choice on the form card, %s theme', (scheme) => {
  const vars = schemeVars(TOKENS, scheme);
  let drawn: Record<Item, Drawn>;
  const table: string[] = [];

  beforeAll(async () => {
    drawn = await measure(scheme);
  });

  afterAll(() => {
    console.log(`seen-before choice, ${scheme}:\n${table.join('\n')}`);
  });

  it('"Add to it" is the chosen one, exposed as checked', () => {
    expect([drawn['Add to it'].checked, drawn['New capture'].checked]).toEqual(['true', 'false']);
  });

  it.each([...ITEMS])('%s: text >= 4.5:1 on what is painted behind it', (name) => {
    const d = drawn[name];
    const r = contrast(rgb(vars.get(d.text.token)!), composite(d.ground, vars));
    table.push(`  ${name.padEnd(12)} text ${d.text.token} on ${describeLayers(d.ground)}: ${ratio(r)}`);
    expect({ name, ratio: ratio(r), ok: r >= TEXT_MIN }).toMatchObject({ ok: true });
  });

  it('the chosen item carries a mark the other has not, >= 3:1 on its ground', () => {
    const chosen = drawn['Add to it'];
    const fill = contrast(composite(chosen.ground, vars), composite(drawn['New capture'].ground, vars));
    table.push(`  chosen fill ${describeLayers(chosen.ground)} vs other ${describeLayers(drawn['New capture'].ground)}: ${ratio(fill)}`);
    expect(drawn['New capture'].mark).toBeNull();
    const t = token(chosen.mark);
    const r = t ? contrast(rgb(vars.get(t)!), composite(chosen.ground, vars)) : 0;
    table.push(`  chosen mark ${t ?? 'none'} on ${describeLayers(chosen.ground)}: ${ratio(r)}`);
    expect({ mark: t ?? null, ratio: ratio(r), ok: r >= MARK_MIN }).toMatchObject({ ok: true });
  });
});
