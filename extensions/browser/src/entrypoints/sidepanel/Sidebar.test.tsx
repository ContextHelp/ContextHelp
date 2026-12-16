import { act, render, screen, waitFor } from '@testing-library/react';
import { fakeSource, object } from '../../data/testing/fake-source';
import { memoryRouteStore, memorySwitcherStore } from '../../worker/testing/navigator';
import { Sidebar } from './Sidebar';

jest.mock('../../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('sidebar', () => {
  it('opens on the start view (the capture form) with no route handed over', () => {
    render(<Sidebar source={fakeSource()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} openOptions={() => undefined} windowId={3} home={<p>capture form</p>} />);
    expect(screen.getByText('capture form')).toBeTruthy();
  });

  it('opens the route the worker handed over, in memory: the page URL stays put', async () => {
    const routes = memoryRouteStore();
    await routes.set({ path: '/objects/o1', windowId: 3 });
    const before = window.location.href;
    render(
      <Sidebar
        source={fakeSource({ objects: [object('o1', { summaries: ['First object'] })] })}
        routes={routes}
        switcher={memorySwitcherStore()}
        openOptions={() => undefined}
        windowId={3}
        home={<p>capture form</p>}
      />,
    );
    expect(await screen.findByRole('heading', { name: 'First object' })).toBeTruthy();
    expect(window.location.href).toBe(before);
    expect(routes.get()).toBeNull();
  });

  it('follows a route handed over while open, and back returns to the start view', async () => {
    const routes = memoryRouteStore();
    render(
      <Sidebar
        source={fakeSource({ entities: [{ slug: 'people.ada', title: 'Ada' }] })}
        routes={routes}
        switcher={memorySwitcherStore()}
        openOptions={() => undefined}
        windowId={3}
        home={<p>capture form</p>}
      />,
    );
    await act(async () => {
      await flush();
      await routes.set({ path: '/entities/people.ada', windowId: 3 });
    });
    expect(await screen.findByRole('heading', { name: 'Ada' })).toBeTruthy();
    act(() => screen.getByRole('button', { name: 'Back' }).click());
    await waitFor(() => expect(screen.getByText('capture form')).toBeTruthy());
  });

  it("a route for another window waits; once the sidebar acts on that window, it is taken", async () => {
    const routes = memoryRouteStore();
    await routes.set({ path: '/entities/people.ada', windowId: 2 });
    const sidebar = (windowId: number) => (
      <Sidebar
        source={fakeSource({ entities: [{ slug: 'people.ada', title: 'Ada' }] })}
        routes={routes}
        switcher={memorySwitcherStore()}
        openOptions={() => undefined}
        windowId={windowId}
        home={<p>capture form</p>}
      />
    );
    const view = render(sidebar(3));
    await act(flush);
    expect(screen.getByText('capture form')).toBeTruthy();
    expect(routes.get()).toEqual({ path: '/entities/people.ada', windowId: 2 });
    view.rerender(sidebar(2));
    expect(await screen.findByRole('heading', { name: 'Ada' })).toBeTruthy();
    expect(routes.get()).toBeNull();
  });

  it('opens Recent captures from the start view; the link hides while it is open', async () => {
    render(<Sidebar source={fakeSource()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} openOptions={() => undefined} windowId={3} home={<p>capture form</p>} />);
    act(() => screen.getByRole('button', { name: 'Recent captures' }).click());
    expect(await screen.findByRole('heading', { name: 'Recent captures' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Recent captures' })).toBeNull();
  });

  it('subscribes to the event feed it is given while mounted', () => {
    const subs: number[] = [];
    let n = 0;
    const events = { subscribe: () => (subs.push(++n), () => void subs.pop()) };
    const { unmount } = render(
      <Sidebar source={fakeSource()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} openOptions={() => undefined} windowId={3} home={<p>capture form</p>} events={events} />,
    );
    expect(subs).toHaveLength(1);
    unmount();
    expect(subs).toHaveLength(0);
  });
});
