/**
 * Secondary text on a control while it is pressed, in the light and the
 * dark theme. The design's secondary text falls under 4.5:1 on the pressed
 * fill, so a control that shows secondary text over that fill draws it in
 * the stronger secondary token (or in ink, where the control already turns
 * its label ink on hover). Built with the real Tailwind compiler; `:active`
 * is matched by a marker attribute on the control, so the cascade is the
 * one the browser paints under a keyboard press (no hover).
 */
import { render } from '@testing-library/react';
import type { ReactElement } from 'react';
import type { Profile } from '../../api/types';
import { SaveBar } from './SettingsPage';
import { StanceFilter } from '../../routes/views/StanceFilter';
import { NavCard, ProfileSwitcher } from '../../ui/composites';
import { classesIn, installDomShims } from '../../ui/testing/dom';
import { composite, contrast, describeLayers, groundLayers, ratio, rgb, textPaint } from '../../ui/testing/contrast';
import { buildCss, schemeRules, schemeVars } from '../../ui/testing/tailwind';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, '../../ui/tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;
const MIN = 4.5;
const PRESSED = 'data-test-pressed';

const PROFILES: Profile[] = [{ slug: 'work', description: 'Work', tags: [], default: true }];

/** Each control with secondary text, and how to find it once rendered. */
const SURFACES: Array<[name: string, ui: () => ReactElement, control: (root: HTMLElement) => Element[]]> = [
  ['settings nav card', () => <NavCard title="Privacy" summary="Page lookups off · redaction default" />, (r) => [r.querySelector('button')!]],
  [
    'Saving to (profile switcher)',
    () => <ProfileSwitcher profiles={PROFILES} active="work" onSelect={() => {}} server="ctxt.example.test" />,
    (r) => [r.querySelector('button')!],
  ],
  [
    'stance filter items',
    () => (
      <StanceFilter counts={{ agree: 2, 'lean-agree': 1, neutral: 1, 'lean-disagree': 1, disagree: 1 }} total={6} value="agree" onChange={() => {}} />
    ),
    (r) => Array.from(r.querySelectorAll('button')),
  ],
  [
    'settings Cancel',
    () => <SaveBar dirty invalid={0} message={null} onCancel={() => {}} />,
    (r) => Array.from(r.querySelectorAll('button')).filter((b) => b.textContent === 'Cancel'),
  ],
];

/** Every element under `control` that draws its own text. */
function texts(control: Element): Element[] {
  const own = (el: Element) => !el.closest('[aria-hidden="true"], .sr-only, svg') && el.children.length === 0 && (el.textContent ?? '').trim() !== '';
  return [control, ...Array.from(control.querySelectorAll('*'))].filter(own);
}

describe.each(SCHEMES)('secondary text on a pressed control, %s theme', (scheme) => {
  it.each(SURFACES)('%s: every text >= 4.5:1 while pressed', async (_name, ui, find) => {
    const { container } = render(ui());
    const vars = schemeVars(TOKENS, scheme);
    const css = schemeRules((await buildCss(classesIn(container))).replaceAll(':active', `[${PRESSED}]`), scheme);
    const controls = find(container);
    expect(controls.length).toBeGreaterThan(0);
    const rows: string[] = [];
    const failing: string[] = [];
    let filled = 0;
    for (const control of controls) {
      control.setAttribute(PRESSED, '');
      // The pressed fill is the control's own (a picked stance item keeps no fill).
      if (groundLayers(control, control, css, '--background').some((l) => l.token === '--accent-pressed')) filled++;
      for (const el of texts(control)) {
        const text = textPaint(el, container, css, '--foreground');
        const ground = groundLayers(el, container, css, '--background');
        const r = contrast(rgb(vars.get(text.token)!), composite(ground, vars));
        const what = (el.textContent ?? '').trim().slice(0, 32);
        rows.push(`  ${what.padEnd(32)} ${text.token} on ${describeLayers(ground)}: ${ratio(r)}`);
        if (r < MIN) failing.push(`${what} ${ratio(r)}`);
      }
      control.removeAttribute(PRESSED);
    }
    console.log(`${_name}, pressed, ${scheme}:\n${rows.join('\n')}`);
    expect(filled).toBeGreaterThan(0);
    expect(rows.length).toBeGreaterThan(0);
    expect(failing).toEqual([]);
  });
});
