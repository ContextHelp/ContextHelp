/** @jest-environment node */
/**
 * Item staging (FR-24): each picked item becomes a pending capture of kind
 * `item` in the current sitting, through the worker, under the refusals of
 * `stageSelection` (incognito, the server's own pages, the sender's origin,
 * the domain lists, the 500 pending cap). The worker checks and bounds
 * every field; the list is the sender's page; nothing is counted or sent
 * until "Capture N".
 */
import { CAPTURE_OFF, CaptureOff } from '../models/outbound';
import {
  CONFIRM_ITEMS_ABOVE,
  MAX_ITEM_CONTENT_BYTES,
  MAX_ITEM_LINE_CHARS,
  MAX_ITEMS_PER_STAGE,
  type ItemsDraft,
  type StagedItems,
} from '../models/item-draft';
import { DAILY_CAPTURE_LIMIT } from '../models/daily-limit';
import { DEDUPE_WINDOW_MS, PENDING_CAPTURE_LIMIT, StagingFull } from './capture';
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

/** The ids of a stage that refused nothing. */
async function ids(staged: Promise<StagedItems>): Promise<string[]> {
  const a = await staged;
  expect(a.refused).toEqual({ domain: 0 });
  return a.captureIds as string[];
}

function at(w: World, facts: { url?: string; incognito?: boolean } = {}) {
  w.tabFacts.set(FROM.tabId, { url: LIST, incognito: false, title: 'Results', ...facts });
}

describe('stageItems', () => {
  it('stages one pending item capture per item: list from the sender page, source from the normalized link', async () => {
    const w = world();
    at(w);
    const captureIds = await ids(w.worker.stageItems(FROM, DRAFT));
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
    const captureIds = await ids(w.worker.stageItems(FROM, DRAFT));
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

  it('re-collecting the same list stages every picked item again and sends the same sources: the server dedupes', async () => {
    const w = world();
    at(w);
    const first = await ids(w.worker.stageItems(FROM, DRAFT));
    await w.send(...first);
    w.clock.advance(DEDUPE_WINDOW_MS);
    const again = await ids(w.worker.stageItems(FROM, DRAFT));
    // No "already collected" filter on this device: each picked item is a new pending capture.
    expect(again).toHaveLength(DRAFT.items.length);
    for (const id of again) {
      expect(first).not.toContain(id);
      expect((await w.captures.get(id))?.state).toBe('pending');
    }
    await w.send(...again);
    // Nothing but the item posts: no lookup of what the server already holds.
    expect(w.calls.map((c) => c.path)).toEqual(Array(4).fill('/api/v1/capture/item'));
    const sent = (calls: typeof w.calls) => calls.map((c) => ({ source: c.body.source, list: c.body.list }));
    expect(sent(w.calls.slice(2))).toEqual(sent(w.calls.slice(0, 2)));
    expect(sent(w.calls.slice(0, 2)).map((c) => c.source)).toEqual(['https://papers.example.com/p/1', 'https://papers.example.com/p/2']);
  });

  it('a list URL with no known search parameter sends no query', async () => {
    const w = world();
    at(w, { url: 'https://papers.example.com/latest?page=2' });
    const captureIds = await ids(w.worker.stageItems({ tabId: 3, url: 'https://papers.example.com/latest?page=2' }, DRAFT));
    expect((await w.captures.get(captureIds[0]))!.listRef).toEqual({
      url: 'https://papers.example.com/latest?page=2',
      pages: ['https://papers.example.com/latest?page=2'],
    });
  });

  it('a secret-shaped search in the list URL never leaves the worker in clear: list url, pages and query are redacted', async () => {
    const GH = 'ghp_' + 'f'.repeat(36);
    const page = `https://papers.example.com/search?q=${GH}%20Project%20Nightjar&page=2`;
    const sent = 'https://papers.example.com/search?q=%5BGITHUB_PAT_REDACTED%5D%20%5BREDACTED%5D&page=2';
    const w = world();
    w.settings.rules.redactCustom = ['Project Nightjar'];
    at(w, { url: page });
    const first = await ids(w.worker.stageItems({ tabId: 3, url: page }, { ...DRAFT, items: [DRAFT.items[0]] }));
    const again = await ids(w.worker.stageItems({ tabId: 3, url: page }, { ...DRAFT, items: [DRAFT.items[1]] }));
    // The local copy keeps the list as picked, like other captured text.
    expect((await w.captures.get(first[0]))!.listRef).toEqual({ url: page, query: `${GH} Project Nightjar`, pages: [page] });
    await w.send(...first, ...again);
    expect(w.calls).toHaveLength(2);
    for (const call of w.calls) {
      expect(JSON.stringify(call)).not.toContain(GH);
      expect(JSON.stringify(call)).not.toContain('Nightjar');
      // Same page, same redaction: the same list (the server keys it on url and query).
      expect(call.body).toMatchObject({ list: { url: sent, query: '[GITHUB_PAT_REDACTED] [REDACTED]', pages: [sent] } });
    }
  });

  it('an item without a usable link has no source and no link field; its title falls back to its text', async () => {
    const w = world();
    at(w);
    const captureIds = await ids(w.worker.stageItems(FROM, {
      stance: null,
      items: [{ content: 'Just text, no link at all', fields: { link: 'javascript:alert(1)' } }],
    }));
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
    const captureIds = await ids(w.worker.stageItems(FROM, planted));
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
    const captureIds = await ids(w.worker.stageItems(FROM, planted));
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

  describe('the domain lists apply to each item link', () => {
    const OFF = 'https://elsewhere.test/p/9';
    const mixed = (link: string): ItemsDraft => ({
      stance: null,
      items: [DRAFT.items[1], { content: 'Off-list item', fields: { title: 'Off-list', link } }],
    });

    it.each<[string, Partial<{ domainAllow: string[]; domainDeny: string[] }>, string]>([
      ['a deny match', { domainDeny: ['elsewhere.test'] }, OFF],
      ['an allow-list miss', { domainAllow: ['papers.example.com'] }, OFF],
      ['a denied *.host on the bare host', { domainDeny: ['*.elsewhere.test'] }, OFF],
      ['a denied *.host on a subdomain', { domainDeny: ['*.elsewhere.test'] }, 'https://a.elsewhere.test/p/9'],
    ])('%s: that item is refused, not staged, and counted in the answer; the others stage', async (_, rules, link) => {
      const w = world();
      at(w);
      Object.assign(w.settings.rules, rules);
      const answer = await w.worker.stageItems(FROM, mixed(link));
      expect(answer.captureIds).toEqual([expect.any(String), null]);
      expect(answer.refused).toEqual({ domain: 1 });
      const stored = await w.captures.list();
      expect(stored).toHaveLength(1);
      expect(stored[0]).toMatchObject({ sourceKey: 'https://papers.example.com/p/2' });
      expect(JSON.stringify(stored)).not.toContain('elsewhere');
    });

    it('a link the lists allow stages; an answer with nothing refused counts 0', async () => {
      const w = world();
      at(w);
      w.settings.rules.domainDeny = ['elsewhere.test'];
      const answer = await w.worker.stageItems(FROM, DRAFT);
      expect(answer.captureIds).toEqual([expect.any(String), expect.any(String)]);
      expect(answer.refused).toEqual({ domain: 0 });
    });

    it('every item refused: nothing stored, no sitting opened', async () => {
      const w = world();
      at(w);
      w.settings.rules.domainDeny = ['elsewhere.test'];
      const answer = await w.worker.stageItems(FROM, { stance: null, items: [{ content: 'x', fields: { link: OFF } }] });
      expect(answer).toMatchObject({ captureIds: [null], refused: { domain: 1 } });
      expect(await w.captures.list()).toEqual([]);
    });

    it('a link too long to be a source is still checked', async () => {
      const w = world();
      at(w);
      w.settings.rules.domainDeny = ['elsewhere.test'];
      const long = `${OFF}/${'a'.repeat(600)}`;
      const answer = await w.worker.stageItems(FROM, { stance: null, items: [{ content: 'x', fields: { link: long } }] });
      expect(answer).toMatchObject({ captureIds: [null], refused: { domain: 1 } });
    });

    it('a link too long to be a source keeps its host, re-checked on send and never sent', async () => {
      const w = world();
      at(w);
      const long = `${OFF}/${'a'.repeat(600)}`;
      const [kept, denied] = await ids(
        w.worker.stageItems(FROM, { stance: null, items: [{ content: 'kept', fields: { link: long } }, { content: 'denied', fields: { link: long } }] }),
      );
      expect(await w.captures.get(kept)).toMatchObject({ sourceKey: '', linkHost: 'elsewhere.test' });
      await w.send(kept);
      expect(w.calls).toHaveLength(1);
      expect(JSON.stringify(w.calls[0])).not.toContain('elsewhere');
      // The user denies the link's host after staging, before Capture N.
      w.settings.rules.domainDeny = ['elsewhere.test'];
      await w.send(denied);
      expect(w.calls).toHaveLength(1);
      expect(await w.captures.get(denied)).toMatchObject({ state: 'rejected', error: CAPTURE_OFF });
    });

    it('a link that is not http(s) is not a host the lists name: the item stages without it', async () => {
      const w = world();
      at(w);
      w.settings.rules.domainAllow = ['papers.example.com'];
      const answer = await w.worker.stageItems(FROM, { stance: null, items: [{ content: 'x', fields: { link: 'mailto:a@b.c' } }] });
      expect(answer).toMatchObject({ captureIds: [expect.any(String)], refused: { domain: 0 } });
    });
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
