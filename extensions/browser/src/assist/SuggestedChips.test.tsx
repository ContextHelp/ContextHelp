/**
 * The sidebar capture form with suggestions and `#`/`@`
 * autocomplete, over a fake worker suggest service.
 */
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { fakeSource, type FakeData } from '../data/testing/fake-source';
import { installDomShims } from '../ui/testing/dom';
import { memoryRouteStore, memorySwitcherStore } from '../worker/testing/navigator';
import type { Capture } from '../models/captures';
import type { Page } from '../page';
import type { CaptureRequest } from '../services/contracts';
import type { InboxNote } from '../services/inbox';
import { PREFIX_DEBOUNCE_MS, type DraftRequest, type PrefixRequest, type SuggestAnswer } from './suggest';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
installDomShims();

jest.mock('@exo/adapter-react/storage', () => ({ usePersisted: () => [null, () => undefined] }));
jest.mock('../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
  defaultStance: { name: 'defaultStance' },
  defaultHighlightStance: { name: 'defaultHighlightStance' },
}));

import { Sidebar } from '../entrypoints/sidepanel/Sidebar';
import { CaptureForm, type FormServices } from '../entrypoints/sidepanel/capture/CaptureForm';
import { MATCH_ONLY_HOSTED } from './SuggestedChips';

const PAGE: Page = { tabId: 5, title: 'A post', url: 'https://example.com/post', captureUrl: 'https://example.com/post' };
const PROFILES = [{ slug: 'personal', description: '', tags: [], default: true }];
const LOCAL = { model: 'local', embedding: 'local' } as const;

type Deferred<T> = { promise: Promise<T>; resolve: (v: T) => void; reject: (e: unknown) => void };
function deferred<T>(): Deferred<T> {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const answer = (rows: SuggestAnswer['rows'], backends: SuggestAnswer['backends'] = LOCAL): SuggestAnswer => ({ rows, backends });

function setup({ data = {}, draft }: { data?: FakeData; draft?: () => Promise<SuggestAnswer | null> } = {}) {
  const drafts: DraftRequest[] = [];
  const prefixes: Array<PrefixRequest & { reply: Deferred<SuggestAnswer | null> }> = [];
  const requests: CaptureRequest[] = [];
  const notes: InboxNote[] = [];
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
    inbox: {
      send: async (n) => {
        notes.push(n);
        return { captureId: 'n1' };
      },
    },
    suggest: {
      draft: (r) => {
        drafts.push(r);
        return draft ? draft() : Promise.resolve(null);
      },
      prefix: (r) => {
        const reply = deferred<SuggestAnswer | null>();
        prefixes.push({ ...r, reply });
        return reply.promise;
      },
    },
    activePage: async () => PAGE,
    watchActivePage: () => () => undefined,
    preview: { hold: () => undefined, release: () => undefined },
    settings: {
      get: async () => ({ defaultStance: { status: 'ok' as const, value: null }, defaultHighlightStance: { status: 'ok' as const, value: null } }),
    },
    watchSettings: () => () => undefined,
  };
  const source = fakeSource({ profiles: PROFILES, connection: 'connected', owner: true, ...data });
  render(
    <Sidebar
      source={source}
      routes={memoryRouteStore()}
      switcher={memorySwitcherStore()}
      windowId={3}
      openOptions={() => undefined}
      home={<CaptureForm services={services} />}
    />,
  );
  return { drafts, prefixes, requests, notes };
}

async function ready() {
  await screen.findByText('A post');
  await waitFor(() => expect(screen.getByRole('button', { name: /^Profile:/ })).toBeTruthy());
}

const hints = () => screen.getByRole('combobox', { name: 'Hints' }) as HTMLInputElement;
const noteField = () => screen.getByRole('combobox', { name: 'Note (optional)' }) as HTMLTextAreaElement;
const clip = () => fireEvent.click(screen.getByRole('button', { name: 'Clip page' }));

/** Type `value` with the caret at its end, as a person does. */
function type(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
  fireEvent.focus(el);
  fireEvent.change(el, { target: { value, selectionStart: value.length, selectionEnd: value.length } });
  el.setSelectionRange(value.length, value.length);
  fireEvent.keyUp(el);
}

const options = () => screen.queryAllByRole('option').filter((o) => !o.closest('[hidden]'));

describe('suggested chips', () => {
  it('asks once the form opens, for the tab it shows, with no page content', async () => {
    const w = setup();
    await ready();
    await waitFor(() => expect(w.drafts).toEqual([{ tabId: 5 }]));
  });

  it('render as dashed chips, NEW on a value not in the knowledge base; accept adds it to the hints, dismiss hides it', async () => {
    const w = setup({
      draft: async () =>
        answer([
          { value: '#go', kind: 'tag', existing: true, count: 3 },
          { value: '@person.ada', kind: 'mention', existing: false, count: 0 },
          { value: '#rust', kind: 'tag', existing: true, count: 1 },
        ]),
    });
    await ready();
    const list = await screen.findByRole('list', { name: 'Suggested' });
    expect(within(list).getAllByRole('listitem')).toHaveLength(3);
    const ada = within(list).getByRole('button', { name: 'Add @person.ada' }).closest('li')!;
    expect(within(ada).getByText('new')).toBeTruthy();
    expect(within(list).getByRole('button', { name: 'Add #go' }).closest('[data-state]')?.className).toContain('border-dashed');

    fireEvent.click(within(list).getByRole('button', { name: 'Add #go' }));
    fireEvent.click(within(list).getByRole('button', { name: 'Add @person.ada' }));
    fireEvent.click(within(list).getByRole('button', { name: 'Dismiss #rust' }));
    expect(hints().value).toBe('#go @person.ada');
    expect(within(list).queryByText('#rust')).toBeNull();

    clip();
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).toMatchObject({
      hints: ['go'],
      mentions: ['@person.ada'],
      suggestionsFeedback: [
        { value: 'go', kind: 'tag', accepted: true },
        { value: '@person.ada', kind: 'mention', accepted: true },
        { value: 'rust', kind: 'tag', accepted: false },
      ],
    });
  });

  it('do not block: a capture before they arrive goes without them, and without feedback', async () => {
    const pending = deferred<SuggestAnswer | null>();
    const w = setup({ draft: () => pending.promise });
    await ready();
    clip();
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta).not.toHaveProperty('suggestionsFeedback');
    await act(async () => pending.resolve(answer([{ value: '#go', kind: 'tag', existing: true, count: 1 }])));
    expect(await screen.findByRole('list', { name: 'Suggested' })).toBeTruthy();
  });

  it.each([
    ['the server is unreachable', () => Promise.reject(Object.assign(new Error('x'), { kind: 'unreachable' }))],
    ['a non-owner key is refused', () => Promise.reject(Object.assign(new Error('x'), { kind: 'rejected', status: 403 }))],
    ['nothing may be sent about the page', () => Promise.resolve(null)],
  ])('render nothing, and no error, when %s', async (_n, draft) => {
    const w = setup({ draft });
    await ready();
    await waitFor(() => expect(w.drafts).toHaveLength(1));
    await act(async () => undefined);
    expect(screen.queryByRole('list', { name: 'Suggested' })).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    clip();
    await waitFor(() => expect(w.requests).toHaveLength(1));
  });

  it('a hosted suggest model: the form says suggestions are match-only, and why', async () => {
    setup({ draft: async () => answer([{ value: '#go', kind: 'tag', existing: true, count: 1 }], { model: 'hosted', embedding: 'none' }) });
    await ready();
    expect(await screen.findByText(MATCH_ONLY_HOSTED)).toBeTruthy();
  });

  it('a local model says nothing of it', async () => {
    setup({ draft: async () => answer([{ value: '#go', kind: 'tag', existing: true, count: 1 }]) });
    await ready();
    await screen.findByRole('list', { name: 'Suggested' });
    expect(screen.queryByText(MATCH_ONLY_HOSTED)).toBeNull();
  });

  it('a restricted caller sends no feedback: the server would refuse the capture', async () => {
    const w = setup({ data: { owner: false }, draft: async () => answer([{ value: '#go', kind: 'tag', existing: true, count: 1 }]) });
    await ready();
    fireEvent.click(await screen.findByRole('button', { name: 'Add #go' }));
    clip();
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta.hints).toEqual(['go']);
    expect(w.requests[0].meta).not.toHaveProperty('suggestionsFeedback');
  });
});

describe('autocomplete', () => {
  beforeEach(() => jest.useFakeTimers());
  afterEach(() => jest.useRealTimers());

  const tick = (ms: number) => act(async () => void jest.advanceTimersByTime(ms));

  it('asks 150 ms after typing pauses, for the token only, about the tab the form shows', async () => {
    const w = setup();
    await ready();
    type(hints(), '#g');
    type(hints(), '#go');
    await tick(PREFIX_DEBOUNCE_MS - 1);
    expect(w.prefixes).toEqual([]);
    await tick(1);
    expect(w.prefixes.map(({ reply: _r, ...p }) => p)).toEqual([{ tabId: 5, sigil: '#', query: 'go' }]);
  });

  it('lists case variants once with their counts added, then "Create … as new"; keys move and accept', async () => {
    const w = setup();
    await ready();
    type(hints(), 'x #lo');
    await tick(PREFIX_DEBOUNCE_MS);
    await act(async () =>
      w.prefixes[0].reply.resolve(
        answer([
          { value: '#Local', kind: 'tag', existing: true, count: 2 },
          { value: '#local', kind: 'tag', existing: true, count: 3 },
          { value: '#lore', kind: 'tag', existing: true, count: 1 },
        ]),
      ),
    );
    // Shortest prefix match first; `#Local`/`#local` once, first spelling, 2 + 3.
    expect(options().map((o) => o.textContent)).toEqual(['#lore1', '#Local5', 'Create #lo as new']);
    fireEvent.keyDown(hints(), { key: 'ArrowDown' });
    expect(options()[1].getAttribute('aria-selected')).toBe('true');
    fireEvent.keyDown(hints(), { key: 'ArrowDown' });
    fireEvent.keyDown(hints(), { key: 'ArrowUp' });
    fireEvent.keyDown(hints(), { key: 'Enter' });
    expect(hints().value).toBe('x #Local ');
  });

  it('Esc closes the list; Tab accepts', async () => {
    const w = setup();
    await ready();
    type(hints(), '#lo');
    await tick(PREFIX_DEBOUNCE_MS);
    await act(async () => w.prefixes[0].reply.resolve(answer([{ value: '#local', kind: 'tag', existing: true, count: 3 }])));
    fireEvent.keyDown(hints(), { key: 'Escape' });
    expect(options()).toEqual([]);
    type(hints(), '#loc');
    await tick(PREFIX_DEBOUNCE_MS);
    await act(async () => w.prefixes[1].reply.resolve(answer([{ value: '#local', kind: 'tag', existing: true, count: 3 }])));
    fireEvent.keyDown(hints(), { key: 'Tab' });
    expect(hints().value).toBe('#local ');
  });

  it('drops a stale answer: an earlier token answering late never shows', async () => {
    const w = setup();
    await ready();
    type(hints(), '#g');
    await tick(PREFIX_DEBOUNCE_MS);
    type(hints(), '#go');
    await tick(PREFIX_DEBOUNCE_MS);
    await act(async () => w.prefixes[1].reply.resolve(answer([{ value: '#golang', kind: 'tag', existing: true, count: 1 }])));
    await act(async () => w.prefixes[0].reply.resolve(answer([{ value: '#gardening', kind: 'tag', existing: true, count: 9 }])));
    expect(options().map((o) => o.textContent)).toEqual(['#golang1', 'Create #go as new']);
  });

  it('a value not accepted is never sent: the ghost of the highlighted entry stays out of the capture', async () => {
    const w = setup();
    await ready();
    type(hints(), '#gol');
    await tick(PREFIX_DEBOUNCE_MS);
    await act(async () => w.prefixes[0].reply.resolve(answer([{ value: '#golang', kind: 'tag', existing: true, count: 1 }])));
    expect(document.querySelector('[data-ghost]')?.textContent).toBe('ang');
    fireEvent.blur(hints());
    clip();
    await waitFor(() => expect(w.requests).toHaveLength(1));
    expect(w.requests[0].meta.hints).toEqual(['gol']);
  });

  it('a failed or refused lookup lists nothing but "Create … as new"', async () => {
    const w = setup();
    await ready();
    type(hints(), '#go');
    await tick(PREFIX_DEBOUNCE_MS);
    await act(async () => w.prefixes[0].reply.reject(Object.assign(new Error('x'), { kind: 'rejected', status: 403 })));
    expect(options().map((o) => o.textContent)).toEqual(['Create #go as new']);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('works in the note: `@` lists entities and accepting writes the mention into the note', async () => {
    const w = setup();
    await ready();
    type(noteField(), 'ask @ad');
    await tick(PREFIX_DEBOUNCE_MS);
    expect(w.prefixes.map((p) => [p.sigil, p.query])).toEqual([['@', 'ad']]);
    await act(async () => w.prefixes[0].reply.resolve(answer([{ value: '@person.ada', kind: 'mention', existing: true, count: 4 }])));
    fireEvent.keyDown(noteField(), { key: 'Enter' });
    expect(noteField().value).toBe('ask @person.ada ');
  });

  describe('a value committed through "Create … as new" shows as new until sent', () => {
    it('in the hints: marked new; an existing value picked is not', async () => {
      const w = setup();
      await ready();
      type(hints(), '#lo');
      await tick(PREFIX_DEBOUNCE_MS);
      await act(async () => w.prefixes[0].reply.resolve(answer([{ value: '#local', kind: 'tag', existing: true, count: 3 }])));
      fireEvent.keyDown(hints(), { key: 'ArrowDown' });
      fireEvent.keyDown(hints(), { key: 'Enter' });
      expect(hints().value).toBe('#lo ');
      type(hints(), '#lo #loc');
      await tick(PREFIX_DEBOUNCE_MS);
      await act(async () => w.prefixes[1].reply.resolve(answer([{ value: '#local', kind: 'tag', existing: true, count: 3 }])));
      fireEvent.keyDown(hints(), { key: 'Enter' });
      expect(hints().value).toBe('#lo #local ');
      fireEvent.blur(hints());

      const list = screen.getByRole('list', { name: 'New in hints' });
      expect(within(list).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['#lonew']);

      clip();
      await waitFor(() => expect(w.requests).toHaveLength(1));
      expect(w.requests[0].meta.hints).toEqual(['lo', 'local']);
      await waitFor(() => expect(screen.queryByRole('list', { name: 'New in hints' })).toBeNull());
    });

    it('in the note: a created mention is marked new while the note still holds it', async () => {
      const w = setup();
      await ready();
      type(noteField(), 'ask @person.zed');
      await tick(PREFIX_DEBOUNCE_MS);
      await act(async () => w.prefixes[0].reply.resolve(answer([])));
      expect(options().map((o) => o.textContent)).toEqual(['Create @person.zed as new']);
      fireEvent.keyDown(noteField(), { key: 'Enter' });
      expect(noteField().value).toBe('ask @person.zed ');

      const list = screen.getByRole('list', { name: 'New in note' });
      expect(within(list).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['@person.zednew']);
      expect(screen.queryByRole('list', { name: 'New in hints' })).toBeNull();

      type(noteField(), 'ask ');
      expect(screen.queryByRole('list', { name: 'New in note' })).toBeNull();
    });
  });

  it('a hosted model reported by a lookup shows the match-only notice', async () => {
    const w = setup();
    await ready();
    type(hints(), '#go');
    await tick(PREFIX_DEBOUNCE_MS);
    await act(async () => w.prefixes[0].reply.resolve(answer([], { model: 'hosted', embedding: 'local' })));
    expect(screen.getByText(MATCH_ONLY_HOSTED)).toBeTruthy();
  });
});
