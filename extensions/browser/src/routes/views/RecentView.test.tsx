import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { GRANT_DENIED, NOT_DUE } from '../../models/captures';
import { DataProvider } from '../../data/provider';
import type { CaptureSummary, ServerCapture } from '../../data/source';
import { fakeSource, type FakeData } from '../../data/testing/fake-source';
import { createMemoryHistory } from '../history';
import { RouteRoot } from '../RouteRoot';

const HOME = 'https://ctxt.example.test';
const WORK = 'https://ctxt.work.example';
const MIN = 60_000;
/**
 * The clock every test reads: a fixed local midday, so a row minutes old
 * is from today and Today and Earlier never depend on when the suite runs.
 * Only Date is frozen; timers stay real.
 */
const NOW = new Date(2026, 5, 15, 12, 0);
beforeEach(() =>
  jest.useFakeTimers({
    now: NOW,
    doNotFake: [
      'hrtime',
      'nextTick',
      'performance',
      'queueMicrotask',
      'requestAnimationFrame',
      'cancelAnimationFrame',
      'requestIdleCallback',
      'cancelIdleCallback',
      'setImmediate',
      'clearImmediate',
      'setInterval',
      'clearInterval',
      'setTimeout',
      'clearTimeout',
    ],
  }),
);
afterEach(() => jest.useRealTimers());
/** `n` minutes before now: rows read their age against the clock. */
const ago = (n: number) => new Date(Date.now() - n * MIN).toISOString();
/** Ten months before now: Earlier. */
const longAgo = () => new Date(2025, 7, 15, 12, 0).toISOString();

function local(id: string, minutes: number, extra: Partial<CaptureSummary> = {}): CaptureSummary {
  return {
    id,
    kind: 'page',
    url: `https://example.test/${id}`,
    title: `Page ${id}`,
    profile: '',
    state: 'done',
    serverOrigin: HOME,
    createdAt: ago(minutes),
    updatedAt: ago(minutes),
    ...extra,
  };
}

function job(id: string, minutes: number, extra: Partial<ServerCapture> = {}): ServerCapture {
  return { jobId: id, status: 'completed', url: `https://example.test/${id}`, createdAt: ago(minutes), ...extra };
}

function mount(given: FakeData) {
  // Kept by reference: a test changes what the source answers from now on.
  const data: FakeData = { serverOrigin: HOME, ...given };
  const source = fakeSource(data);
  const history = createMemoryHistory('/recent');
  render(
    <DataProvider source={source}>
      <RouteRoot history={history} home={<p>capture form</p>} />
    </DataProvider>,
  );
  return { source, history, data };
}

/** Hold the source's `op` calls until released; each call is recorded. */
function hold(source: ReturnType<typeof fakeSource>, op: 'retry' | 'resend' | 'discard') {
  const releases: (() => void)[] = [];
  source.captures[op] = (id: string) => {
    source.calls.push(`captures.${op} ${id}`);
    return new Promise<void>((r) => releases.push(r));
  };
  return () => releases.splice(0).forEach((r) => r());
}

const row = async (title: string) => (await screen.findByText(title)).closest('li') as HTMLElement;
/** A row's status tag: the fixed slot at its start. */
const tag = (r: HTMLElement) => r.querySelector('[data-slot="badge"]') as HTMLElement;
const meta = (r: HTMLElement) => r.querySelector('[data-part="meta"]')?.textContent;
const search = () => screen.getByRole('searchbox', { name: 'Search' });

describe('Recent view (#/recent)', () => {
  it('names itself for assistive tech and lists every capture in one of three statuses', async () => {
    mount({
      captures: [
        local('a', 5, { state: 'sent', jobId: 'j1' }),
        local('b', 4, { state: 'queued' }),
        local('c', 3, { state: 'unauthorized' }),
        local('d', 2, { state: 'rejected', error: 'bad url' }),
      ],
      recent: [job('j9', 6, { status: 'running' })],
    });
    expect(screen.getByRole('heading', { name: 'Recent captures' })).toBeTruthy();
    const today = await screen.findByRole('list', { name: 'Today' });
    await waitFor(() => expect(within(today).getAllByRole('listitem')).toHaveLength(5));
    expect(tag(await row('https://example.test/j9')).textContent).toBe('Sent');
    expect(tag(await row('Page a')).textContent).toBe('Sent');
    expect(tag(await row('Page b')).textContent).toBe('Queued');
    expect(tag(await row('Page c')).textContent).toBe('Queued');
    expect(tag(await row('Page d')).textContent).toBe('Failed');
  });

  it('status tags share one fixed width and take the status colours', async () => {
    mount({ captures: [local('s', 3), local('q', 2, { state: 'queued' }), local('f', 1, { state: 'failed', error: 'boom' })] });
    const tags = await Promise.all(['Page s', 'Page q', 'Page f'].map(async (t) => tag(await row(t))));
    for (const t of tags) expect(t.className).toContain('min-w-15');
    expect(tags.map((t) => t.dataset.variant)).toEqual(['ok', 'warn', 'err']);
  });

  it('a row: serif title, then the kind and its age, or the kind and why it waits or failed', async () => {
    mount({
      captures: [
        local('s', 2, { kind: 'element' }),
        local('q', 3, { state: 'queued', error: 'server unreachable' }),
        local('u', 4, { state: 'unauthorized', error: '401 Unauthorized' }),
        local('f', 5, { state: 'failed', jobId: 'j1', error: '500 from server' }),
        local('x', 6, { state: 'cancelled', jobId: 'j2' }),
        local('n', 7, { state: 'queued', kind: 'selection' }),
      ],
    });
    const s = await row('Page s');
    expect(screen.getByText('Page s').className).toContain('font-serif');
    expect(meta(s)).toBe('Element · 2 min ago');
    expect(meta(await row('Page q'))).toBe('Page · server unreachable');
    expect(meta(await row('Page u'))).toBe('Page · token rejected');
    expect(meta(await row('Page f'))).toBe('Page · 500 from server');
    expect(meta(await row('Page x'))).toBe('Page · cancelled on the server');
    expect(meta(await row('Page n'))).toBe('Selection · 7 min ago');
  });

  it('a server job no local capture sent shows its age only, and its reason when it failed', async () => {
    mount({ recent: [job('j1', 2), job('j2', 3, { status: 'failed' }), job('j3', 4, { status: 'failed', error: 'pipeline broke' })] });
    expect(meta(await row('https://example.test/j1'))).toBe('2 min ago');
    expect(meta(await row('https://example.test/j2'))).toBe('failed on the server');
    expect(meta(await row('https://example.test/j3'))).toBe('pipeline broke');
  });

  it("groups the active server's captures into Today and Earlier", async () => {
    mount({ captures: [local('new', 2), local('old', 0, { createdAt: longAgo(), updatedAt: longAgo() })] });
    const today = await screen.findByRole('list', { name: 'Today' });
    const earlier = screen.getByRole('list', { name: 'Earlier' });
    expect(within(today).getByText('Page new')).toBeTruthy();
    expect(within(earlier).getByText('Page old')).toBeTruthy();
    expect(meta(within(earlier).getByRole('listitem'))).toBe('Page · 10 months ago');
    expect(screen.getByRole('heading', { name: 'Today' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Earlier' })).toBeTruthy();
  });

  it('only Earlier when nothing is from today', async () => {
    mount({ captures: [local('old', 0, { createdAt: longAgo(), updatedAt: longAgo() })] });
    await screen.findByRole('list', { name: 'Earlier' });
    expect(screen.queryByRole('heading', { name: 'Today' })).toBeNull();
  });

  describe('Open in ctxt, on sent rows', () => {
    it("opens the object in the server's own UI, in a new tab, when the server serves one", async () => {
      mount({ captures: [local('d', 1, { objectId: 'o 1' })], uiLink: `${HOME}/ui/` });
      const link = await within(await row('Page d')).findByRole('link', { name: 'Open in ctxt' });
      expect(link.getAttribute('href')).toBe(`${HOME}/ui/objects/o%201`);
      expect(link.getAttribute('target')).toBe('_blank');
      expect(link.getAttribute('rel')).toContain('noopener');
    });

    it('the link keeps its row description while its tooltip shows', async () => {
      mount({ captures: [local('d', 1, { objectId: 'o1' })], uiLink: `${HOME}/ui/` });
      const link = await within(await row('Page d')).findByRole('link', { name: 'Open in ctxt' });
      act(() => link.focus());
      await screen.findByRole('tooltip', { name: 'Open in ctxt' });
      expect(document.getElementById(link.getAttribute('aria-describedby')!)?.textContent).toBe('Page d');
    });

    it('builds the link under the UI path whether or not it ends in a slash', async () => {
      mount({ captures: [local('d', 1, { objectId: 'o/1' })], uiLink: `${HOME}/ui` });
      const link = await within(await row('Page d')).findByRole('link', { name: 'Open in ctxt' });
      expect(link.getAttribute('href')).toBe(`${HOME}/ui/objects/o%2F1`);
    });

    it('no Open for an object id that is a path step', async () => {
      mount({ captures: [local('a', 1, { objectId: '.' }), local('b', 2, { objectId: '..' }), local('c', 3, { objectId: 'ok' })], uiLink: `${HOME}/ui/` });
      await within(await row('Page c')).findByRole('link', { name: 'Open in ctxt' });
      for (const t of ['Page a', 'Page b']) {
        const r = await row(t);
        expect(within(r).queryByRole('link', { name: 'Open in ctxt' })).toBeNull();
        expect(within(r).queryByRole('button', { name: 'Open in ctxt' })).toBeNull();
      }
    });

    it("after a server change, opens in the new server's UI", async () => {
      const { source, data } = mount({ captures: [local('d', 1, { objectId: 'o1', serverOrigin: HOME })], uiLink: `${HOME}/ui/` });
      await within(await row('Page d')).findByRole('link', { name: 'Open in ctxt' });
      data.serverOrigin = WORK;
      data.uiLink = `${WORK}/ui/`;
      data.captures = [local('d', 1, { objectId: 'o1', serverOrigin: WORK })];
      act(() => {
        source.emit({ kind: 'session' });
        source.emit({ kind: 'captures' });
      });
      await waitFor(() =>
        expect(within(screen.getByText('Page d').closest('li')!).getByRole('link', { name: 'Open in ctxt' }).getAttribute('href')).toBe(
          `${WORK}/ui/objects/o1`,
        ),
      );
    });

    it('opens the object in the panel when the server serves no UI', async () => {
      const { history } = mount({ captures: [local('d', 1, { objectId: 'o1' })], uiLink: null });
      fireEvent.click(within(await row('Page d')).getByRole('button', { name: 'Open in ctxt' }));
      expect(history.location()).toBe('/objects/o1');
    });

    it('a server job that made an object opens too', async () => {
      const { history } = mount({ recent: [job('j1', 1, { objectId: 'o9' })] });
      fireEvent.click(within(await row('https://example.test/j1')).getByRole('button', { name: 'Open in ctxt' }));
      expect(history.location()).toBe('/objects/o9');
    });

    it('not on a row without an object yet, nor on queued or failed rows, nor on one sent to another server', async () => {
      mount({
        captures: [
          local('s', 1, { state: 'sent', jobId: 'j1' }),
          local('q', 2, { state: 'queued' }),
          local('f', 3, { state: 'failed', error: 'boom' }),
          local('w', 4, { objectId: 'o2', serverOrigin: WORK }),
        ],
        uiLink: `${HOME}/ui/`,
      });
      for (const t of ['Page s', 'Page q', 'Page f', 'Page w']) {
        const r = await row(t);
        expect(within(r).queryByRole('link', { name: 'Open in ctxt' })).toBeNull();
        expect(within(r).queryByRole('button', { name: 'Open in ctxt' })).toBeNull();
      }
    });
  });

  it('Retry on failed and refused captures, as named icon buttons, through the worker', async () => {
    const { source } = mount({
      captures: [local('f', 2, { state: 'failed', error: 'boom' }), local('r', 1, { state: 'rejected', error: 'bad url' })],
    });
    const retry = within(await row('Page f')).getByRole('button', { name: 'Retry' });
    expect(retry.textContent).toBe('');
    fireEvent.click(retry);
    fireEvent.click(within(await row('Page r')).getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(source.calls).toEqual(expect.arrayContaining(['captures.retry f', 'captures.retry r'])));
  });

  it('no Retry on sent or server-only rows, nor after a rejected token', async () => {
    mount({
      captures: [local('d', 4), local('s', 3, { state: 'sent', jobId: 'j1' }), local('u', 1, { state: 'unauthorized' })],
      recent: [job('j8', 5, { status: 'failed' })],
    });
    for (const t of ['Page d', 'Page s', 'Page u', 'https://example.test/j8']) {
      expect(within(await row(t)).queryByRole('button', { name: 'Retry' })).toBeNull();
    }
  });

  it('a queued capture offers Retry and Discard, each told apart by its row title', async () => {
    const { source } = mount({
      captures: [local('q', 2, { state: 'queued', error: 'server unreachable' }), local('f', 1, { state: 'failed', error: 'boom' })],
    });
    const q = await row('Page q');
    const retry = within(q).getByRole('button', { name: 'Retry' });
    expect(document.getElementById(retry.getAttribute('aria-describedby')!)?.textContent).toBe('Page q');
    expect(within(q).getByRole('button', { name: 'Discard' }).dataset.variant).toBe('destructive');
    fireEvent.click(retry);
    await waitFor(() => expect(source.calls).toContain('captures.retry q'));
    fireEvent.click(within(await row('Page q')).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(source.calls).toContain('captures.discard q'));
  });

  it("a queued capture's Retry that sent nothing says so, under the list", async () => {
    const refusal = Object.assign(new Error(NOT_DUE), { name: 'NotSent', kind: 'not-sent', tried: false });
    mount({ captures: [local('q', 1, { state: 'queued', error: 'server unreachable' })], failing: { 'captures.retry': refusal } });
    fireEvent.click(within(await row('Page q')).getByRole('button', { name: 'Retry' }));
    expect((await screen.findByRole('alert')).textContent).toBe(NOT_DUE);
  });

  it('a capture the server failed offers Retry and Discard', async () => {
    const { source } = mount({
      captures: [
        local('x', 2, { state: 'failed', jobId: 'j1', error: 'pipeline broke' }),
        local('y', 1, { state: 'failed', jobId: 'j2', error: 'pipeline broke' }),
      ],
    });
    fireEvent.click(within(await row('Page x')).getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(source.calls).toContain('captures.retry x'));
    fireEvent.click(within(await row('Page y')).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(source.calls).toContain('captures.discard y'));
  });

  it('a capture the server cancelled offers Discard, no Retry', async () => {
    const { source } = mount({ captures: [local('x', 2, { state: 'cancelled', jobId: 'j1' })] });
    const r = await row('Page x');
    expect(within(r).queryByRole('button', { name: 'Retry' })).toBeNull();
    fireEvent.click(within(r).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(source.calls).toContain('captures.discard x'));
  });

  it('a refused capture offers Discard beside Retry; one refused for site access offers Discard only', async () => {
    const { source } = mount({
      captures: [local('r', 2, { state: 'rejected', error: 'bad url' }), local('g', 1, { state: 'rejected', error: GRANT_DENIED })],
    });
    const r = await row('Page r');
    expect(within(r).getByRole('button', { name: 'Retry' })).toBeTruthy();
    fireEvent.click(within(r).getByRole('button', { name: 'Discard' }));
    const g = await row('Page g');
    expect(within(g).queryByRole('button', { name: 'Retry' })).toBeNull();
    fireEvent.click(within(g).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(source.calls).toEqual(expect.arrayContaining(['captures.discard r', 'captures.discard g'])));
  });

  it('row actions are the shared icon buttons: Discard destructive, the rest neutral; all in one fixed-width lane', async () => {
    mount({
      captures: [local('r', 2, { state: 'rejected', error: 'bad url' }), local('d', 1, { objectId: 'o1' })],
      recent: [],
      uiLink: null,
    });
    const r = await row('Page r');
    expect(within(r).getByRole('button', { name: 'Discard' }).dataset.variant).toBe('destructive');
    expect(within(r).getByRole('button', { name: 'Retry' }).dataset.variant).toBe('neutral');
    expect(within(await row('Page d')).getByRole('button', { name: 'Open in ctxt' }).dataset.variant).toBe('neutral');
    expect(r.querySelectorAll('[data-slot="icon-button"]')).toHaveLength(2);
    expect((r.querySelector('[data-part="actions"]') as HTMLElement).className).toContain('w-[66px]');
  });

  it("while a row's action runs, its actions are disabled and a second click sends nothing; other rows stay usable", async () => {
    const { source } = mount({
      captures: [local('f', 2, { state: 'failed', jobId: 'j1', error: 'boom' }), local('g', 1, { state: 'failed', jobId: 'j2', error: 'boom' })],
    });
    const release = hold(source, 'retry');
    const f = await row('Page f');
    const retry = within(f).getByRole('button', { name: 'Retry' });
    fireEvent.click(retry);
    fireEvent.click(retry);
    fireEvent.click(within(f).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(retry.getAttribute('aria-disabled')).toBe('true'));
    expect(within(f).getByRole('button', { name: 'Discard' }).getAttribute('aria-disabled')).toBe('true');
    expect(source.calls.filter((c) => c.startsWith('captures.retry'))).toEqual(['captures.retry f']);
    expect(source.calls).not.toContain('captures.discard f');
    const g = await row('Page g');
    expect(within(g).getByRole('button', { name: 'Retry' }).getAttribute('aria-disabled')).toBeNull();
    await act(async () => release());
    await waitFor(() => expect(within(screen.getByText('Page f').closest('li')!).getByRole('button', { name: 'Retry' }).getAttribute('aria-disabled')).toBeNull());
  });

  it('a held row: Send cannot be pressed twice while it runs', async () => {
    const { source } = mount({ captures: [local('w', 1, { state: 'held', error: 'server-changed', serverOrigin: WORK })] });
    const release = hold(source, 'resend');
    const send = within(await row('Page w')).getByRole('button', { name: 'Send to ctxt.example.test' });
    fireEvent.click(send);
    fireEvent.click(send);
    await waitFor(() => expect(send.getAttribute('aria-disabled')).toBe('true'));
    fireEvent.click(send);
    expect(source.calls.filter((c) => c.startsWith('captures.resend'))).toEqual(['captures.resend w']);
    await act(async () => release());
  });

  it('a row action is described by its row title, so repeated names stay apart', async () => {
    mount({ captures: [local('r', 2, { state: 'rejected', error: 'bad url' })] });
    const discard = within(await row('Page r')).getByRole('button', { name: 'Discard' });
    expect(document.getElementById(discard.getAttribute('aria-describedby')!)?.textContent).toBe('Page r');
  });

  it('Discard keeps keyboard focus in the view: the search field takes it', async () => {
    mount({ captures: [local('r', 2, { state: 'rejected', error: 'bad url' }), local('d', 1)] });
    const discard = within(await row('Page r')).getByRole('button', { name: 'Discard' });
    discard.focus();
    fireEvent.click(discard);
    await waitFor(() => expect(screen.queryByText('Page r')).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(search()));
  });

  describe('captures held for another server', () => {
    const held = (id: string, minutes: number, extra: Partial<CaptureSummary> = {}) =>
      local(id, minutes, { state: 'held', error: 'server-changed', serverOrigin: WORK, ...extra });

    it("sit in a group of their own named after that server, above the active server's captures", async () => {
      mount({ captures: [held('w1', 12), held('w2', 180, { kind: 'element' }), local('h', 2)] });
      const group = await screen.findByRole('list', { name: 'Queued for ctxt.work.example' });
      expect(within(group).getAllByRole('listitem')).toHaveLength(2);
      const note = screen.getByText('These captures belong to ctxt.work.example. They stay queued and send when you switch to ctxt.work.example. Nothing is sent to ctxt.example.test.');
      expect(group.getAttribute('aria-describedby')).toBe(note.id);
      expect(meta(within(group).getAllByRole('listitem')[0])).toBe('Page · 12 min ago · sends when ctxt.work.example is active');
      expect(meta(within(group).getAllByRole('listitem')[1])).toBe('Element · 3 h ago · sends when ctxt.work.example is active');
      expect(tag(within(group).getAllByRole('listitem')[0]).textContent).toBe('Queued');
      const active = screen.getByRole('list', { name: 'Active server: ctxt.example.test' });
      expect(within(active).getByText('Page h')).toBeTruthy();
      expect(screen.queryByRole('heading', { name: 'Today' })).toBeNull();
      // The other server's group comes first.
      const lists = screen.getAllByRole('list').map((l) => document.getElementById(l.getAttribute('aria-labelledby')!)?.textContent);
      expect(lists).toEqual(['Queued for ctxt.work.example', 'Active server: ctxt.example.test']);
    });

    it('offer Discard, and Send to the active server', async () => {
      const { source } = mount({ captures: [held('w', 1)] });
      const r = await row('Page w');
      fireEvent.click(within(r).getByRole('button', { name: 'Send to ctxt.example.test' }));
      await waitFor(() => expect(source.calls).toContain('captures.resend w'));
      fireEvent.click(within(r).getByRole('button', { name: 'Discard' }));
      await waitFor(() => expect(source.calls).toContain('captures.discard w'));
      await waitFor(() => expect(screen.queryByText('Page w')).toBeNull());
    });

    it('a refused send says why, under the list', async () => {
      const refusal = Object.assign(new Error('Daily capture limit reached for https://ctxt.example.test: 0 of 500 left today. Nothing was sent.'), {
        name: 'LimitReached',
      });
      mount({ captures: [held('w', 1)], failing: { 'captures.resend': refusal } });
      fireEvent.click(within(await row('Page w')).getByRole('button', { name: 'Send to ctxt.example.test' }));
      expect((await screen.findByRole('alert')).textContent).toContain('Daily capture limit reached');
    });

    it('a capture held on the active server (a setting unreadable) stays in the main list with its reason', async () => {
      mount({ captures: [local('h', 1, { state: 'held', error: 'The server setting cannot be read.' })] });
      const today = await screen.findByRole('list', { name: 'Today' });
      const r = within(today).getByRole('listitem');
      expect(tag(r).textContent).toBe('Queued');
      expect(meta(r)).toBe('Page · The server setting cannot be read.');
      expect(screen.queryByText(/These captures belong to/)).toBeNull();
    });
  });

  describe('search', () => {
    const rows = () => [
      local('a', 3, { title: 'Field notes on slow reading' }),
      local('b', 2, { title: 'Pacing chart', url: 'https://charts.example/pace' }),
    ];

    it("the field reads Search or RSQL and filters this device's list as you type", async () => {
      mount({ captures: rows() });
      await screen.findByText('Pacing chart');
      expect(search().getAttribute('placeholder')).toBe('Search or RSQL');
      fireEvent.change(search(), { target: { value: 'SLOW' } });
      expect(screen.getByText('Field notes on slow reading')).toBeTruthy();
      expect(screen.queryByText('Pacing chart')).toBeNull();
      fireEvent.change(search(), { target: { value: 'charts.example' } });
      expect(screen.getByText('Pacing chart')).toBeTruthy();
    });

    it('nothing matching: says so, and Clear search brings the list back with focus in the field', async () => {
      mount({ captures: rows() });
      await screen.findByText('Pacing chart');
      fireEvent.change(search(), { target: { value: 'zzz-nothing' } });
      expect(screen.getByRole('heading', { name: 'No recent captures match "zzz-nothing"' })).toBeTruthy();
      expect(screen.queryByRole('list')).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
      expect((search() as HTMLInputElement).value).toBe('');
      expect(document.activeElement).toBe(search());
      expect(screen.getByText('Pacing chart')).toBeTruthy();
      expect(screen.queryByRole('heading', { name: /No recent captures match/ })).toBeNull();
    });

    it('nothing matching here: the empty state does not claim nothing exists, and offers to search the server', async () => {
      const { history } = mount({ captures: rows() });
      await screen.findByText('Pacing chart');
      fireEvent.change(search(), { target: { value: ' zzz-nothing ' } });
      expect(screen.getByRole('heading', { name: 'No recent captures match "zzz-nothing"' })).toBeTruthy();
      expect(screen.getByText('Only your latest captures are listed here.')).toBeTruthy();
      const server = screen.getByRole('button', { name: 'Search the server for "zzz-nothing"' });
      // A long query wraps in the narrow panel instead of running past it.
      expect(server.className).toContain('whitespace-normal');
      fireEvent.click(server);
      expect(history.location()).toBe(`/browse?q=${encodeURIComponent('zzz-nothing')}`);
    });

    it('says what a search leaves, to assistive tech, and how Enter differs', async () => {
      mount({ captures: rows() });
      await screen.findByText('Pacing chart');
      const live = screen.getByRole('status', { name: 'Search results' });
      expect(live.textContent).toBe('');
      fireEvent.change(search(), { target: { value: 'pac' } });
      expect(live.textContent).toBe('1 capture shown');
      fireEvent.change(search(), { target: { value: 'zzz-nothing' } });
      expect(live.textContent).toBe('No recent captures match "zzz-nothing"');
      expect(document.getElementById(search().getAttribute('aria-describedby')!)?.textContent).toBe(
        'Typing filters this list. Enter searches the server.',
      );
    });

    it('Enter searches the server, in the panel', async () => {
      const { history } = mount({ captures: rows() });
      await screen.findByText('Pacing chart');
      fireEvent.change(search(), { target: { value: ' mention=="slow" ' } });
      fireEvent.submit(search().closest('form')!);
      expect(history.location()).toBe(`/browse?q=${encodeURIComponent('mention=="slow"')}`);
    });

    it('the field has no button of its own: Enter submits', async () => {
      mount({ captures: rows() });
      await screen.findByText('Pacing chart');
      expect(within(screen.getByRole('search')).queryByRole('button')).toBeNull();
    });
  });

  it('nothing yet: an empty state, and no search field', async () => {
    mount({});
    expect(await screen.findByRole('heading', { name: 'No captures yet' })).toBeTruthy();
    expect(screen.getByText('Captures you make show up here, with their status.')).toBeTruthy();
    expect(screen.queryByRole('searchbox')).toBeNull();
  });

  it('a server that cannot be reached leaves the local rows and says so', async () => {
    mount({ captures: [local('a', 1)], failing: { 'captures.recent': { kind: 'unreachable', reason: 'network' } } });
    expect(await row('Page a')).toBeTruthy();
    // The data client retries a failed read once before it reports it.
    expect((await screen.findByRole('status', { name: 'Server list' }, { timeout: 4000 })).textContent).toContain('Cannot reach the server');
  });

  it('refreshes after an action', async () => {
    const { source } = mount({ captures: [local('f', 1, { state: 'failed' })] });
    const before = source.calls.filter((c) => c === 'captures.list').length;
    await act(async () => {
      fireEvent.click(within(await row('Page f')).getByRole('button', { name: 'Retry' }));
    });
    await waitFor(() => expect(source.calls.filter((c) => c === 'captures.list').length).toBeGreaterThan(before));
  });
});

describe('Recent view, design values', () => {
  const c = (el: Element) => (el.getAttribute('class') ?? '').split(/\s+/);

  it('the section adds no padding of its own; the search field is 38 tall', async () => {
    mount({ captures: [local('d', 1)] });
    await row('Page d');
    expect(c(search().closest('section')!)).not.toEqual(expect.arrayContaining(['px-1']));
    expect(c(search())).toContain('h-[38px]');
  });

  it('the Open link is drawn as an icon button: 32px hit area around a 28px face; actions 66 wide, 2px apart', async () => {
    mount({ captures: [local('d', 1, { objectId: 'o1' })], uiLink: `${HOME}/ui/` });
    const r = await row('Page d');
    const link = await within(r).findByRole('link', { name: 'Open in ctxt' });
    expect(c(link)).toContain('size-8');
    const face = link.querySelector('[data-slot="icon-button-face"]')!;
    expect(c(face)).toEqual(expect.arrayContaining(['size-7', 'border-border', 'bg-secondary']));
    expect(c(r.querySelector('[data-part="actions"]')!)).toEqual(expect.arrayContaining(['w-[66px]', 'gap-0.5']));
  });

  it("the row glyphs are the design's: open, retry and a plain bin, 15px in the 24 grid at stroke 2", async () => {
    mount({
      captures: [local('r', 2, { state: 'rejected', error: 'bad url' }), local('d', 1, { objectId: 'o1' })],
      recent: [],
      uiLink: null,
    });
    const r = await row('Page r');
    const glyph = (button: HTMLElement) => {
      const svg = button.querySelector('svg')!;
      return {
        d: [...svg.querySelectorAll('path')].map((p) => p.getAttribute('d')).join(' '),
        others: svg.querySelectorAll(':not(path)').length,
        viewBox: svg.getAttribute('viewBox'),
        size: c(svg).includes('size-[15px]'),
        stroke: svg.getAttribute('stroke-width'),
      };
    };
    const at = { viewBox: '0 0 24 24', size: true, stroke: '2', others: 0 };
    expect(glyph(within(r).getByRole('button', { name: 'Retry' }))).toEqual({ ...at, d: 'M20 12a8 8 0 1 1-2.3-5.6M20 4v5h-5' });
    expect(glyph(within(r).getByRole('button', { name: 'Discard' }))).toEqual({ ...at, d: 'M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13' });
    expect(glyph(within(await row('Page d')).getByRole('button', { name: 'Open in ctxt' }))).toEqual({
      ...at,
      d: 'M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5',
    });
  });
});
