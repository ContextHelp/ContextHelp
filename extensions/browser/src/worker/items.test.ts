/** @jest-environment node */
/**
 * Item staging (FR-24): each picked item becomes a pending capture of kind
 * `item` in the current sitting, through the worker, under the refusals of
 * `stageSelection` (incognito, the server's own pages, the sender's origin,
 * the domain lists, the 500 pending cap). The worker checks and bounds
 * every field; the list is the sender's page; nothing is counted or sent
 * until "Capture N".
 */
import { CaptureOff } from '../models/outbound';
import {
  CONFIRM_ITEMS_ABOVE,
  MAX_ITEM_CONTENT_BYTES,
  MAX_ITEM_LINE_CHARS,
  MAX_ITEMS_PER_STAGE,
  type ItemsDraft,
} from '../models/item-draft';
import { DAILY_CAPTURE_LIMIT } from '../models/daily-limit';
import { PENDING_CAPTURE_LIMIT, StagingFull } from './capture';
import { checkItemsDraft, itemSource } from './items';
import { DraftTooLarge } from './page-staging';
import { SERVER, world, type World } from './testing/capture-world';

const LIST = 'https://papers.example.com/search?q=otters&utm_source=feed';
const LIST_N = 'https://papers.example.com/search?q=otters';
const FROM = { tabId: 3, url: `${LIST}#top` };

const DRAFT: ItemsDraft = {
  stance: 'agree',
  items: [
    {
      content: 'Tool use in sea otters A. Lutra',
      fields: {
        title: 'Tool use in sea otters',
        link: 'https://papers.example.com/p/1?utm_source=x#abs',
        authors: 'A. Lutra',
        date: '2026-03-01',
        summary: 'Sea otters crack shellfish on rocks.',
      },
    },
    { content: 'Otter dens B. Enhydra', fields: { title: 'Otter dens', link: 'https://papers.example.com/p/2' } },
  ],
};

function at(w: World, facts: { url?: string; incognito?: boolean } = {}) {
  w.tabFacts.set(FROM.tabId, { url: LIST, incognito: false, title: 'Results', ...facts });
}

describe('stageItems', () => {
  it('stages one pending item capture per item: list from the sender page, source from the normalized link', async () => {
    const w = world();
    at(w);
    const { captureIds } = await w.worker.stageItems(FROM, DRAFT);
    expect(captureIds).toHaveLength(2);
    const c = (await w.captures.get(captureIds[0]))!;
    expect(c).toMatchObject({
      kind: 'item',
      state: 'pending',
      title: 'Tool use in sea otters',
      sourceKey: 'https://papers.example.com/p/1',
      stance: 'agree',
      serverOrigin: SERVER,
      fields: { ...DRAFT.items[0].fields, link: 'https://papers.example.com/p/1' },
      listRef: { url: LIST_N, query: 'otters', pages: [LIST_N] },
    });
    expect(await w.captures.body(captureIds[0])).toBe('Tool use in sea otters A. Lutra');
    // The worker never asks the page for anything: the items came with the draft.
    expect(w.extracted).toEqual([]);
  });

  it('counts nothing and sends nothing until Capture N; then one POST /capture/item per item', async () => {
    const w = world();
    at(w);
    const { captureIds } = await w.worker.stageItems(FROM, DRAFT);
    await w.jobs.settled();
    expect(w.calls).toEqual([]);
    expect(await w.limit.used(SERVER)).toBe(0);
    await w.send(...captureIds);
    expect(w.calls.map((c) => c.path)).toEqual(['/api/v1/capture/item', '/api/v1/capture/item']);
    expect(w.calls[1].body).toMatchObject({
      content: 'Otter dens B. Enhydra',
      source: 'https://papers.example.com/p/2',
      list: { url: LIST_N, query: 'otters', pages: [LIST_N] },
    });
    expect(await w.limit.used(SERVER)).toBe(2);
  });

  it('a list URL with no known search parameter sends no query', async () => {
    const w = world();
    at(w, { url: 'https://papers.example.com/latest?page=2' });
    const { captureIds } = await w.worker.stageItems({ tabId: 3, url: 'https://papers.example.com/latest?page=2' }, DRAFT);
    expect((await w.captures.get(captureIds[0]))!.listRef).toEqual({
      url: 'https://papers.example.com/latest?page=2',
      pages: ['https://papers.example.com/latest?page=2'],
    });
  });

  it('an item without a usable link has no source and no link field; its title falls back to its text', async () => {
    const w = world();
    at(w);
    const { captureIds } = await w.worker.stageItems(FROM, {
      stance: null,
      items: [{ content: 'Just text, no link at all', fields: { link: 'javascript:alert(1)' } }],
    });
    const c = (await w.captures.get(captureIds[0]))!;
    expect(c.sourceKey).toBe('');
    expect(c.fields).toEqual({});
    expect(c.title).toBe('Just text, no link at all');
    expect(c.stance).toBeUndefined();
  });

  it('url, source, list, hints or tab fields the page puts in the draft are never read', async () => {
    const w = world();
    at(w);
    const planted = {
      ...DRAFT,
      url: 'https://bank.example/',
      list: { url: 'https://bank.example/' },
      hints: ['planted'],
      tabId: 99,
      items: [{ ...DRAFT.items[0], source: 'https://bank.example/x', fields: { ...DRAFT.items[0].fields, extra: 'planted' } }],
    } as unknown as ItemsDraft;
    const { captureIds } = await w.worker.stageItems(FROM, planted);
    const c = (await w.captures.get(captureIds[0]))!;
    expect(JSON.stringify(c)).not.toContain('bank.example');
    expect(JSON.stringify(c)).not.toContain('planted');
    expect(c.hints).toEqual([]);
  });

  it('the profile is the worker\'s, stamped from the settings; a profile in the draft is never read', async () => {
    const w = world();
    at(w);
    w.settings.profile = 'research';
    const planted = { ...DRAFT, profile: 'planted' } as unknown as ItemsDraft;
    const { captureIds } = await w.worker.stageItems(FROM, planted);
    for (const id of captureIds) expect((await w.captures.get(id))?.profile).toBe('research');
  });

  it('a profile that cannot be known refuses before anything is stored', async () => {
    const w = world();
    at(w);
    w.settings.profile = null;
    await expect(w.worker.stageItems(FROM, DRAFT)).rejects.toMatchObject({ name: 'SettingsUnavailable' });
    expect(await w.captures.list()).toEqual([]);
  });

  it('the same item picked again within the window answers the earlier capture', async () => {
    const w = world();
    at(w);
    const a = await w.worker.stageItems(FROM, { ...DRAFT, items: [DRAFT.items[0]] });
    const b = await w.worker.stageItems(FROM, { ...DRAFT, items: [DRAFT.items[0]] });
    expect(b.captureIds).toEqual(a.captureIds);
    expect(await w.captures.list()).toHaveLength(1);
  });

  describe('more than 50 items at once need the user\'s yes (spend bound)', () => {
    const many = (n: number, confirmed?: boolean): ItemsDraft => ({
      stance: null,
      items: Array.from({ length: n }, (_, i) => ({ content: `Paper ${i}`, fields: { title: `Paper ${i}`, link: `https://papers.example.com/p/${i}` } })),
      ...(confirmed === undefined ? {} : { confirmed }),
    });

    it('the bound is 50', () => {
      expect(CONFIRM_ITEMS_ABOVE).toBe(50);
    });

    it('50 items stage without a yes; the answer names the embedder kind the worker knows', async () => {
      const w = world();
      at(w);
      w.embeddings.set(SERVER, 'local');
      const r = await w.worker.stageItems(FROM, many(50));
      expect(r.captureIds).toHaveLength(50);
      expect(r.embedding).toBe('local');
    });

    it('51 items without a yes are refused whole: NeedsConfirmation, nothing stored', async () => {
      const w = world();
      at(w);
      await expect(w.worker.stageItems(FROM, many(51))).rejects.toMatchObject({ name: 'NeedsConfirmation' });
      await expect(w.worker.stageItems(FROM, many(51, false))).rejects.toMatchObject({ name: 'NeedsConfirmation' });
      expect(await w.captures.list()).toEqual([]);
    });

    it('51 items with a yes stage; an embedder not known yet is null', async () => {
      const w = world();
      at(w);
      const r = await w.worker.stageItems(FROM, many(51, true));
      expect(r.captureIds).toHaveLength(51);
      expect(r.embedding).toBeNull();
    });

    it('a page refused for staging gets the refusal, not the question', async () => {
      const w = world();
      at(w, { incognito: true });
      await expect(w.worker.stageItems(FROM, many(51))).rejects.toMatchObject({ name: 'CaptureRefused' });
    });

    it('a confirmed flag that is not a boolean is refused', () => {
      expect(() => checkItemsDraft({ ...many(1), confirmed: 'yes' })).toThrow(TypeError);
    });
  });

  describe('refusals, before anything is stored', () => {
    it('an incognito tab', async () => {
      const w = world();
      at(w, { incognito: true });
      await expect(w.worker.stageItems(FROM, DRAFT)).rejects.toMatchObject({ name: 'CaptureRefused', reason: 'incognito' });
      expect(await w.captures.list()).toEqual([]);
    });

    it('a page on the configured server', async () => {
      const w = world();
      at(w, { url: `${SERVER}/objects` });
      await expect(w.worker.stageItems({ tabId: 3, url: `${SERVER}/objects` }, DRAFT)).rejects.toMatchObject({
        name: 'CaptureRefused',
        reason: 'server',
      });
      expect(await w.captures.list()).toEqual([]);
    });

    it('a sending document on another origin than the tab', async () => {
      const w = world();
      at(w, { url: 'https://other.example/x' });
      await expect(w.worker.stageItems(FROM, DRAFT)).rejects.toMatchObject({ name: 'CaptureRefused', reason: 'origin' });
      expect(await w.captures.list()).toEqual([]);
    });

    it('a page the domain lists refuse', async () => {
      const w = world();
      at(w);
      w.settings.rules.domainDeny = ['papers.example.com'];
      await expect(w.worker.stageItems(FROM, DRAFT)).rejects.toBeInstanceOf(CaptureOff);
      expect(await w.captures.list()).toEqual([]);
    });

    it(`a batch that would pass ${PENDING_CAPTURE_LIMIT} pending is refused whole: StagingFull`, async () => {
      const w = world();
      at(w);
      const many = (n: number, tag: string) => ({
        stance: null,
        items: Array.from({ length: n }, (_, i) => ({ content: `${tag} ${i}`, fields: {} })),
        confirmed: true,
      });
      await w.worker.stageItems(FROM, many(PENDING_CAPTURE_LIMIT - 1, 'a'));
      await expect(w.worker.stageItems(FROM, many(2, 'b'))).rejects.toBeInstanceOf(StagingFull);
      expect(await w.captures.list()).toHaveLength(PENDING_CAPTURE_LIMIT - 1);
      await expect(w.worker.stageItems(FROM, many(1, 'c'))).resolves.toMatchObject({ captureIds: [expect.any(String)] });
      // More items than the cap in one gesture: refused whole, nothing read.
      const x = world();
      at(x);
      await expect(x.worker.stageItems(FROM, many(MAX_ITEMS_PER_STAGE + 1, 'd'))).rejects.toBeInstanceOf(StagingFull);
      expect(await x.captures.list()).toEqual([]);
    });

    it.each<[string, unknown]>([
      ['not an object', 'x'],
      ['no items', { stance: null, items: [] }],
      ['items not a list', { stance: null, items: 'x' }],
      ['an empty item text', { stance: null, items: [{ content: '  ', fields: {} }] }],
      ['an item text not a string', { stance: null, items: [{ content: 1, fields: {} }] }],
      ['fields not an object', { stance: null, items: [{ content: 'x', fields: 'x' }] }],
      ['a field not a string', { stance: null, items: [{ content: 'x', fields: { authors: ['A'] } }] }],
      ['a stance outside the five', { stance: 'love', items: [{ content: 'x', fields: {} }] }],
    ])('%s: TypeError', async (_, draft) => {
      const w = world();
      at(w);
      await expect(w.worker.stageItems(FROM, draft as ItemsDraft)).rejects.toBeInstanceOf(TypeError);
      expect(await w.captures.list()).toEqual([]);
    });

    it.each<[string, ItemsDraft]>([
      ['an item text', { stance: null, items: [{ content: 'a'.repeat(MAX_ITEM_CONTENT_BYTES + 1), fields: {} }] }],
      ['a title', { stance: null, items: [{ content: 'x', fields: { title: 'a'.repeat(MAX_ITEM_LINE_CHARS + 1) } }] }],
    ])('%s past its limit: DraftTooLarge', async (_, draft) => {
      const w = world();
      at(w);
      await expect(w.worker.stageItems(FROM, draft)).rejects.toBeInstanceOf(DraftTooLarge);
      expect(await w.captures.list()).toEqual([]);
    });
  });
});

describe('checks', () => {
  it('the per-gesture item limit is the pending cap', () => {
    expect(MAX_ITEMS_PER_STAGE).toBe(PENDING_CAPTURE_LIMIT);
    expect(MAX_ITEMS_PER_STAGE).toBe(DAILY_CAPTURE_LIMIT);
  });

  it('itemSource: normalized http(s) links within 512 bytes, else none', () => {
    expect(itemSource('https://U:P@Papers.Example.com/p/1/?utm_medium=x&a=1#f')).toBe('https://papers.example.com/p/1?a=1');
    expect(itemSource('mailto:a@b.c')).toBeUndefined();
    expect(itemSource(`https://x.example/${'a'.repeat(600)}`)).toBeUndefined();
    expect(itemSource(undefined)).toBeUndefined();
  });

  it('checkItemsDraft trims fields and drops empty ones', () => {
    const d = checkItemsDraft({ stance: null, items: [{ content: ' x ', fields: { title: ' T ', date: '  ' } }] });
    expect(d.items).toEqual([{ content: 'x', fields: { title: 'T' } }]);
  });
});
