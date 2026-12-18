/**
 * Alert text, and the links and buttons inside an alert, meet 4.5:1 (normal
 * text) against what is painted behind them, in the light and the dark
 * theme, for every variant (the state banners included). textOf and ground
 * declare, per part, the token each text is drawn in and the layers behind
 * it; the as-rendered tests check the
 * rendered alert paints exactly that (built with the real Tailwind
 * compiler, cascade at rest), and the token tests carry the measured ratio
 * in their title. Values are read from tokens.css, never restated here.
 * Hover and focus states are transient: not measured.
 */
import { render } from '@testing-library/react';
import { Alert, AlertDescription, AlertTitle } from './primitives/alert';
import { Button } from './primitives/button';
import { classesIn, installDomShims } from './testing/dom';
import { composite, contrast, describeLayers, groundLayers, ratio, resting, rgb, textPaint, type Paint } from './testing/contrast';
import { buildCss, schemeRules, schemeVars } from './testing/tailwind';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;
const VARIANTS = ['destructive', 'default', 'success', 'warning', 'info'] as const;
type Variant = (typeof VARIANTS)[number];
const MIN = 4.5;

const PARTS = ['bare text', 'title', 'description', 'outline button', 'ghost button', 'link button', 'link'] as const;
type Part = (typeof PARTS)[number];

/** The token each variant draws its text in. */
const VARIANT_TEXT: Record<Variant, string> = {
  destructive: '--destructive',
  default: '--card-foreground',
  success: '--success',
  warning: '--warning',
  info: '--foreground',
};

/** The token a part's text is drawn in: the variant's, except a secondary button, which keeps its own. */
const textOf = (variant: Variant, part: Part) => (part === 'outline button' ? '--secondary-foreground' : VARIANT_TEXT[variant]);

/** The variant's fill. */
const FILL: Record<Variant, string> = {
  destructive: '--destructive-bg',
  default: '--card',
  success: '--success-bg',
  warning: '--warning-bg',
  info: '--info-bg',
};

const solid = (token: string): Paint => ({ token, alpha: 1 });

/** Layers behind each part, bottom first: a secondary button on its own fill, the rest on the alert's. */
function ground(variant: Variant, part: Part): Paint[] {
  return [solid(part === 'outline button' ? '--secondary' : FILL[variant])];
}

/** Each part of a rendered alert, found by its marker. */
function renderAlert(variant: Variant) {
  return render(
    <div>
      <Alert variant={variant} data-testid="bare">
        Bare text
      </Alert>
      <Alert variant={variant} data-testid="full">
        <AlertTitle data-part="title">Title</AlertTitle>
        <AlertDescription data-part="description">
          Description
          <Button type="button" variant="outline" size="sm" data-part="outline button">
            Open settings
          </Button>
          <Button type="button" variant="ghost" size="sm" data-part="ghost button">
            Retry
          </Button>
          <Button type="button" variant="link" size="sm" data-part="link button">
            Details
          </Button>
          <a href="#x" data-part="link">
            Help
          </a>
        </AlertDescription>
      </Alert>
    </div>,
  );
}

interface Drawn {
  text: Paint;
  ground: Paint[];
}

describe.each(VARIANTS)('%s alert', (variant) => {
  describe.each(SCHEMES)('%s theme, as rendered', (scheme) => {
    let drawn: Record<Part, Drawn>;

    beforeAll(async () => {
      const { container, getByTestId, unmount } = renderAlert(variant);
      const css = schemeRules(await buildCss(classesIn(container)), scheme);
      drawn = {} as Record<Part, Drawn>;
      const bare = getByTestId('bare');
      const bareText = Array.from(bare.querySelectorAll('*')).find((n) => n.textContent === 'Bare text') ?? bare;
      drawn['bare text'] = {
        text: textPaint(bareText, bare, css, '--foreground'),
        ground: groundLayers(bareText, bare, css, '--background'),
      };
      const full = getByTestId('full');
      for (const part of PARTS.filter((p) => p !== 'bare text')) {
        const el = full.querySelector(`[data-part="${part}"]`)!;
        drawn[part] = {
          text: textPaint(el, full, css, '--foreground'),
          ground: groundLayers(el, full, css, '--background'),
        };
      }
      unmount();
    });

    it.each([...PARTS])('%s paints the declared text token on the declared ground', (part) => {
      expect(drawn[part]).toEqual({ text: solid(textOf(variant, part)), ground: ground(variant, part) });
    });
  });

  describe.each(SCHEMES)('%s theme, from the tokens', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    it.each(
      PARTS.map((part) => {
        const token = textOf(variant, part);
        const fg = vars.get(token) ?? 'unset';
        const layers = ground(variant, part);
        // An unset token measures 0, so the test fails instead of the suite.
        const r = fg === 'unset' ? 0 : contrast(rgb(fg), composite(layers, vars));
        return [`${part}: ${token} ${fg} on ${describeLayers(layers)}: ${ratio(r)}`, r] as const;
      }),
    )('%s', (_title, r) => {
      expect(r).toBeGreaterThanOrEqual(MIN);
    });
  });
});

describe('alert text', () => {
  it('bare text is set as the description, like wrapped text', () => {
    const { getByRole } = render(<Alert variant="destructive">Server not set</Alert>);
    const desc = getByRole('alert').querySelector('[data-slot="alert-description"]');
    expect(desc?.textContent).toBe('Server not set');
  });

  it('element children are kept as given', () => {
    const { getByRole } = render(
      <Alert variant="destructive">
        <AlertDescription>Server not set</AlertDescription>
      </Alert>,
    );
    expect(getByRole('alert').querySelectorAll('[data-slot="alert-description"]')).toHaveLength(1);
  });

  it('links inside an alert are underlined at rest, not told apart by colour alone', async () => {
    const { container, unmount } = renderAlert('destructive');
    const css = schemeRules(await buildCss(classesIn(container)), 'light');
    const link = container.querySelector('[data-part="link button"]')!;
    expect(resting(link, ['text-decoration-line', 'text-decoration'], css)).toBe('underline');
    unmount();
  });
});
