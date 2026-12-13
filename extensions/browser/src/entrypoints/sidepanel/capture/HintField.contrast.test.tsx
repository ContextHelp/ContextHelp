/**
 * The hints field's warning on a malformed mention meets 4.5:1 (normal
 * text) against the card the capture form sits on, in the light and the
 * dark theme. The as-rendered test checks the warning paints the declared
 * token on --card (real Tailwind compiler, cascade at rest); the token test
 * carries the measured ratio in its title. Values are read from tokens.css.
 */
import { render } from '@testing-library/react';
import { Card, CardContent } from '../../../ui/primitives/card';
import { classesIn, installDomShims } from '../../../ui/testing/dom';
import {
  composite,
  contrast,
  describeLayers,
  groundLayers,
  ratio,
  rgb,
  textPaint,
  type Paint,
} from '../../../ui/testing/contrast';
import { buildCss, schemeRules, schemeVars } from '../../../ui/testing/tailwind';
import { HintField } from './HintField';

jest.mock('../../../data/capture-hooks', () => ({ useCompletions: () => [] }));

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, '../../../ui/tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;
const MIN = 4.5;
const TEXT = '--destructive-text';
const GROUND: Paint[] = [{ token: '--card', alpha: 1 }];

describe('hints field mention warning', () => {
  describe.each(SCHEMES)('%s theme', (scheme) => {
    it('paints the declared text token on the card, as rendered', async () => {
      const { container, getByRole, getByTestId, unmount } = render(
        <Card data-testid="card">
          <CardContent>
            <HintField value="@bad" onChange={() => {}} forceValidate />
          </CardContent>
        </Card>,
      );
      const card = getByTestId('card');
      const warn = getByRole('alert');
      const css = schemeRules(await buildCss(classesIn(container)), scheme);
      expect({
        text: textPaint(warn, card, css, '--foreground'),
        ground: groundLayers(warn, card, css, '--background'),
      }).toEqual({ text: { token: TEXT, alpha: 1 }, ground: GROUND });
      unmount();
    });

    const vars = schemeVars(TOKENS, scheme);
    const fg = vars.get(TEXT) ?? 'unset';
    const r = fg === 'unset' ? 0 : contrast(rgb(fg), composite(GROUND, vars));
    it(`${TEXT} ${fg} on ${describeLayers(GROUND)}: ${ratio(r)}`, () => {
      expect(r).toBeGreaterThanOrEqual(MIN);
    });
  });
});
