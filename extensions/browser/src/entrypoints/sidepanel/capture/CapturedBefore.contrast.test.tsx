/**
 * Secondary text on the Captured before details panel (the raised fill),
 * in the light and the dark theme. Light, the design's value reads 6:1 on
 * the white panel, so the panel draws it as drawn. Dark, the design's value
 * falls under 4.5:1 on the raised fill, so the panel draws the stronger
 * secondary value. Built with the real Tailwind compiler from the classes
 * the panel renders.
 */
import { fireEvent, render, screen, within } from '@testing-library/react';
import { DataProvider } from '../../../data/provider';
import { fakeSource, object } from '../../../data/testing/fake-source';
import { createMemoryHistory } from '../../../routes/history';
import { RouteRoot } from '../../../routes/RouteRoot';
import { classesIn, installDomShims } from '../../../ui/testing/dom';
import { composite, contrast, describeLayers, groundLayers, ratio, rgb, textPaint } from '../../../ui/testing/contrast';
import { buildCss, schemeRules, schemeVars } from '../../../ui/testing/tailwind';
import { CapturedBefore } from './CapturedBefore';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, '../../../ui/tokens.css'), 'utf8');
const MIN = 4.5;
/** What the panel's secondary text paints, per theme. */
const EXPECTED = { light: '#5b6470', dark: '#a4aebb' } as const;

const NOW = Date.parse('2026-12-18T12:00:00Z');
const WHEN = new Date(NOW - 9 * 30 * 86_400_000 - 86_400_000).toISOString();
const PAGE = object('p1', { summaries: ['Field notes on slow reading'], created_at: WHEN, mentions: ['ctxt://entity/topic.slow-reading'] });

async function openPanel(): Promise<HTMLElement> {
  const source = fakeSource({
    objects: [PAGE],
    pageCaptures: {
      items: [{ id: 'h1', quote: 'Reading slowly is a habit', stance: null, note: '', own: true, capturedAt: WHEN }],
      missing: [],
      overLimit: 0,
      moreOnServer: false,
    },
    pageRelated: { p1: { items: [object('r1', { summaries: ['Writing in the margins'], created_at: WHEN })] } },
  });
  render(
    <DataProvider source={source}>
      <RouteRoot history={createMemoryHistory('/')} home={<CapturedBefore object={PAGE} total={1} keyed now={NOW} />} />
    </DataProvider>,
  );
  const banner = screen.getByRole('region', { name: 'Captured before' });
  fireEvent.click(within(banner).getByRole('button', { name: 'Details' }));
  await within(banner).findByText('Reading slowly is a habit');
  await within(banner).findByRole('list', { name: 'Related' });
  return within(banner).getByRole('heading', { name: 'Captures from this page' }).parentElement!;
}

/** Every element in `root` that draws its own text. */
function texts(root: Element): Element[] {
  const own = (el: Element) => !el.closest('[aria-hidden="true"], .sr-only, svg') && (el.textContent ?? '').trim() !== '' &&
    Array.from(el.childNodes).some((c) => c.nodeType === 3 && (c.textContent ?? '').trim() !== '');
  return Array.from(root.querySelectorAll('*')).filter(own);
}

describe.each(['light', 'dark'] as const)('secondary text on the details panel, %s theme', (scheme) => {
  it(`headings and dates paint ${EXPECTED[scheme]}, each >= 4.5:1 on the panel`, async () => {
    const panel = await openPanel();
    const vars = schemeVars(TOKENS, scheme);
    const css = schemeRules(await buildCss(classesIn(panel)), scheme);
    const rows: string[] = [];
    const secondary: string[] = [];
    const failing: string[] = [];
    for (const el of texts(panel)) {
      const text = textPaint(el, panel, css, '--foreground');
      const value = vars.get(text.token)!.toLowerCase();
      if (value === vars.get('--foreground')!.toLowerCase()) continue;
      const ground = groundLayers(el, panel, css, '--raised');
      const r = contrast(rgb(value), composite(ground, vars));
      const what = Array.from(el.childNodes).filter((c) => c.nodeType === 3).map((c) => c.textContent).join('').trim().slice(0, 32);
      rows.push(`  ${what.padEnd(32)} ${text.token} ${value} on ${describeLayers(ground)}: ${ratio(r)}`);
      secondary.push(`${what}: ${value}`);
      if (r < MIN) failing.push(`${what} ${ratio(r)}`);
    }
    console.log(`details panel, ${scheme}:\n${rows.join('\n')}`);
    // Three headings, the page capture's date, the selection's date, the related date.
    expect(secondary).toHaveLength(6);
    expect(secondary.filter((s) => !s.endsWith(EXPECTED[scheme]))).toEqual([]);
    expect(failing).toEqual([]);
  });
});
