import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useSyncExternalStore, type ReactNode } from 'react';
import { DataProvider } from '../data/provider';
import { fakeSource, object, type FakeData } from '../data/testing/fake-source';
import { createHashHistory, createMemoryHistory, type RouteHistory } from './history';
import { RouteRoot } from './RouteRoot';
import { MAX_PARAM } from './targets';

const DATA: FakeData = {
  objects: [
    object('o1', { summaries: ['First object\nmore'], tags: [{ label: 'reading' }], source: 'https://example.test/a' }),
    object('o2', { summaries: ['Second object'] }),
  ],
  entities: [{ slug: 'people.ada', title: 'Ada' }],
  backlinks: { 'people.ada': [object('o2', { summaries: ['Second object'] })] },
  results: { '': [object('o1', { summaries: ['First object'] })] },
  lists: [{ id: 'l1', title: 'Reading list', items: [object('o2', { summaries: ['Second object'] })] }],
  page: { url: 'https://example.com/post', title: 'A page', total: 1, object: object('o1', { summaries: ['First object'] }) },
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
    const title = await screen.findByRole('heading', { name: 'First object', level: 2 });
    expect(title.tagName).toBe('H2');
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
    // The route caps a query like an id; the field never takes a longer one.
    expect(screen.getByRole('searchbox', { name: 'Search' }).getAttribute('maxlength')).toBe(String(MAX_PARAM));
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

  it('this page: the object from the active tab', async () => {
    mount(make('/page'));
    expect(await screen.findByRole('heading', { name: 'This page' })).toBeTruthy();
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

describe('object source link', () => {
  const withSource = (source: string): FakeData => ({ ...DATA, objects: [object('o1', { summaries: ['First object'], source })] });

  it.each(['https://example.test/a', 'http://example.test/a'])('%s renders one link that opens apart', async (source) => {
    mount(createMemoryHistory('/objects/o1'), withSource(source));
    await screen.findByRole('heading', { name: 'First object' });
    const links = screen.getAllByRole('link');
    expect(links).toHaveLength(1);
    expect(links[0].getAttribute('href')).toBe(source);
    expect(links[0].getAttribute('rel')?.split(' ').sort()).toEqual(['noopener', 'noreferrer']);
  });

  it.each([
    'javascript:alert(1)',
    'data:text/html,<p>x</p>',
    'chrome-extension://abcdefghijklmnop/options.html',
    'moz-extension://0b3c1d2e/options.html',
    'file:///etc/passwd',
    'not a url',
  ])('%s renders as text, never a link', async (source) => {
    mount(createMemoryHistory('/objects/o1'), withSource(source));
    await screen.findByRole('heading', { name: 'First object' });
    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.getByText(source)).toBeTruthy();
  });
});

describe('route container', () => {
  it('takes its width from the container: no fixed panel width', () => {
    mount(createMemoryHistory('/page'));
    const root = screen.getByTestId('route-root');
    expect(root.className).toContain('w-full');
    expect(root.className).not.toMatch(/\bw-\[|\bmax-w-/);
  });

  it('the view is the main landmark, between the header and footer slots', () => {
    render(
      <DataProvider source={fakeSource(DATA)}>
        <RouteRoot history={createMemoryHistory('/')} home={<p>capture form</p>} header={<header>top</header>} footer={<footer>bottom</footer>} />
      </DataProvider>,
    );
    const root = screen.getByTestId('route-root');
    expect(Array.from(root.children).map((e) => e.tagName)).toEqual(['HEADER', 'MAIN', 'FOOTER']);
    expect(within(screen.getByRole('main')).getByText('capture form')).toBeTruthy();
    expect(screen.getByRole('banner').textContent).toBe('top');
    expect(screen.getByRole('contentinfo').textContent).toBe('bottom');
  });

  it('a frame wraps the main landmark; a view given in place of the route fills it', () => {
    render(
      <DataProvider source={fakeSource(DATA)}>
        <RouteRoot
          history={createMemoryHistory('/')}
          home={<p>capture form</p>}
          view={<p>options view</p>}
          frame={(v) => <section aria-label="Frame">{v}</section>}
        />
      </DataProvider>,
    );
    const main = within(screen.getByRole('region', { name: 'Frame' })).getByRole('main');
    expect(within(main).getByText('options view')).toBeTruthy();
    expect(screen.queryByText('capture form')).toBeNull();
  });
});

describe('focus after a route change', () => {
  /** A surface whose frame and header follow the route, as the sidebar's do. */
  function Surface({ history, header }: { history: RouteHistory; header: ReactNode }) {
    const location = useSyncExternalStore(history.subscribe, history.location, history.location);
    return (
      <RouteRoot
        history={history}
        home={<p>capture form</p>}
        header={header}
        frame={(v) => (location === '/' ? <div data-testid="home-frame">{v}</div> : v)}
      />
    );
  }

  function mountSurface(header: ReactNode = null) {
    const history = createMemoryHistory('/');
    render(
      <DataProvider source={fakeSource(DATA)}>
        <Surface history={history} header={header} />
      </DataProvider>,
    );
    return history;
  }

  it('moves to the new view, also when the frame around it changes with the route', async () => {
    const history = mountSurface();
    act(() => history.push('/objects/o1'));
    const title = await screen.findByRole('heading', { name: 'First object' });
    await waitFor(() => expect(document.activeElement).toBe(title.closest('main > [tabindex="-1"], main [tabindex="-1"]')));
  });

  it("stays on the nav's tab, so arrow keys go on through the nav; any other tab gives way to the view", async () => {
    const history = mountSurface(
      <>
        <div role="tablist" aria-label="Nav" data-route-nav="">
          <button role="tab" aria-selected="true">
            Nav tab
          </button>
        </div>
        <div role="tablist" aria-label="Other">
          <button role="tab" aria-selected="true">
            Other tab
          </button>
        </div>
      </>,
    );
    const nav = screen.getByRole('tab', { name: 'Nav tab' });
    act(() => nav.focus());
    act(() => history.push('/objects/o1'));
    await screen.findByRole('heading', { name: 'First object' });
    expect(document.activeElement).toBe(nav);

    act(() => screen.getByRole('tab', { name: 'Other tab' }).focus());
    act(() => history.push('/objects/o2'));
    const title = await screen.findByRole('heading', { name: 'Second object' });
    await waitFor(() => expect(document.activeElement).toBe(title.closest('main > [tabindex="-1"], main [tabindex="-1"]')));
  });
});
