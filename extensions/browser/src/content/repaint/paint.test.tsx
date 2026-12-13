/**
 * Repaint on revisit (FR-21) as the content script runs it: resolved
 * anchors drawn as boxes in their stance colour inside a closed shadow
 * root, so no stance reaches anything the page can read (ADR-092 rule 15);
 * unresolved ones reported, never painted; a read-only hover card in the
 * same root.
 */
import { act, within } from '@testing-library/react';
import { installDomShims } from '../../ui/testing/dom';
import { STANCES, STANCE_FILL } from '../../ui/stance';
import type { Box } from '../card/place';
import type { PaintHighlight, PaintRequest } from './request';
import { formatDay, startRepaint, type RepaintController } from './paint';

installDomShims();

function hl(id: string, exact: string, over: Partial<PaintHighlight> = {}): PaintHighlight {
  return { id, anchor: { exact, prefix: '', suffix: '' }, stance: 'neutral', note: '', capturedAt: '2026-11-03T09:01:00Z', ...over };
}

const request = (highlights: PaintHighlight[]): PaintRequest => ({ url: 'https://example.com/a', highlights });

type Glob = { CSS?: unknown; Highlight?: unknown };

function world({ trusted = true, html = '<p id="p">alpha beta gamma delta</p>' } = {}) {
  document.body.innerHTML = html;
  const text = document.body.querySelector('p')!.firstChild as Text;
  let shadow: ShadowRoot | null = null;
  const attach = Element.prototype.attachShadow;
  const spy = jest.spyOn(Element.prototype, 'attachShadow').mockImplementation(function (this: Element, init) {
    shadow = attach.call(this, init);
    return shadow;
  });
  // A document Highlight API, so any use of it would show.
  const g = globalThis as Glob;
  const registry = new Map<string, unknown>();
  g.CSS = { highlights: registry };
  g.Highlight = class {
    constructor(..._ranges: Range[]) {}
  };
  // Line boxes per highlight text, in viewport coordinates; tests move them.
  const rects = new Map<string, Box[]>();
  const queued: (() => void)[] = [];
  const painter: RepaintController = startRepaint({
    css: '',
    // The caret under the pointer: x is the character offset in the paragraph.
    pointAt: (x) => ({ node: text, offset: x }),
    rectsOf: (range) => rects.get(range.toString()) ?? [{ top: 0, left: 0, width: 1000, height: 20 }],
    isTrusted: () => trusted,
    formatDate: (iso) => iso.slice(5, 10),
    schedule: (fn) => void queued.push(fn),
  });
  const flush = () =>
    act(() => {
      for (const fn of queued.splice(0)) fn();
    });
  const boxes = () =>
    Array.from(shadow?.querySelectorAll<HTMLElement>('[data-layer] > div') ?? [], (b) => ({
      fill: b.className.split(' ').find((c) => c.startsWith('bg-stance-')),
      cls: b.className,
      top: b.style.top,
      left: b.style.left,
      width: b.style.width,
      height: b.style.height,
    }));
  const page = () => ({
    markup: document.documentElement.outerHTML,
    styles: Array.from(document.querySelectorAll('style, link'), (s) => s.outerHTML),
    sheets: document.styleSheets.length,
    adopted: (document as Document & { adoptedStyleSheets?: unknown[] }).adoptedStyleSheets?.length ?? 0,
    highlights: [...registry.keys()].sort(),
  });
  const paint = (req: PaintRequest) => {
    let res!: ReturnType<RepaintController['paint']>;
    act(() => {
      res = painter.paint(req);
    });
    return res;
  };
  return { painter, paint, rects, flush, boxes, page, registry, spy, root: () => shadow as unknown as HTMLElement, hasRoot: () => shadow !== null };
}

async function hover(x: number) {
  await act(async () => {
    document.dispatchEvent(new MouseEvent('mousemove', { clientX: x, clientY: 5, bubbles: true }));
  });
}

let w: ReturnType<typeof world>;
afterEach(() => {
  act(() => w?.painter.stop());
  w?.spy.mockRestore();
  document.documentElement.querySelectorAll(':scope > div').forEach((d) => d.remove());
  delete (globalThis as Glob).CSS;
  delete (globalThis as Glob).Highlight;
  window.scrollX = 0;
  window.scrollY = 0;
});

const SLOTS = [...STANCES, null] as const;

describe('nothing in the page tells the stance', () => {
  it('the document is the same for all five stances and none: markup, styles, highlight names', () => {
    const seen = SLOTS.map((stance) => {
      act(() => w?.painter.stop());
      w?.spy.mockRestore();
      document.documentElement.querySelectorAll(':scope > div').forEach((d) => d.remove());
      w = world();
      expect(w.paint(request([hl('a', 'beta', { stance, note: 'my private note' })]))).toEqual({ painted: ['a'], missing: [] });
      return w.page();
    });
    // Something was drawn (a host for the closed root), and it is identical for every stance.
    expect(seen[0].markup).not.toBe('<html><head></head><body><p id="p">alpha beta gamma delta</p></body></html>');
    for (const s of seen) expect(s).toEqual(seen[0]);
    expect(seen[0].highlights).toEqual([]);
    expect(seen[0].styles).toEqual([]);
    expect(seen[0].markup).not.toMatch(/my private note|agree|neutral|stance|highlight/i);
  });

  it('the page DOM is left alone', () => {
    w = world();
    w.paint(request([hl('a', 'alpha', { stance: 'lean-agree', note: 'my private note' })]));
    expect(document.body.innerHTML).toBe('<p id="p">alpha beta gamma delta</p>');
  });
});

describe('painting', () => {
  it('draws each resolved anchor in its stance colour inside the closed root, translucent, taking no pointer', () => {
    w = world({ html: `<p>${SLOTS.map((_, i) => `w${i}`).join(' ')}</p>` });
    SLOTS.forEach((_, i) => w.rects.set(`w${i}`, [{ top: 10 * i, left: 5, width: 30, height: 12 }]));
    const res = w.paint(request(SLOTS.map((stance, i) => hl(`s${i}`, `w${i}`, { stance }))));
    expect(res.missing).toEqual([]);
    const boxes = w.boxes();
    expect(boxes.map((b) => b.fill)).toEqual(SLOTS.map((s) => STANCE_FILL[s ?? 'none']));
    expect(boxes.map((b) => b.top)).toEqual(SLOTS.map((_, i) => `${10 * i}px`));
    for (const b of boxes) expect(b.cls).toMatch(/\babsolute\b.*\bopacity-40\b|\bopacity-40\b.*\babsolute\b/);
    expect(w.root().querySelector('[data-layer]')!.className).toContain('pointer-events-none');
    expect((w.root().getRootNode() as ShadowRoot).host.shadowRoot).toBeNull();
  });

  it('one box per line box, placed in page coordinates', () => {
    w = world();
    window.scrollX = 3;
    window.scrollY = 200;
    w.rects.set('beta gamma', [
      { top: 10, left: 50, width: 40, height: 18 },
      { top: 30, left: 0, width: 25, height: 18 },
    ]);
    w.paint(request([hl('a', 'beta gamma', { stance: 'agree' })]));
    expect(w.boxes().map(({ top, left, width, height }) => [top, left, width, height])).toEqual([
      ['210px', '53px', '40px', '18px'],
      ['230px', '3px', '25px', '18px'],
    ]);
  });

  it('follows the text on scroll, resize and page changes, once per frame', async () => {
    w = world();
    w.rects.set('beta', [{ top: 10, left: 0, width: 30, height: 18 }]);
    w.paint(request([hl('a', 'beta', { stance: 'agree' })]));
    expect(w.boxes()[0].top).toBe('10px');

    // An inner scroller moved the text: the scroll event is caught on its way down.
    w.rects.set('beta', [{ top: -40, left: 0, width: 30, height: 18 }]);
    const inner = document.getElementById('p')!;
    inner.dispatchEvent(new Event('scroll'));
    inner.dispatchEvent(new Event('scroll'));
    expect(w.boxes()[0].top).toBe('10px');
    w.flush();
    expect(w.boxes()[0].top).toBe('-40px');

    w.rects.set('beta', [{ top: 70, left: 0, width: 30, height: 18 }]);
    window.dispatchEvent(new Event('resize'));
    w.flush();
    expect(w.boxes()[0].top).toBe('70px');

    w.rects.set('beta', [{ top: 90, left: 0, width: 30, height: 18 }]);
    await act(async () => {
      document.body.prepend(document.createElement('div'));
    });
    w.flush();
    expect(w.boxes()[0].top).toBe('90px');
  });

  it('reports an anchor it cannot find and draws nothing for it', () => {
    w = world();
    const res = w.paint(request([hl('a', 'alpha'), hl('gone', 'not on this page')]));
    expect(res).toEqual({ painted: ['a'], missing: ['gone'] });
    expect(w.boxes()).toHaveLength(1);
  });

  it('nothing resolved: nothing added to the page', () => {
    w = world();
    w.paint(request([hl('gone', 'not on this page')]));
    expect(w.hasRoot()).toBe(false);
    expect(document.documentElement.querySelectorAll(':scope > div')).toHaveLength(0);
  });

  it('a new paint replaces the old one; unpaint removes the layer and stops following', () => {
    w = world();
    w.paint(request([hl('a', 'alpha', { stance: 'agree' })]));
    w.paint(request([hl('b', 'beta', { stance: 'disagree' }), hl('c', 'gamma', { stance: 'disagree' })]));
    expect(w.boxes()).toHaveLength(2);
    act(() => w.painter.unpaint());
    expect(document.documentElement.querySelectorAll(':scope > div')).toHaveLength(0);
    window.dispatchEvent(new Event('resize'));
    expect(() => w.flush()).not.toThrow();
    expect(document.documentElement.querySelectorAll(':scope > div')).toHaveLength(0);
  });
});

describe('the hover card', () => {
  const card = (root: HTMLElement | null) => (root ? within(root).queryByRole('tooltip') : null);

  it('shows stance, note, date and previous stance, read only, in a closed shadow root', async () => {
    w = world();
    w.paint(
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
    w.paint(request([hl('b', 'beta', { stance: null, note: '' })]));
    await hover(7);
    const c = card(w.root())!;
    expect(c.textContent).toContain('No stance');
    expect(c.textContent).not.toMatch(/Was /);
  });

  it('goes when the pointer leaves the highlight, or on Escape', async () => {
    w = world();
    w.paint(request([hl('b', 'beta')]));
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
    w.paint(request([hl('b', 'beta')]));
    await hover(7);
    expect(card(w.root())).toBeNull();
  });

  it('unpaint closes it and hovering finds nothing after', async () => {
    w = world();
    w.paint(request([hl('b', 'beta')]));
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
