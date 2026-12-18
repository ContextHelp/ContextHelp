/**
 * The in-page capture card, as the content script mounts it: a selection
 * release opens it in a closed shadow root under the selection; it stages
 * through a fake page capture service and sends nothing itself.
 */
import { act, fireEvent, within } from '@testing-library/react';
import type { SelectionDefaults, SelectionDraft } from '../../services/page-capture';
import { MAX_ANCHOR_EXACT_BYTES, MAX_TITLE_CHARS } from '../../models/selection-draft';
import { classesIn, installDomShims } from '../../ui/testing/dom';
import type { Stance, StanceStyle } from '../../ui/stance';
import { CARD_ARM_MS, startCard, type CardController } from './mount';
import { CARD_GAP, placeCard, type Box } from './place';
import { stanceName } from '../../ui/testing/stance';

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

interface WorldOptions {
  /** `browser`: the real `isTrusted` check (jsdom events are untrusted); `test`: every event trusted. */
  trust?: 'browser' | 'test';
  /** What the worker answers for `owner`; `missing` answers without it. */
  owner?: boolean | 'missing';
  /** A clock the test sets; by default every reading is a second after the last, so cards are armed. */
  clock?: { t: number };
}

function world(initial: Stance | null = 'neutral', { trust = 'test', owner = true, clock }: WorldOptions = {}) {
  const staged: SelectionDraft[] = [];
  const state = {
    stance: initial,
    owner,
    refuse: undefined as Error | undefined,
    /** The worker refuses the page: defaults answer with the refusal. */
    refuseDefaults: undefined as Error | undefined,
    defaultsAsked: 0,
    /** What each defaults() call carried. */
    defaultsArgs: [] as unknown[],
    /** The stance style the worker answers; absent: the answer has none. */
    stanceStyle: undefined as string | undefined,
  };
  const service = {
    async stageSelection(d: SelectionDraft) {
      if (state.refuse) throw state.refuse;
      staged.push(d);
      return { captureId: `c${staged.length}` };
    },
    async defaults(...args: unknown[]) {
      state.defaultsAsked++;
      state.defaultsArgs.push(...args);
      if (state.refuseDefaults) throw state.refuseDefaults;
      const style = state.stanceStyle === undefined ? {} : { stanceStyle: state.stanceStyle as StanceStyle };
      // Answers without a field the worker would send play an older or odd worker.
      return (
        state.owner === 'missing' ? { stance: state.stance, ...style } : { stance: state.stance, owner: state.owner, ...style }
      ) as SelectionDefaults;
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
    ...(trust === 'test' ? { isTrusted: () => true } : {}),
    now: clock ? () => clock.t : (() => {
      let t = 0;
      return () => (t += 1000);
    })(),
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

/** The user reaches into the card (a press inside it), as a click or Tab into it does. */
async function touch(root: HTMLElement) {
  await act(async () => {
    fireEvent.pointerDown(dialog(root));
  });
}

/** Enter on `el`, after the user reached into the card. */
async function enter(root: HTMLElement, el: Element = dialog(root)) {
  await touch(root);
  await act(async () => {
    fireEvent.keyDown(el, { key: 'Enter' });
  });
}

const radio = (root: HTMLElement, label: string) => within(root).getByRole('radio', { name: stanceName(label) });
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

  it('opened by a gesture (command, menu), focus starts on the picked stance', async () => {
    w = world('neutral');
    select();
    await act(async () => {
      await w.card.open({ gesture: 'g-1' });
    });
    expect((w.root().getRootNode() as unknown as ShadowRoot).activeElement ?? null).toBe(radio(w.root(), 'Neutral'));
  });

  it('draws its own tokened ground: page colours never sit under the swatches', async () => {
    w = world();
    select();
    await release();
    const ground = dialog(w.root()).querySelector('[data-slot="card"]')!;
    expect(classesIn(ground.parentElement!)).toEqual(expect.arrayContaining(['bg-background', 'text-foreground']));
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

describe('stance style', () => {
  const style = (root: HTMLElement) => within(root).getByRole('radiogroup', { name: 'Stance' }).getAttribute('data-appearance');

  it('draws the stance picker in the style the worker answers', async () => {
    w = world();
    w.state.stanceStyle = 'face';
    select();
    await release();
    expect(style(w.root())).toBe('face');
  });

  it('face while the answer carries none', async () => {
    w = world();
    select();
    await release();
    expect(style(w.root())).toBe('face');
  });

  it('a style it does not know draws face', async () => {
    w = world();
    w.state.stanceStyle = 'sparkles';
    select();
    await release();
    expect(style(w.root())).toBe('face');
  });

  it('a style changed in options applies to the next card', async () => {
    w = world();
    w.state.stanceStyle = 'emoji';
    select();
    await release();
    expect(style(w.root())).toBe('emoji');
    fireEvent.keyDown(dialog(w.root()), { key: 'Escape' });
    w.state.stanceStyle = 'icon-label';
    select();
    await release();
    expect(style(w.root())).toBe('icon-label');
    expect(w.state.defaultsAsked).toBe(2);
  });
});

describe('a page cannot open or drive the card', () => {
  const active = () => document.activeElement;

  it('an untrusted mouse release opens no card, and the worker is not asked', async () => {
    w = world('neutral', { trust: 'browser' });
    select();
    await release();
    expect(w.host()).toBeNull();
    expect(w.state.defaultsAsked).toBe(0);
  });

  it('an untrusted Shift release opens no card', async () => {
    w = world('neutral', { trust: 'browser' });
    select();
    await act(async () => {
      fireEvent.keyUp(document.body, { key: 'Shift' });
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(w.host()).toBeNull();
    expect(w.state.defaultsAsked).toBe(0);
  });

  it('a card opened by a selection release does not take focus', async () => {
    w = world('neutral');
    const t = document.getElementById('t') as HTMLTextAreaElement;
    t.focus();
    select();
    await release();
    expect(w.host()).not.toBeNull();
    expect(active()).toBe(t);
    expect((w.root().getRootNode() as unknown as ShadowRoot).activeElement ?? null).toBeNull();
  });

  it('Enter before the user reaches into a release-opened card does nothing', async () => {
    w = world('neutral');
    select();
    await release();
    await act(async () => {
      fireEvent.keyDown(dialog(w.root()), { key: 'Enter' });
      fireEvent.keyDown(radio(w.root(), 'Neutral'), { key: 'Enter' });
    });
    expect(w.staged).toEqual([]);
    expect(w.host()?.isConnected).toBe(true);
  });

  it('once the user clicks into the card, Enter captures', async () => {
    w = world('neutral');
    select();
    await release();
    await enter(w.root());
    expect(w.staged.map((d) => d.selection)).toEqual(['first quote']);
  });

  it('once focus enters the card (Tab into it), Enter captures', async () => {
    w = world('neutral');
    select();
    await release();
    await act(async () => {
      radio(w.root(), 'Neutral').focus();
    });
    await act(async () => {
      fireEvent.keyDown(radio(w.root(), 'Neutral'), { key: 'Enter' });
    });
    expect(w.staged).toHaveLength(1);
  });

  it('a card the worker asked for (a gesture) captures on Enter at once: the gesture was the user', async () => {
    w = world('neutral');
    select();
    await act(async () => {
      await w.card.open({ gesture: 'g-1' });
    });
    await act(async () => {
      fireEvent.keyDown(radio(w.root(), 'Neutral'), { key: 'Enter' });
    });
    expect(w.staged).toHaveLength(1);
  });

  it(`a click on Capture within ${CARD_ARM_MS} ms of a release-opened card appearing does nothing`, async () => {
    const clock = { t: 0 };
    w = world('neutral', { clock });
    select();
    await release();
    const capture = within(w.root()).getByRole('button', { name: 'Capture' });
    // The second click of a double-click lands where the card just appeared.
    clock.t = CARD_ARM_MS - 1;
    await act(async () => {
      fireEvent.pointerDown(capture);
      fireEvent.click(capture);
    });
    expect(w.staged).toEqual([]);
    clock.t = CARD_ARM_MS;
    await act(async () => {
      fireEvent.click(capture);
    });
    expect(w.staged).toHaveLength(1);
  });

  it('Enter within the arming time does nothing either, even once the user reached in', async () => {
    const clock = { t: 0 };
    w = world('neutral', { clock });
    select();
    await release();
    clock.t = 100;
    await enter(w.root());
    expect(w.staged).toEqual([]);
  });

  it('a card the worker asked for (a gesture) is armed at once', async () => {
    const clock = { t: 0 };
    w = world('neutral', { clock });
    select();
    await act(async () => {
      await w.card.open({ gesture: 'g1' });
    });
    await act(async () => {
      fireEvent.click(within(w.root()).getByRole('button', { name: 'Capture' }));
    });
    expect(w.staged).toHaveLength(1);
  });

  it('a gesture card hands the gesture to the worker; a release card hands none', async () => {
    w = world();
    select();
    await act(async () => {
      await w.card.open({ gesture: 'g-7' });
    });
    select();
    await release();
    expect(w.state.defaultsArgs).toEqual([{ gesture: 'g-7' }, {}]);
  });

  it('a gesture the worker no longer holds (its fallback ran) opens no card', async () => {
    w = world();
    w.state.refuseDefaults = Object.assign(new Error('The selection was already clipped.'), { name: 'CardTooLate' });
    select();
    let opened = true;
    await act(async () => {
      opened = await w.card.open({ gesture: 'g-late' });
    });
    expect(opened).toBe(false);
    expect(w.host()).toBeNull();
  });
});

describe('what the card sends: no hints, bounded fields', () => {
  it('the draft carries no hints', async () => {
    w = world();
    select();
    await release();
    await enter(w.root());
    expect(w.staged[0]).not.toHaveProperty('hints');
  });

  it('a page title past the limit is clipped to it', async () => {
    w = world();
    document.title = 'T'.repeat(MAX_TITLE_CHARS + 50);
    select();
    await release();
    await enter(w.root());
    expect(Array.from(w.staged[0].title)).toHaveLength(MAX_TITLE_CHARS);
  });

  it('a quote past the anchor limit is staged without an anchor', async () => {
    w = world();
    const long = 'w'.repeat(MAX_ANCHOR_EXACT_BYTES + 1);
    document.getElementById('p')!.textContent = `Before ${long} after.`;
    select(long);
    await release();
    await enter(w.root());
    expect(w.staged[0].selection).toBe(long);
    expect(w.staged[0]).not.toHaveProperty('anchor');
  });

  it('a selection too large for the worker: its refusal stays in the card, as its fixed text', async () => {
    w = world();
    select();
    await release();
    w.state.refuse = Object.assign(new Error('This selection is too large to capture.'), { name: 'DraftTooLarge' });
    await enter(w.root());
    expect(within(w.root()).getByRole('alert').textContent).toBe('This selection is too large to capture.');
  });
});

describe('the note notice', () => {
  const OWNER = 'notes are private to you';
  const RESTRICTED = "the server owner can read your notes; people they share with cannot. you won't see it again";

  const notice = (root: HTMLElement) => {
    const note = within(root).getByLabelText('Note (optional)');
    const id = note.getAttribute('aria-describedby') ?? '';
    return root.querySelector(`[id="${id}"]`)?.textContent ?? null;
  };

  it('the owner reads that notes are private to them, next to the note', async () => {
    w = world('neutral', { owner: true });
    select();
    await release();
    expect(notice(w.root())).toBe(OWNER);
    expect(w.root().textContent).not.toContain(RESTRICTED);
  });

  it('anyone else reads the restricted wording', async () => {
    w = world('neutral', { owner: false });
    select();
    await release();
    expect(notice(w.root())).toBe(RESTRICTED);
    expect(w.root().textContent).not.toContain(OWNER);
  });

  it('an answer without owner (unknown) reads the restricted wording', async () => {
    w = world('neutral', { owner: 'missing' });
    select();
    await release();
    expect(notice(w.root())).toBe(RESTRICTED);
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
    await enter(w.root(), note);
    expect(w.staged).toEqual([
      {
        selection: 'first quote',
        title: 'A post',
        // Range text, as the selection helper reads it (no break between blocks).
        anchor: { exact: 'first quote', prefix: 'IntroBefore the ', suffix: ' and after it.typed text' },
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
    // Keys go to the focused stance: focus is on one, never on the group.
    fireEvent.keyDown(radio(w.root(), 'Neutral'), { key: '5' });
    await enter(w.root(), radio(w.root(), 'Disagree'));
    expect(w.staged.map((d) => d.stance)).toEqual(['disagree']);
  });

  it('Enter on a stance that is not the picked one captures the picked one', async () => {
    w = world('neutral');
    select();
    await release();
    await enter(w.root(), radio(w.root(), 'Agree'));
    expect(w.staged.map((d) => d.stance)).toEqual(['neutral']);
  });

  it('no default and none picked: stance null', async () => {
    w = world(null);
    select();
    await release();
    await enter(w.root());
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
    await enter(w.root());
    expect(w.staged.map((d) => d.stance)).toEqual(['agree']);
  });

  it('a refusal stays in the card, as its fixed text; nothing staged', async () => {
    w = world();
    select();
    await release();
    w.state.refuse = Object.assign(new Error('Private windows are not captured.'), { name: 'CaptureRefused' });
    await enter(w.root());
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
    await enter(w.root());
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
    await enter(w.root());
    expect(within(w.root()).getByRole('alert').textContent).toBe('Nothing was captured. Try again.');
  });
});

describe('cancel', () => {
  it('the header × (named Close) removes the card and the preview, nothing staged', async () => {
    w = world();
    select();
    await release();
    const host = w.host()!;
    fireEvent.click(within(w.root()).getByRole('button', { name: 'Close' }));
    expect(host.isConnected).toBe(false);
    expect(previews(w.root())).toEqual([]);
    expect(w.staged).toEqual([]);
  });

  it('Esc closes from any control: the stance, Close, Capture', async () => {
    for (const target of ['radio', 'Close', 'Capture'] as const) {
      w = world('neutral');
      select();
      await release();
      const host = w.host()!;
      const el =
        target === 'radio' ? radio(w.root(), 'Neutral') : within(w.root()).getByRole('button', { name: target });
      fireEvent.keyDown(el, { key: 'Escape' });
      expect(host.isConnected).toBe(false);
      expect(w.staged).toEqual([]);
      w.card.stop();
      w.spy.mockRestore();
    }
  });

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
  it('Tab and Shift+Tab stay inside the card: Close is the first stop, Capture the last', async () => {
    w = world('neutral');
    select();
    await release();
    const active = () => (w.root().getRootNode() as unknown as ShadowRoot).activeElement;
    const capture = within(w.root()).getByRole('button', { name: 'Capture' });
    const closer = within(w.root()).getByRole('button', { name: 'Close' });
    capture.focus();
    fireEvent.keyDown(capture, { key: 'Tab' });
    expect(active()).toBe(closer);
    fireEvent.keyDown(closer, { key: 'Tab', shiftKey: true });
    expect(active()).toBe(capture);
    // Inside the card the browser moves focus as usual: Close to the picker, the picker to the note.
    expect(fireEvent.keyDown(closer, { key: 'Tab' })).toBe(true);
    expect(fireEvent.keyDown(radio(w.root(), 'Neutral'), { key: 'Tab', shiftKey: true })).toBe(true);
    const note = within(w.root()).getByLabelText('Note (optional)');
    expect(fireEvent.keyDown(note, { key: 'Tab' })).toBe(true);
  });

  it('the picker is one stop between Close and the note, entered at the picked stance', async () => {
    w = world('lean-agree');
    select();
    await release();
    const stops = Array.from(dialog(w.root()).querySelectorAll<HTMLElement>('button, textarea, [role="radio"]')).filter(
      (el) => el.tabIndex >= 0,
    );
    expect(stops.map((el) => el.getAttribute('aria-label') ?? el.textContent?.trim() ?? el.tagName)).toEqual([
      'Close',
      expect.stringMatching(/Lean agree/),
      expect.anything(),
      'Cancel',
      'Capture',
    ]);
    expect(stops[2].tagName).toBe('TEXTAREA');
  });

  it('Enter on the picked swatch captures and keeps the stance', async () => {
    w = world('agree');
    select();
    await release();
    await enter(w.root(), radio(w.root(), 'Agree'));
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
    await enter(w.root());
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

describe('the footer line', () => {
  const URL_LINE = 'Page URL is sent with the text';
  const KEYS_LINE = 'Esc closes · Tab moves between controls';

  it('says the page URL goes with the text', async () => {
    w = world();
    select();
    await release();
    expect(dialog(w.root()).textContent).toContain(URL_LINE);
    expect(dialog(w.root()).textContent).not.toContain(KEYS_LINE);
  });

  it('while the keyboard moves through the card, it says how to close and move; a press brings the URL line back', async () => {
    w = world();
    select();
    await release();
    const capture = within(w.root()).getByRole('button', { name: 'Capture' });
    await act(async () => {
      fireEvent.keyDown(capture, { key: 'Tab', shiftKey: true });
    });
    expect(dialog(w.root()).textContent).toContain(KEYS_LINE);
    expect(dialog(w.root()).textContent).not.toContain(URL_LINE);
    await touch(w.root());
    expect(dialog(w.root()).textContent).toContain(URL_LINE);
  });

  it('typing in the note is not moving: the URL line stays', async () => {
    w = world();
    select();
    await release();
    const note = within(w.root()).getByLabelText('Note (optional)');
    await act(async () => {
      fireEvent.keyDown(note, { key: 'a' });
    });
    expect(dialog(w.root()).textContent).toContain(URL_LINE);
  });
});

describe('the card acts only on the user: untrusted events inside it do nothing', () => {
  // A gesture card: opened by the worker, so no page event is needed to open it.
  async function gestureCard() {
    w = world('neutral', { trust: 'browser' });
    select();
    await act(async () => {
      await w.card.open({ gesture: 'g-1' });
    });
    return w.host()!;
  }

  it('a synthetic click on Capture stages nothing', async () => {
    await gestureCard();
    await act(async () => {
      fireEvent.click(within(w.root()).getByRole('button', { name: 'Capture' }));
    });
    expect(w.staged).toEqual([]);
  });

  it('a synthetic Enter stages nothing', async () => {
    await gestureCard();
    await act(async () => {
      fireEvent.keyDown(dialog(w.root()), { key: 'Enter' });
    });
    expect(w.staged).toEqual([]);
  });

  it('a synthetic Esc, Close or Cancel leaves the card open', async () => {
    const host = await gestureCard();
    fireEvent.keyDown(dialog(w.root()), { key: 'Escape' });
    fireEvent.click(within(w.root()).getByRole('button', { name: 'Close' }));
    fireEvent.click(within(w.root()).getByRole('button', { name: 'Cancel' }));
    expect(host.isConnected).toBe(true);
  });

  it('a synthetic key on the picker picks no stance', async () => {
    await gestureCard();
    fireEvent.keyDown(radio(w.root(), 'Neutral'), { key: '1' });
    expect(radio(w.root(), 'Agree').getAttribute('aria-checked')).toBe('false');
    expect(radio(w.root(), 'Neutral').getAttribute('aria-checked')).toBe('true');
  });
});

describe('stance', () => {
  it('named Stance with its keys beside it, drawn in faces by default', async () => {
    w = world('neutral');
    select();
    await release();
    // Named "Stance" as everywhere; the keys are said beside the name.
    const group = within(w.root()).getByRole('radiogroup', { name: 'Stance' });
    const label = w.root().querySelector(`[id="${group.getAttribute('aria-labelledby')}"]`)!;
    expect(label.parentElement?.textContent).toBe('Stance · keys 1 to 5');
    expect(group.getAttribute('data-appearance')).toBe('face');
  });

  it('the picked face carries a ring in its own colour; no face fades', async () => {
    w = world('neutral');
    select();
    await release();
    const group = within(w.root()).getByRole('radiogroup', { name: 'Stance' });
    // Ringed on the face's own edge, in its stance colour: border and a 1px inset shadow.
    expect(classesIn(group.parentElement!)).toEqual(
      expect.arrayContaining(['data-[state=on]:border-[var(--exo-rating-stroke)]', 'data-[state=on]:shadow-[inset_0_0_0_1px_var(--exo-rating-stroke)]']),
    );
    expect(classesIn(dialog(w.root())).filter((c) => /opacity/.test(c) && !c.startsWith('data-preview'))).toEqual([]);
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
