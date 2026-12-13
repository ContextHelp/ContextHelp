import { act, render, screen, waitFor } from '@testing-library/react';
import { fakeSource, object } from '../../data/testing/fake-source';
import { memoryRouteStore } from '../../worker/testing/navigator';
import { Sidebar } from './Sidebar';

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('sidebar', () => {
  it('opens on the start view (the capture form) with no route handed over', () => {
    render(<Sidebar source={fakeSource()} routes={memoryRouteStore()} windowId={3} home={<p>capture form</p>} />);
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
});
