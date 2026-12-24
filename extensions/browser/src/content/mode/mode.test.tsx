/**
 * Capture mode in the content script: after the first capture on a
 * page the toolbar stays, in a closed shadow root, until Done or Esc; each
 * trusted release stages a pending capture through the page capture
 * service (nothing else is called); leaving keeps every pending capture.
 */
import { act, fireEvent, within } from '@testing-library/react';
import { userClick, userKey } from '@ideacrafters/page-tools/testing';
import type { ElementDraft, ItemsDraft, NoteDraft, PageDraft, SelectionDraft, UnstageItemsDraft } from '../../services/page-capture';
import { SEARCH_LIST, longList } from '../../../tests/fixtures/item-lists';
import { installDomShims } from '../../ui/testing/dom';
import { startCard, type CardController } from '../card/mount';
import { INBOX_TEXT_NOTICE } from '../../ui/note-notice';
import type { Marks } from './marks';
import { startCaptureMode, type CaptureMode } from './mode';
import { stanceName } from '../../ui/testing/stance';
import type { StanceStyle } from '../../ui/stance';

installDomShims();

function page() {
  document.title = 'A post';
  document.body.innerHTML =
    '<article><p id="p">one two three four five six seven eight</p><table id="t"><tr><td>1</td></tr></table><ul id="u"><li>x</li></ul></article>';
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
  const other: { method: string; draft: ElementDraft | PageDraft | NoteDraft }[] = [];
  const calls: string[] = [];
  const items: ItemsDraft[] = [];
  const dropped: UnstageItemsDraft[] = [];
  const state = { refuse: undefined as Error | undefined, stanceStyle: 'swatch' as StanceStyle };
  const service = {
    async stageSelection(d: SelectionDraft) {
      calls.push('stageSelection');
      if (state.refuse) throw state.refuse;
      staged.push(d);
      return { captureId: `c${staged.length}` };
    },
    async stageElement(d: ElementDraft) {
      calls.push('stageElement');
      if (state.refuse) throw state.refuse;
      other.push({ method: 'stageElement', draft: d });
      return { captureId: `e${other.length}` };
    },
    async stagePage(d: PageDraft) {
      calls.push('stagePage');
      if (state.refuse) throw state.refuse;
      other.push({ method: 'stagePage', draft: d });
      return { captureId: `p${other.length}` };
    },
    async stageNote(d: NoteDraft) {
      calls.push('stageNote');
      if (state.refuse) throw state.refuse;
      other.push({ method: 'stageNote', draft: d });
      return { captureId: `n${other.length}` };
    },
    async stageItems(d: ItemsDraft) {
      calls.push('stageItems');
      if (state.refuse) throw state.refuse;
      items.push(d);
      return { captureIds: d.items.map((_, i) => `i${items.length}-${i}`), refused: { domain: 0 }, embedding: 'local' as const };
    },
    async unstageItems(d: UnstageItemsDraft) {
      calls.push('unstageItems');
      dropped.push(d);
      return { removed: d.captureIds.length };
    },
    async defaults() {
      calls.push('defaults');
      return { stance: 'neutral' as const, owner: true, stanceStyle: state.stanceStyle, profile: '' };
    },
  };
  const marked = new Map<string, Range>();
  const marks: Marks = {
    add: (id, r) => void marked.set(id, r),
    remove: (id) => marked.delete(id),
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
    // Every reading a second after the last: the card is armed by its first click.
    now: (() => {
      let t = 0;
      return () => (t += 1000);
    })(),
  });
  const live = () => roots.filter((r) => r.host.isConnected) as unknown as HTMLElement[];
  return {
    staged,
    other,
    items,
    dropped,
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
      fireEvent.click(within(w.toolbar()!).getByRole('radio', { name: stanceName('Disagree') }));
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

  it('the bar draws its stance picker in the style the card opened with', async () => {
    w = world();
    w.state.stanceStyle = 'face';
    await captureWithCard(w, 'one');
    expect(within(w.toolbar()!).getByRole('radiogroup', { name: 'Stance' }).getAttribute('data-appearance')).toBe('face');
  });

  it('opened again after Done, the bar takes the style changed in options meanwhile', async () => {
    w = world();
    w.state.stanceStyle = 'emoji';
    await captureWithCard(w, 'one');
    const bar = () => within(w.toolbar()!).getByRole('radiogroup', { name: 'Stance' });
    expect(bar().getAttribute('data-appearance')).toBe('emoji');
    await act(async () => {
      fireEvent.click(within(w.toolbar()!).getByRole('button', { name: 'Done' }));
    });
    w.state.stanceStyle = 'icon-label';
    await captureWithCard(w, 'three');
    expect(bar().getAttribute('data-appearance')).toBe('icon-label');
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

describe('capture-mode toolbar: Pick element, Whole page, Note', () => {
  const settle = () =>
    act(async () => {
      await new Promise((r) => setTimeout(r, 0));
      await new Promise((r) => setTimeout(r, 0));
    });
  const button = (name: string) => within(w.toolbar()!).getByRole('button', { name });

  async function on() {
    await act(async () => w.mode.start({ captureId: 'c0', stance: 'agree' }));
  }

  it('the toolbar offers Highlight, Pick element, Note, Whole page, the stance and Done', async () => {
    w = world();
    await on();
    for (const name of ['Highlight', 'Pick element', 'Pick items', 'Note', 'Whole page', 'Done']) expect(button(name)).toBeTruthy();
  });

  describe('Pick items', () => {
    const bar = () => within(w.toolbar()!).queryByRole('group', { name: 'Items' });
    const outlines = () => Array.from(w.toolbar()!.querySelectorAll('[data-candidate]'));

    async function pickItems() {
      document.body.innerHTML = SEARCH_LIST;
      w = world();
      await on();
      await act(async () => {
        fireEvent.click(button('Pick items'));
      });
    }

    it('no bar and no outlines before the first pick; then candidates outlined, the bar in the same closed root', async () => {
      await pickItems();
      expect(button('Pick items').getAttribute('aria-pressed')).toBe('true');
      expect(bar()).toBeNull();
      expect(outlines()).toEqual([]);
      await act(async () => {
        userClick(document.querySelector('li.result:nth-child(2) h3 a')!);
      });
      await settle();
      expect(w.items).toHaveLength(1);
      expect(w.items[0]).toMatchObject({ stance: 'agree', items: [{ fields: { title: 'Otter dens' } }] });
      expect(outlines().map((o) => o.getAttribute('data-candidate'))).toEqual(['', 'selected', '', '']);
      expect(within(bar()!).getByText('1 selected')).toBeTruthy();
      expect(within(bar()!).getByRole('button', { name: 'All across pages' })).toHaveProperty('disabled', true);
      // Outlines, bar and toolbar share capture mode's one shadow root.
      expect(w.toolbar()!.querySelector('[aria-label="Capture mode"]')).toBeTruthy();
    });

    it('All M on this page stages the rest in one batch; the count follows', async () => {
      await pickItems();
      await act(async () => {
        userClick(document.querySelector('li.result h3 a')!);
      });
      await settle();
      await act(async () => {
        fireEvent.click(within(bar()!).getByRole('button', { name: 'All 4 on this page' }));
      });
      await settle();
      expect(w.items.map((d) => d.items.length)).toEqual([1, 3]);
      expect(within(bar()!).getByText('4 selected')).toBeTruthy();
      expect(within(bar()!).getByRole('button', { name: 'All 4 on this page' })).toHaveProperty('disabled', true);
      expect(w.mode.items.scope()).toEqual({ selected: 4, onPage: 4 });
    });

    it('All 51 on this page asks on the bar first: the count and the embedder; Cancel stages nothing, Select 51 stages the rest', async () => {
      document.body.innerHTML = longList(51);
      w = world();
      await on();
      await act(async () => {
        fireEvent.click(button('Pick items'));
      });
      await act(async () => {
        userClick(document.querySelector('li.result h3 a')!);
      });
      await settle();
      await act(async () => {
        fireEvent.click(within(bar()!).getByRole('button', { name: 'All 51 on this page' }));
      });
      await settle();
      const question = within(bar()!).getByRole('status');
      expect(question.textContent).toContain('Select 51 items? Each is its own ingest run on the server (embedder: local).');
      expect(w.items).toHaveLength(1);
      await act(async () => {
        fireEvent.click(within(bar()!).getByRole('button', { name: 'Cancel' }));
      });
      expect(within(bar()!).queryByRole('status')).toBeNull();
      expect(w.items).toHaveLength(1);
      await act(async () => {
        fireEvent.click(within(bar()!).getByRole('button', { name: 'All 51 on this page' }));
      });
      await settle();
      await act(async () => {
        fireEvent.click(within(bar()!).getByRole('button', { name: 'Select 51' }));
      });
      await settle();
      expect(w.items.map((d) => [d.items.length, d.confirmed])).toEqual([
        [1, undefined],
        [50, true],
      ]);
      expect(within(bar()!).getByText('51 selected')).toBeTruthy();
    });

    it('a field toggle on the bar restages the selection without that field', async () => {
      await pickItems();
      await act(async () => {
        userClick(document.querySelector('li.result h3 a')!);
      });
      await settle();
      await act(async () => {
        fireEvent.click(within(bar()!).getByRole('button', { name: 'Summary' }));
      });
      await settle();
      expect(w.dropped).toHaveLength(1);
      expect(w.items[1].items[0].fields.summary).toBeUndefined();
    });

    it('× in the sidebar (the worker’s unmark) deselects the item here', async () => {
      await pickItems();
      await act(async () => {
        userClick(document.querySelector('li.result h3 a')!);
      });
      await settle();
      await act(async () => {
        expect(w.mode.unmark('i1-0')).toBe(true);
      });
      expect(within(bar()!).getByText('0 selected')).toBeTruthy();
    });

    it('Esc inside the bar: the first disarms the picker, the second leaves capture mode; the items stay staged', async () => {
      await pickItems();
      await act(async () => {
        userClick(document.querySelector('li.result h3 a')!);
      });
      await settle();
      const escInBar = () =>
        act(async () => {
          fireEvent.keyDown(within(bar()!).getByRole('button', { name: 'All 4 on this page' }), { key: 'Escape' });
        });
      await escInBar();
      expect(w.mode.active).toBe(true);
      expect(button('Pick items').getAttribute('aria-pressed')).toBe('false');
      await escInBar();
      expect(w.mode.active).toBe(false);
      expect(w.dropped).toEqual([]);
      expect(w.mode.items.scope().selected).toBe(1);
    });

    it('Pick items and Pick element are one at a time', async () => {
      await pickItems();
      await act(async () => {
        fireEvent.click(button('Pick element'));
      });
      expect(button('Pick items').getAttribute('aria-pressed')).toBe('false');
      await act(async () => {
        fireEvent.click(button('Pick items'));
      });
      expect(button('Pick element').getAttribute('aria-pressed')).toBe('false');
    });
  });

  it('Pick element stays armed between picks: each pick stages the element by selector only and marks it', async () => {
    w = world();
    await on();
    await act(async () => {
      fireEvent.click(button('Pick element'));
    });
    expect(button('Pick element').getAttribute('aria-pressed')).toBe('true');
    await act(async () => {
      userClick(document.getElementById('t')!);
    });
    await settle();
    await act(async () => {
      userClick(document.querySelector('#u li')!);
    });
    await settle();
    expect(w.other.map((o) => o.method)).toEqual(['stageElement', 'stageElement']);
    // The selector and the stance: no element text crosses to the worker.
    expect(Object.keys(w.other[0].draft).sort()).toEqual(['selector', 'stance']);
    expect(document.querySelector((w.other[0].draft as ElementDraft).selector)).toBe(document.getElementById('t'));
    expect(w.other[0].draft).toMatchObject({ stance: 'agree' });
    expect(button('Pick element').getAttribute('aria-pressed')).toBe('true');
    expect([...w.marked.keys()]).toEqual(['e1', 'e2']);
    expect(w.marked.get('e1')!.toString()).toBe('1');
  });

  it('Esc disarms the picker without leaving capture mode or discarding; a second Esc leaves', async () => {
    w = world();
    await on();
    await act(async () => {
      fireEvent.click(button('Pick element'));
    });
    await act(async () => {
      userClick(document.getElementById('t')!);
    });
    await settle();
    await act(async () => {
      userKey(document, 'Escape');
    });
    await settle();
    expect(w.mode.active).toBe(true);
    expect(button('Pick element').getAttribute('aria-pressed')).toBe('false');
    expect([...w.marked.keys()]).toEqual(['e1']);
    await esc();
    expect(w.mode.active).toBe(false);
    expect([...w.marked.keys()]).toEqual(['e1']);
  });

  it('a toolbar click while armed is not taken as a pick', async () => {
    w = world();
    await on();
    await act(async () => {
      fireEvent.click(button('Pick element'));
    });
    await act(async () => {
      userClick((w.toolbar() as unknown as ShadowRoot).host);
    });
    await act(async () => {
      fireEvent.click(button('Pick element'));
    });
    await settle();
    expect(w.other).toEqual([]);
    expect(button('Pick element').getAttribute('aria-pressed')).toBe('false');
  });

  it('Whole page stages the page with the toolbar stance; nothing of the page goes with it', async () => {
    w = world();
    await on();
    await act(async () => {
      fireEvent.click(button('Whole page'));
    });
    await settle();
    expect(w.other).toEqual([{ method: 'stagePage', draft: { stance: 'agree' } }]);
  });

  it('Note stages the typed text with the toolbar stance, then clears it', async () => {
    w = world();
    await on();
    await act(async () => {
      fireEvent.click(button('Note'));
    });
    const field = within(w.toolbar()!).getByRole('textbox', { name: 'Note' });
    await act(async () => {
      fireEvent.change(field, { target: { value: 'check the second table' } });
    });
    await act(async () => {
      fireEvent.click(button('Add note'));
    });
    await settle();
    expect(w.other).toEqual([{ method: 'stageNote', draft: { text: 'check the second table', stance: 'agree' } }]);
    expect((within(w.toolbar()!).getByRole('textbox', { name: 'Note' }) as HTMLTextAreaElement).value).toBe('');
  });

  it('the note field says who can read the note: it becomes the inbox item', async () => {
    w = world();
    await on();
    await act(async () => {
      fireEvent.click(button('Note'));
    });
    const field = within(w.toolbar()!).getByRole('textbox', { name: 'Note' });
    const hint = (w.toolbar() as unknown as ShadowRoot).getElementById(field.getAttribute('aria-describedby')!);
    expect(hint?.textContent).toBe(INBOX_TEXT_NOTICE);
    expect(INBOX_TEXT_NOTICE).toBe('Saved as the inbox item; people it is shared with can read it.');
  });

  it('the toolbar is held by the shared Card', async () => {
    w = world();
    await on();
    expect(within(w.toolbar()!).getByRole('group', { name: 'Capture mode' }).getAttribute('data-slot')).toBe('card');
  });

  it('an empty note stages nothing', async () => {
    w = world();
    await on();
    await act(async () => {
      fireEvent.click(button('Note'));
    });
    await act(async () => {
      fireEvent.click(button('Add note'));
    });
    await settle();
    expect(w.other).toEqual([]);
  });

  it('a refused stage shows the refusal on the toolbar', async () => {
    w = world();
    await on();
    w.state.refuse = Object.assign(new Error('Private windows are not captured.'), { name: 'CaptureRefused' });
    await act(async () => {
      fireEvent.click(button('Whole page'));
    });
    await settle();
    expect(within(w.toolbar()!).getByRole('alert').textContent).toBe('Private windows are not captured.');
  });

  it('untrusted clicks on Pick element, Note and Whole page do nothing', async () => {
    w = world({ trust: 'browser' });
    await on();
    for (const name of ['Pick element', 'Whole page', 'Note']) {
      await act(async () => {
        fireEvent.click(button(name));
      });
    }
    await settle();
    expect(w.other).toEqual([]);
    expect(button('Pick element').getAttribute('aria-pressed')).toBe('false');
    expect(within(w.toolbar()!).queryByRole('textbox', { name: 'Note' })).toBeNull();
  });

  it('an untrusted click on the page while armed picks nothing', async () => {
    w = world();
    await on();
    await act(async () => {
      fireEvent.click(button('Pick element'));
    });
    await act(async () => {
      fireEvent.click(document.getElementById('t')!);
    });
    await settle();
    expect(w.other).toEqual([]);
  });

  it('unmark answers whether the capture had a mark here', async () => {
    w = world();
    await captureWithCard(w, 'one');
    expect(w.mode.unmark('c1')).toBe(true);
    expect(w.mode.unmark('c1')).toBe(false);
  });
});
