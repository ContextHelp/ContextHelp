/**
 * Icon buttons read in the light and the dark theme. The icon is the
 * control's only mark, so its stroke holds 3:1 (non-text contrast) on the
 * face at rest and hovered: the neutral icon in the ink, the destructive
 * one in red (red only for destroy). The tooltip is text: 4.5:1. The
 * destructive face's red line is decoration beside the stroke and is not
 * measured. paint() declares the token per part; the as-rendered tests
 * check the rendered element paints exactly that (real Tailwind compiler,
 * cascade at rest), and the token tests carry the measured ratio in their
 * title. Values are read from tokens.css, never restated here.
 */
import { act, render, screen } from '@testing-library/react';
import { Pencil, Trash2 } from 'lucide-react';
import { IconButton } from './IconButton';
import { classesIn, installDomShims } from '../testing/dom';
import { composite, contrast, describeLayers, groundLayers, ratio, rgb, textPaint, type Paint } from '../testing/contrast';
import { buildCss, schemeRules, schemeVars } from '../testing/tailwind';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, '..', 'tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;

const solid = (token: string): Paint => ({ token, alpha: 1 });

interface Case {
  title: string;
  text: Paint;
  ground: Paint[];
  min: number;
}

/** What each part paints, at rest and (from the tokens only) hovered. */
const CASES: Case[] = [
  { title: 'neutral icon at rest', text: solid('--secondary-foreground'), ground: [solid('--secondary')], min: 3 },
  { title: 'neutral icon hovered', text: solid('--secondary-foreground'), ground: [solid('--accent')], min: 3 },
  { title: 'neutral icon pressed', text: solid('--secondary-foreground'), ground: [solid('--accent-pressed')], min: 3 },
  { title: 'destructive icon at rest', text: solid('--destructive'), ground: [solid('--secondary')], min: 3 },
  { title: 'destructive icon hovered', text: solid('--destructive'), ground: [solid('--destructive-bg')], min: 3 },
  { title: 'tooltip text', text: solid('--background'), ground: [solid('--foreground')], min: 4.5 },
];

describe.each(SCHEMES)('icon button, %s theme, as rendered', (scheme) => {
  const drawn: Record<string, { text: Paint; ground: Paint[] }> = {};

  beforeAll(async () => {
    const { container, unmount } = render(
      <div>
        <IconButton icon={Pencil} label="Edit" />
        <IconButton icon={Trash2} label="Delete" destructive />
      </div>,
    );
    const edit = screen.getByRole('button', { name: 'Edit' });
    act(() => edit.focus());
    const tip = await screen.findByRole('tooltip');
    const css = schemeRules(await buildCss(classesIn(document.body)), scheme);
    drawn['tooltip text'] = {
      text: textPaint(tip, document.body, css, '--foreground'),
      ground: groundLayers(tip, document.body, css, '--background'),
    };
    // Faces at rest: jsdom matches :active on the focused element, so nothing holds focus.
    act(() => edit.blur());
    const face = (name: string) => screen.getByRole('button', { name }).querySelector('[data-slot="icon-button-face"]')!;
    for (const [title, name] of [
      ['neutral icon at rest', 'Edit'],
      ['destructive icon at rest', 'Delete'],
    ] as const) {
      drawn[title] = {
        text: textPaint(face(name), container, css, '--foreground'),
        ground: groundLayers(face(name), container, css, '--background'),
      };
    }
    unmount();
  });

  it.each(['neutral icon at rest', 'destructive icon at rest', 'tooltip text'])('%s paints the declared token on the declared fill', (title) => {
    const want = CASES.find((c) => c.title === title)!;
    expect(drawn[title]).toEqual({ text: want.text, ground: want.ground });
  });
});

describe.each(SCHEMES)('icon button, %s theme, from the tokens', (scheme) => {
  const vars = schemeVars(TOKENS, scheme);
  it.each(
    CASES.map(({ title, text, ground, min }) => {
      const fg = vars.get(text.token) ?? 'unset';
      // An unset token measures 0, so the test fails instead of the suite.
      const r = fg === 'unset' ? 0 : contrast(rgb(fg), composite(ground, vars));
      return [`${title}: ${text.token} ${fg} on ${describeLayers(ground)}: ${ratio(r)} (floor ${min}:1)`, r, min] as const;
    }),
  )('%s', (_title, r, min) => {
    expect(r).toBeGreaterThanOrEqual(min);
  });
});
