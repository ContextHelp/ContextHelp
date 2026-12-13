/**
 * The in-page capture card, as the content script mounts it: a selection
 * release opens it in a closed shadow root under the selection; it stages
 * through a fake page capture service and sends nothing itself.
 */
import { act, fireEvent, within } from '@testing-library/react';
import type { SelectionDraft } from '../../services/page-capture';
import { classesIn, installDomShims } from '../../ui/testing/dom';
import type { Stance } from '../../ui/stance';
import { startCard, type CardController } from './mount';
import { CARD_GAP, placeCard, type Box } from './place';

installDomShims();

const BOUNDS: Box = { top: 100, left: 40, width: 200, height: 20 };
const LINES: Box[] = [
  { top: 100, left: 40, width: 200, height: 10 },
  { top: 110, left: 40, width: 120, height: 10 },
];

function page() {
  document.title = 'A post';
  document.body.innerHTML =
    '<article><h2>Intro</h2><p id="p">Before the first quote and after it.</p><textarea id="t">typed text</textarea></article>';
}

function select(text = 'first quote') {
  const node = document.getElementById('p')!.firstChild!;
  const start = node.textContent!.indexOf(text);
  const range = document.createRange();
  range.setStart(node, start);
  range.setEnd(node, start + text.length);
  const sel = document.getSelection()!;
  sel.removeAllRanges();
  sel.addRange(range);
}

function world(initial: Stance | null = 'neutral') {
  const staged: SelectionDraft[] = [];
  const state = {
    stance: initial,
    refuse: undefined as Error | undefined,
    /** The worker refuses the page: defaults answer with the refusal. */
    refuseDefaults: undefined as Error | undefined,
    defaultsAsked: 0,
  };
  const service = {
    async stageSelection(d: SelectionDraft) {
      if (state.refuse) throw state.refuse;
      staged.push(d);
      return { captureId: `c${staged.length}` };
    },
    async defaults() {
      state.defaultsAsked++;
      if (state.refuseDefaults) throw state.refuseDefaults;
      return { stance: state.stance };
    },
  };
  let shadow: ShadowRoot | null = null;
  const attach = Element.prototype.attachShadow;
  const spy = jest.spyOn(Element.prototype, 'attachShadow').mockImplementation(function (this: Element, init) {
    shadow = attach.call(this, init);
    return shadow;
  });
  const card: CardController = startCard({
    service,
    css: '',
    rectsOf: () => ({ bounds: BOUNDS, rects: LINES }),
  });
  return {
    staged,
    state,
    card,
    spy,
    root: () => shadow as unknown as HTMLElement,
    host: () => (shadow ? (shadow as ShadowRoot).host : null),
  };
}

/** A mouse release, then the task the card reads the selection on. */
async function release(target: Element = document.getElementById('p')!) {
  await act(async () => {
    fireEvent.mouseUp(target);
    await new Promise((r) => setTimeout(r, 0));
  });
}

const radio = (root: HTMLElement, name: string) => within(root).getByRole('radio', { name });
const dialog = (root: HTMLElement) => within(root).getByRole('dialog', { name: 'Capture selection' });
const previews = (root: HTMLElement) => Array.from(root.querySelectorAll<HTMLElement>('[data-preview]'));

let w: ReturnType<typeof world>;
beforeEach(() => page());
afterEach(() => {
  w?.card.stop();
  w?.spy.mockRestore();
  document.getSelection()?.removeAllRanges();
  document.documentElement.querySelectorAll(':scope > div').forEach((d) => d.remove());
});

describe('opening', () => {
  it('appears on a selection release, in a closed shadow root', async () => {
    w = world();
    select();
    await release();
    const host = w.host()!;
    expect(host).not.toBeNull();
    expect(host.shadowRoot).toBeNull();
    expect(dialog(w.root())).toBeTruthy();
    expect(document.body.textContent).not.toContain('Stance');
  });

  it('a release with nothing selected opens nothing', async () => {
    w = world();
    await release();
    expect(w.host()).toBeNull();
  });

  it('open() for a gesture: false with nothing selected, and the worker is not asked', async () => {
    w = world();
    await expect(w.card.open()).resolves.toBe(false);
    expect(w.host()).toBeNull();
    expect(w.state.defaultsAsked).toBe(0);
  });

  it('open() for a gesture: true with a selection, the card under it', async () => {
    w = world();
    select();
    let opened = false;
    await act(async () => {
      opened = await w.card.open();
    });
    expect(opened).toBe(true);
    expect(dialog(w.root())).toBeTruthy();
  });

  it('asks the worker for its defaults once per card', async () => {
    w = world();
    select();
    await release();
    expect(w.state.defaultsAsked).toBe(1);
  });

  it('a page the worker refuses opens no card: its defaults answer with the refusal', async () => {
    w = world();
    w.state.refuseDefaults = Object.assign(new Error('Private windows are not captured.'), { name: 'CaptureRefused' });
    select();
    await release();
    expect(w.host()).toBeNull();
    await expect(w.card.open()).resolves.toBe(false);
    expect(w.host()).toBeNull();
  });

  it('a selection inside a text field is editing: no card', async () => {
    w = world();
    const t = document.getElementById('t') as HTMLTextAreaElement;
    const range = document.createRange();
    range.selectNodeContents(t);
    document.getSelection()!.addRange(range);
    await release(t);
    expect(w.host()).toBeNull();
  });

  it('opens after a keyboard selection too (Shift released)', async () => {
    w = world();
    select();
    await act(async () => {
      fireEvent.keyUp(document.body, { key: 'Shift' });
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(w.host()).not.toBeNull();
  });

  it('shows the options default, visible and picked before anything is captured', async () => {
    w = world('lean-agree');
    select();
    await release();
    expect(radio(w.root(), 'Lean agree').getAttribute('aria-checked')).toBe('true');
    for (const s of ['Agree', 'Neutral', 'Lean disagree', 'Disagree']) {
      expect(radio(w.root(), s).getAttribute('aria-checked')).toBe('false');
    }
  });

  it('focus starts on the picked stance', async () => {
    w = world('neutral');
    select();
    await release();
    expect((w.root().getRootNode() as unknown as ShadowRoot).activeElement ?? null).toBe(radio(w.root(), 'Neutral'));
  });

  it('draws its own tokened ground: page colours never sit under the swatches', async () => {
    w = world();
    select();
    await release();
    const ground = dialog(w.root()).querySelector('[data-slot="card"]')!;
    expect(classesIn(ground.parentElement!)).toEqual(expect.arrayContaining(['bg-card', 'text-card-foreground']));
  });

  it('puts neither stance nor note where the page can read them', async () => {
    w = world('disagree');
    select();
    await release();
    fireEvent.change(within(w.root()).getByLabelText('Note (optional)'), { target: { value: 'my secret note' } });
    const host = w.host()!;
    expect(host.getAttributeNames().filter((n) => n !== 'style')).toEqual([]);
    expect(document.documentElement.outerHTML).not.toMatch(/disagree|secret note|stance/i);
  });
});

describe('preview', () => {
  it('paints each line of the selection in the active stance colour, by token class', async () => {
    w = world('neutral');
    select();
    await release();
    const p = previews(w.root());
    expect(p).toHaveLength(2);
    for (const el of p) expect(el.className).toContain('bg-stance-neutral');
    expect(p[0].style.top).toBe('100px');
    expect(p[1].style.width).toBe('120px');
  });

  it('follows the picked stance', async () => {
    w = world('neutral');
    select();
    await release();
    fireEvent.click(radio(w.root(), 'Agree'));
    for (const el of previews(w.root())) {
      expect(el.className).toContain('bg-stance-agree');
      expect(el.className).not.toContain('bg-stance-neutral');
    }
  });

  it('gray while no stance is picked', async () => {
    w = world(null);
    select();
    await release();
    for (const el of previews(w.root())) expect(el.className).toContain('bg-stance-none');
  });

  it('never carries a colour literal', async () => {
    w = world('agree');
    select();
    await release();
    expect(w.root().innerHTML).not.toMatch(/#[0-9a-f]{3,8}\b|rgb\(/i);
  });
});

describe('capture', () => {
  it('Enter stages the expected payload via the service: no tab, no URL', async () => {
    w = world('neutral');
    select();
    await release();
    const note = within(w.root()).getByLabelText('Note (optional)');
    fireEvent.change(note, { target: { value: '  worth a reread  ' } });
    await act(async () => {
      fireEvent.keyDown(note, { key: 'Enter' });
    });
    expect(w.staged).toEqual([
      {
        selection: 'first quote',
        title: 'A post',
        // Range text, as the selection helper reads it (no break between blocks).
        anchor: { exact: 'first quote', prefix: 'IntroBefore the ', suffix: ' and after it.typed text' },
        hints: [],
        stance: 'neutral',
        note: 'worth a reread',
      },
    ]);
    expect(w.host()?.isConnected).toBe(false);
  });

  it('stages the stance as the typed value the user picked', async () => {
    w = world('neutral');
    select();
    await release();
    fireEvent.click(radio(w.root(), 'Lean disagree'));
    await act(async () => {
      fireEvent.click(within(w.root()).getByRole('button', { name: 'Capture' }));
    });
    expect(w.staged.map((d) => d.stance)).toEqual(['lean-disagree']);
    expect(w.staged[0]).not.toHaveProperty('note');
  });

  it('keys 1-5 pick on the picker; Enter there captures', async () => {
    w = world('neutral');
    select();
    await release();
    const group = within(w.root()).getByRole('radiogroup');
    fireEvent.keyDown(group, { key: '5' });
    await act(async () => {
      fireEvent.keyDown(radio(w.root(), 'Disagree'), { key: 'Enter' });
    });
    expect(w.staged.map((d) => d.stance)).toEqual(['disagree']);
  });

  it('no default and none picked: stance null', async () => {
    w = world(null);
    select();
    await release();
    await act(async () => {
      fireEvent.keyDown(dialog(w.root()), { key: 'Enter' });
    });
    expect(w.staged.map((d) => d.stance)).toEqual([null]);
  });

  it('Shift+Enter in the note is a new line, not a capture', async () => {
    w = world();
    select();
    await release();
    fireEvent.keyDown(within(w.root()).getByLabelText('Note (optional)'), { key: 'Enter', shiftKey: true });
    expect(w.staged).toEqual([]);
  });

  it('a changed default in options applies to the next card and its capture', async () => {
    w = world('neutral');
    select();
    await release();
    fireEvent.keyDown(dialog(w.root()), { key: 'Escape' });
    w.state.stance = 'agree';
    select();
    await release();
    expect(radio(w.root(), 'Agree').getAttribute('aria-checked')).toBe('true');
    await act(async () => {
      fireEvent.keyDown(dialog(w.root()), { key: 'Enter' });
    });
    expect(w.staged.map((d) => d.stance)).toEqual(['agree']);
  });

  it('a refusal stays in the card, as its fixed text; nothing staged', async () => {
    w = world();
    select();
    await release();
    w.state.refuse = Object.assign(new Error('Private windows are not captured.'), { name: 'CaptureRefused' });
    await act(async () => {
      fireEvent.keyDown(dialog(w.root()), { key: 'Enter' });
    });
    expect(within(w.root()).getByRole('alert').textContent).toBe('Private windows are not captured.');
    expect(w.staged).toEqual([]);
    expect(w.host()?.isConnected).toBe(true);
  });

  it('a full staging area stays in the card, as its fixed text', async () => {
    w = world();
    select();
    await release();
    w.state.refuse = Object.assign(
      new Error('500 captures are already waiting. Capture or discard some, then clip again.'),
      { name: 'StagingFull' },
    );
    await act(async () => {
      fireEvent.keyDown(dialog(w.root()), { key: 'Enter' });
    });
    expect(within(w.root()).getByRole('alert').textContent).toBe(
      '500 captures are already waiting. Capture or discard some, then clip again.',
    );
    expect(w.host()?.isConnected).toBe(true);
  });

  it('any other failure shows a fixed text, never the error', async () => {
    w = world();
    select();
    await release();
    w.state.refuse = new Error('Service not found: "capture.page" http://kb.test');
    await act(async () => {
      fireEvent.keyDown(dialog(w.root()), { key: 'Enter' });
    });
    expect(within(w.root()).getByRole('alert').textContent).toBe('Nothing was captured. Try again.');
  });
});

describe('cancel', () => {
  it('Esc removes the card and the preview', async () => {
    w = world();
    select();
    await release();
    const host = w.host()!;
    fireEvent.keyDown(within(w.root()).getByLabelText('Note (optional)'), { key: 'Escape' });
    expect(host.isConnected).toBe(false);
    expect(previews(w.root())).toEqual([]);
    expect(w.staged).toEqual([]);
  });

  it('Cancel does the same', async () => {
    w = world();
    select();
    await release();
    const host = w.host()!;
    fireEvent.click(within(w.root()).getByRole('button', { name: 'Cancel' }));
    expect(host.isConnected).toBe(false);
  });
});

describe('focus and the page', () => {
  it('Tab and Shift+Tab stay inside the card: the picker is the first stop, Capture the last', async () => {
    w = world('neutral');
    select();
    await release();
    const active = () => (w.root().getRootNode() as unknown as ShadowRoot).activeElement;
    const capture = within(w.root()).getByRole('button', { name: 'Capture' });
    capture.focus();
    fireEvent.keyDown(capture, { key: 'Tab' });
    expect(active()).toBe(radio(w.root(), 'Neutral'));
    fireEvent.keyDown(radio(w.root(), 'Neutral'), { key: 'Tab', shiftKey: true });
    expect(active()).toBe(capture);
    // Inside the card the browser moves focus as usual.
    const note = within(w.root()).getByLabelText('Note (optional)');
    expect(fireEvent.keyDown(note, { key: 'Tab' })).toBe(true);
  });

  it('with no stance picked, Tab from Capture enters the picker at its first swatch', async () => {
    w = world(null);
    select();
    await release();
    const capture = within(w.root()).getByRole('button', { name: 'Capture' });
    capture.focus();
    fireEvent.keyDown(capture, { key: 'Tab' });
    expect((w.root().getRootNode() as unknown as ShadowRoot).activeElement).toBe(radio(w.root(), 'Agree'));
  });

  it('Enter on the picked swatch captures and keeps the stance', async () => {
    w = world('agree');
    select();
    await release();
    await act(async () => {
      fireEvent.keyDown(radio(w.root(), 'Agree'), { key: 'Enter' });
    });
    expect(w.staged.map((d) => d.stance)).toEqual(['agree']);
  });

  it("keys and clicks inside the card never reach the page's handlers", async () => {
    w = world();
    select();
    await release();
    const seen: string[] = [];
    const listen = (e: Event) => seen.push(e.type);
    for (const t of ['keydown', 'keyup', 'mouseup', 'click']) document.addEventListener(t, listen);
    const note = within(w.root()).getByLabelText('Note (optional)');
    fireEvent.keyDown(note, { key: 'j' });
    fireEvent.keyUp(note, { key: 'j' });
    fireEvent.mouseUp(note);
    fireEvent.click(note);
    for (const t of ['keydown', 'keyup', 'mouseup', 'click']) document.removeEventListener(t, listen);
    expect(seen).toEqual([]);
  });

  it('a new selection release replaces the open card', async () => {
    w = world();
    select();
    await release();
    const first = w.host()!;
    select('after it');
    await release();
    expect(first.isConnected).toBe(false);
    expect(w.host()?.isConnected).toBe(true);
    await act(async () => {
      fireEvent.keyDown(dialog(w.root()), { key: 'Enter' });
    });
    expect(w.staged.map((d) => d.selection)).toEqual(['after it']);
  });

  it('stop() removes the card and stops listening', async () => {
    w = world();
    select();
    await release();
    const host = w.host()!;
    w.card.stop();
    expect(host.isConnected).toBe(false);
    select();
    await release();
    expect(w.host()).toBe(host);
  });
});

describe('placeCard: never over the selection', () => {
  const VIEW = { width: 1000, height: 800 };
  const CARD = { width: 384, height: 260 };
  const overlaps = (a: Box, b: Box) =>
    a.left < b.left + b.width && b.left < a.left + a.width && a.top < b.top + b.height && b.top < a.top + a.height;

  it('under the selection when it fits', () => {
    const at = placeCard(BOUNDS, CARD, VIEW);
    expect(at).toEqual({ top: 120 + CARD_GAP, left: 40, side: 'below' });
  });

  it('above it when it does not fit below', () => {
    const sel = { top: 700, left: 40, width: 200, height: 20 };
    const at = placeCard(sel, CARD, VIEW);
    expect(at).toEqual({ top: 700 - CARD_GAP - 260, left: 40, side: 'above' });
  });

  it('under it when it fits on neither side (the page scrolls)', () => {
    expect(placeCard({ top: 100, left: 0, width: 10, height: 600 }, CARD, VIEW).side).toBe('below');
  });

  it('kept inside the viewport sideways', () => {
    expect(placeCard({ ...BOUNDS, left: 900 }, CARD, VIEW).left).toBe(1000 - 384 - CARD_GAP);
    expect(placeCard({ ...BOUNDS, left: -50 }, CARD, VIEW).left).toBe(CARD_GAP);
  });

  it.each([
    [{ top: 100, left: 40, width: 200, height: 20 }],
    [{ top: 700, left: 800, width: 150, height: 40 }],
    [{ top: 0, left: 0, width: 1000, height: 790 }],
    [{ top: 400, left: 300, width: 300, height: 100 }],
  ])('never overlaps %o', (sel) => {
    const at = placeCard(sel, CARD, VIEW);
    expect(overlaps({ top: at.top, left: at.left, ...CARD }, sel)).toBe(false);
  });
});
