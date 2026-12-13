import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { DataProvider } from '../data/provider';
import { fakeSource, object, type FakeData } from '../data/testing/fake-source';
import { createHashHistory, createMemoryHistory, type RouteHistory } from './history';
import { RouteRoot } from './RouteRoot';

const DATA: FakeData = {
  objects: [
    object('o1', { summaries: ['First object\nmore'], tags: [{ label: 'reading' }], source: 'https://example.test/a' }),
    object('o2', { summaries: ['Second object'] }),
  ],
  entities: [{ slug: 'people.ada', title: 'Ada' }],
  backlinks: { 'people.ada': [object('o2', { summaries: ['Second object'] })] },
  results: { '': [object('o1', { summaries: ['First object'] })] },
  lists: [{ id: 'l1', title: 'Reading list', items: [object('o2', { summaries: ['Second object'] })] }],
  thisPage: [object('o1', { summaries: ['First object'] })],
};

function mount(history: RouteHistory, data: FakeData = DATA) {
  const source = fakeSource(data);
  render(
    <DataProvider source={source}>
      <RouteRoot history={history} home={<p>capture form</p>} />
    </DataProvider>,
  );
  return source;
}

const histories: Array<[string, (path: string) => RouteHistory]> = [
  ['memory', (p) => createMemoryHistory(p)],
  [
    'hash',
    (p) => {
      window.location.hash = p;
      return createHashHistory(window);
    },
  ],
];

describe.each(histories)('route components under %s history', (_, make) => {
  afterEach(() => {
    window.location.hash = '';
  });

  it('home renders the surface start view', () => {
    mount(make('/'));
    expect(screen.getByText('capture form')).toBeTruthy();
  });

  it('object: title, type, tags and source', async () => {
    mount(make('/objects/o1'));
    expect(await screen.findByRole('heading', { name: 'First object' })).toBeTruthy();
    expect(screen.getByRole('list', { name: 'Tags' }).textContent).toContain('#reading');
    expect(screen.getByRole('link', { name: 'https://example.test/a' }).getAttribute('rel')).toContain('noreferrer');
  });

  it('entity: title and backlinks; a backlink opens its object', async () => {
    const h = make('/entities/people.ada');
    mount(h);
    expect(await screen.findByRole('heading', { name: 'Ada' })).toBeTruthy();
    fireEvent.click(await screen.findByRole('button', { name: 'Second object' }));
    await waitFor(() => expect(h.location()).toBe('/objects/o2'));
    expect(await screen.findByRole('heading', { name: 'Second object' })).toBeTruthy();
    // Focus follows the route change to the new view.
    expect(document.activeElement?.contains(screen.getByRole('heading', { name: 'Second object' }))).toBe(true);
  });

  it('browse: searches the query and a new query moves the route', async () => {
    const h = make('/browse?q=first');
    const source = mount(h);
    expect(await screen.findByRole('button', { name: 'First object' })).toBeTruthy();
    expect(source.calls).toContain('search first profile= cursor=');
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search' }), { target: { value: 'other' } });
    fireEvent.submit(screen.getByRole('search'));
    await waitFor(() => expect(h.location()).toBe('/browse?q=other'));
  });

  it('list: title and objects', async () => {
    mount(make('/lists/l1'));
    expect(await screen.findByRole('heading', { name: 'Reading list' })).toBeTruthy();
    expect(await screen.findByRole('button', { name: 'Second object' })).toBeTruthy();
  });

  it('list: hidden when the server has no lists', async () => {
    mount(make('/lists/l1'), { ...DATA, unsupported: ['lists.get'] });
    expect(await screen.findByText('Lists are not available on this server.')).toBeTruthy();
  });

  it('this page: objects from the active tab', async () => {
    mount(make('/page'));
    expect(await screen.findByRole('button', { name: 'First object' })).toBeTruthy();
  });

  it('an unknown path shows not found with a way home', async () => {
    const h = make('/settings');
    mount(h);
    expect(screen.getByText('Nothing to show here.')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Back to start' }));
    await waitFor(() => expect(h.location()).toBe('/'));
  });

  it('a read failure shows under the view as an alert', async () => {
    mount(make('/objects/missing'));
    expect(await screen.findByRole('alert', {}, { timeout: 3000 })).toBeTruthy();
  });

  it('back returns to the previous view', async () => {
    const h = make('/entities/people.ada');
    mount(h);
    fireEvent.click(await screen.findByRole('button', { name: 'Second object' }));
    await screen.findByRole('heading', { name: 'Second object' });
    act(() => screen.getByRole('button', { name: 'Back' }).click());
    await waitFor(() => expect(h.location()).toBe('/entities/people.ada'));
  });
});

describe('route container', () => {
  it('takes its width from the container: no fixed panel width', () => {
    mount(createMemoryHistory('/page'));
    const root = screen.getByTestId('route-root');
    expect(root.className).toContain('w-full');
    expect(root.className).not.toMatch(/\bw-\[|\bmax-w-/);
  });
});
