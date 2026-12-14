/**
 * Pick items in the page (FR-24): the first click finds the list and
 * stages the clicked item; candidates toggle on click; all on this page
 * stages the rest in one batch; field toggles restage the selection; only
 * the user's own clicks act; nothing is sent from the page.
 */
import { fireEvent } from '@testing-library/react';
import type { ItemsDraft, UnstageItemsDraft } from '../../models/item-draft';
import { GRID, IRREGULAR, NO_LIST, SEARCH_LIST, longList } from '../../../tests/fixtures/item-lists';
import type { PageCaptureService } from '../../services/page-capture';
import { itemsOffText } from '../../models/item-draft';
import { createItemPicker, NO_LIST_TEXT, type ItemPicker } from './session';

const $ = (sel: string) => document.querySelector(sel)!;
const live: ItemPicker[] = [];

function world({ trusted = true, refuse, off }: { trusted?: boolean; refuse?: Error; off?: (link: string) => boolean } = {}) {
  const staged: ItemsDraft[] = [];
  const dropped: UnstageItemsDraft[] = [];
  let n = 0;
  const state = { refuse };
  const service: Pick<PageCaptureService, 'stageItems' | 'unstageItems'> = {
    async stageItems(d: ItemsDraft) {
      if (state.refuse) throw state.refuse;
      staged.push(d);
      // As the worker answers an item whose link the domain lists refuse: no id, counted.
      const refused = d.items.map((i) => !!off?.(i.fields.link ?? ''));
      return {
        captureIds: refused.map((r) => (r ? null : `i${++n}`)),
        refused: { domain: refused.filter(Boolean).length },
        embedding: 'local' as const,
      };
    },
    async unstageItems(d: UnstageItemsDraft) {
      dropped.push(d);
      return { removed: d.captureIds.length };
    },
  };
  let changes = 0;
  const ui = document.createElement('div');
  document.documentElement.append(ui);
  const picker: ItemPicker = createItemPicker({
    service,
    doc: document,
    stance: () => 'lean-agree',
    exclude: () => [ui],
    onChange: () => changes++,
    ...(trusted ? { isTrusted: () => true } : {}),
  });
  live.push(picker);
  /** A click as the browser delivers it, then the staging it started. */
  const click = async (el: Element) => {
    fireEvent.click(el);
    await new Promise((r) => setTimeout(r, 0));
  };
  return { picker, service, staged, dropped, click, ui, state, changes: () => changes };
}

afterEach(() => {
  live.splice(0).forEach((p) => p.stop());
  document.documentElement.querySelectorAll(':scope > div').forEach((d) => d.remove());
});

describe('item picker', () => {
  it('the first click finds the list: every sibling a candidate, the clicked one staged with its fields', async () => {
    document.body.innerHTML = SEARCH_LIST;
    const w = world();
    w.picker.arm();
    await w.click($('li.result:nth-child(2) h3 a'));
    expect(w.picker.candidates().map((c) => c.selected)).toEqual([false, true, false, false]);
    expect(w.staged).toHaveLength(1);
    expect(w.staged[0]).toEqual({
      stance: 'lean-agree',
      items: [
        {
          content: expect.stringContaining('Otter dens'),
          fields: { title: 'Otter dens', link: `${location.origin}/p/2`, authors: 'B. Enhydra', date: '2025-11-12', summary: 'Where otters rest.' },
        },
      ],
    });
    expect(w.picker.fields().mapped).toEqual(['title', 'link', 'authors', 'date', 'summary']);
    expect(w.picker.scope()).toEqual({ selected: 1, onPage: 4 });
  });

  it('a click toggles a candidate: staged, then dropped again by its capture id', async () => {
    document.body.innerHTML = GRID;
    const w = world();
    w.picker.arm();
    await w.click($('div.card:nth-child(1) p'));
    await w.click($('div.card:nth-child(3) img'));
    expect(w.picker.scope()).toEqual({ selected: 2, onPage: 5 });
    await w.click($('div.card:nth-child(3) h2'));
    expect(w.dropped).toEqual([{ captureIds: ['i2'] }]);
    expect(w.picker.scope()).toEqual({ selected: 1, onPage: 5 });
  });

  it('all on this page stages the M − N candidates left in one batch', async () => {
    document.body.innerHTML = IRREGULAR;
    const w = world();
    w.picker.arm();
    await w.click($('div.item h3 a'));
    await expect(w.picker.selectAll()).resolves.toEqual({ selected: 4, onPage: 4 });
    expect(w.staged.map((d) => d.items.length)).toEqual([1, 3]);
    // The item missing a byline goes without one.
    expect(w.staged[1].items[1].fields).toEqual({ title: 'Three', link: `${location.origin}/r/3`, summary: 'No author here.' });
    // Again: nothing left to stage.
    await w.picker.selectAll();
    expect(w.staged).toHaveLength(2);
  });

  it('a field toggled off restages the selection without it', async () => {
    document.body.innerHTML = SEARCH_LIST;
    const w = world();
    w.picker.arm();
    await w.click($('li.result h3 a'));
    await w.picker.toggleField('summary');
    expect(w.picker.fields().enabled.has('summary')).toBe(false);
    expect(w.dropped).toEqual([{ captureIds: ['i1'] }]);
    expect(w.staged[1].items[0].fields.summary).toBeUndefined();
    expect(w.picker.scope().selected).toBe(1);
  });

  it('a click with no list around it says so and stages nothing', async () => {
    document.body.innerHTML = NO_LIST;
    const w = world();
    w.picker.arm();
    await w.click($('#only'));
    expect(w.picker.error).toBe(NO_LIST_TEXT);
    expect(w.staged).toEqual([]);
  });

  it('a refusal from the worker is shown; nothing is selected', async () => {
    document.body.innerHTML = SEARCH_LIST;
    const refusal = Object.assign(new Error('500 captures are already waiting.'), { name: 'StagingFull' });
    const w = world({ refuse: refusal });
    w.picker.arm();
    await w.click($('li.result h3 a'));
    expect(w.picker.error).toBeTruthy();
    expect(w.picker.scope().selected).toBe(0);
  });

  it('items whose link capture is off for are not selected, and the bar says how many', async () => {
    document.body.innerHTML = IRREGULAR;
    const w = world({ off: (link) => /\/r\/[23]$/.test(link) });
    w.picker.arm();
    await w.click($('div.item h3 a'));
    expect(w.picker.error).toBeNull();
    await w.picker.selectAll();
    expect(w.picker.scope()).toEqual({ selected: 2, onPage: 4 });
    expect(w.picker.error).toBe(itemsOffText(2));
    // The next pick clears it.
    await w.click($('div.item h3 a'));
    expect(w.picker.error).toBeNull();
  });

  it('itemsOffText counts one item or several', () => {
    expect(itemsOffText(1)).toBe('1 item links to a site capture is off for in Options, so it was not staged.');
    expect(itemsOffText(3)).toBe('3 items link to sites capture is off for in Options, so they were not staged.');
  });

  it('a click is swallowed: the page link does not get it', async () => {
    document.body.innerHTML = SEARCH_LIST;
    const w = world();
    const seen = jest.fn();
    $('li.result h3 a').addEventListener('click', seen);
    w.picker.arm();
    await w.click($('li.result h3 a'));
    expect(seen).not.toHaveBeenCalled();
  });

  it('only the user’s clicks act: a page-dispatched click stages nothing', async () => {
    document.body.innerHTML = SEARCH_LIST;
    const w = world({ trusted: false });
    w.picker.arm();
    await w.click($('li.result h3 a'));
    expect(w.staged).toEqual([]);
  });

  it('disarmed (or Esc), clicks reach the page again; the selection stays', async () => {
    document.body.innerHTML = SEARCH_LIST;
    const w = world();
    w.picker.arm();
    await w.click($('li.result h3 a'));
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(w.picker.armed).toBe(false);
    await w.click($('li.result:nth-child(2) h3 a'));
    expect(w.staged).toHaveLength(1);
    expect(w.picker.scope().selected).toBe(1);
  });

  it('clicks on capture mode’s own UI are not picks', async () => {
    document.body.innerHTML = SEARCH_LIST;
    const w = world();
    const button = document.createElement('button');
    w.ui.append(button);
    w.picker.arm();
    await w.click(button);
    expect(w.staged).toEqual([]);
    expect(w.picker.error).toBeNull();
  });

  it('forget: a capture removed in the sidebar is no longer selected here', async () => {
    document.body.innerHTML = SEARCH_LIST;
    const w = world();
    w.picker.arm();
    await w.click($('li.result h3 a'));
    expect(w.picker.forget('i1')).toBe(true);
    expect(w.picker.forget('i1')).toBe(false);
    expect(w.picker.scope().selected).toBe(0);
  });

  describe('more than 50 items at once asks first (spend bound)', () => {
    const first = 'li.result:nth-child(1) h3 a';

    it('all 50 on this page stages without asking', async () => {
      document.body.innerHTML = longList(50);
      const w = world();
      w.picker.arm();
      await w.click($(first));
      await w.picker.selectAll();
      expect(w.picker.confirmation()).toBeNull();
      expect(w.staged.map((d) => d.items.length)).toEqual([1, 49]);
      expect(w.staged[1].confirmed).toBeUndefined();
    });

    it('all 51 on this page asks with the count and the embedder before anything is staged', async () => {
      document.body.innerHTML = longList(51);
      const w = world();
      w.picker.arm();
      await w.click($(first));
      await expect(w.picker.selectAll()).resolves.toEqual({ selected: 1, onPage: 51 });
      expect(w.picker.confirmation()).toEqual({ count: 51, embedding: 'local' });
      expect(w.staged).toHaveLength(1);
    });

    it('confirmed, the rest is staged in one batch marked confirmed', async () => {
      document.body.innerHTML = longList(51);
      const w = world();
      w.picker.arm();
      await w.click($(first));
      await w.picker.selectAll();
      await w.picker.confirm();
      expect(w.picker.confirmation()).toBeNull();
      expect(w.staged.map((d) => [d.items.length, d.confirmed])).toEqual([
        [1, undefined],
        [50, true],
      ]);
      expect(w.picker.scope()).toEqual({ selected: 51, onPage: 51 });
    });

    it('declined, nothing is staged and the question goes', async () => {
      document.body.innerHTML = longList(51);
      const w = world();
      w.picker.arm();
      await w.click($(first));
      await w.picker.selectAll();
      w.picker.cancel();
      expect(w.picker.confirmation()).toBeNull();
      expect(w.staged).toHaveLength(1);
      expect(w.picker.scope().selected).toBe(1);
    });

    it('already confirmed in the sidebar, all on this page stages without asking again', async () => {
      document.body.innerHTML = longList(51);
      const w = world();
      w.picker.arm();
      await w.click($(first));
      await w.picker.selectAll({ confirmed: true });
      expect(w.picker.confirmation()).toBeNull();
      expect(w.staged[1]).toMatchObject({ confirmed: true });
      expect(w.staged[1].items).toHaveLength(50);
    });

    it('a field toggle that would restage 51 asks first; nothing is dropped until confirmed', async () => {
      document.body.innerHTML = longList(51);
      const w = world();
      w.picker.arm();
      await w.click($(first));
      await w.picker.selectAll({ confirmed: true });
      await w.picker.toggleField('summary');
      expect(w.picker.confirmation()).toEqual({ count: 51, embedding: 'local' });
      expect(w.dropped).toEqual([]);
      expect(w.picker.fields().enabled.has('summary')).toBe(true);
      await w.picker.confirm();
      expect(w.picker.fields().enabled.has('summary')).toBe(false);
      expect(w.dropped[0].captureIds).toHaveLength(51);
      expect(w.staged[2]).toMatchObject({ confirmed: true });
      expect(w.staged[2].items).toHaveLength(51);
    });

    it('the embedder the worker has not learnt is shown as not known', async () => {
      document.body.innerHTML = longList(51);
      const w = world();
      const stage = w.service.stageItems;
      w.service.stageItems = async (d) => ({ ...(await stage(d)), embedding: null });
      w.picker.arm();
      await w.click($(first));
      await w.picker.selectAll();
      expect(w.picker.confirmation()).toEqual({ count: 51, embedding: null });
    });
  });
});
