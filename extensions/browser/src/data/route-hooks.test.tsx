import { act, render, screen, waitFor } from '@testing-library/react';
import { useList, useThisPage } from './hooks';
import { DataProvider } from './provider';
import { fakeSource, object } from './testing/fake-source';

function List({ id }: { id: string }) {
  const l = useList(id);
  if (!l.supported) return <p>hidden</p>;
  return (
    <div>
      <p data-testid="title">{l.data?.title ?? ''}</p>
      <p data-testid="items">{(l.items.data ?? []).map((o) => o.id).join(',')}</p>
      {l.items.hasMore && <button onClick={l.items.fetchMore}>more</button>}
    </div>
  );
}

function ThisPage() {
  const p = useThisPage();
  if (!p.supported) return <p>hidden</p>;
  const v = p.data;
  return <p data-testid="items">{!v ? 'loading' : v.blocked ? `blocked:${v.blocked}` : (v.object?.id ?? 'none')}</p>;
}

describe('useList', () => {
  it('reads a list and pages its objects by cursor, keyed by profile', async () => {
    const source = fakeSource({
      activeProfile: 'work',
      pageSize: 1,
      lists: [{ id: 'l1', title: 'Reading', items: [object('a'), object('b')] }],
    });
    render(<DataProvider source={source}><List id="l1" /></DataProvider>);
    await waitFor(() => expect(screen.getByTestId('items').textContent).toBe('a'));
    expect(screen.getByTestId('title').textContent).toBe('Reading');
    act(() => screen.getByText('more').click());
    await waitFor(() => expect(screen.getByTestId('items').textContent).toBe('a,b'));
    expect(source.calls.filter((c) => c.startsWith('lists'))).toEqual(['lists.get l1 cursor=', 'lists.get l1 cursor=1']);
  });

  it('hides the feature when the server has no lists', async () => {
    const source = fakeSource({ unsupported: ['lists.get'] });
    render(<DataProvider source={source}><List id="l1" /></DataProvider>);
    await waitFor(() => expect(screen.getByText('hidden')).toBeTruthy());
  });
});

describe('useThisPage', () => {
  it('reads the object of the active tab page', async () => {
    const source = fakeSource({ page: { url: 'https://example.com/post', title: 'P', total: 2, object: object('p1') } });
    render(<DataProvider source={source}><ThisPage /></DataProvider>);
    await waitFor(() => expect(screen.getByTestId('items').textContent).toBe('p1'));
  });

  it('passes the reason a page was not looked up', async () => {
    const source = fakeSource({ page: { blocked: 'domain' } });
    render(<DataProvider source={source}><ThisPage /></DataProvider>);
    await waitFor(() => expect(screen.getByTestId('items').textContent).toBe('blocked:domain'));
  });

  it('reads the page again when the source says the tab changed', async () => {
    const source = fakeSource({ page: { url: 'https://example.com/post', title: 'P', total: 0 } });
    render(<DataProvider source={source}><ThisPage /></DataProvider>);
    await waitFor(() => expect(source.calls.filter((c) => c.startsWith('thisPage.view'))).toHaveLength(1));
    act(() => source.emit({ kind: 'page' }));
    await waitFor(() => expect(source.calls.filter((c) => c.startsWith('thisPage.view'))).toHaveLength(2));
  });

  it('hides the feature when the source has no this-page read', async () => {
    const source = fakeSource();
    delete (source as { thisPage?: unknown }).thisPage;
    render(<DataProvider source={source}><ThisPage /></DataProvider>);
    await waitFor(() => expect(screen.getByText('hidden')).toBeTruthy());
  });
});
