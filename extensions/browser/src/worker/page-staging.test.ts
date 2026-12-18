/** @jest-environment node */
/**
 * Capture-mode staging from the page toolbar: Pick element, Whole page and
 * Note. The content script names an element (a selector) or nothing; the
 * worker reads the page itself through the content extract path, so no
 * page text arrives as a field of the request. Identity, refusals, the
 * pending cap and the size caps are those of `stageSelection`; nothing is
 * counted or sent until "Capture N".
 */
import type { ExtractResult } from '../content/protocol';
import { elementBody } from '../models/captures';
import { CaptureOff, CaptureRefused } from '../models/outbound';
import { MAX_MARKDOWN_BYTES } from '../models/markdown';
import { MAX_NOTE_BYTES } from '../models/selection-draft';
import { sourceKey } from '../url/normalize';
import { PENDING_CAPTURE_LIMIT, StagingFull } from './capture';
import { DraftTooLarge, MAX_SELECTOR_BYTES, type ElementDraft, type NoteDraft, type PageDraft } from './page-staging';
import { SERVER, world, type World } from './testing/capture-world';

const FROM = { tabId: 3, url: 'https://example.com/post#intro' };
const TAB_URL = 'https://example.com/post';
const SELECTOR = 'main > table:nth-of-type(1)';
const TABLE: ExtractResult = {
  kind: 'element',
  url: TAB_URL,
  title: 'A post',
  selector: SELECTOR,
  content: '| a | b |\n|---|---|\n| 1 | 2 |',
};
const ARTICLE: ExtractResult = { kind: 'page', url: TAB_URL, title: 'A post', content: '# A post\n\nBody text.' };

const ELEMENT: ElementDraft = { selector: SELECTOR, stance: 'agree', note: ' why ' };
const PAGE: PageDraft = { stance: 'lean-disagree', note: 'later' };
const NOTE: NoteDraft = { text: '  remember this  ', stance: 'neutral' };

/** The tab as the browser reports it, and what its content script answers. */
function at(w: World, answer: ExtractResult | undefined, facts: { url?: string; incognito?: boolean; title?: string } = {}) {
  w.tabFacts.set(FROM.tabId, { url: TAB_URL, incognito: false, title: 'A post · Example', ...facts });
  if (answer) w.pages.set(FROM.tabId, answer);
}

async function keyOf(w: World, id: string) {
  return (await w.captures.get(id))!.idempotencyKey;
}

const pendingCount = async (w: World) => (await w.captures.list()).filter((c) => c.state === 'pending').length;

describe('stageElement: Pick element in capture mode', () => {
  it('the worker extracts the element by selector in the top frame and stages it pending', async () => {
    const w = world();
    at(w, TABLE);
    const { captureId } = await w.worker.stageElement(FROM, ELEMENT);
    expect(w.extracted).toEqual([{ tabId: 3, kind: 'element', opts: { selector: SELECTOR, frameId: 0 } }]);
    const c = (await w.captures.get(captureId))!;
    expect(c).toMatchObject({
      kind: 'element',
      state: 'pending',
      url: TAB_URL,
      title: 'A post',
      selectors: [SELECTOR],
      stance: 'agree',
      note: 'why',
      serverOrigin: SERVER,
      sourceKey: await sourceKey('element', TAB_URL, SELECTOR),
    });
    expect(await w.captures.body(captureId)).toBe(elementBody([TABLE.content!]));
    // The content script is already there: the tab is not made ready again.
    expect(w.ensured).toEqual([]);
  });

  it('counts nothing and sends nothing until Capture N; then the element body', async () => {
    const w = world();
    at(w, TABLE);
    const { captureId } = await w.worker.stageElement(FROM, ELEMENT);
    await w.jobs.settled();
    expect(w.calls).toEqual([]);
    expect(await w.limit.used(SERVER)).toBe(0);
    await w.send(captureId);
    expect(w.calls).toEqual([
      {
        path: '/api/v1/capture/element',
        body: expect.objectContaining({ url: TAB_URL, elements: [{ selector: SELECTOR, content: TABLE.content }], stance: 'agree' }),
      },
    ]);
    expect(w.calls[0].body.idempotency_key).toBe(await keyOf(w, captureId));
    expect(await w.limit.used(SERVER)).toBe(1);
  });

  it('a content, title, url or tab the page puts in the request is never read', async () => {
    const w = world();
    at(w, TABLE);
    const planted = {
      ...ELEMENT,
      content: 'planted text',
      markdown: 'planted text',
      title: 'Planted title',
      url: 'https://bank.example/',
      tabId: 99,
      hints: ['planted'],
    } as ElementDraft;
    const { captureId } = await w.worker.stageElement(FROM, planted);
    const c = (await w.captures.get(captureId))!;
    expect(await w.captures.body(captureId)).toBe(elementBody([TABLE.content!]));
    expect(c).toMatchObject({ title: 'A post', url: TAB_URL, hints: [] });
    expect(JSON.stringify(c)).not.toContain('planted');
    expect(JSON.stringify(c)).not.toContain('Planted');
    expect(w.extracted.map((e) => e.tabId)).toEqual([3]);
  });

  it.each<[string, Partial<ExtractResult>]>([
    ['another origin', { url: 'https://evil.example/post' }],
    ['another kind', { kind: 'page' }],
    ['another element', { selector: 'body' }],
  ])('a content answer for %s: CaptureRefused, nothing staged', async (_, answer) => {
    const w = world();
    at(w, undefined);
    w.setAnswer(() => ({ ...TABLE, ...answer }));
    await expect(w.worker.stageElement(FROM, ELEMENT)).rejects.toBeInstanceOf(CaptureRefused);
    expect(await w.captures.list()).toEqual([]);
  });

  it.each<[string, unknown]>([
    ['a selector that is not text', { stance: null, selector: 7 }],
    ['an empty selector', { stance: null, selector: '  ' }],
    ['a selector with an id', { stance: null, selector: '#user-jane' }],
    ['a selector with a class', { stance: null, selector: 'main > table.account-jsmith' }],
    ['no selector', { stance: null }],
    ['a stance outside the five', { selector: SELECTOR, stance: 'maybe' }],
    ['a note that is not text', { selector: SELECTOR, stance: null, note: 3 }],
    ['not an object', 'main'],
  ])('%s: TypeError before the tab is read, nothing staged', async (_, draft) => {
    const w = world();
    at(w, TABLE);
    await expect(w.worker.stageElement(FROM, draft as ElementDraft)).rejects.toBeInstanceOf(TypeError);
    expect(w.extracted).toEqual([]);
    expect(await w.captures.list()).toEqual([]);
  });

  it('a selector over the cap: DraftTooLarge, nothing extracted or staged', async () => {
    const w = world();
    at(w, TABLE);
    const err = await w.worker
      .stageElement(FROM, { selector: 'a'.repeat(MAX_SELECTOR_BYTES + 1), stance: null })
      .catch((e: unknown) => e);
    expect(err).toBeInstanceOf(DraftTooLarge);
    expect(err).toMatchObject({ name: 'DraftTooLarge', field: 'selector' });
    expect(w.extracted).toEqual([]);
    expect(await w.captures.list()).toEqual([]);
  });

  it('a selector at the cap is accepted', async () => {
    const w = world();
    const selector = 'a'.repeat(MAX_SELECTOR_BYTES);
    at(w, { ...TABLE, selector });
    await expect(w.worker.stageElement(FROM, { selector, stance: null })).resolves.toEqual({ captureId: expect.any(String) });
  });

  it('a note over the cap: DraftTooLarge', async () => {
    const w = world();
    at(w, TABLE);
    await expect(w.worker.stageElement(FROM, { ...ELEMENT, note: 'n'.repeat(MAX_NOTE_BYTES + 1) })).rejects.toMatchObject({
      name: 'DraftTooLarge',
      field: 'note',
    });
  });
});

describe('stagePage: Whole page in capture mode', () => {
  it('the worker extracts the readable page in the top frame and stages it pending', async () => {
    const w = world();
    at(w, ARTICLE);
    const { captureId } = await w.worker.stagePage(FROM, PAGE);
    expect(w.extracted).toEqual([{ tabId: 3, kind: 'page', opts: { frameId: 0 } }]);
    expect(await w.captures.get(captureId)).toMatchObject({
      kind: 'page',
      state: 'pending',
      url: TAB_URL,
      title: 'A post',
      stance: 'lean-disagree',
      note: 'later',
    });
    expect(await w.captures.body(captureId)).toBe(ARTICLE.content);
    expect(await w.limit.used(SERVER)).toBe(0);
    expect(w.calls).toEqual([]);
  });

  it('a content or title the page puts in the request is never read', async () => {
    const w = world();
    at(w, ARTICLE);
    const { captureId } = await w.worker.stagePage(FROM, { ...PAGE, content: 'planted', title: 'planted' } as PageDraft);
    expect(await w.captures.body(captureId)).toBe(ARTICLE.content);
    expect((await w.captures.get(captureId))!.title).toBe('A post');
  });

  it('a repository page stages no page content: the server fetches it', async () => {
    const w = world();
    const repo = 'https://github.com/acme/widgets';
    at(w, { kind: 'page', url: repo, title: 'acme/widgets', content: 'README' }, { url: repo });
    const { captureId } = await w.worker.stagePage({ tabId: 3, url: repo }, PAGE);
    expect(await w.captures.body(captureId)).toBe('');
    expect((await w.captures.get(captureId))!.pipeline).toBe('url.repo');
  });

  it('a content answer from another origin: CaptureRefused, nothing staged', async () => {
    const w = world();
    at(w, { ...ARTICLE, url: 'https://evil.example/' });
    await expect(w.worker.stagePage(FROM, PAGE)).rejects.toBeInstanceOf(CaptureRefused);
    expect(await w.captures.list()).toEqual([]);
  });

  it('a stance outside the five: TypeError, nothing extracted', async () => {
    const w = world();
    at(w, ARTICLE);
    await expect(w.worker.stagePage(FROM, { stance: 'maybe' } as unknown as PageDraft)).rejects.toBeInstanceOf(TypeError);
    expect(w.extracted).toEqual([]);
  });
});

describe('stageNote: Note in capture mode', () => {
  it('stages a pending note: the typed text, the title from the tab, the URL from the tab; nothing extracted', async () => {
    const w = world();
    at(w, undefined);
    const { captureId } = await w.worker.stageNote(FROM, NOTE);
    expect(await w.captures.get(captureId)).toMatchObject({
      kind: 'note',
      state: 'pending',
      url: TAB_URL,
      title: 'A post · Example',
      stance: 'neutral',
      serverOrigin: SERVER,
    });
    expect(await w.captures.body(captureId)).toBe('remember this');
    expect(w.extracted).toEqual([]);
    expect(w.calls).toEqual([]);
    expect(await w.limit.used(SERVER)).toBe(0);
  });

  it('Capture N posts it to the inbox with the tab URL as source', async () => {
    const w = world();
    at(w, undefined);
    const { captureId } = await w.worker.stageNote(FROM, NOTE);
    await w.send(captureId);
    expect(w.calls).toEqual([
      {
        path: '/api/v1/inbox',
        body: expect.objectContaining({ content: 'remember this', source: TAB_URL, stance: 'neutral' }),
      },
    ]);
    expect(await w.limit.used(SERVER)).toBe(1);
  });

  it('a title the page puts in the request is never read', async () => {
    const w = world();
    at(w, undefined);
    const { captureId } = await w.worker.stageNote(FROM, { ...NOTE, title: 'Planted' } as NoteDraft);
    expect((await w.captures.get(captureId))!.title).toBe('A post · Example');
  });

  it('text over the inbox note limit: DraftTooLarge, nothing staged', async () => {
    const w = world();
    at(w, undefined);
    const err = await w.worker
      .stageNote(FROM, { text: 'x'.repeat(MAX_MARKDOWN_BYTES + 1), stance: null })
      .catch((e: unknown) => e);
    expect(err).toMatchObject({ name: 'DraftTooLarge', field: 'text', message: 'The note is too long to capture.' });
    expect(await w.captures.list()).toEqual([]);
  });

  it.each<[string, unknown]>([
    ['empty text', { text: '   ', stance: null }],
    ['text that is not text', { text: 5, stance: null }],
    ['a stance outside the five', { text: 'x', stance: 'maybe' }],
  ])('%s: TypeError, nothing staged', async (_, draft) => {
    const w = world();
    at(w, undefined);
    await expect(w.worker.stageNote(FROM, draft as NoteDraft)).rejects.toBeInstanceOf(TypeError);
    expect(await w.captures.list()).toEqual([]);
  });
});

type Stage = [string, (w: World) => Promise<unknown>];
const STAGES: Stage[] = [
  ['stageElement', (w) => w.worker.stageElement(FROM, ELEMENT)],
  ['stagePage', (w) => w.worker.stagePage(FROM, PAGE)],
  ['stageNote', (w) => w.worker.stageNote(FROM, NOTE)],
];

describe.each(STAGES)('%s: the refusals of stageSelection, before anything is read or stored', (_name, stage) => {
  function ready(w: World) {
    at(w, undefined);
    // Whichever kind the stage asks for, the answer is of the tab's origin.
    w.setAnswer((_t, kind) => (kind === 'page' ? ARTICLE : TABLE));
  }

  it('an incognito tab: CaptureRefused', async () => {
    const w = world();
    ready(w);
    at(w, undefined, { incognito: true });
    await expect(stage(w)).rejects.toMatchObject({ name: 'CaptureRefused', reason: 'incognito' });
    expect(w.extracted).toEqual([]);
    expect(await w.captures.list()).toEqual([]);
  });

  it('a page on the configured server: CaptureRefused', async () => {
    const w = world();
    ready(w);
    at(w, undefined, { url: `${SERVER}/objects` });
    await expect(stage(w)).rejects.toMatchObject({ name: 'CaptureRefused', reason: 'server' });
    expect(w.extracted).toEqual([]);
    expect(await w.captures.list()).toEqual([]);
  });

  it('a sending document on another origin than the tab: CaptureRefused', async () => {
    const w = world();
    ready(w);
    at(w, undefined, { url: 'https://other.example/x' });
    await expect(stage(w)).rejects.toMatchObject({ name: 'CaptureRefused', reason: 'origin' });
    expect(w.extracted).toEqual([]);
    expect(await w.captures.list()).toEqual([]);
  });

  it('a page the domain lists refuse: CaptureOff', async () => {
    const w = world();
    ready(w);
    w.settings.rules.domainDeny = ['example.com'];
    await expect(stage(w)).rejects.toBeInstanceOf(CaptureOff);
    expect(await w.captures.list()).toEqual([]);
  });

  it(`past the cap of ${PENDING_CAPTURE_LIMIT} pending: StagingFull, nothing stored, nothing sent`, async () => {
    const w = world();
    ready(w);
    for (let i = 0; i < PENDING_CAPTURE_LIMIT; i++) {
      await w.captures.stage(
        {
          kind: 'selection',
          url: TAB_URL,
          title: '',
          sourceKey: `k${i}`,
          fingerprint: `f${i}`,
          hints: [],
          mentions: [],
          sittingId: '',
          serverOrigin: SERVER,
        },
        `q${i}`,
      );
    }
    await expect(stage(w)).rejects.toBeInstanceOf(StagingFull);
    expect(await pendingCount(w)).toBe(PENDING_CAPTURE_LIMIT);
    expect(w.calls).toEqual([]);
  });
});
