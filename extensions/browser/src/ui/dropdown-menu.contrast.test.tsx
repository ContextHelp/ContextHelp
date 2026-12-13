/**
 * The destructive menu item's label and icon meet 4.5:1 (normal text)
 * against what is painted behind them, in the light and the dark theme, at
 * rest (on --popover) and focused (the destructive tint over --popover):
 * the focused item is the one the keyboard is on, so it is measured.
 * DRAWN declares the token and the layers per state; the as-rendered tests
 * check the open menu paints exactly that (real Tailwind compiler,
 * cascade with focus as jsdom reports it), and the token tests carry the
 * measured ratio in their title. Values are read from tokens.css.
 */
import { render } from '@testing-library/react';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from './primitives/dropdown-menu';
import { classesIn, installDomShims } from './testing/dom';
import {
  composite,
  contrast,
  describeLayers,
  groundLayers,
  ratio,
  rgb,
  textPaint,
  type Paint,
} from './testing/contrast';
import { buildCss, schemeRules, schemeVars } from './testing/tailwind';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;
type Scheme = (typeof SCHEMES)[number];
const STATES = ['at rest', 'focused'] as const;
type State = (typeof STATES)[number];
const PARTS = ['label', 'icon'] as const;
type Part = (typeof PARTS)[number];
const MIN = 4.5;
const TEXT = '--destructive-text';

const solid = (token: string): Paint => ({ token, alpha: 1 });

/** Layers behind the destructive item, bottom first. */
function ground(state: State, scheme: Scheme): Paint[] {
  if (state === 'at rest') return [solid('--popover')];
  return [solid('--popover'), { token: '--destructive', alpha: scheme === 'light' ? 0.1 : 0.2 }];
}

function renderMenu() {
  return render(
    <DropdownMenu open>
      <DropdownMenuTrigger>Profile</DropdownMenuTrigger>
      <DropdownMenuContent data-testid="menu">
        <DropdownMenuItem variant="destructive" data-testid="item">
          <svg data-part="icon" />
          <span data-part="label">Remove profile</span>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>,
  );
}

describe('destructive dropdown item', () => {
  describe.each(SCHEMES)('%s theme, as rendered', (scheme) => {
    let drawn: Record<State, Record<Part, { text: Paint; ground: Paint[] }>>;

    beforeAll(async () => {
      const { getByTestId, unmount } = renderMenu();
      const menu = getByTestId('menu');
      const item = getByTestId('item');
      const css = schemeRules(await buildCss(classesIn(document.body)), scheme);
      const read = () =>
        Object.fromEntries(
          PARTS.map((part) => {
            const el = item.querySelector(`[data-part="${part}"]`)!;
            return [part, { text: textPaint(el, menu, css, '--foreground'), ground: groundLayers(el, menu, css, '--background') }];
          }),
        ) as Record<Part, { text: Paint; ground: Paint[] }>;
      (document.activeElement as HTMLElement | null)?.blur();
      const rest = read();
      item.focus();
      expect(document.activeElement).toBe(item);
      drawn = { 'at rest': rest, focused: read() };
      unmount();
    });

    it.each(STATES.flatMap((state) => PARTS.map((part) => [state, part] as const)))(
      '%s, %s paints the declared text token on the declared ground',
      (state, part) => {
        expect(drawn[state][part]).toEqual({ text: solid(TEXT), ground: ground(state, scheme) });
      },
    );
  });

  describe.each(SCHEMES)('%s theme, from the tokens', (scheme) => {
    const vars = schemeVars(TOKENS, scheme);
    it.each(
      STATES.map((state) => {
        const fg = vars.get(TEXT) ?? 'unset';
        const layers = ground(state, scheme);
        const r = fg === 'unset' ? 0 : contrast(rgb(fg), composite(layers, vars));
        return [`${state}: ${TEXT} ${fg} on ${describeLayers(layers)}: ${ratio(r)}`, r] as const;
      }),
    )('%s', (_title, r) => {
      expect(r).toBeGreaterThanOrEqual(MIN);
    });
  });
});
