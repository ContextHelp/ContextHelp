import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { fakeSource, object } from '../../data/testing/fake-source';
import { installDomShims } from '../../ui/testing/dom';
import { memoryRouteStore, memorySwitcherStore } from '../../worker/testing/navigator';
import { FooterAction } from './footer-action';
import { useOpenOptions } from './open-options';
import { Sidebar } from './Sidebar';

/** A tab as a pointer picks it: Radix tabs take mousedown. */
const pick = (el: HTMLElement) => fireEvent.mouseDown(el, { button: 0 });

/** A start view with a primary action, as the capture form has: the button goes to the shell's footer. */
function HomeWithAction() {
  return (
    <form id="home-form">
      <p>capture form</p>
      <FooterAction>
        <button type="submit" form="home-form">
          Capture page
        </button>
      </FooterAction>
    </form>
  );
}

installDomShims();

jest.mock('../../settings', () => ({
  BUILD: { mode: 'production', badge: '', serverUrl: 'https://ctxt.example.test' },
}));

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('sidebar', () => {
  it('opens on the start view (the capture form) with no route handed over', () => {
    render(<Sidebar source={fakeSource()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={() => <p>options view</p>} windowId={3} home={<p>capture form</p>} />);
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
        options={() => <p>options view</p>}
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
        options={() => <p>options view</p>}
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
        options={() => <p>options view</p>}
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

  describe('nav: Capture and Recent', () => {
    const shell = (source = fakeSource({ profiles: [{ slug: 'research', description: '', tags: [], default: true }], activeProfile: 'research', server: 'ctxt.example.test' })) => (
      <Sidebar source={source} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={() => <p>options view</p>} windowId={3} home={<HomeWithAction />} />
    );
    const tabs = () => screen.getByRole('tablist', { name: 'Views' });
    const tab = (name: string) => within(tabs()).getByRole('tab', { name });

    it('opens on Capture; Recent shows Recent captures, and Capture comes back to the form', async () => {
      render(shell());
      expect(within(tabs()).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Capture', 'Recent']);
      expect(tab('Capture').getAttribute('aria-selected')).toBe('true');
      expect(screen.getByText('capture form')).toBeTruthy();
      // No separate link to Recent any more: the nav is the way there.
      expect(screen.queryByRole('button', { name: 'Recent captures' })).toBeNull();
      pick(tab('Recent'));
      expect(await screen.findByRole('heading', { name: 'Recent captures' })).toBeTruthy();
      expect(tab('Recent').getAttribute('aria-selected')).toBe('true');
      expect(tab('Capture').getAttribute('aria-selected')).toBe('false');
      // A place the nav goes, not a step down: no Back.
      expect(screen.queryByRole('button', { name: 'Back' })).toBeNull();
      pick(tab('Capture'));
      expect(await screen.findByText('capture form')).toBeTruthy();
    });

    it('arrow keys move between the tabs and open the one reached; one tab stop', async () => {
      render(shell());
      act(() => tab('Capture').focus());
      expect(tab('Capture').tabIndex).toBe(0);
      expect(tab('Recent').tabIndex).toBe(-1);
      fireEvent.keyDown(tab('Capture'), { key: 'ArrowRight' });
      await waitFor(() => expect(document.activeElement).toBe(tab('Recent')));
      expect(await screen.findByRole('heading', { name: 'Recent captures' })).toBeTruthy();
      fireEvent.keyDown(tab('Recent'), { key: 'ArrowLeft' });
      await waitFor(() => expect(document.activeElement).toBe(tab('Capture')));
      expect(await screen.findByText('capture form')).toBeTruthy();
    });

    it('the selected tab names the view under it; the panel is no tab stop of its own', async () => {
      render(shell());
      const panel = screen.getByRole('tabpanel', { name: 'Capture' });
      expect(panel.contains(screen.getByText('capture form'))).toBe(true);
      // Tab from the nav goes into the view, not to a ring round all of it.
      expect(panel.tabIndex).toBe(-1);
      // The view is the page's main landmark, inside the panel.
      expect(panel.contains(screen.getByRole('main'))).toBe(true);
    });

    it('a view reached from another (an object) selects neither tab, and has its Back', async () => {
      const routes = memoryRouteStore();
      render(
        <Sidebar
          source={fakeSource({ objects: [object('o1', { summaries: ['First object'] })] })}
          routes={routes}
          switcher={memorySwitcherStore()}
          options={() => <p>options view</p>}
          windowId={3}
          home={<HomeWithAction />}
        />,
      );
      await act(async () => {
        await flush();
        await routes.set({ path: '/objects/o1', windowId: 3 });
      });
      expect(await screen.findByRole('heading', { name: 'First object' })).toBeTruthy();
      expect(within(tabs()).getAllByRole('tab').map((t) => t.getAttribute('aria-selected'))).toEqual(['false', 'false']);
      expect(screen.getByRole('button', { name: 'Back' })).toBeTruthy();
      expect(screen.queryByRole('contentinfo')).toBeNull();
      // Tabbing through the nav on the way to the view does not leave it: a tab opens on Enter or Space here.
      act(() => tab('Capture').focus());
      fireEvent.keyDown(tab('Capture'), { key: 'ArrowRight' });
      await act(flush);
      expect(screen.getByRole('heading', { name: 'First object' })).toBeTruthy();
      fireEvent.keyDown(tab('Recent'), { key: 'Enter' });
      expect(await screen.findByRole('heading', { name: 'Recent captures' })).toBeTruthy();
    });
  });

  it("a route handed over while a tab inside the view has focus (the form's kinds) moves focus to the new view", async () => {
    const routes = memoryRouteStore();
    render(
      <Sidebar
        source={fakeSource({ objects: [object('o1', { summaries: ['First object'] })] })}
        routes={routes}
        switcher={memorySwitcherStore()}
        options={() => null}
        windowId={3}
        home={
          <div role="tablist" aria-label="Kind">
            <button role="tab" aria-selected="true">
              Page
            </button>
          </div>
        }
      />,
    );
    act(() => screen.getByRole('tab', { name: 'Page' }).focus());
    await act(async () => {
      await flush();
      await routes.set({ path: '/objects/o1', windowId: 3 });
    });
    const title = await screen.findByRole('heading', { name: 'First object' });
    await waitFor(() => expect(document.activeElement).toBe(title.closest('main > [tabindex="-1"], main [tabindex="-1"]')));
  });

  describe('footer: Saving to and the primary action', () => {
    const source = () =>
      fakeSource({
        profiles: [{ slug: 'research', description: '', tags: [], default: true }],
        activeProfile: 'research',
        server: 'ctxt.example.test',
      });

    it('on Capture: "Saving to server › profile" beside the view\'s primary action, in the footer', async () => {
      render(<Sidebar source={source()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={() => <p>options view</p>} windowId={3} home={<HomeWithAction />} />);
      const footer = screen.getByRole('contentinfo');
      await waitFor(() => expect(within(footer).getByRole('button', { name: 'Saving to ctxt.example.test › research' })).toBeTruthy());
      // The primary action sits after the trigger, at the end of the row.
      const buttons = within(footer).getAllByRole('button');
      expect(buttons.map((b) => b.textContent)).toEqual(['Saving toctxt.example.test › research', 'Capture page']);
      // It still submits the view's form from out here.
      expect(within(footer).getByRole('button', { name: 'Capture page' }).getAttribute('form')).toBe('home-form');
    });

    it('the view scrolls in its own region between the nav and the footer; the footer paints nothing and covers nothing', async () => {
      render(<Sidebar source={source()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={() => <p>options view</p>} windowId={3} home={<HomeWithAction />} />);
      const footer = await screen.findByRole('contentinfo');
      const root = screen.getByTestId('route-root');
      expect(root.className).toMatch(/\bh-dvh\b/);
      expect(root.className).not.toMatch(/\bmin-h-dvh\b/);
      expect(screen.getByRole('main').className).toMatch(/\boverflow-y-auto\b/);
      expect(footer.className).not.toMatch(/\b(sticky|bg-[\w-]+)\b/);
      expect(footer.className).toMatch(/\bshrink-0\b/);
      // The target switcher in it is drawn on the same ground: no fill of its own.
      expect((await screen.findByRole('button', { name: /^Saving to / })).className).not.toMatch(/\bbg-background\b/);
    });

    it('not on Recent, nor while options show', async () => {
      render(<Sidebar source={fakeSource({ connection: 'unreachable' })} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={() => <p>options view</p>} windowId={3} home={<HomeWithAction />} />);
      pick(screen.getByRole('tab', { name: 'Recent' }));
      expect(await screen.findByRole('heading', { name: 'Recent captures' })).toBeTruthy();
      expect(screen.queryByRole('contentinfo')).toBeNull();
      pick(screen.getByRole('tab', { name: 'Capture' }));
      expect(await screen.findByRole('contentinfo')).toBeTruthy();
      fireEvent.click(await screen.findByRole('button', { name: 'Settings' }));
      expect(screen.getByText('options view')).toBeTruthy();
      expect(screen.queryByRole('contentinfo')).toBeNull();
      expect(screen.queryByRole('tablist')).toBeNull();
    });

    it('the switch-profile command from Recent comes back to Capture with the list open', async () => {
      const switcher = memorySwitcherStore();
      render(<Sidebar source={source()} routes={memoryRouteStore()} switcher={switcher} options={() => <p>options view</p>} windowId={3} home={<HomeWithAction />} />);
      pick(screen.getByRole('tab', { name: 'Recent' }));
      expect(await screen.findByRole('heading', { name: 'Recent captures' })).toBeTruthy();
      await act(async () => {
        await switcher.set({ windowId: 3, at: 1 });
      });
      expect(await screen.findByRole('menu')).toBeTruthy();
      // The open menu hides the rest from assistive tech while it is up.
      expect(screen.getByRole('tab', { name: 'Capture', hidden: true }).getAttribute('aria-selected')).toBe('true');
      expect(switcher.get()).toBeNull();
    });

    it('a route handed over while the list is open closes it: back on Capture it stays shut', async () => {
      const switcher = memorySwitcherStore();
      const routes = memoryRouteStore();
      const src = fakeSource({
        profiles: [{ slug: 'research', description: '', tags: [], default: true }],
        activeProfile: 'research',
        server: 'ctxt.example.test',
        objects: [object('o1', { summaries: ['First object'] })],
      });
      render(<Sidebar source={src} routes={routes} switcher={switcher} options={() => <p>options view</p>} windowId={3} home={<HomeWithAction />} />);
      await act(async () => {
        await flush();
        await switcher.set({ windowId: 3, at: 1 });
      });
      expect(await screen.findByRole('menu')).toBeTruthy();
      await act(async () => {
        await routes.set({ path: '/objects/o1', windowId: 3 });
      });
      expect(await screen.findByRole('heading', { name: 'First object' })).toBeTruthy();
      expect(screen.queryByRole('menu')).toBeNull();
      pick(screen.getByRole('tab', { name: 'Capture' }));
      await screen.findByRole('contentinfo', { hidden: true });
      await act(flush);
      expect(screen.queryByRole('menu')).toBeNull();
    });
  });

  it('subscribes to the event feed it is given while mounted', () => {
    const subs: number[] = [];
    let n = 0;
    const events = { subscribe: () => (subs.push(++n), () => void subs.pop()) };
    const { unmount } = render(
      <Sidebar source={fakeSource()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={() => <p>options view</p>} windowId={3} home={<p>capture form</p>} events={events} />,
    );
    expect(subs).toHaveLength(1);
    unmount();
    expect(subs).toHaveLength(0);
  });

  describe('options in the panel', () => {
    const unreachable = () => fakeSource({ connection: 'unreachable' });
    const openOptions = async () => {
      fireEvent.click(await screen.findByRole('button', { name: 'Open settings' }));
    };

    it('"Open settings" shows settings in place of the capture form; their Back returns to the form', async () => {
      render(<Sidebar source={unreachable()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={(close) => <><button type="button" onClick={close}>Back</button><p>options view</p></>} windowId={3} home={<p>capture form</p>} />);
      await openOptions();
      expect(screen.getByText('options view')).toBeTruthy();
      expect(screen.queryByText('capture form')).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
      expect(screen.getByText('capture form')).toBeTruthy();
      expect(screen.queryByText('options view')).toBeNull();
    });

    it("while settings show, the panel's header (mark, server pill, gear) is not drawn; Back brings it back", async () => {
      render(<Sidebar source={fakeSource({ connection: 'connected' })} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={(close) => <><button type="button" onClick={close}>Back</button><p>options view</p></>} windowId={3} home={<p>capture form</p>} />);
      await screen.findByRole('img', { name: 'ctxt' });
      fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
      expect(screen.getByText('options view')).toBeTruthy();
      expect(screen.queryByRole('banner')).toBeNull();
      expect(screen.queryByRole('img', { name: 'ctxt' })).toBeNull();
      expect(screen.queryByRole('button', { name: 'Settings' })).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
      expect(screen.getByRole('img', { name: 'ctxt' })).toBeTruthy();
      expect(screen.getByRole('banner')).toBeTruthy();
      expect(screen.getByRole('button', { name: 'Settings' })).toBeTruthy();
    });

    it('shows settings in a region named Settings', async () => {
      render(<Sidebar source={unreachable()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={(close) => <><button type="button" onClick={close}>Back</button><p>options view</p></>} windowId={3} home={<p>capture form</p>} />);
      await openOptions();
      expect(screen.getByRole('region', { name: 'Settings' }).contains(screen.getByText('options view'))).toBe(true);
    });

    it('closing settings opened from the gear (not drawn while they show) puts focus on the gear', async () => {
      render(<Sidebar source={unreachable()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={(close) => <><button type="button" onClick={close}>Back</button><p>options view</p></>} windowId={3} home={<p>capture form</p>} />);
      const gear = screen.getByRole('button', { name: 'Settings' });
      gear.focus();
      fireEvent.click(gear);
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Settings' }));
    });

    it('while settings show, no connection alert is drawn (the server pages show their own state); Back brings it back', async () => {
      render(<Sidebar source={unreachable()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={(close) => <><button type="button" onClick={close}>Back</button><p>options view</p></>} windowId={3} home={<p>capture form</p>} />);
      await openOptions();
      expect(screen.getByText('options view')).toBeTruthy();
      expect(screen.queryByText('Cannot reach the server.')).toBeNull();
      expect(screen.queryByRole('alert')).toBeNull();
      expect(screen.queryByRole('button', { name: 'Open settings' })).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
      expect(screen.getByText('Cannot reach the server.')).toBeTruthy();
      expect(screen.getByRole('button', { name: 'Open settings' })).toBeTruthy();
    });

    it('the gear opens settings; their Back closes them', async () => {
      render(<Sidebar source={unreachable()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={(close) => <><button type="button" onClick={close}>Back</button><p>options view</p></>} windowId={3} home={<p>capture form</p>} />);
      fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
      expect(screen.getByText('options view')).toBeTruthy();
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
      expect(screen.getByText('capture form')).toBeTruthy();
    });

    it('Back from settings opened from the alert (gone while they show) puts focus on the gear', async () => {
      render(<Sidebar source={unreachable()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={(close) => <><button type="button" onClick={close}>Back</button><p>options view</p></>} windowId={3} home={<p>capture form</p>} />);
      const opener = await screen.findByRole('button', { name: 'Open settings' });
      opener.focus();
      fireEvent.click(opener);
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Settings' }));
    });

    it('a view can open settings on a page of them (Privacy)', async () => {
      function Opener() {
        const open = useOpenOptions();
        return (
          <button type="button" onClick={() => open?.('privacy')}>
            to privacy
          </button>
        );
      }
      render(<Sidebar source={unreachable()} routes={memoryRouteStore()} switcher={memorySwitcherStore()} options={(close, page) => <><button type="button" onClick={close}>Back</button><p>options on {page ?? 'root'}</p></>} windowId={3} home={<Opener />} />);
      fireEvent.click(screen.getByRole('button', { name: 'to privacy' }));
      expect(screen.getByText('options on privacy')).toBeTruthy();
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
      fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
      expect(screen.getByText('options on root')).toBeTruthy();
    });

    it('a route handed over while options show leaves options for that route', async () => {
      const routes = memoryRouteStore();
      render(
        <Sidebar
          source={fakeSource({ connection: 'unreachable', entities: [{ slug: 'people.ada', title: 'Ada' }] })}
          routes={routes}
          switcher={memorySwitcherStore()}
          options={(close) => <><button type="button" onClick={close}>Back</button><p>options view</p></>}
          windowId={3}
          home={<p>capture form</p>}
        />,
      );
      await openOptions();
      await act(async () => {
        await flush();
        await routes.set({ path: '/entities/people.ada', windowId: 3 });
      });
      expect(await screen.findByRole('heading', { name: 'Ada' })).toBeTruthy();
      expect(screen.queryByText('options view')).toBeNull();
    });
  });
});
