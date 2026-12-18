/** @jest-environment node */
/**
 * Include anyway: the ingest preview asks the worker to add a
 * dropped block to the pending page capture that holds the tab's preview.
 * The page names the block (a selector) and nothing else; the worker reads
 * the block's markdown itself through the content extract path, appends it
 * to the stored body and the selector to the capture's `include[]`.
 * Identity and refusals are those of the other stage methods; nothing is
 * counted or sent until "Capture N".
 */
import type { ExtractResult } from '../content/protocol';
import { MAX_PREVIEW_INCLUDE, MAX_PREVIEW_SELECTOR } from '../content/protocol';
import { MAX_MARKDOWN_BYTES } from '../models/markdown';
import { CaptureOff, CaptureRefused } from '../models/outbound';
import { NothingToInclude } from './capture';
import type { IncludeDraft } from './page-staging';
import { SERVER, world, type World } from './testing/capture-world';

const FROM = { tabId: 3, url: 'https://example.com/post#intro' };
const TAB_URL = 'https://example.com/post';
const AD = 'div.ad-slot';
const ARTICLE: ExtractResult = { kind: 'page', url: TAB_URL, title: 'A post', content: '# A post\n\nBody text.' };
const BLOCK: ExtractResult = { kind: 'element', url: TAB_URL, title: 'A post', selector: AD, content: 'Sponsored: a widget.' };
const RELATED = 'aside.related';
/** Distinct markdown per block, so the body shows the order blocks went in. */
const BLOCK_TEXT: Record<string, string> = { [AD]: 'Sponsored: a widget.', [RELATED]: 'Related: three more posts.' };

/** The tab as the browser reports it; its content script answers the page, or the block it is asked for. */
function at(w: World, facts: { url?: string; incognito?: boolean } = {}) {
  w.tabFacts.set(FROM.tabId, { url: TAB_URL, incognito: false, title: 'A post · Example', ...facts });
  w.setAnswer((_t, kind, opts) => (kind === 'page' ? ARTICLE : { ...BLOCK, selector: opts?.selector ?? AD }));
}

/** Stage the whole page from the toolbar; it holds the tab's preview. */
async function staged(w: World): Promise<string> {
  at(w);
  const { captureId } = await w.worker.stagePage(FROM, { stance: null });
  w.setHeldPage((tabId, url) => (tabId === FROM.tabId && url === TAB_URL ? captureId : undefined));
  w.extracted.length = 0;
  return captureId;
}

const include = (w: World, draft: unknown = { selector: AD }) => w.worker.include(FROM, draft as IncludeDraft);

describe('include anyway', () => {
  it('the posted body changes exactly by the block markdown; include[] gains the selector', async () => {
    const w = world();
    const id = await staged(w);
    const before = (await w.captures.get(id))!;
    await expect(include(w)).resolves.toEqual({ captureId: id });
    // The worker reads the block itself, in the top frame, as a dropped block.
    expect(w.extracted).toEqual([{ tabId: 3, kind: 'element', opts: { selector: AD, frameId: 0, dropped: true } }]);
    const after = (await w.captures.get(id))!;
    expect(after.include).toEqual([AD]);
    expect(await w.captures.body(id)).toBe(`${ARTICLE.content}\n\n${BLOCK.content}`);
    // Everything else stays as staged: profile, pipeline, key, state; the fingerprint follows the body.
    const { include: _i, fingerprint: _f, updatedAt: _u, ...rest } = after;
    const { fingerprint: _bf, updatedAt: _bu, ...was } = before;
    expect(rest).toEqual(was);
    expect(after.fingerprint).not.toBe(before.fingerprint);

    await w.send(id);
    expect(w.calls).toHaveLength(1);
    expect(w.calls[0]).toMatchObject({ path: '/api/v1/capture/page' });
    expect(w.calls[0].body.content).toBe(`${ARTICLE.content}\n\n${BLOCK.content}`);
    // include[] is the extension's record; the body carries the markdown only.
    expect(w.calls[0].body).not.toHaveProperty('include');
  });

  it('sends and counts nothing before Capture N', async () => {
    const w = world();
    await staged(w);
    await include(w);
    await w.jobs.settled();
    expect(w.calls).toEqual([]);
    expect(await w.limit.used(SERVER)).toBe(0);
  });

  it.each([
    ['the ad, then the related list', [AD, RELATED]],
    ['the related list, then the ad', [RELATED, AD]],
  ])('two blocks (%s): each appended once, in the order included', async (_, order) => {
    const w = world();
    const id = await staged(w);
    w.setAnswer((_t, _k, opts) => ({ ...BLOCK, selector: opts!.selector!, content: BLOCK_TEXT[opts!.selector!] }));
    for (const selector of order) await include(w, { selector });
    expect((await w.captures.get(id))!.include).toEqual(order);
    const body = [ARTICLE.content, ...order.map((s) => BLOCK_TEXT[s])].join('\n\n');
    expect(await w.captures.body(id)).toBe(body);
    await w.send(id);
    expect(w.calls[0].body.content).toBe(body);
  });

  it('a block already included: unchanged, nothing read again', async () => {
    const w = world();
    const id = await staged(w);
    await include(w);
    w.extracted.length = 0;
    await expect(include(w)).resolves.toEqual({ captureId: id });
    expect(w.extracted).toEqual([]);
    expect(await w.captures.body(id)).toBe(`${ARTICLE.content}\n\n${BLOCK.content}`);
  });

  it('markdown, content, profile, pipeline, url or tab the page puts in the request are never read', async () => {
    const w = world();
    const id = await staged(w);
    await include(w, {
      selector: AD,
      markdown: 'planted text',
      content: 'planted text',
      profile: 'planted',
      pipeline: 'planted',
      captureId: 'planted',
      url: 'https://bank.example/',
      tabId: 99,
    });
    const c = (await w.captures.get(id))!;
    expect(await w.captures.body(id)).toBe(`${ARTICLE.content}\n\n${BLOCK.content}`);
    expect(JSON.stringify(c)).not.toContain('planted');
    expect(c.pipeline).toBeUndefined();
    expect(c.profile).toBeUndefined();
    expect(w.extracted.map((e) => e.tabId)).toEqual([3]);
  });

  it("the profile and pipeline stay the worker's stamp from staging", async () => {
    const w = world();
    w.settings.profile = 'work';
    w.settings.pipeline = 'text.long';
    const id = await staged(w);
    w.settings.profile = 'home';
    w.settings.pipeline = 'text.short';
    await include(w);
    expect(await w.captures.get(id)).toMatchObject({ profile: 'work', pipeline: 'text.long', include: [AD] });
  });
});

describe('include anyway: refused, nothing read or changed', () => {
  async function unchanged(w: World, id: string) {
    expect((await w.captures.get(id))!.include).toBeUndefined();
    expect(await w.captures.body(id)).toBe(ARTICLE.content);
  }

  it.each<[string, Record<string, unknown>, string]>([
    ['an incognito tab', { incognito: true }, 'incognito'],
    ['a page on the configured server', { url: `${SERVER}/objects` }, 'server'],
    ['a sending document on another origin than the tab', { url: 'https://other.example/x' }, 'origin'],
  ])('%s: CaptureRefused', async (_, facts, reason) => {
    const w = world();
    const id = await staged(w);
    at(w, facts);
    await expect(include(w)).rejects.toMatchObject({ name: 'CaptureRefused', reason });
    expect(w.extracted).toEqual([]);
    await unchanged(w, id);
  });

  it('a page the domain lists refuse: CaptureOff', async () => {
    const w = world();
    const id = await staged(w);
    w.settings.rules.domainDeny = ['example.com'];
    await expect(include(w)).rejects.toBeInstanceOf(CaptureOff);
    expect(w.extracted).toEqual([]);
    await unchanged(w, id);
  });

  it('no pending page capture holds the tab: NothingToInclude', async () => {
    const w = world();
    const id = await staged(w);
    w.setHeldPage(() => undefined);
    await expect(include(w)).rejects.toBeInstanceOf(NothingToInclude);
    expect(w.extracted).toEqual([]);
    await unchanged(w, id);
  });

  it('the held capture was submitted meanwhile: NothingToInclude, its body as sent', async () => {
    const w = world();
    const id = await staged(w);
    await w.send(id);
    await expect(include(w)).rejects.toBeInstanceOf(NothingToInclude);
    expect(w.extracted).toEqual([]);
    expect(w.calls[0].body.content).toBe(ARTICLE.content);
  });

  it.each<[string, (other: string) => string | undefined]>([
    ['lets the capture go', () => undefined],
    ['now holds the tab with another capture', (other) => other],
  ])('the page %s while the include waits its turn: NothingToInclude, the block not read', async (_, holder) => {
    const w = world();
    const id = await staged(w);
    // Another pending page capture of the tab, under another profile.
    w.settings.profile = 'work';
    const other = (await w.worker.stagePage(FROM, { stance: null })).captureId;
    expect(other).not.toBe(id);
    w.extracted.length = 0;
    // The first include holds the queue while its block is read.
    let release!: () => void;
    const reading = new Promise<void>((r) => (release = r));
    w.setAnswer(((_t: number, _k: string, opts?: { selector?: string }) =>
      reading.then(() => ({ ...BLOCK, selector: opts!.selector!, content: BLOCK_TEXT[opts!.selector!] }))) as unknown as Parameters<
      typeof w.setAnswer
    >[0]);
    const first = include(w, { selector: AD });
    const second = include(w, { selector: RELATED });
    await new Promise((r) => setTimeout(r, 0));
    // Meanwhile the pending list lets the capture go (discarded), or another holds the tab.
    w.setHeldPage(() => holder(other));
    release();
    await expect(first).resolves.toEqual({ captureId: id });
    await expect(second).rejects.toBeInstanceOf(NothingToInclude);
    expect(w.extracted.map((e) => e.opts?.selector)).toEqual([AD]);
    expect((await w.captures.get(id))!.include).toEqual([AD]);
    expect(await w.captures.body(id)).toBe(`${ARTICLE.content}\n\n${BLOCK_TEXT[AD]}`);
    expect((await w.captures.get(other))!.include).toBeUndefined();
    expect(await w.captures.body(other)).toBe(ARTICLE.content);
  });

  it('a held capture that is not a page (an element): NothingToInclude', async () => {
    const w = world();
    at(w);
    const { captureId } = await w.worker.stageElement(FROM, { selector: 'main > div', stance: null });
    w.setHeldPage(() => captureId);
    w.extracted.length = 0;
    await expect(include(w)).rejects.toBeInstanceOf(NothingToInclude);
    expect(w.extracted).toEqual([]);
  });

  it('a repository page (fetched by the server, no body): NothingToInclude', async () => {
    const w = world();
    const repo = 'https://github.com/acme/widgets';
    w.tabFacts.set(3, { url: repo, incognito: false });
    w.setAnswer(() => ({ kind: 'page', url: repo, title: 'acme/widgets', content: 'README' }));
    const { captureId } = await w.worker.stagePage({ tabId: 3, url: repo }, { stance: null });
    w.setHeldPage(() => captureId);
    w.extracted.length = 0;
    await expect(w.worker.include({ tabId: 3, url: repo }, { selector: AD })).rejects.toBeInstanceOf(NothingToInclude);
    expect(w.extracted).toEqual([]);
    expect(await w.captures.body(captureId)).toBe('');
  });

  it.each<[string, unknown]>([
    ['a selector that is not text', { selector: 7 }],
    ['an empty selector', { selector: '  ' }],
    ['no selector', {}],
    ['not an object', AD],
  ])('%s: TypeError before the tab is read', async (_, draft) => {
    const w = world();
    const id = await staged(w);
    await expect(include(w, draft)).rejects.toBeInstanceOf(TypeError);
    expect(w.extracted).toEqual([]);
    await unchanged(w, id);
  });

  it(`a selector past ${MAX_PREVIEW_SELECTOR} characters: DraftTooLarge, nothing read`, async () => {
    const w = world();
    const id = await staged(w);
    const err = await include(w, { selector: 'd'.repeat(MAX_PREVIEW_SELECTOR + 1) }).catch((e: unknown) => e);
    expect(err).toMatchObject({ name: 'DraftTooLarge', field: 'include' });
    expect(w.extracted).toEqual([]);
    await unchanged(w, id);
  });

  it(`more than ${MAX_PREVIEW_INCLUDE} blocks on one capture: DraftTooLarge`, async () => {
    const w = world();
    const id = await staged(w);
    for (let i = 0; i < MAX_PREVIEW_INCLUDE; i++) await include(w, { selector: `#b${i}` });
    const body = await w.captures.body(id);
    await expect(include(w, { selector: '#one-more' })).rejects.toMatchObject({ name: 'DraftTooLarge', field: 'include' });
    expect((await w.captures.get(id))!.include).toHaveLength(MAX_PREVIEW_INCLUDE);
    expect(await w.captures.body(id)).toBe(body);
  });

  it('a body that would pass the markdown cap: DraftTooLarge', async () => {
    const w = world();
    const id = await staged(w);
    w.setAnswer((_t, _k, opts) => ({ ...BLOCK, selector: opts?.selector ?? AD, content: 'x'.repeat(MAX_MARKDOWN_BYTES - 10) }));
    await expect(include(w)).rejects.toMatchObject({ name: 'DraftTooLarge', field: 'include' });
    await unchanged(w, id);
  });

  it('a block the content script cut at the cap: DraftTooLarge', async () => {
    const w = world();
    const id = await staged(w);
    w.setAnswer((_t, _k, opts) => ({ ...BLOCK, selector: opts?.selector ?? AD, truncated: true }));
    await expect(include(w)).rejects.toMatchObject({ name: 'DraftTooLarge', field: 'include' });
    await unchanged(w, id);
  });

  it('a block with no text: NothingToInclude', async () => {
    const w = world();
    const id = await staged(w);
    w.setAnswer((_t, _k, opts) => ({ ...BLOCK, selector: opts?.selector ?? AD, content: '  \n' }));
    await expect(include(w)).rejects.toBeInstanceOf(NothingToInclude);
    await unchanged(w, id);
  });

  it.each<[string, Partial<ExtractResult>]>([
    ['another origin', { url: 'https://evil.example/post' }],
    ['another kind', { kind: 'page' }],
    ['another element', { selector: 'body' }],
  ])('a content answer for %s: CaptureRefused', async (_, answer) => {
    const w = world();
    const id = await staged(w);
    w.setAnswer(() => ({ ...BLOCK, ...answer }));
    await expect(include(w)).rejects.toBeInstanceOf(CaptureRefused);
    await unchanged(w, id);
  });

  it('the content script refuses the block (not a dropped block, gone): passed on, nothing changed', async () => {
    const w = world();
    const id = await staged(w);
    w.setAnswer(() => {
      throw Object.assign(new Error('This element is no longer on the page.'), { name: 'ElementNotFound' });
    });
    await expect(include(w)).rejects.toMatchObject({ name: 'ElementNotFound' });
    await unchanged(w, id);
  });
});
