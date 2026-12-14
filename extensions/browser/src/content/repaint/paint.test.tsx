/**
 * Repaint on revisit (FR-21) as the content script runs it: resolved
 * anchors painted through the CSS Custom Highlight API under neutral names,
 * one colour per stance from the theme tokens (ADR-092 rule 15); unresolved
 * ones reported, never painted; a read-only hover card in a closed shadow
 * root.
 */
import { act, within } from '@testing-library/react';
import { installDomShims } from '../../ui/testing/dom';
import { STANCES } from '../../ui/stance';
import type { PaintHighlight, PaintRequest } from './request';
import { formatDay, highlightCss, stanceColors, startRepaint, type RepaintController } from './paint';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

installDomShims();

const TOKENS = readFileSync(join(__dirname, '../../ui/tokens.css'), 'utf8');
const COLORS = stanceColors(TOKENS);

/** FR-16 colours, as the theme tokens carry them. */
const FR16 = {
  agree: '#2e9e5b',
  'lean-agree': '#1e9aa0',
  neutral: '#3b6fd8',
  'lean-disagree': '#7e52c8',
  disagree: '#d64545',
};

function hl(id: string, exact: string, over: Partial<PaintHighlight> = {}): PaintHighlight {
  return { id, anchor: { exact, prefix: '', suffix: '' }, stance: 'neutral', note: '', capturedAt: '2026-11-03T09:01:00Z', ...over };
}

const request = (highlights: PaintHighlight[]): PaintRequest => ({ url: 'https://example.com/a', highlights });

function world({ supported = true, trusted = true } = {}) {
  document.body.innerHTML = '<p id="p">alpha beta gamma delta</p>';
  const text = document.getElementById('p')!.firstChild as Text;
  const registry = new Map<string, { ranges: Range[] }>();
  let shadow: ShadowRoot | null = null;
  const attach = Element.prototype.attachShadow;
  const spy = jest.spyOn(Element.prototype, 'attachShadow').mockImplementation(function (this: Element, init) {
    shadow = attach.call(this, init);
    return shadow;
  });
  const painter: RepaintController = startRepaint({
    css: '',
    colors: COLORS,
    highlights: supported ? registry : null,
    makeHighlight: (ranges) => ({ ranges }),
    // The caret under the pointer: x is the character offset in the paragraph.
    pointAt: (x) => ({ node: text, offset: x }),
    rectsOf: () => [{ top: 0, left: 0, width: 1000, height: 20 }],
    isTrusted: () => trusted,
    formatDate: (iso) => iso.slice(5, 10),
  });
  const painted = () =>
    [...registry.entries()].map(([name, h]) => ({ name, texts: h.ranges.map((r) => r.toString()) }));
  const sheet = () => Array.from(document.querySelectorAll('style'), (s) => s.textContent ?? '').join('\n');
  return { painter, registry, painted, sheet, spy, root: () => shadow as unknown as HTMLElement };
}

async function hover(x: number) {
  await act(async () => {
    document.dispatchEvent(new MouseEvent('mousemove', { clientX: x, clientY: 5, bubbles: true }));
  });
}

let w: ReturnType<typeof world>;
afterEach(() => {
  w?.painter.stop();
  w?.spy.mockRestore();
  document.documentElement.querySelectorAll(':scope > div').forEach((d) => d.remove());
});

describe('stance colours from the theme', () => {
  it('reads the FR-16 colours from the tokens, and a gray for no stance, light and dark', () => {
    expect(COLORS.light).toMatchObject(FR16);
    expect(COLORS.light.none).toMatch(/^#[0-9a-f]{6}$/i);
    // The dark scheme overrides only the gray of no stance.
    expect(Object.keys(COLORS.dark)).toEqual(['none']);
    expect(COLORS.dark.none).not.toBe(COLORS.light.none);
  });

  it('reads the tokens as a production build minifies them too', () => {
    const min =
      ':root,:host{--stance-agree:#2e9e5b;--stance-lean-agree:#1e9aa0;--stance-neutral:#3b6fd8;--stance-lean-disagree:#7e52c8;--stance-disagree:#d64545;--stance-none:#9ca3af}' +
      '@media (prefers-color-scheme:dark){:root,:host{--background:#111620;--stance-none:#6b7280}}';
    expect(stanceColors(min)).toEqual({ light: { ...FR16, none: '#9ca3af' }, dark: { none: '#6b7280' } });
  });

  it('follows the dark scheme where the tokens do', () => {
    const css = highlightCss({ agree: 'n1', none: 'n2' }, COLORS);
    expect(css).toContain(
      `@media (prefers-color-scheme: dark){::highlight(n2){background-color:color-mix(in srgb, ${COLORS.dark.none} 40%, transparent)}}`,
    );
    expect(css).not.toContain(`::highlight(n1){background-color:color-mix(in srgb, ${FR16.agree} 40%, transparent)}}`);
  });

  it('styles each neutral name with its stance colour, translucent, text colour untouched', () => {
    const css = highlightCss({ agree: 'n1', none: 'n2' }, COLORS);
    expect(css).toContain(`::highlight(n1){background-color:color-mix(in srgb, ${FR16.agree} 40%, transparent)}`);
    expect(css).toContain(`::highlight(n2){background-color:color-mix(in srgb, ${COLORS.light.none} 40%, transparent)}`);
    expect(css).not.toMatch(/(^|[^-])color:/);
  });
});

describe('painting', () => {
  it('paints each resolved anchor in its stance colour, under names that do not tell the stance', () => {
    w = world();
    const res = w.painter.paint(
      request([hl('a', 'alpha', { stance: 'agree' }), hl('b', 'gamma', { stance: 'lean-disagree' }), hl('c', 'delta', { stance: null })]),
    );
    expect(res).toEqual({ painted: ['a', 'b', 'c'], missing: [] });
    const byText = Object.fromEntries(w.painted().flatMap((p) => p.texts.map((t) => [t, p.name])));
    expect(Object.keys(byText).sort()).toEqual(['alpha', 'delta', 'gamma']);
    for (const name of Object.values(byText)) {
      expect(name).not.toMatch(/agree|neutral|disagree|stance|none|ctxt/i);
    }
    const sheet = w.sheet();
    expect(sheet).toContain(`::highlight(${byText.alpha}){background-color:color-mix(in srgb, ${FR16.agree} 40%`);
    expect(sheet).toContain(`::highlight(${byText.gamma}){background-color:color-mix(in srgb, ${FR16['lean-disagree']} 40%`);
    expect(sheet).toContain(`::highlight(${byText.delta}){background-color:color-mix(in srgb, ${COLORS.light.none} 40%`);
  });

  it('highlights of one stance share one name; five stances and none get six different names', () => {
    w = world();
    document.body.innerHTML = `<p>${[...STANCES, 'none'].map((_, i) => `w${i} x${i}`).join(' ')}</p>`;
    w.painter.paint(
      request([
        ...STANCES.map((s, i) => hl(`s${i}`, `w${i}`, { stance: s })),
        hl('n', 'w5', { stance: null }),
        hl('again', 'x0', { stance: 'agree' }),
      ]),
    );
    const entries = w.painted();
    expect(entries).toHaveLength(6);
    expect(new Set(entries.map((e) => e.name)).size).toBe(6);
    expect(entries.find((e) => e.texts.includes('w0'))!.texts.sort()).toEqual(['w0', 'x0']);
  });

  it('reports an anchor it cannot find and paints nothing for it', () => {
    w = world();
    const res = w.painter.paint(request([hl('a', 'alpha'), hl('gone', 'not on this page')]));
    expect(res).toEqual({ painted: ['a'], missing: ['gone'] });
    expect(w.painted().flatMap((p) => p.texts)).toEqual(['alpha']);
  });

  it('a new paint replaces the old one; unpaint removes highlights and the stylesheet', () => {
    w = world();
    w.painter.paint(request([hl('a', 'alpha', { stance: 'agree' })]));
    w.painter.paint(request([hl('b', 'beta', { stance: 'agree' })]));
    expect(w.painted().flatMap((p) => p.texts)).toEqual(['beta']);
    expect(w.registry.size).toBe(1);
    w.painter.unpaint();
    expect(w.registry.size).toBe(0);
    expect(w.sheet()).toBe('');
  });

  it('leaves the page DOM alone: no stance or note in page-readable markup', () => {
    w = world();
    w.painter.paint(request([hl('a', 'alpha', { stance: 'lean-agree', note: 'my private note' })]));
    const markup = document.documentElement.outerHTML;
    expect(markup).toContain('<p id="p">alpha beta gamma delta</p>');
    expect(markup).not.toMatch(/my private note|lean-agree|data-stance/);
  });

  it('without the Highlight API it paints nothing and says so', () => {
    w = world({ supported: false });
    expect(() => w.painter.paint(request([hl('a', 'alpha')]))).toThrow(/not supported/i);
    expect(w.sheet()).toBe('');
  });
});

describe('the hover card', () => {
  const card = (root: HTMLElement | null) => (root ? within(root).queryByRole('tooltip') : null);

  it('shows stance, note, date and previous stance, read only, in a closed shadow root', async () => {
    w = world();
    w.painter.paint(
      request([
        hl('b', 'beta', {
          stance: 'lean-disagree',
          note: 'contradicts the design doc',
          previous: { stance: 'lean-agree', at: '2026-11-03T10:00:00Z' },
          capturedAt: '2026-11-01T09:00:00Z',
        }),
      ]),
    );
    await hover(7);
    const c = card(w.root())!;
    expect(c).toBeTruthy();
    expect(c.textContent).toContain('Lean disagree');
    expect(c.textContent).toContain('contradicts the design doc');
    expect(c.textContent).toContain('Captured 11-01');
    expect(c.textContent).toContain('Was lean agree on 11-03');
    expect((w.root().getRootNode() as ShadowRoot).host.shadowRoot).toBeNull();
    // Read only: nothing to press, nothing to type into.
    expect(within(c).queryAllByRole('radio')).toEqual([]);
    expect(within(c).queryAllByRole('button')).toEqual([]);
    expect(c.querySelector('input, textarea')).toBeNull();
  });

  it('a viewer’s highlight shows no stance and no note', async () => {
    w = world();
    w.painter.paint(request([hl('b', 'beta', { stance: null, note: '' })]));
    await hover(7);
    const c = card(w.root())!;
    expect(c.textContent).toContain('No stance');
    expect(c.textContent).not.toMatch(/Was /);
  });

  it('goes when the pointer leaves the highlight, or on Escape', async () => {
    w = world();
    w.painter.paint(request([hl('b', 'beta')]));
    await hover(7);
    expect(card(w.root())).toBeTruthy();
    await hover(1);
    expect(card(w.root())).toBeNull();
    await hover(7);
    await act(async () => {
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    });
    expect(card(w.root())).toBeNull();
  });

  it('a pointer move the browser did not see from the user opens nothing', async () => {
    w = world({ trusted: false });
    w.painter.paint(request([hl('b', 'beta')]));
    await hover(7);
    expect(card(w.root())).toBeNull();
  });

  it('unpaint closes it and hovering finds nothing after', async () => {
    w = world();
    w.painter.paint(request([hl('b', 'beta')]));
    await hover(7);
    await act(async () => w.painter.unpaint());
    expect(card(w.root())).toBeNull();
    await hover(7);
    expect(card(w.root())).toBeNull();
  });
});

describe('formatDay', () => {
  it('writes a day as the spec does ("Nov 3"), with the year when it is not this year', () => {
    const now = new Date('2026-12-13T12:00:00Z');
    expect(formatDay('2026-11-03T09:01:00Z', 'en-US', now)).toBe('Nov 3');
    expect(formatDay('2025-11-03T09:01:00Z', 'en-US', now)).toBe('Nov 3, 2025');
    expect(formatDay('not a date', 'en-US', now)).toBe('');
  });
});
