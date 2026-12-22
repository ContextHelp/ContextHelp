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
import { CARD_ARM_MS, lineBoxes, selectionRects, shownDate, startCard, type CardController } from './mount';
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
  /** The wall clock the card reads "captured before" against; fixed by default. */
  today?: number;
  /** A capture mode to hand the card; none by default. */
  mode?: { active: boolean; start: jest.Mock; release: jest.Mock };
  /** The selection's bounds; `BOUNDS` by default. */
  bounds?: Box;
  /** Whether the extension that started the card is still there; always by default. */
  alive?: { now: boolean };
}

/** The fixed wall clock: 2026-12-18 noon UTC. */
const TODAY = Date.parse('2026-12-18T12:00:00Z');

function world(
  initial: Stance | null = 'neutral',
  { trust = 'test', owner = true, clock, today = TODAY, mode, bounds = BOUNDS, alive }: WorldOptions = {},
) {
  const staged: SelectionDraft[] = [];
  let stageOverride: ((d: SelectionDraft) => Promise<{ captureId: string }>) | undefined;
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
    /** The profile name the worker answers; absent: the answer has none. */
    profile: undefined as unknown,
    /** The captured-before time the worker answers; absent: the answer has none. */
    capturedAt: undefined as unknown,
  };
  const service = {
    async stageSelection(d: SelectionDraft) {
      if (stageOverride) return stageOverride(d);
      if (state.refuse) throw state.refuse;
      staged.push(d);
      return { captureId: `c${staged.length}` };
    },
    async defaults(...args: unknown[]) {
      state.defaultsAsked++;
      state.defaultsArgs.push(...args);
      if (state.refuseDefaults) throw state.refuseDefaults;
      const style = {
        ...(state.stanceStyle === undefined ? {} : { stanceStyle: state.stanceStyle as StanceStyle }),
        ...(state.profile === undefined ? {} : { profile: state.profile }),
        ...(state.capturedAt === undefined ? {} : { capturedAt: state.capturedAt }),
      };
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
    rectsOf: () => ({ bounds, rects: LINES }),
    ...(trust === 'test' ? { isTrusted: () => true } : {}),
    ...(mode ? { mode } : {}),
    ...(alive ? { alive: () => alive.now } : {}),
    today: () => today,
    now: clock ? () => clock.t : (() => {
      let t = 0;
      return () => (t += 1000);
    })(),
  });
  return {
    staged,
    state,
    card,
    /** Answer stageSelection with `f` from now on. */
    setStage: (f: (d: SelectionDraft) => Promise<{ captureId: string }>) => (stageOverride = f),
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

/** The note field, whichever label it carries (owner: "(optional, private)"). */
const noteField = (root: HTMLElement) => within(root).getByLabelText(/^Note \(optional/);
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
    fireEvent.change(noteField(w.root()), { target: { value: 'my secret note' } });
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

  it('thumbs and faces while the answer carries none', async () => {
    w = world();
    select();
    await release();
    expect(style(w.root())).toBe('thumbs');
  });

  it('a style it does not know draws thumbs and faces', async () => {
    w = world();
    w.state.stanceStyle = 'sparkles';
    select();
    await release();
    expect(style(w.root())).toBe('thumbs');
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

describe('the note: who can read it', () => {
  const OWNER = 'notes are private to you';
  const RESTRICTED = "the server owner can read your notes; people they share with cannot. you won't see it again";

  const notice = (root: HTMLElement) => {
    const id = noteField(root).getAttribute('aria-describedby');
    return id ? (root.querySelector(`[id="${id}"]`)?.textContent ?? null) : null;
  };

  it('the owner: the label says the note is private, and no other notice', async () => {
    w = world('neutral', { owner: true });
    select();
    await release();
    expect(within(w.root()).getByLabelText('Note (optional, private)')).toBe(noteField(w.root()));
    expect(notice(w.root())).toBeNull();
    expect(w.root().textContent).not.toContain(RESTRICTED);
    expect(w.root().textContent).not.toContain(OWNER);
  });

  it('anyone else: "Note (optional)" and the restricted wording next to it', async () => {
    w = world('neutral', { owner: false });
    select();
    await release();
    expect(within(w.root()).getByLabelText('Note (optional)')).toBe(noteField(w.root()));
    expect(notice(w.root())).toBe(RESTRICTED);
    expect(w.root().textContent).not.toContain('private)');
  });

  it('an answer without owner (unknown) reads as anyone else', async () => {
    w = world('neutral', { owner: 'missing' });
    select();
    await release();
    expect(within(w.root()).getByLabelText('Note (optional)')).toBeTruthy();
    expect(notice(w.root())).toBe(RESTRICTED);
  });
});

describe('header: the profile captures go into', () => {
  const title = (root: HTMLElement) => dialog(root).querySelector('[data-card-title]')?.textContent;
  const avatar = (root: HTMLElement) => dialog(root).querySelector('[data-slot="profile-avatar"]');

  it('names the profile, with its initial on a tile the reader skips', async () => {
    w = world();
    w.state.profile = 'research';
    select();
    await release();
    expect(title(w.root())).toBe('Capture selection into research');
    expect(avatar(w.root())?.textContent).toBe('R');
    expect(avatar(w.root())?.getAttribute('aria-hidden')).toBe('true');
    // The dialog keeps its short name.
    expect(dialog(w.root())).toBeTruthy();
  });

  it.each(['research', 'team:journal'])(
    'the tile for %s is neutral, the same for every profile: surface fill, body ink, the field edge; never the action colour',
    async (profile) => {
      w = world();
      w.state.profile = profile;
      select();
      await release();
      const classes = avatar(w.root())?.className.split(/\s+/) ?? [];
      expect(classes).toEqual(expect.arrayContaining(['bg-muted', 'text-foreground', 'border', 'border-input']));
      expect(classes.filter((c) => c.includes('primary'))).toEqual([]);
    },
  );

  it('a namespaced profile: the initial of its name', async () => {
    w = world();
    w.state.profile = 'team:journal';
    select();
    await release();
    expect(title(w.root())).toBe('Capture selection into team:journal');
    expect(avatar(w.root())?.textContent).toBe('J');
  });

  it.each([
    ['none (the server default)', ''],
    ['missing', undefined],
    ['not text', 7],
    ['too long', 'p'.repeat(129)],
    ['with a control character', 'research\u001b[31m'],
  ])('a profile that is %s: no name, no tile', async (_, profile) => {
    w = world();
    w.state.profile = profile;
    select();
    await release();
    expect(title(w.root())).toBe('Capture selection');
    expect(avatar(w.root())).toBeNull();
  });
});

describe('captured before: only when the worker found an earlier capture', () => {
  const strip = (root: HTMLElement) => dialog(root).querySelector('[data-captured-before]')?.textContent ?? null;

  it.each([
    ['2026-03-18T12:00:00Z', 'Captured before, 9 months ago.'],
    ['2025-11-01T12:00:00Z', 'Captured before, last year.'],
    ['2026-12-17T12:00:00Z', 'Captured before, yesterday.'],
    ['2026-12-18T09:00:00Z', 'Captured before, 3 hours ago.'],
    ['2026-12-18T11:59:30Z', 'Captured before, just now.'],
    // A server clock ahead of this one.
    ['2026-12-18T12:05:00Z', 'Captured before, just now.'],
  ])('captured at %s: "%s"', async (at, text) => {
    w = world();
    w.state.capturedAt = at;
    select();
    await release();
    expect(strip(w.root())).toBe(text);
  });

  it('the strip also describes the dialog, so a reader hears it on opening', async () => {
    w = world();
    w.state.capturedAt = '2026-03-18T12:00:00Z';
    select();
    await release();
    const ids = (dialog(w.root()).getAttribute('aria-describedby') ?? '').split(' ');
    expect(ids.map((id) => w.root().querySelector(`[id="${id}"]`)?.textContent)).toContain('Captured before, 9 months ago.');
  });

  it.each([
    ['no answer', undefined],
    ['not a date', 'last spring'],
    ['not text', 1_700_000_000],
    // A date a `Date` reads, past the length any ISO date needs.
    ['too long', 'Wed Mar 18 2026 12:00:00 GMT+0000 (Coordinated Universal Time)'],
    ['more than 5 minutes ahead of this clock', '2026-12-18T12:05:01Z'],
    ['before 2000', '1999-12-31T23:59:59Z'],
  ])('%s: no strip', async (_, at) => {
    w = world();
    w.state.capturedAt = at;
    select();
    await release();
    expect(strip(w.root())).toBeNull();
  });
});

describe('the date the content script passes to the card', () => {
  it.each([
    ['a date in bounds', '2026-03-18T12:00:00Z', '2026-03-18T12:00:00Z'],
    ['up to 5 minutes ahead (a server clock ahead of this one)', '2026-12-18T12:05:00Z', '2026-12-18T12:05:00Z'],
    ['2000-01-01, the earliest', '2000-01-01T00:00:00Z', '2000-01-01T00:00:00Z'],
    ['more than 5 minutes ahead', '2026-12-18T12:05:01Z', undefined],
    ['before 2000', '1999-12-31T23:59:59Z', undefined],
    ['not a date', 'last spring', undefined],
    ['not text', 1_700_000_000, undefined],
  ])('%s: %s', (_, at, shown) => {
    expect(shownDate(at, TODAY)).toBe(shown);
  });
});

describe('added: Capture stages the selection and the card says so', () => {
  const ADDED_TITLE = 'Added to your capture';
  const ADDED_TEXT = 'Selection added. Nothing is sent until you capture from the side panel.';

  async function added(opts: WorldOptions = {}) {
    w = world('neutral', opts);
    w.state.profile = 'research';
    select();
    await release();
    await enter(w.root());
  }

  it('the card stays, titled for the profile, says nothing was sent, and offers Done', async () => {
    await added();
    expect(w.staged).toHaveLength(1);
    expect(w.host()?.isConnected).toBe(true);
    const d = dialog(w.root());
    expect(d.querySelector('[data-card-title]')?.textContent).toBe(ADDED_TITLE);
    expect(d.querySelector('[data-slot="profile-avatar"]')?.textContent).toBe('R');
    expect(d.querySelector('[data-added]')?.textContent).toBe(ADDED_TEXT);
    // The form is gone: no stance, note, Cancel or Capture to act on twice.
    expect(within(d).queryByRole('radiogroup')).toBeNull();
    expect(within(d).queryByRole('textbox')).toBeNull();
    expect(within(d).queryByRole('button', { name: 'Capture' })).toBeNull();
    expect(within(d).queryByRole('button', { name: 'Cancel' })).toBeNull();
    expect(previews(w.root())).toEqual([]);
  });

  it('focus moves to Done, which is described by what happened', async () => {
    await added();
    const done = within(w.root()).getByRole('button', { name: 'Done' });
    expect((w.root().getRootNode() as unknown as ShadowRoot).activeElement).toBe(done);
    const id = done.getAttribute('aria-describedby')!;
    expect(w.root().querySelector(`[id="${id}"]`)?.textContent).toBe(ADDED_TEXT);
  });

  it.each(['Done', 'Close'])('%s closes it', async (name) => {
    await added();
    const host = w.host()!;
    fireEvent.click(within(w.root()).getByRole('button', { name }));
    expect(host.isConnected).toBe(false);
  });

  it('Esc closes it; Enter on the card stages nothing more', async () => {
    await added();
    const host = w.host()!;
    fireEvent.keyDown(dialog(w.root()), { key: 'Enter' });
    expect(w.staged).toHaveLength(1);
    fireEvent.keyDown(dialog(w.root()), { key: 'Escape' });
    expect(host.isConnected).toBe(false);
  });

  it('Tab stays between Close and Done', async () => {
    await added();
    const active = () => (w.root().getRootNode() as unknown as ShadowRoot).activeElement;
    const done = within(w.root()).getByRole('button', { name: 'Done' });
    fireEvent.keyDown(done, { key: 'Tab' });
    expect(active()).toBe(within(w.root()).getByRole('button', { name: 'Close' }));
  });

  it('capture mode starts with the staged capture; its next selection closes the card', async () => {
    const mode: { active: boolean; start: jest.Mock; release: jest.Mock } = {
      active: false,
      start: jest.fn(() => {
        mode.active = true;
      }),
      release: jest.fn(async () => true),
    };
    await added({ mode });
    expect(mode.start).toHaveBeenCalledWith(expect.objectContaining({ captureId: 'c1', stance: 'neutral' }));
    const host = w.host()!;
    select('after it');
    await release();
    expect(mode.release).toHaveBeenCalledTimes(1);
    expect(host.isConnected).toBe(false);
  });

  it.each([
    ['a mouse release', () => release()],
    [
      'a Shift release',
      async () => {
        await act(async () => {
          fireEvent.keyUp(document.getElementById('p')!, { key: 'Shift', shiftKey: true });
          await new Promise((r) => setTimeout(r, 0));
        });
      },
    ],
  ])('in capture mode, %s leaves a card not yet added open, its note kept', async (_, act2) => {
    const mode = { active: true, start: jest.fn(), release: jest.fn(async () => true) };
    w = world('neutral', { mode });
    select();
    await act(async () => {
      await w.card.open({ gesture: 'g-1' });
    });
    const host = w.host()!;
    await act(async () => {
      fireEvent.change(noteField(w.root()), { target: { value: 'half a thought' } });
    });
    select('after it');
    await act2();
    expect(mode.release).toHaveBeenCalledTimes(1);
    expect(host.isConnected).toBe(true);
    expect((noteField(w.root()) as HTMLTextAreaElement).value).toBe('half a thought');
  });

  it('a refusal keeps the form, its fixed text shown; nothing reads as added', async () => {
    w = world('neutral');
    w.state.refuse = Object.assign(new Error('x'), { name: 'StagingFull' });
    select();
    await release();
    await enter(w.root());
    expect(dialog(w.root()).querySelector('[data-added]')).toBeNull();
    expect(within(w.root()).getByRole('button', { name: 'Capture' })).toBeTruthy();
  });
});

describe('preview', () => {
  it("paints each line of the selection in the design's preview colour, by token class, the token's own alpha only", async () => {
    w = world('neutral');
    select();
    await release();
    const p = previews(w.root());
    expect(p).toHaveLength(2);
    for (const el of p) {
      expect(el.className).toContain('bg-card-preview');
      expect(el.className).not.toMatch(/opacity-|mix-blend/);
    }
    expect(p[0].style.top).toBe('100px');
    expect(p[1].style.width).toBe('120px');
  });

  it('one colour whatever the stance, picked or not: the design draws one', async () => {
    w = world(null);
    select();
    await release();
    for (const el of previews(w.root())) expect(el.className).toContain('bg-card-preview');
    fireEvent.click(radio(w.root(), 'Agree'));
    for (const el of previews(w.root())) {
      expect(el.className).toContain('bg-card-preview');
      expect(el.className).not.toMatch(/bg-stance-/);
    }
  });

  it('the band has square ends, as drawn: no rounding', async () => {
    w = world('neutral');
    select();
    await release();
    expect(previews(w.root()).length).toBeGreaterThan(0);
    for (const el of previews(w.root())) expect(el.className).not.toMatch(/\brounded/);
  });

  it('never carries a colour literal', async () => {
    w = world('agree');
    select();
    await release();
    expect(w.root().innerHTML).not.toMatch(/#[0-9a-f]{3,8}\b|rgb\(/i);
  });

  /** The page stylesheet that hides the page's own selection paint, if present. */
  const hidingSelection = () =>
    Array.from(document.querySelectorAll('style')).filter((el) =>
      /::selection\s*\{\s*background-color:\s*transparent\s*!important/.test(el.textContent ?? ''),
    );

  it("the page's own selection paints nothing under the preview: one band, no grey around it", async () => {
    w = world('neutral');
    select();
    await release();
    expect(hidingSelection()).toHaveLength(1);
  });

  it("the page's own selection comes back when the card closes", async () => {
    w = world('neutral');
    select();
    await release();
    fireEvent.keyDown(noteField(w.root()), { key: 'Escape' });
    expect(hidingSelection()).toEqual([]);
  });

  it("the page's own selection comes back once the passage is added", async () => {
    w = world('neutral');
    select();
    await release();
    await enter(w.root());
    expect(w.staged).toHaveLength(1);
    expect(previews(w.root())).toEqual([]);
    expect(hidingSelection()).toEqual([]);
  });

  it('the extension reloaded while a card is open: the next release takes the card and the stylesheet away, and opens none', async () => {
    const alive = { now: true };
    w = world('neutral', { alive });
    select();
    await release();
    expect(hidingSelection()).toHaveLength(1);
    alive.now = false;
    select('after it');
    await release();
    expect(hidingSelection()).toEqual([]);
    expect(w.host()?.isConnected ?? false).toBe(false);
    expect(w.state.defaultsAsked).toBe(1);
  });

  it("a stylesheet a card of an earlier load left behind goes when the card starts again", async () => {
    w = world('neutral');
    select();
    await release();
    const left = hidingSelection()[0];
    w.card.stop();
    // As an earlier load leaves it: its script gone, its style element still in the page.
    (document.head ?? document.documentElement).append(left);
    w = world('neutral');
    expect(left.isConnected).toBe(false);
    expect(hidingSelection()).toEqual([]);
  });

  it('a second card over the first leaves one such stylesheet', async () => {
    w = world('neutral');
    select();
    await release();
    select('after it');
    await release();
    expect(hidingSelection()).toHaveLength(1);
  });
});

describe('selectionRects: each line takes the line height of the text on it', () => {
  const real = Range.prototype.getClientRects;
  afterEach(() => {
    Range.prototype.getClientRects = real;
    document.body.innerHTML = '';
  });

  it('a selection from a 20px-line paragraph into a 40px-line heading: each band as tall as its own line', () => {
    document.body.innerHTML = '<p id="a" style="line-height:20px">first</p><h2 id="b" style="line-height:40px">second</h2>';
    const a = document.getElementById('a')!.firstChild!;
    const b = document.getElementById('b')!.firstChild!;
    const glyphs = new Map<Node, DOMRect[]>([
      [a, [new DOMRect(10, 100, 50, 16)]],
      [b, [new DOMRect(10, 140, 80, 30)]],
    ]);
    // The browser's boxes, by what a range holds: one text node's, or every one's.
    Range.prototype.getClientRects = function (this: Range) {
      const rects = this.startContainer === this.endContainer ? (glyphs.get(this.startContainer) ?? []) : [...glyphs.values()].flat();
      return Object.assign(rects, { item: (i: number) => rects[i] }) as unknown as DOMRectList;
    };
    Range.prototype.getBoundingClientRect = () => new DOMRect(10, 100, 80, 70);
    const range = document.createRange();
    range.setStart(a, 0);
    range.setEnd(b, 6);
    expect(selectionRects(range).rects).toEqual([
      { top: 98, left: 10, width: 50, height: 20 },
      { top: 135, left: 10, width: 80, height: 40 },
    ]);
  });
});

describe('lineBoxes: each preview rect spans its whole line, as the design draws one band', () => {
  it.each([
    ['a 20px glyph box on a 28px line grows 4px each way', 28, { top: 128, left: 10, width: 90, height: 20 }, { top: 124, left: 10, width: 90, height: 28 }],
    ['a box as tall as its line stays', 20, { top: 128, left: 10, width: 90, height: 20 }, { top: 128, left: 10, width: 90, height: 20 }],
    ['a box taller than the line (a block in the range) stays', 28, { top: 0, left: 0, width: 300, height: 80 }, { top: 0, left: 0, width: 300, height: 80 }],
    ['no line height known (normal) leaves it', Number.NaN, { top: 128, left: 10, width: 90, height: 20 }, { top: 128, left: 10, width: 90, height: 20 }],
  ])('%s', (_name, lh, rect, want) => {
    expect(lineBoxes([rect], lh)).toEqual([want]);
  });
});

describe('capture', () => {
  it('Enter stages the expected payload via the service: no tab, no URL', async () => {
    w = world('neutral');
    select();
    await release();
    const note = noteField(w.root());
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
    expect(w.host()?.isConnected).toBe(true);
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
    fireEvent.keyDown(noteField(w.root()), { key: 'Enter', shiftKey: true });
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
    fireEvent.keyDown(noteField(w.root()), { key: 'Escape' });
    expect(host.isConnected).toBe(false);
    expect(previews(w.root())).toEqual([]);
    expect(w.staged).toEqual([]);
  });

  it('Cancel does the same', async () => {
    w = world();
    select();
    await release();
    const host = w.host()!;
    // Secondary text at rest; pressed (the fill too dark for it), the label turns ink as on hover.
    const cancel = within(w.root()).getByRole('button', { name: 'Cancel' });
    expect(cancel.className.split(/\s+/)).toEqual(expect.arrayContaining(['text-muted-foreground', 'hover:text-accent-foreground', 'active:text-accent-foreground']));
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
    const note = noteField(w.root());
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
    const note = noteField(w.root());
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
    // What the eye sees: the keys line; the URL line stays for assistive tech only.
    const seen = () => {
      const copy = dialog(w.root()).cloneNode(true) as HTMLElement;
      copy.querySelectorAll('.sr-only').forEach((n) => n.remove());
      return copy.textContent ?? '';
    };
    expect(seen()).toContain(KEYS_LINE);
    expect(seen()).not.toContain(URL_LINE);
    await touch(w.root());
    expect(dialog(w.root()).textContent).toContain(URL_LINE);
  });

  it('the keys line and the URL line kept for assistive tech are separate texts, never read as one', async () => {
    w = world();
    select();
    await release();
    await act(async () => {
      fireEvent.keyDown(within(w.root()).getByRole('button', { name: 'Capture' }), { key: 'Tab', shiftKey: true });
    });
    const keys = within(dialog(w.root())).getByText(KEYS_LINE);
    expect(keys.textContent).toBe(KEYS_LINE);
    expect(within(dialog(w.root())).getByText(URL_LINE).textContent).toBe(URL_LINE);
  });

  it('the card is measured again when the footer swaps lines: above the selection, it stays clear of it', async () => {
    // The keys line wraps: the card is taller while it shows.
    const tall = jest.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
      return this.textContent?.includes(KEYS_LINE) ? 320 : 300;
    });
    try {
      const low: Box = { top: 700, left: 40, width: 200, height: 20 };
      w = world('neutral', { bounds: low });
      select();
      await release();
      const viewport = { width: window.innerWidth, height: window.innerHeight };
      expect(dialog(w.root()).style.top).toBe(`${placeCard(low, { width: 0, height: 300 }, viewport).top}px`);
      await act(async () => {
        fireEvent.keyDown(within(w.root()).getByRole('button', { name: 'Capture' }), { key: 'Tab', shiftKey: true });
      });
      const at = placeCard(low, { width: 0, height: 320 }, viewport);
      expect(at.side).toBe('above');
      expect(dialog(w.root()).style.top).toBe(`${at.top}px`);
    } finally {
      tall.mockRestore();
    }
  });

  it('typing in the note is not moving: the URL line stays', async () => {
    w = world();
    select();
    await release();
    const note = noteField(w.root());
    await act(async () => {
      fireEvent.keyDown(note, { key: 'a' });
    });
    expect(dialog(w.root()).textContent).toContain(URL_LINE);
  });
});

describe('for assistive tech', () => {
  const described = (el: Element, root: HTMLElement) =>
    (el.getAttribute('aria-describedby') ?? '')
      .split(' ')
      .filter(Boolean)
      .map((id) => root.querySelector(`[id="${id}"]`)?.textContent)
      .join(' | ');

  it('the dialog is described by its visible title', async () => {
    w = world();
    select();
    await release();
    expect(described(dialog(w.root()), w.root())).toContain('Capture selection');
  });

  it('Capture is described by the URL line, even while the footer shows the keys line', async () => {
    w = world();
    select();
    await release();
    const capture = within(w.root()).getByRole('button', { name: 'Capture' });
    await act(async () => {
      fireEvent.keyDown(capture, { key: 'Tab', shiftKey: true });
    });
    expect(described(capture, w.root())).toBe('Page URL is sent with the text');
  });

  it('while staging, Capture keeps focus: marked aria-disabled, not disabled', async () => {
    w = world();
    let finish: (v: { captureId: string }) => void = () => undefined;
    select();
    await release();
    const capture = within(w.root()).getByRole('button', { name: 'Capture' });
    const stage = jest.fn(() => new Promise<{ captureId: string }>((r) => (finish = r)));
    w.setStage(stage);
    capture.focus();
    await touch(w.root());
    await act(async () => {
      fireEvent.click(capture);
    });
    expect(stage).toHaveBeenCalledTimes(1);
    expect(capture.hasAttribute('disabled')).toBe(false);
    expect(capture.getAttribute('aria-disabled')).toBe('true');
    expect((w.root().getRootNode() as unknown as ShadowRoot).activeElement).toBe(capture);
    await act(async () => {
      fireEvent.click(capture);
    });
    expect(stage).toHaveBeenCalledTimes(1);
    await act(async () => finish({ captureId: 'c9' }));
  });

  describe('focus on close', () => {
    let button: HTMLButtonElement;
    let focus: jest.SpyInstance;
    /** A gesture card, opened while `button` on the page has focus; the card takes it. */
    async function gestureCard(opts: WorldOptions = {}) {
      w = world('neutral', opts);
      button = document.createElement('button');
      document.body.append(button);
      button.focus();
      focus = jest.spyOn(button, 'focus');
      select();
      await act(async () => {
        await w.card.open({ gesture: 'g-1' });
      });
      expect(document.activeElement).toBe(w.host());
    }
    afterEach(() => button?.remove());

    it('a card opened by a gesture gives focus back where it was, without scrolling the page', async () => {
      await gestureCard();
      fireEvent.keyDown(dialog(w.root()), { key: 'Escape' });
      expect(document.activeElement).toBe(button);
      expect(focus).toHaveBeenCalledWith({ preventScroll: true });
    });

    it('focus the user moved out of the card stays where it went', async () => {
      await gestureCard();
      const other = document.createElement('input');
      document.body.append(other);
      other.focus();
      fireEvent.click(within(w.root()).getByRole('button', { name: 'Close' }));
      expect(w.host()?.isConnected).toBe(false);
      expect(document.activeElement).toBe(other);
      expect(focus).not.toHaveBeenCalled();
      other.remove();
    });

    it('a new selection replacing the card does not pull focus back', async () => {
      await gestureCard();
      const first = w.host()!;
      select('after it');
      await release();
      expect(first.isConnected).toBe(false);
      expect(focus).not.toHaveBeenCalled();
    });

    it('capture mode closing the added card for its next selection does not pull focus back', async () => {
      const mode: { active: boolean; start: jest.Mock; release: jest.Mock } = {
        active: false,
        start: jest.fn(() => {
          mode.active = true;
        }),
        release: jest.fn(async () => true),
      };
      await gestureCard({ mode });
      await enter(w.root());
      const host = w.host()!;
      select('after it');
      await release();
      expect(host.isConnected).toBe(false);
      expect(focus).not.toHaveBeenCalled();
    });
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
  it('named Stance with its keys beside it, drawn in thumbs and faces by default', async () => {
    w = world('neutral');
    select();
    await release();
    // Named "Stance" as everywhere; the keys are said beside the name.
    const group = within(w.root()).getByRole('radiogroup', { name: 'Stance' });
    const label = w.root().querySelector(`[id="${group.getAttribute('aria-labelledby')}"]`)!;
    expect(label.parentElement?.textContent).toBe('Stance · keys 1 to 5');
    expect(group.getAttribute('data-appearance')).toBe('thumbs');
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

describe('design values', () => {
  const c = (el: Element | null | undefined) => (el?.getAttribute('class') ?? '').split(/\s+/);

  it('the card: its own elevation; title on a 16px line; the strip on 17px; Capture 14px each side', async () => {
    w = world();
    w.state.capturedAt = '2026-03-18T12:00:00Z';
    select();
    await release();
    const d = dialog(w.root());
    expect(c(d.querySelector('[data-slot="card"]'))).toContain('shadow-elevation-card');
    expect(c(d.querySelector('[data-slot="card"]'))).not.toContain('shadow-sm');
    // Close stays bare: no line, no fill at rest.
    const close = within(d).getByRole('button', { name: 'Close' });
    expect(close.getAttribute('data-variant')).toBe('quiet');
    // As drawn: a 14px ×, stroke 2, in the secondary ink; its centre 7px in from the header's end.
    const glyph = close.querySelector('svg')!;
    expect(c(glyph)).toContain('size-[14px]');
    expect(glyph.getAttribute('stroke-width')).toBe('2');
    expect(c(close.querySelector('[data-slot=icon-button-face]'))).toContain('text-muted-foreground');
    expect(c(close.closest('[data-slot=icon-button]'))).toEqual(expect.arrayContaining(['-my-1.5', '-mr-[9px]']));
    expect(c(d.querySelector('[data-card-title]'))).toContain('leading-4');
    expect(c(d.querySelector('[data-captured-before]'))).toContain('leading-[17px]');
    expect(c(within(d).getByRole('button', { name: 'Capture' }))).toContain('px-3.5');
  });

  it('added: the message box 10 by 12, 13/18, a 16px check in a circle; Done 14px each side', async () => {
    w = world('neutral');
    select();
    await release();
    await enter(w.root());
    const d = dialog(w.root());
    const box = d.querySelector('[data-added]')!;
    expect(c(box)).toEqual(expect.arrayContaining(['gap-2', 'px-3', 'py-2.5', 'text-small', 'leading-[18px]']));
    expect(c(box.querySelector('svg'))).toEqual(expect.arrayContaining(['size-4', 'lucide-circle-check']));
    expect(c(within(d).getByRole('button', { name: 'Done' }))).toContain('px-3.5');
  });

  it('the full stance picker: 34px white tiles, 17px icons', async () => {
    w = world();
    select();
    await release();
    const group = within(dialog(w.root())).getByRole('radiogroup');
    const host = group.closest('[data-slot=rating-host]')!;
    expect(c(host)).toContain('[--exo-rating-size:34px]');
    for (const r of within(group).getAllByRole('radio')) expect(c(r)).toEqual(expect.arrayContaining(['bg-secondary', '[&_svg]:size-[17px]']));
  });
});
