/**
 * Related and seen-before in the sidebar capture form, as the panel
 * mounts it: the real Sidebar and CaptureForm over a fake source and fake
 * worker services. What the worker answers comes from the fake source;
 * what the form sends is recorded.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { fakeSource, object, type FakeData } from '../data/testing/fake-source';
import { createApiClient } from '../api/client';
import type { KnowledgeSource } from '../data/source';
import type { Capture } from '../models/captures';
import type { Page } from '../page';
import type { CaptureRequest } from '../services/contracts';
import { installDomShims } from '../ui/testing/dom';
import { EmbeddingKinds, RelatedWorker } from '../worker/related';
import { memoryRouteStore, memorySwitcherStore } from '../worker/testing/navigator';
import type { RelatedAnswer, RelatedRequest, RelatedRow } from './related';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
installDomShims();

jest.mock('../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

import { CaptureForm, type FormServices } from '../entrypoints/sidepanel/capture/CaptureForm';
import { Sidebar } from '../entrypoints/sidepanel/Sidebar';
import { createFormDraft } from './related-draft';
import { HOSTED_EMBEDDER, LOOKUPS_OFF, REMOTE_OFF, UNKNOWN_EMBEDDER } from './RelatedList';

const PAGE: Page = { tabId: 5, title: 'A post', url: 'https://example.com/post', captureUrl: 'https://example.com/post' };
const PROFILES = [
  { slug: 'personal', description: '', tags: [], default: true },
  { slug: 'work', description: '', tags: [], default: false },
];

const row = (objectId: string, reason: RelatedRow['reason'], extra: Partial<RelatedRow> = {}): RelatedRow => ({
  objectId,
  title: `Title ${objectId}`,
  type: 'article',
  createdAt: '2026-11-02T09:00:00Z',
  reason,
  stance: null,
  ...extra,
});

const ok = (rows: RelatedRow[], extra: Partial<Extract<RelatedAnswer, { status: 'ok' }>> = {}): RelatedAnswer => ({
  status: 'ok',
  rows,
  seenBefore: null,
  embedding: 'none',
  draftSent: false,
  ...extra,
});

const SEEN = ok([row('o9', 'same_source')], { seenBefore: { objectId: 'o9', capturedAt: '2026-11-02T09:00:00Z', count: 2 } });

/** The page the form shows, changed by the test: another tab, or a new URL in the same tab. */
function pageControl(first: Page = PAGE) {
  let page = first;
  const listeners = new Set<() => void>();
  return {
    activePage: async () => page,
    watchActivePage: (l: () => void) => {
      listeners.add(l);
      return () => void listeners.delete(l);
    },
    goTo: async (p: Page) => {
      page = p;
      await act(async () => listeners.forEach((l) => l()));
    },
  };
}

/** A related read the test answers: SEEN at once until `hold()`, then every later read stays pending. */
function heldRelated(first: RelatedAnswer = SEEN) {
  let holding = false;
  const asked: RelatedRequest[] = [];
  return {
    asked,
    hold: () => void (holding = true),
    related: {
      forDraft: (r: RelatedRequest) => {
        asked.push(r);
        return holding ? new Promise<RelatedAnswer>(() => undefined) : Promise.resolve(first);
      },
    },
  };
}

function setup(data: FakeData = {}, related?: KnowledgeSource['related'], pages = pageControl()) {
  const requests: CaptureRequest[] = [];
  const services: FormServices = {
    clipAccess: { request: async () => true },
    capture: {
      request: async (r) => {
        requests.push(r);
        return { captureId: 'c1' };
      },
      submit: async () => undefined,
      pick: async () => ({ selector: 'main', url: 'https://example.com/post', title: '', preview: '' }),
      list: async () => [] as Capture[],
    },
    inbox: { send: async () => ({ captureId: 'n1' }) },
    activePage: pages.activePage,
    watchActivePage: pages.watchActivePage,
    preview: { hold: () => undefined, release: () => undefined },
    suggest: { draft: async () => null, prefix: async () => null },
    // The stance defaults come from the worker's settings view.
    settings: {
      get: async () => ({
        defaultStance: { status: 'ok' as const, value: null },
        defaultHighlightStance: { status: 'ok' as const, value: 'neutral' as const },
      }),
    },
    watchSettings: () => () => undefined,
  };
  const source = fakeSource({ profiles: PROFILES, connection: 'connected', ...data });
  if (related) source.related = related;
  const draft = createFormDraft();
  render(
    <Sidebar
      source={source}
      routes={memoryRouteStore()}
      switcher={memorySwitcherStore()}
      windowId={3}
      options={(close) => <><button type="button" onClick={close}>Back</button><p>options view</p></>}
      home={<CaptureForm services={services} draft={draft} />}
    />,
  );
  const relatedCalls = () => source.calls.filter((c) => c.startsWith('related '));
  return { requests, source, relatedCalls };
}

async function ready() {
  await screen.findByText('A post');
  await waitFor(() => expect(screen.getByRole('button', { name: /^Saving to / })).toBeTruthy());
}

const relatedList = () => screen.findByRole('list', { name: 'Related captures' });
const rowIds = (list: HTMLElement) =>
  Array.from(list.querySelectorAll('[data-object-id]')).map((el) => el.getAttribute('data-object-id'));

describe('related list', () => {
  it('rows ordered by reason: same source, then shared mention, then similar; at most 5', async () => {
    setup({
      related: ok([
        row('s1', 'similar'),
        row('m1', 'shared_mention'),
        row('a1', 'same_source'),
        row('m2', 'shared_mention'),
        row('s2', 'similar'),
        row('a2', 'same_source'),
      ]),
    });
    await ready();
    expect(rowIds(await relatedList())).toEqual(['a1', 'a2', 'm1', 'm2', 's1']);
  });

  it('each row: title, type, date, reason and a stance bar (gray when none)', async () => {
    setup({ related: ok([row('a1', 'same_source', { stance: 'agree' }), row('m1', 'shared_mention', { stance: null })]) });
    await ready();
    const list = await relatedList();
    const [first, second] = within(list).getAllByRole('listitem');
    expect(within(first).getByRole('button', { name: 'Title a1' })).toBeTruthy();
    expect(within(first).getByText('article')).toBeTruthy();
    expect(within(first).getByText('2026-11-02')).toBeTruthy();
    expect(within(first).getByText('same page')).toBeTruthy();
    expect(within(first).getByRole('img', { name: '1 agree' })).toBeTruthy();
    expect(within(second).getByText('shared mention')).toBeTruthy();
    expect(within(second).getByRole('img', { name: '1 no stance' })).toBeTruthy();
  });

  it('asks for the tab the form shows, with the mentions typed in the hints and the note as typed text', async () => {
    const w = setup({ related: ok([]), activeProfile: 'work' });
    await ready();
    fireEvent.change(screen.getByRole('combobox', { name: 'Hints' }), { target: { value: '#go @person.ada' } });
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'orbits' } });
    await waitFor(() =>
      expect(w.relatedCalls().at(-1)).toBe('related tab=5 mentions=@person.ada content=orbits'),
    );
  });

  it('asks again after a switch in the header; the profile sent is the worker’s, not the page’s', async () => {
    const r = heldRelated(ok([row('a1', 'same_source')]));
    setup({ activeProfile: 'personal' }, r.related);
    await ready();
    await relatedList();
    const asked = r.asked.length;
    fireEvent.keyDown(screen.getByRole('button', { name: /^Saving to / }), { key: 'Enter' });
    fireEvent.keyDown(screen.getByRole('menu'), { key: '2' });
    await waitFor(() => expect(r.asked.length).toBeGreaterThan(asked));
    for (const req of r.asked) expect(req).not.toHaveProperty('profile');
  });

  it('embedding hosted: the form says why similar captures are left out', async () => {
    setup({ related: ok([row('a1', 'same_source')], { withheld: 'hosted', embedding: 'none' }) });
    await ready();
    expect(await screen.findByText(HOSTED_EMBEDDER)).toBeTruthy();
  });

  it('embedder not known yet: the form says the title and typed text are held back', async () => {
    setup({ related: ok([row('a1', 'same_source')], { withheld: 'unknown' }) });
    await ready();
    expect(await screen.findByText(UNKNOWN_EMBEDDER)).toBeTruthy();
    expect(screen.queryByText(HOSTED_EMBEDDER)).toBeNull();
  });

  it('draft sent (embedder known, not hosted): no notice', async () => {
    setup({ related: ok([row('a1', 'same_source')], { embedding: 'local', draftSent: true }) });
    await ready();
    await relatedList();
    expect(screen.queryByText(HOSTED_EMBEDDER)).toBeNull();
    expect(screen.queryByText(UNKNOWN_EMBEDDER)).toBeNull();
  });

  it.each([
    ['lookups', LOOKUPS_OFF],
    ['remote', REMOTE_OFF],
  ] as const)('off (%s): says why, no list', async (reason, text) => {
    setup({ related: { status: 'off', reason } });
    await ready();
    expect(await screen.findByText(text)).toBeTruthy();
    expect(screen.queryByRole('list', { name: 'Related captures' })).toBeNull();
  });

  it('a page never looked up: no related section at all', async () => {
    const w = setup({ related: { status: 'off', reason: 'page' } });
    await ready();
    await waitFor(() => expect(w.relatedCalls()).not.toHaveLength(0));
    expect(screen.queryByText('Related')).toBeNull();
  });

  it('nothing related: says so', async () => {
    setup({ related: ok([]) });
    await ready();
    expect(await screen.findByText('Nothing related yet.')).toBeTruthy();
  });

  it('a failed read does not block the capture: no error state, submit works', async () => {
    const w = setup({ failing: { related: new Error('down') } });
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Clip page' }));
    await screen.findByText('Captured.');
    expect(w.requests).toHaveLength(1);
    expect(screen.queryByRole('list', { name: 'Related captures' })).toBeNull();
  });

  it('opening a related object shows it in the side panel; back, the draft is kept', async () => {
    setup({ related: ok([row('a1', 'same_source')]), objects: [object('a1', { summaries: ['Opened object'] })] });
    await ready();
    fireEvent.change(screen.getByRole('combobox', { name: 'Hints' }), { target: { value: '#go' } });
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'half a thought' } });
    fireEvent.mouseDown(screen.getByRole('tab', { name: 'Highlight' }), { button: 0, ctrlKey: false });
    fireEvent.click(within(await relatedList()).getByRole('button', { name: 'Title a1' }));
    expect(await screen.findByText('Opened object')).toBeTruthy();
    expect(screen.queryByLabelText('Note (optional)')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(((await screen.findByLabelText('Note (optional)')) as HTMLTextAreaElement).value).toBe('half a thought');
    expect((screen.getByRole('combobox', { name: 'Hints' }) as HTMLInputElement).value).toBe('#go');
    expect(screen.getByRole('tab', { name: 'Highlight' }).getAttribute('aria-selected')).toBe('true');
  });

  it('options in the panel replace the form; back, the draft is kept', async () => {
    setup({ related: ok([]), connection: 'unreachable' });
    await screen.findByText('A post');
    fireEvent.change(screen.getByRole('combobox', { name: 'Hints' }), { target: { value: '#go' } });
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'half a thought' } });
    fireEvent.click(await screen.findByRole('button', { name: 'Open options' }));
    expect(screen.getByText('options view')).toBeTruthy();
    expect(screen.queryByLabelText('Note (optional)')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(((await screen.findByLabelText('Note (optional)')) as HTMLTextAreaElement).value).toBe('half a thought');
    expect((screen.getByRole('combobox', { name: 'Hints' }) as HTMLInputElement).value).toBe('#go');
  });
});

/**
 * The real worker behind the form, over a fake local server: the kind
 * probe decides what the form's draft sends, and the form shows the
 * result.
 */
function serverBehind(probeKind: string) {
  const LOCAL = 'http://127.0.0.1:8080';
  const asked: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  // jsdom has no Response: what the client reads of one.
  const answer = (payload: unknown) => ({ ok: true, status: 200, text: async () => JSON.stringify(payload) });
  const fetchImpl = (async (url: string, init: RequestInit) => {
    const u = new URL(url);
    if (u.pathname === '/api/v1/suggest/tags') {
      asked.push({ method: String(init.method), path: `${u.pathname}${u.search}` });
      return answer({ data: [], model: 'none', embedding: probeKind });
    }
    asked.push({ method: String(init.method), path: u.pathname, body: JSON.parse(String(init.body)) as Record<string, unknown> });
    // One server: related names the same embedder the probe did.
    return answer({ data: [], seen_before: null, embedding: probeKind });
  }) as unknown as typeof fetch;
  const worker = new RelatedWorker({
    connect: async () => ({
      serverUrl: LOCAL,
      rules: { domainAllow: [], domainDeny: [], redactPreset: 'default' as const, redactCustom: [] },
      api: createApiClient({ baseUrl: LOCAL, token: 't', fetchImpl }),
    }),
    lookupsEnabled: async () => true,
    tabInfo: { get: async () => ({ url: PAGE.url, incognito: false, title: PAGE.title }) },
    embeddings: new EmbeddingKinds(),
    profile: async () => '',
  });
  return {
    related: { forDraft: (r: Parameters<RelatedWorker['forDraft']>[0]) => worker.forDraft(r) },
    asked,
    posts: () => asked.filter((a) => a.method === 'POST'),
  };
}

describe('embedder kind, worker behind the form (ADR-092 rule 18)', () => {
  it('probe says hosted: no title or note reaches the server, and the form says why', async () => {
    const server = serverBehind('hosted');
    setup({}, server.related);
    await ready();
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'orbits' } });
    expect(await screen.findByText(HOSTED_EMBEDDER)).toBeTruthy();
    await waitFor(() => expect(server.posts().length).toBeGreaterThan(1));
    expect(server.asked.filter((a) => a.method === 'GET')).toEqual([{ method: 'GET', path: '/api/v1/suggest/tags?q=a&limit=1' }]);
    for (const p of server.posts()) {
      expect(p.body).not.toHaveProperty('title');
      expect(p.body).not.toHaveProperty('content');
    }
  });

  it.each(['local', 'none'])('probe says %s: title and note go to the similar leg, no notice', async (kind) => {
    const server = serverBehind(kind);
    setup({}, server.related);
    await ready();
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'orbits' } });
    await waitFor(() => expect(server.posts().at(-1)?.body).toMatchObject({ title: 'A post', content: 'orbits' }));
    expect(server.posts()[0].body).toMatchObject({ title: 'A post' });
    expect(screen.queryByText(HOSTED_EMBEDDER)).toBeNull();
  });
});

describe('seen before', () => {
  const banner = () => screen.findByRole('region', { name: 'Seen before' });

  it('known URL: "You captured this page on <date> · <n> captures"', async () => {
    setup({ related: SEEN });
    await ready();
    expect(within(await banner()).getByText('You captured this page on 2026-11-02 · 2 captures')).toBeTruthy();
  });

  it('one capture: singular', async () => {
    setup({ related: { ...SEEN, seenBefore: { objectId: 'o9', capturedAt: '2026-11-02T09:00:00Z', count: 1 } } as RelatedAnswer });
    await ready();
    expect(within(await banner()).getByText('You captured this page on 2026-11-02 · 1 capture')).toBeTruthy();
  });

  it('no seen-before: no banner', async () => {
    setup({ related: ok([row('m1', 'shared_mention')]) });
    await ready();
    await relatedList();
    expect(screen.queryByRole('region', { name: 'Seen before' })).toBeNull();
  });

  it('"Add to it" sends attach_to = that object; "New capture" omits it', async () => {
    const w = setup({ related: SEEN });
    await ready();
    const b = await banner();
    const choice = within(b).getByRole('radiogroup', { name: 'You captured this page on 2026-11-02 · 2 captures' });
    expect(within(choice).getByRole('radio', { name: 'New capture' }).getAttribute('aria-checked')).toBe('true');
    fireEvent.click(within(b).getByRole('radio', { name: 'Add to it' }));
    expect(within(b).getByRole('radio', { name: 'Add to it' }).getAttribute('aria-checked')).toBe('true');
    // Clicking the chosen one again keeps it chosen.
    fireEvent.click(within(b).getByRole('radio', { name: 'Add to it' }));
    expect(within(b).getByRole('radio', { name: 'Add to it' }).getAttribute('aria-checked')).toBe('true');
    fireEvent.click(screen.getByRole('button', { name: 'Clip page' }));
    await screen.findByText('Captured.');
    expect(w.requests[0].meta.attachTo).toBe('o9');

    // After a send the next capture starts as a new one again.
    fireEvent.click(screen.getByRole('button', { name: 'Clip page' }));
    await waitFor(() => expect(w.requests).toHaveLength(2));
    expect(w.requests[1].meta).not.toHaveProperty('attachTo');

    fireEvent.click(within(await banner()).getByRole('radio', { name: 'Add to it' }));
    fireEvent.click(within(await banner()).getByRole('radio', { name: 'New capture' }));
    fireEvent.click(screen.getByRole('button', { name: 'Clip page' }));
    await waitFor(() => expect(w.requests).toHaveLength(3));
    expect(w.requests[2].meta).not.toHaveProperty('attachTo');
  });

  it('the Note tab (an inbox item) shows no banner and sends no attach_to', async () => {
    setup({ related: SEEN });
    await ready();
    fireEvent.click(within(await banner()).getByRole('radio', { name: 'Add to it' }));
    fireEvent.mouseDown(screen.getByRole('tab', { name: 'Note' }), { button: 0, ctrlKey: false });
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Seen before' })).toBeNull());
  });

  it('"Add to it" is dropped when the page no longer has that seen-before', async () => {
    const w = setup({ related: SEEN });
    await ready();
    fireEvent.click(within(await banner()).getByRole('radio', { name: 'Add to it' }));
    await act(async () => {
      w.source.emit({ kind: 'session' });
    });
    (w.source as unknown as { setRelated(a: RelatedAnswer): void }).setRelated(ok([]));
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'x' } });
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Seen before' })).toBeNull());
    fireEvent.click(screen.getByRole('button', { name: 'Clip page' }));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).not.toHaveProperty('attachTo');
  });
});

/**
 * "Add to it" never uses a related answer from another tab, URL or profile:
 * while the new answer is pending, a submit carries no
 * attach_to.
 */
describe('seen before: a pending refetch for another page or profile drops "Add to it"', () => {
  const banner = () => screen.findByRole('region', { name: 'Seen before' });

  async function chooseAddToIt() {
    await ready();
    fireEvent.click(within(await banner()).getByRole('radio', { name: 'Add to it' }));
  }

  async function clip(w: ReturnType<typeof setup>) {
    fireEvent.click(screen.getByRole('button', { name: 'Clip page' }));
    await waitFor(() => expect(w.requests).toHaveLength(1));
    return w.requests[0];
  }

  it('tab switch while the new answer is pending: no attach_to, no banner', async () => {
    const r = heldRelated();
    const pages = pageControl();
    const w = setup({}, r.related, pages);
    await chooseAddToIt();
    r.hold();
    const other: Page = { tabId: 6, title: 'Another post', url: 'https://example.org/b', captureUrl: 'https://example.org/b' };
    await pages.goTo(other);
    await screen.findByText('Another post');
    await waitFor(() => expect(r.asked.at(-1)?.tabId).toBe(6));
    const req = await clip(w);
    expect(req.tabId).toBe(6);
    expect(req.meta).not.toHaveProperty('attachTo');
    expect(screen.queryByRole('region', { name: 'Seen before' })).toBeNull();
  });

  it('new URL in the same tab while the new answer is pending: no attach_to, no banner', async () => {
    const r = heldRelated();
    const pages = pageControl();
    const w = setup({}, r.related, pages);
    await chooseAddToIt();
    r.hold();
    const asked = r.asked.length;
    await pages.goTo({ ...PAGE, title: 'Next post', url: 'https://example.com/next', captureUrl: 'https://example.com/next' });
    await screen.findByText('Next post');
    await waitFor(() => expect(r.asked.length).toBeGreaterThan(asked));
    const req = await clip(w);
    expect(req.tabId).toBe(5);
    expect(req.meta).not.toHaveProperty('attachTo');
    expect(screen.queryByRole('region', { name: 'Seen before' })).toBeNull();
  });

  it('profile switch while the new answer is pending: no attach_to, no banner', async () => {
    const r = heldRelated();
    const w = setup({ activeProfile: 'personal' }, r.related);
    await chooseAddToIt();
    r.hold();
    const asked = r.asked.length;
    fireEvent.keyDown(screen.getByRole('button', { name: /^Saving to / }), { key: 'Enter' });
    fireEvent.keyDown(screen.getByRole('menu'), { key: '2' });
    await waitFor(() => expect(r.asked.length).toBeGreaterThan(asked));
    const req = await clip(w);
    expect(req.meta).not.toHaveProperty('attachTo');
    expect(screen.queryByRole('region', { name: 'Seen before' })).toBeNull();
  });

  it('same page and profile, only the typed text changed while pending: "Add to it" holds', async () => {
    const r = heldRelated();
    const w = setup({}, r.related);
    await chooseAddToIt();
    r.hold();
    const asked = r.asked.length;
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'more' } });
    await waitFor(() => expect(r.asked.length).toBeGreaterThan(asked));
    expect(within(await banner()).getByRole('radio', { name: 'Add to it' }).getAttribute('aria-checked')).toBe('true');
    const req = await clip(w);
    expect(req.meta.attachTo).toBe('o9');
  });
});

describe('copy', () => {
  it('word for word', () => {
    expect(HOSTED_EMBEDDER).toBe("Similar captures are left out: this server's embedder is hosted, so the page title and what you typed are not sent.");
    expect(UNKNOWN_EMBEDDER).toBe(
      'Similar captures are left out: this server has not said which embedder it uses yet, so the page title and what you typed are not sent.',
    );
    expect(LOOKUPS_OFF).toBe('Turn on lookups in Options to see related captures.');
    expect(REMOTE_OFF).toBe('Related captures are shown for a local server only.');
  });
});
