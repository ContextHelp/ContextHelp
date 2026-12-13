import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { GRANT_DENIED } from '../../models/captures';
import { DataProvider } from '../../data/provider';
import type { CaptureSummary, ServerCapture } from '../../data/source';
import { fakeSource, type FakeData } from '../../data/testing/fake-source';
import { createMemoryHistory } from '../history';
import { RouteRoot } from '../RouteRoot';

const at = (n: number) => new Date(Date.UTC(2026, 11, 1, 0, n)).toISOString();

function local(id: string, n: number, extra: Partial<CaptureSummary> = {}): CaptureSummary {
  return {
    id,
    kind: 'page',
    url: `https://example.test/${id}`,
    title: `Page ${id}`,
    profile: '',
    state: 'done',
    serverOrigin: 'https://ctxt.example.test',
    createdAt: at(n),
    updatedAt: at(n),
    ...extra,
  };
}

function job(id: string, n: number, extra: Partial<ServerCapture> = {}): ServerCapture {
  return { jobId: id, status: 'completed', url: `https://example.test/${id}`, createdAt: at(n), ...extra };
}

function mount(data: FakeData) {
  const source = fakeSource(data);
  const history = createMemoryHistory('/recent');
  render(
    <DataProvider source={source}>
      <RouteRoot history={history} home={<p>capture form</p>} />
    </DataProvider>,
  );
  return { source, history };
}

const row = async (title: string) => (await screen.findByText(title)).closest('li') as HTMLElement;

describe('Recent view (#/recent)', () => {
  it('lists local captures and server jobs with a state badge each', async () => {
    mount({
      captures: [
        local('a', 5, { state: 'sent', jobId: 'j1' }),
        local('b', 4, { state: 'queued' }),
        local('c', 3, { state: 'unauthorized' }),
      ],
      recent: [job('j9', 6, { status: 'running' })],
    });
    expect(screen.getByRole('heading', { name: 'Recent captures' })).toBeTruthy();
    const list = await screen.findByRole('list', { name: 'Recent captures' });
    await waitFor(() => expect(within(list).getAllByRole('listitem')).toHaveLength(4));
    expect(within(await row('https://example.test/j9')).getByText('Processing')).toBeTruthy();
    expect(within(await row('Page a')).getByText('Processing')).toBeTruthy();
    expect(within(await row('Page b')).getByText('Queued')).toBeTruthy();
    expect(within(await row('Page c')).getByText('Token refused')).toBeTruthy();
  });

  it('shows a finished server job on its local capture without reload', async () => {
    mount({ captures: [local('a', 1, { state: 'sent', jobId: 'j1' })], recent: [job('j1', 1, { status: 'failed', error: 'pipeline broke' })] });
    const r = await row('Page a');
    await waitFor(() => expect(within(r).getByText('Failed on the server')).toBeTruthy());
    expect(within(r).getByText('pipeline broke')).toBeTruthy();
  });

  it('Retry on failed and rejected captures, through the worker', async () => {
    const { source } = mount({
      captures: [local('f', 2, { state: 'failed', error: 'boom' }), local('r', 1, { state: 'rejected', error: 'bad url' })],
    });
    fireEvent.click(within(await row('Page f')).getByRole('button', { name: 'Retry' }));
    fireEvent.click(within(await row('Page r')).getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(source.calls).toEqual(expect.arrayContaining(['captures.retry f', 'captures.retry r'])));
  });

  it('no Retry on done, sent or server-only rows', async () => {
    mount({ captures: [local('d', 2), local('s', 1, { state: 'sent', jobId: 'j1' })], recent: [job('j8', 3, { status: 'failed' })] });
    for (const t of ['Page d', 'Page s', 'https://example.test/j8']) {
      expect(within(await row(t)).queryByRole('button', { name: 'Retry' })).toBeNull();
    }
  });

  it('a capture the server failed says so and offers Retry and Discard', async () => {
    const { source } = mount({
      captures: [
        local('x', 2, { state: 'failed', jobId: 'j1', error: 'pipeline broke' }),
        local('y', 1, { state: 'failed', jobId: 'j2', error: 'pipeline broke' }),
      ],
    });
    const r = await row('Page x');
    expect(within(r).getByText('Failed on the server')).toBeTruthy();
    expect(within(r).getByText('pipeline broke')).toBeTruthy();
    fireEvent.click(within(r).getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(source.calls).toContain('captures.retry x'));
    fireEvent.click(within(await row('Page y')).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(source.calls).toContain('captures.discard y'));
  });

  it('a capture the server cancelled says so and offers Discard, no Retry', async () => {
    const { source } = mount({
      captures: [local('x', 2, { state: 'cancelled', jobId: 'j1' })],
      recent: [job('j9', 1, { status: 'cancelled' })],
    });
    const r = await row('Page x');
    expect(within(r).getByText('Cancelled on the server')).toBeTruthy();
    expect(within(r).queryByText('Failed on the server')).toBeNull();
    expect(within(r).queryByRole('button', { name: 'Retry' })).toBeNull();
    const other = await row('https://example.test/j9');
    expect(within(other).getByText('Cancelled on the server')).toBeTruthy();
    expect(within(other).queryByRole('button')).toBeNull();
    fireEvent.click(within(r).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(source.calls).toContain('captures.discard x'));
  });

  it('a capture that failed before the server accepted it keeps Retry', async () => {
    mount({ captures: [local('n', 1, { state: 'failed', error: 'network down' })] });
    const r = await row('Page n');
    expect(within(r).getByText('Failed')).toBeTruthy();
    expect(within(r).queryByText('Failed on the server')).toBeNull();
    expect(within(r).getByRole('button', { name: 'Retry' })).toBeTruthy();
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

  it('a held capture names the server it was staged for and offers Resend and Discard', async () => {
    const { source } = mount({
      captures: [local('h', 1, { state: 'held', error: 'server-changed', serverOrigin: 'https://old.example.test' })],
    });
    const r = await row('Page h');
    expect(within(r).getByText('Held')).toBeTruthy();
    expect(within(r).getByText('Staged for https://old.example.test')).toBeTruthy();
    expect(within(r).queryByText('server-changed')).toBeNull();
    fireEvent.click(within(r).getByRole('button', { name: 'Resend' }));
    await waitFor(() => expect(source.calls).toContain('captures.resend h'));
    fireEvent.click(within(r).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(source.calls).toContain('captures.discard h'));
    await waitFor(() => expect(screen.queryByText('Page h')).toBeNull());
  });

  it('a refused resend says why, under the list', async () => {
    const refusal = Object.assign(new Error('Daily capture limit reached for https://ctxt.example.test: 0 of 500 left today. Nothing was sent.'), {
      name: 'LimitReached',
    });
    mount({
      captures: [local('h', 1, { state: 'held', error: 'server-changed' })],
      failing: { 'captures.resend': refusal },
    });
    fireEvent.click(within(await row('Page h')).getByRole('button', { name: 'Resend' }));
    expect((await screen.findByRole('alert')).textContent).toContain('Daily capture limit reached');
  });

  it('a done capture with an object opens it in the sidebar', async () => {
    const { history } = mount({ captures: [local('d', 1, { objectId: 'o1' })] });
    fireEvent.click(within(await row('Page d')).getByRole('button', { name: 'Page d' }));
    expect(history.location()).toBe('/objects/o1');
  });

  it('a server that cannot be reached leaves the local rows and says so', async () => {
    mount({ captures: [local('a', 1)], failing: { 'captures.recent': { kind: 'unreachable', reason: 'network' } } });
    expect(await row('Page a')).toBeTruthy();
    // The data client retries a failed read once before it reports it.
    expect((await screen.findByRole('status', { name: 'Server list' }, { timeout: 4000 })).textContent).toContain('Cannot reach the server');
  });

  it('says so when there is nothing yet', async () => {
    mount({});
    expect(await screen.findByText('No captures yet.')).toBeTruthy();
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
