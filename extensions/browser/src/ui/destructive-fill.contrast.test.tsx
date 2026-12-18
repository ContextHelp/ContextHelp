/**
 * Destroy reads at 4.5:1 (normal text) in the light and the dark theme: a
 * destructive Button is an outline, red text on the secondary fill (red
 * only for destroy); a destructive Badge is the red fill under
 * --destructive-foreground. paint() declares the text token and the fill
 * per part; the as-rendered tests check the rendered element paints exactly
 * that (real Tailwind compiler, cascade at rest), and the token tests carry
 * the measured ratio in their title. Values are read from tokens.css, never
 * restated here. Hover and focus states are transient: not measured.
 */
import { render } from '@testing-library/react';
import { Badge } from './primitives/badge';
import { Button } from './primitives/button';
import { classesIn, installDomShims } from './testing/dom';
import { composite, contrast, describeLayers, groundLayers, ratio, rgb, textPaint, type Paint } from './testing/contrast';
import { buildCss, schemeRules, schemeVars } from './testing/tailwind';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;
const PARTS = ['button', 'badge'] as const;
type Part = (typeof PARTS)[number];
const MIN = 4.5;

const solid = (token: string): Paint => ({ token, alpha: 1 });

/** The text token and the fill behind it, per part: both opaque, so the surface under them does not count. */
function paint(part: Part): { text: Paint; ground: Paint[] } {
  if (part === 'button') return { text: solid('--destructive'), ground: [solid('--secondary')] };
  return { text: solid('--destructive-foreground'), ground: [solid('--destructive')] };
}

function renderParts() {
  return render(
    <div>
      <Button type="button" variant="destructive" data-part="button">
        Delete
      </Button>
      <Badge variant="destructive" data-part="badge">
        Failed
      </Badge>
    </div>,
  );
}

describe.each(SCHEMES)('destructive fill, %s theme, as rendered', (scheme) => {
  let drawn: Record<Part, { text: Paint; ground: Paint[] }>;

  beforeAll(async () => {
    const { container, unmount } = renderParts();
    const css = schemeRules(await buildCss(classesIn(container)), scheme);
    drawn = {} as typeof drawn;
    for (const part of PARTS) {
      const el = container.querySelector(`[data-part="${part}"]`)!;
      drawn[part] = {
        text: textPaint(el, container, css, '--foreground'),
        ground: groundLayers(el, container, css, '--background'),
      };
    }
    unmount();
  });

  it.each([...PARTS])('destructive %s paints the declared text token on the declared fill', (part) => {
    expect(drawn[part]).toEqual(paint(part));
  });
});

describe.each(SCHEMES)('destructive fill, %s theme, from the tokens', (scheme) => {
  const vars = schemeVars(TOKENS, scheme);
  it.each(
    PARTS.map((part) => {
      const { text, ground } = paint(part);
      const fg = vars.get(text.token) ?? 'unset';
      // An unset token measures 0, so the test fails instead of the suite.
      const r = fg === 'unset' ? 0 : contrast(rgb(fg), composite(ground, vars));
      return [`${part}: ${text.token} ${fg} on ${describeLayers(ground)}: ${ratio(r)}`, r] as const;
    }),
  )('%s', (_title, r) => {
    expect(r).toBeGreaterThanOrEqual(MIN);
  });
});
