/**
 * The Page tab's banners where the capture form draws them (on its card),
 * in the light and the dark theme: every text, link and button meets 4.5:1
 * against what is painted behind it (Captured before, closed and with
 * Details open; Page lookups are off, with Why? open). Built with the real
 * Tailwind compiler, cascade at rest; values read from tokens.css, each
 * result logged with its measured ratio. Hover and focus are transient:
 * not measured.
 */
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { DataProvider } from '../../../data/provider';
import { fakeSource, object } from '../../../data/testing/fake-source';
import { createMemoryHistory } from '../../../routes/history';
import { RouteRoot } from '../../../routes/RouteRoot';
import { Card, CardContent } from '../../../ui/primitives/card';
import { classesIn, installDomShims } from '../../../ui/testing/dom';
import { composite, contrast, describeLayers, groundLayers, ratio, rgb, textPaint } from '../../../ui/testing/contrast';
import { buildCss, schemeRules, schemeVars } from '../../../ui/testing/tailwind';
import { CapturedBefore } from './CapturedBefore';
import { LookupsOff } from './LookupsOff';

installDomShims();

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, '../../../ui/tokens.css'), 'utf8');
const SCHEMES = ['light', 'dark'] as const;
type Scheme = (typeof SCHEMES)[number];
const MIN = 4.5;

const NOW = Date.parse('2026-12-18T12:00:00Z');
const PAGE = object('p1', {
  summaries: ['Field notes on slow reading'],
  created_at: '2026-03-01T09:00:00Z',
  mentions: ['ctxt://entity/person.mara'],
});

/** Every element of `root` that draws its own text: a leaf with text, or a control. */
function texts(root: Element): Element[] {
  return Array.from(root.querySelectorAll('*')).filter(
    (el) =>
      !el.closest('[aria-hidden="true"], .sr-only, svg') &&
      (el.matches('button, a') || (el.children.length === 0 && (el.textContent ?? '').trim() !== '')),
  );
}

async function measure(container: HTMLElement, scheme: Scheme): Promise<Array<{ what: string; ratio: number; table: string }>> {
  const vars = schemeVars(TOKENS, scheme);
  const css = schemeRules(await buildCss(classesIn(container)), scheme);
  const root = container.firstElementChild!;
  return texts(root).map((el) => {
    const text = textPaint(el, root, css, '--foreground');
    const ground = groundLayers(el, root, css, '--background');
    const r = contrast(rgb(vars.get(text.token)!), composite(ground, vars));
    const what = (el.textContent ?? '').trim().slice(0, 40);
    return { what, ratio: r, table: `  ${what.padEnd(40)} ${text.token} on ${describeLayers(ground)}: ${ratio(r)}` };
  });
}

function onCard(children: React.ReactNode) {
  return render(
    <Card>
      <CardContent>{children}</CardContent>
    </Card>,
  );
}

describe.each(SCHEMES)('Page tab banners on the form card, %s theme', (scheme) => {
  it('Captured before, closed and with Details open: every text >= 4.5:1', async () => {
    const source = fakeSource({
      objects: [PAGE],
      uiLink: 'http://localhost:8080/ui/',
      pageRelated: { p1: { items: [object('r1', { summaries: ['Reading is a habit'] })] } },
      pageCaptures: {
        items: [{ id: 'h1', quote: 'Reading slowly is a habit', stance: null, note: '', own: true, capturedAt: '2026-03-01T09:00:00Z' }],
        missing: [],
        overLimit: 0,
        moreOnServer: false,
      },
    });
    const { container } = onCard(
      <DataProvider source={source}>
        <RouteRoot history={createMemoryHistory('/')} home={<CapturedBefore object={PAGE} total={1} keyed now={NOW} />} />
      </DataProvider>,
    );
    const banner = screen.getByRole('region', { name: 'Captured before' });
    fireEvent.click(within(banner).getByRole('button', { name: 'Details' }));
    await within(banner).findByRole('link', { name: /^Open in ctxt/ });
    await waitFor(() => expect(within(banner).getByRole('list', { name: 'Related' })).toBeTruthy());
    const rows = await measure(container, scheme);
    console.log(`Captured before, ${scheme}:\n${rows.map((r) => r.table).join('\n')}`);
    expect(rows.length).toBeGreaterThan(8);
    expect(rows.filter((r) => r.ratio < MIN).map((r) => `${r.what} ${ratio(r.ratio)}`)).toEqual([]);
  });

  it('Page lookups are off, Why? open, with Open in settings: every text >= 4.5:1', async () => {
    const { container } = onCard(<LookupsOff capturedHere="just now" turnOn={async () => true} openSettings={() => undefined} />);
    fireEvent.click(screen.getByRole('button', { name: 'Why?' }));
    const rows = await measure(container, scheme);
    console.log(`Page lookups are off, ${scheme}:\n${rows.map((r) => r.table).join('\n')}`);
    expect(rows.length).toBeGreaterThan(4);
    expect(rows.filter((r) => r.ratio < MIN).map((r) => `${r.what} ${ratio(r.ratio)}`)).toEqual([]);
  });
});
