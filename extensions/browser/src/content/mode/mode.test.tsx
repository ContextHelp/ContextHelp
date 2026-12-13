/**
 * Capture mode in the content script (FR-20): after the first capture on a
 * page the toolbar stays, in a closed shadow root, until Done or Esc; each
 * trusted release stages a pending capture through the page capture
 * service (nothing else is called); leaving keeps every pending capture.
 */
import { act, fireEvent, within } from '@testing-library/react';
import type { SelectionDraft } from '../../services/page-capture';
import { installDomShims } from '../../ui/testing/dom';
import { startCard, type CardController } from '../card/mount';
import type { Marks } from './marks';
import { startCaptureMode, type CaptureMode } from './mode';

installDomShims();

function page() {
  document.title = 'A post';
  document.body.innerHTML = '<article><p id="p">one two three four five six seven eight</p></article>';
}

function select(text: string) {
  const node = document.getElementById('p')!.firstChild!;
  const start = node.textContent!.indexOf(text);
  const range = document.createRange();
  range.setStart(node, start);
  range.setEnd(node, start + text.length);
  const sel = document.getSelection()!;
  sel.removeAllRanges();
  sel.addRange(range);
}

function world({ trust = 'test' }: { trust?: 'test' | 'browser' } = {}) {
  const staged: SelectionDraft[] = [];
  const calls: string[] = [];
  const state = { refuse: undefined as Error | undefined };
  const service = {
    async stageSelection(d: SelectionDraft) {
      calls.push('stageSelection');
      if (state.refuse) throw state.refuse;
      staged.push(d);
      return { captureId: `c${staged.length}` };
    },
    async defaults() {
      calls.push('defaults');
      return { stance: 'neutral' as const, owner: true };
    },
  };
  const marked = new Map<string, Range>();
  const marks: Marks = {
    add: (id, r) => void marked.set(id, r),
    remove: (id) => void marked.delete(id),
    clear: () => marked.clear(),
  };
  const roots: ShadowRoot[] = [];
  const attach = Element.prototype.attachShadow;
  const spy = jest.spyOn(Element.prototype, 'attachShadow').mockImplementation(function (this: Element, init) {
    const r = attach.call(this, init);
    roots.push(r);
    return r;
  });
  const trusted = trust === 'test' ? { isTrusted: () => true } : {};
  const mode: CaptureMode = startCaptureMode({ service, css: '', marks, ...trusted });
  const card: CardController = startCard({
    service,
    css: '',
    rectsOf: () => ({ bounds: { top: 0, left: 0, width: 1, height: 1 }, rects: [] }),
    mode,
    ...trusted,
  });
  const live = () => roots.filter((r) => r.host.isConnected) as unknown as HTMLElement[];
  return {
    staged,
    calls,
    state,
    marked,
    mode,
    card,
    spy,
    toolbar: () => live().find((r) => r.querySelector('[aria-label="Capture mode"]')) ?? null,
    cardRoot: () => live().find((r) => r.querySelector('[role="dialog"]')) ?? null,
  };
}

async function release() {
  await act(async () => {
    fireEvent.mouseUp(document.getElementById('p')!);
    await new Promise((r) => setTimeout(r, 0));
    await new Promise((r) => setTimeout(r, 0));
  });
}

/** The first capture of the page, through the in-page card. */
async function captureWithCard(w: ReturnType<typeof world>, text: string) {
  select(text);
  await release();
  const root = w.cardRoot()!;
  const dialog = within(root).getByRole('dialog', { name: 'Capture selection' });
  await act(async () => {
    fireEvent.pointerDown(dialog);
  });
  await act(async () => {
    fireEvent.keyDown(dialog, { key: 'Enter' });
    await new Promise((r) => setTimeout(r, 0));
  });
}

const esc = async (init: KeyboardEventInit = {}) =>
  act(async () => {
    fireEvent.keyDown(document, { key: 'Escape', ...init });
  });

let w: ReturnType<typeof world>;
beforeEach(() => page());
afterEach(async () => {
  await act(async () => {
    w?.card.stop();
    w?.mode.stop();
  });
  w?.spy.mockRestore();
  document.getSelection()?.removeAllRanges();
  document.documentElement.querySelectorAll(':scope > div').forEach((d) => d.remove());
});

describe('capture mode', () => {
  it('the first capture through the card turns it on: a toolbar in a closed shadow root', async () => {
    w = world();
    expect(w.mode.active).toBe(false);
    await captureWithCard(w, 'one');
    expect(w.mode.active).toBe(true);
    const toolbar = w.toolbar()!;
    expect(toolbar).not.toBeNull();
    expect((toolbar as unknown as ShadowRoot).host.shadowRoot).toBeNull();
    expect(within(toolbar).getByRole('button', { name: 'Highlight' }).getAttribute('aria-pressed')).toBe('true');
    expect(within(toolbar).getByRole('radiogroup', { name: 'Stance' })).toBeTruthy();
    expect(within(toolbar).getByRole('button', { name: 'Done' })).toBeTruthy();
    expect(document.body.textContent).not.toContain('Done');
    // The first passage is marked as pending.
    expect([...w.marked.keys()]).toEqual(['c1']);
  });

  it('three gestures stage three pending captures; the page capture service is all it calls', async () => {
    w = world();
    await captureWithCard(w, 'one');
    select('three');
    await release();
    select('five');
    await release();
    expect(w.staged.map((d) => d.selection)).toEqual(['one', 'three', 'five']);
    expect(w.calls).toEqual(['defaults', 'stageSelection', 'stageSelection', 'stageSelection']);
    // In capture mode a release opens no card.
    expect(w.cardRoot()).toBeNull();
    expect([...w.marked.keys()]).toEqual(['c1', 'c2', 'c3']);
  });

  it('the toolbar stance goes with the next captures', async () => {
    w = world();
    await captureWithCard(w, 'one');
    await act(async () => {
      fireEvent.click(within(w.toolbar()!).getByRole('radio', { name: 'Disagree' }));
    });
    select('three');
    await release();
    expect(w.staged.map((d) => d.stance)).toEqual(['neutral', 'disagree']);
    expect(w.staged[1]).toMatchObject({ title: 'A post', anchor: expect.objectContaining({ exact: 'three' }) });
  });

  it('Highlight off: a release stages nothing until it is on again', async () => {
    w = world();
    await captureWithCard(w, 'one');
    const button = () => within(w.toolbar()!).getByRole('button', { name: 'Highlight' });
    await act(async () => {
      fireEvent.click(button());
    });
    expect(button().getAttribute('aria-pressed')).toBe('false');
    select('three');
    await release();
    expect(w.staged).toHaveLength(1);
    expect(w.cardRoot()).toBeNull();
    await act(async () => {
      fireEvent.click(button());
    });
    select('five');
    await release();
    expect(w.staged.map((d) => d.selection)).toEqual(['one', 'five']);
  });

  it('Esc leaves capture mode without discarding: marks stay, the next release opens the card', async () => {
    w = world();
    await captureWithCard(w, 'one');
    select('three');
    await release();
    await esc();
    expect(w.mode.active).toBe(false);
    expect(w.toolbar()).toBeNull();
    expect([...w.marked.keys()]).toEqual(['c1', 'c2']);
    select('five');
    await release();
    expect(w.staged).toHaveLength(2);
    expect(w.cardRoot()).not.toBeNull();
  });

  it('Esc with focus in the toolbar leaves too', async () => {
    w = world();
    await captureWithCard(w, 'one');
    await act(async () => {
      fireEvent.keyDown(within(w.toolbar()!).getByRole('button', { name: 'Done' }), { key: 'Escape' });
    });
    expect(w.mode.active).toBe(false);
  });

  it('Done leaves capture mode the same way', async () => {
    w = world();
    await captureWithCard(w, 'one');
    await act(async () => {
      fireEvent.click(within(w.toolbar()!).getByRole('button', { name: 'Done' }));
    });
    expect(w.mode.active).toBe(false);
    expect(w.toolbar()).toBeNull();
    expect([...w.marked.keys()]).toEqual(['c1']);
  });

  it('a pending capture that left loses its mark; the others keep theirs', async () => {
    w = world();
    await captureWithCard(w, 'one');
    select('three');
    await release();
    w.mode.unmark('c1');
    expect([...w.marked.keys()]).toEqual(['c2']);
  });

  it('a refused stage shows the refusal on the toolbar and capture mode stays on', async () => {
    w = world();
    await captureWithCard(w, 'one');
    w.state.refuse = Object.assign(new Error('500 captures are already waiting. Capture or discard some, then clip again.'), {
      name: 'StagingFull',
    });
    select('three');
    await release();
    expect(within(w.toolbar()!).getByRole('alert').textContent).toBe(
      '500 captures are already waiting. Capture or discard some, then clip again.',
    );
    expect(w.mode.active).toBe(true);
    expect([...w.marked.keys()]).toEqual(['c1']);
  });
});

describe('capture mode takes only the user', () => {
  it('an untrusted release stages nothing; an untrusted Esc does not leave', async () => {
    w = world({ trust: 'browser' });
    select('one');
    await act(async () => w.mode.start({ captureId: 'c0', stance: null }));
    await release();
    expect(w.staged).toEqual([]);
    await esc();
    expect(w.mode.active).toBe(true);
  });

  it('untrusted clicks on the toolbar do nothing', async () => {
    w = world({ trust: 'browser' });
    await act(async () => w.mode.start({ captureId: 'c0', stance: null }));
    await act(async () => {
      fireEvent.click(within(w.toolbar()!).getByRole('button', { name: 'Done' }));
    });
    expect(w.mode.active).toBe(true);
  });
});
